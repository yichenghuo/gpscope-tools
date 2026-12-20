package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"gpscope/internal/crawl"
	"gpscope/internal/discovery"
)

// Both beta links point to the same peer, which links back to the seed.
type fixtureSource struct{ edited bool }

func (fixtureSource) Resolve(_ context.Context, link discovery.Link) (crawl.Peer, error) {
	switch link.Value {
	case "fixture_alpha":
		return crawl.Peer{ID: 1, AccessHash: 10, Username: link.Value, Kind: "broadcast"}, nil
	case "fixture_beta", "fixture_alias":
		return crawl.Peer{ID: 2, AccessHash: 20, Username: "fixture_beta", Kind: "megagroup"}, nil
	default:
		return crawl.Peer{}, crawl.ErrNotPublic
	}
}

func (src fixtureSource) History(_ context.Context, peer crawl.Peer, offset, _ int) (crawl.Page, error) {
	if offset != 0 {
		return crawl.Page{Done: true, NextOffset: offset}, nil
	}
	msg := crawl.Message{ID: 5, SentAt: time.Unix(100, 0), Text: "@fixture_alpha",
		SenderPeerKind: "channel", SenderTelegramID: peer.ID}
	if peer.ID == 1 {
		msg.Text = "@fixture_beta @fixture_alias t.me/+SyntheticInvite"
		if src.edited {
			edit := msg.SentAt.Add(time.Minute)
			msg.EditDate, msg.Pinned = &edit, true
			msg.Text += " edited"
		}
	}
	hash := sha256.Sum256([]byte(msg.Text))
	msg.ContentHash, msg.Links = hash[:], discovery.Extract(msg.Text)
	return crawl.Page{NextOffset: msg.ID, Messages: []crawl.Message{msg}}, nil
}

// Use a fresh, disposable database per run. Leave the schema for inspection.
func TestPostgresTraversal(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("GPSCOPE_TEST_DSN"))
	if dsn == "" {
		t.Skip("set GPSCOPE_TEST_DSN to an empty disposable PostgreSQL database")
	}
	ctx := t.Context()
	db, err := Open(ctx, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var occupied bool
	must(db.conn.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM pg_namespace WHERE nspname NOT IN ('public', 'information_schema')
			AND left(nspname, 3) <> 'pg_')
		OR EXISTS (SELECT FROM pg_class WHERE relnamespace = to_regnamespace('public'))`).Scan(&occupied))
	if occupied {
		t.Fatal("refusing to run in a nonempty database")
	}
	// Fail atomically if another process created the schema since our check.
	_, err = db.conn.Exec(ctx, "CREATE SCHEMA gpscope")
	must(err)
	must(db.Init(ctx))
	seeds := discovery.Extract("@fixture_alpha")
	must(db.Start(ctx, 7, seeds, false))
	if err := db.Start(ctx, 8, seeds, false); !errors.Is(err, ErrAccountMismatch) {
		t.Fatalf("account change returned %v", err)
	}

	var src fixtureSource
	run := func(limit, steps int, exhausted bool) {
		t.Helper()
		result, err := crawl.Run(ctx, src, db, crawl.Options{PageSize: 10, MaxSteps: limit})
		must(err)
		if result.Steps != steps || result.Exhausted != exhausted {
			t.Fatalf("unexpected traversal result %+v", result)
		}
	}
	checkCounts := func(want Counts) {
		t.Helper()
		got, err := db.Counts(ctx)
		must(err)
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	run(1, 1, false)
	job, err := db.Next(ctx)
	must(err)
	if job == nil || job.Peer.ID != 1 {
		t.Fatal("missing seed history job")
	}
	// A malformed second message must roll back the first and its outgoing links.
	page, err := src.History(ctx, job.Peer, 0, 10)
	must(err)
	page.Messages = append(page.Messages, crawl.Message{ID: 4, SentAt: time.Unix(90, 0)})
	page.NextOffset = 4
	if err := db.SavePage(ctx, *job, page); err == nil {
		t.Fatal("accepted missing content hash")
	}
	checkCounts(Counts{Seeds: 1, PendingPeers: 1})
	run(1, 1, false)
	checkCounts(Counts{Seeds: 1, PendingPeers: 1, PendingLinks: 3, Messages: 1, Versions: 1})
	must(db.Start(ctx, 7, seeds, false))
	run(12, 6, true)
	checkCounts(Counts{Seeds: 1, SkippedLinks: 1, DonePeers: 2, Messages: 2, Versions: 2})

	src.edited = true
	must(db.Start(ctx, 7, seeds, true))
	run(12, 4, true)
	checkCounts(Counts{Seeds: 1, SkippedLinks: 1, DonePeers: 2, Messages: 2, Versions: 3})
	var edited bool
	var sources, links int
	must(db.conn.QueryRow(ctx, `
		SELECT pinned AND text LIKE '% edited', (SELECT count(*) FROM message_sources),
		       (SELECT count(*) FROM link_sources)
		FROM current_messages WHERE peer_id = 1 AND telegram_id = 5`).Scan(&edited, &sources, &links))
	if !edited || sources != 4 || links != 7 {
		t.Fatalf("edited=%v, message sources=%d, link sources=%d", edited, sources, links)
	}
	must(db.Pause(ctx, time.Minute))
	wait, err := db.RemainingPause(ctx)
	must(err)
	if wait <= 0 || wait > time.Minute {
		t.Fatalf("invalid persisted pause %s", wait)
	}
	_, err = db.conn.Exec(ctx, "UPDATE crawl_state SET resume_after = NULL")
	must(err)
}
