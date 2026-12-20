package storage

import (
	"context"
	_ "embed"
	"errors"

	"github.com/jackc/pgx/v5"

	"gpscope/internal/crawl"
)

//go:embed message.sql
var messageSQL string

// SavePage commits the observations, every discovered edge, and the new
// history offset together. A crash leaves either the old or the new frontier.
func (s *Store) SavePage(ctx context.Context, job crawl.Job, page crawl.Page) error {
	return pgx.BeginFunc(ctx, s.conn, func(tx pgx.Tx) error {
		peerID := job.Peer.ID
		if page.Peer != nil {
			if page.Peer.ID != peerID {
				return errors.New("history peer mismatch")
			}
			if err := savePeer(ctx, tx, *page.Peer); err != nil {
				return err
			}
		}
		var next *int
		status := "done"
		if !page.Done {
			next, status = &page.NextOffset, "pending"
		}
		var pageID int64
		err := tx.QueryRow(ctx, `
			INSERT INTO history_pages(peer_id, request_offset_id, next_offset_id, message_count)
			VALUES ($1, $2, $3, $4) RETURNING id`,
			peerID, job.Offset, next, len(page.Messages)).Scan(&pageID)
		if err != nil {
			return err
		}

		var batch pgx.Batch
		for _, message := range page.Messages {
			if err := queueMessage(&batch, peerID, pageID, message); err != nil {
				return err
			}
		}
		if batch.Len() != 0 {
			if err := tx.SendBatch(ctx, &batch).Close(); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE history_jobs
			SET offset_id = coalesce($1, offset_id), status = $2,
			    queue_no = nextval('frontier_order'), updated_at = now()
			WHERE peer_id = $3 AND status = 'pending' AND offset_id = $4`,
			next, status, peerID, job.Offset)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("stale history cursor")
		}
		return nil
	})
}

func queueMessage(batch *pgx.Batch, peerID, pageID int64, msg crawl.Message) error {
	raw, codec, size, err := EncodePayload(msg.RawTL)
	if err != nil {
		return err
	}
	kinds, values := make([]string, len(msg.Links)), make([]string, len(msg.Links))
	for i, link := range msg.Links {
		kinds[i], values[i] = link.Kind, link.Value
	}
	batch.Queue(messageSQL, pgx.StrictNamedArgs{
		"peer": peerID, "page": pageID, "id": msg.ID, "album": msg.GroupedID,
		"sent": msg.SentAt, "edit": msg.EditDate, "hash": msg.ContentHash,
		"text": cleanText(msg.Text), "pinned": msg.Pinned,
		"sender_kind": msg.SenderPeerKind, "sender": msg.SenderTelegramID,
		"author": cleanText(msg.PostAuthor), "raw": raw, "codec": codec, "size": size,
		"kinds": kinds, "values": values,
	})
	return nil
}
