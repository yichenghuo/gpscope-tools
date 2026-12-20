// Package storage stores the frontier and versioned archive in one PostgreSQL
// schema. A dedicated connection holds the single-writer advisory lock.
package storage

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"gpscope/internal/discovery"
)

//go:embed schema.sql
var schema string

var (
	ErrInUse           = errors.New("another writer is using this archive")
	ErrAccountMismatch = errors.New("archive belongs to another Telegram account")
)

type Store struct {
	conn *pgx.Conn
}

func Open(ctx context.Context, dsn string, writer bool) (*Store, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL configuration")
	}
	cfg.RuntimeParams["search_path"] = "gpscope"
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if writer {
		var locked bool
		err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtext('gpscope'), 1)").Scan(&locked)
		if err != nil || !locked {
			_ = conn.Close(ctx)
			if err != nil {
				return nil, err
			}
			return nil, ErrInUse
		}
	}
	return &Store{conn: conn}, nil
}

func (s *Store) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.conn.Close(ctx)
}

func (s *Store) Init(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.conn, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, schema)
		return err
	})
}

// Start binds account-specific access hashes to one identity. Repeating the
// same seed file preserves progress, including completed and skipped links.
func (s *Store) Start(ctx context.Context, accountID int64, seeds []discovery.Link, rescan bool) error {
	digest := sha256.Sum256([]byte("gpscope/account/" + strconv.FormatInt(accountID, 10)))
	return pgx.BeginFunc(ctx, s.conn, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE crawl_state SET account_digest = $1
			WHERE account_digest IS NULL OR account_digest = $1`, digest[:])
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrAccountMismatch
		}
		for _, seed := range seeds {
			if _, err := tx.Exec(ctx, `
				INSERT INTO links(kind, value, is_seed) VALUES ($1, $2, true)
				ON CONFLICT (kind, value) DO UPDATE SET is_seed = true
				WHERE NOT links.is_seed`, seed.Kind, seed.Value); err != nil {
				return err
			}
		}
		if rescan {
			_, err = tx.Exec(ctx, `UPDATE history_jobs SET status = 'pending', offset_id = 0,
				queue_no = nextval('frontier_order'), updated_at = now() WHERE status = 'done'`)
		}
		return err
	})
}

func (s *Store) Pause(ctx context.Context, duration time.Duration) error {
	_, err := s.conn.Exec(ctx, `UPDATE crawl_state SET resume_after =
		greatest(resume_after, now() + $1 * interval '1 millisecond')`, duration.Milliseconds())
	return err
}

func (s *Store) RemainingPause(ctx context.Context) (time.Duration, error) {
	var ms int64
	err := s.conn.QueryRow(ctx, `SELECT greatest(0, ceil(extract(epoch FROM
		(resume_after - now())) * 1000))::bigint FROM crawl_state`).Scan(&ms)
	return time.Duration(ms) * time.Millisecond, err
}

type Counts struct {
	Seeds, PendingLinks, SkippedLinks         int64
	PendingPeers, DonePeers, UnavailablePeers int64
	Messages, Versions                        int64
}

func (s *Store) Counts(ctx context.Context) (Counts, error) {
	var c Counts
	err := s.conn.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM links WHERE is_seed),
		       (SELECT count(*) FROM links WHERE status = 'pending'),
		       (SELECT count(*) FROM links WHERE status = 'skipped'),
		       (SELECT count(*) FROM history_jobs WHERE status = 'pending'),
		       (SELECT count(*) FROM history_jobs WHERE status = 'done'),
		       (SELECT count(*) FROM history_jobs WHERE status = 'unavailable'),
		       (SELECT count(*) FROM messages), (SELECT count(*) FROM message_versions)`).
		Scan(&c.Seeds, &c.PendingLinks, &c.SkippedLinks, &c.PendingPeers,
			&c.DonePeers, &c.UnavailablePeers, &c.Messages, &c.Versions)
	return c, err
}
