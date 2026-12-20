package storage

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"gpscope/internal/crawl"
)

// Take the older of the two queue heads. A nonempty history page goes
// back to the tail so a large channel cannot monopolize the crawler.
func (s *Store) Next(ctx context.Context) (*crawl.Job, error) {
	var job crawl.Job
	err := s.conn.QueryRow(ctx, `
		WITH head AS (
			(SELECT queue_no, id AS link_id, NULL::bigint AS peer_id
			 FROM links WHERE status = 'pending' ORDER BY queue_no LIMIT 1)
			UNION ALL
			(SELECT queue_no, NULL::bigint, peer_id
			 FROM history_jobs WHERE status = 'pending' ORDER BY queue_no LIMIT 1)
			ORDER BY queue_no LIMIT 1
		)
		SELECT coalesce(l.id, 0), coalesce(l.kind, ''), coalesce(l.value, ''),
		       coalesce(p.peer_id, 0), coalesce(p.kind, ''), coalesce(p.username, ''),
		       coalesce(p.title, ''), coalesce(p.access_hash, 0), coalesce(h.offset_id, 0)
		FROM head
		LEFT JOIN links l ON head.link_id = l.id
		LEFT JOIN peers p ON head.peer_id = p.peer_id
		LEFT JOIN history_jobs h ON head.peer_id = h.peer_id`).
		Scan(&job.LinkID, &job.Link.Kind, &job.Link.Value,
			&job.Peer.ID, &job.Peer.Kind, &job.Peer.Username,
			&job.Peer.Title, &job.Peer.AccessHash, &job.Offset)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &job, err
}

func (s *Store) Skip(ctx context.Context, job crawl.Job) error {
	if job.LinkID != 0 {
		_, err := s.conn.Exec(ctx, `UPDATE links SET status = 'skipped',
			checked_at = now() WHERE id = $1 AND status = 'pending'`, job.LinkID)
		return err
	}
	_, err := s.conn.Exec(ctx, `UPDATE history_jobs SET status = 'unavailable',
		updated_at = now() WHERE peer_id = $1 AND status = 'pending'`, job.Peer.ID)
	return err
}

func (s *Store) ResolveLink(ctx context.Context, job crawl.Job, peer crawl.Peer) error {
	return pgx.BeginFunc(ctx, s.conn, func(tx pgx.Tx) error {
		if err := savePeer(ctx, tx, peer); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO history_jobs(peer_id)
			VALUES ($1) ON CONFLICT DO NOTHING`, peer.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE links SET status = 'resolved', peer_id = $1,
			checked_at = now() WHERE id = $2 AND status = 'pending'`, peer.ID, job.LinkID)
		return err
	})
}

func savePeer(ctx context.Context, tx pgx.Tx, peer crawl.Peer) error {
	title := cleanText(peer.Title)
	_, err := tx.Exec(ctx, `
		INSERT INTO peers(peer_id, kind, username, title, access_hash)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (peer_id) DO UPDATE SET kind = excluded.kind,
		    username = excluded.username, title = excluded.title,
		    access_hash = excluded.access_hash, last_seen_at = now()`,
		peer.ID, peer.Kind, peer.Username, title, peer.AccessHash)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO peer_versions(peer_id, kind, username, title)
		SELECT $1, $2, $3, $4 WHERE NOT EXISTS (
		    SELECT 1 FROM (
		        SELECT kind, username, title FROM peer_versions
		        WHERE peer_id = $1 ORDER BY id DESC LIMIT 1
		    ) last WHERE kind = $2 AND username = $3 AND title = $4
		)`, peer.ID, peer.Kind, peer.Username, title)
	return err
}

// PostgreSQL text cannot contain NUL. The optional TL payload is unmodified.
func cleanText(value string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(value, "\uFFFD"), "\x00", "\uFFFD")
}
