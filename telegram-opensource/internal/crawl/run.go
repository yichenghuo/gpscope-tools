package crawl

import (
	"context"
	"errors"
	"time"

	"github.com/gotd/td/tgerr"

	"gpscope/internal/discovery"
)

// A job resolves one identifier (LinkID != 0) or reads one history page.
// Reading a job never advances it. A failed request is safe to repeat.
type Job struct {
	LinkID int64
	Link   discovery.Link
	Peer   Peer
	Offset int
}

type Archive interface {
	Next(context.Context) (*Job, error)
	ResolveLink(context.Context, Job, Peer) error
	SavePage(context.Context, Job, Page) error
	Skip(context.Context, Job) error
	Pause(context.Context, time.Duration) error
	RemainingPause(context.Context) (time.Duration, error)
}

type Options struct {
	PageSize int
	MaxSteps int
	OnWait   func(time.Duration)
}

type Result struct {
	Steps     int
	Exhausted bool
}

// Run shares one persistent frontier between all seeds. A step is one attempted
// resolution or history request, including an unsuccessful attempt.
func Run(ctx context.Context, src Source, db Archive, opts Options) (Result, error) {
	var result Result
	if opts.PageSize < 1 || opts.PageSize > 100 || opts.MaxSteps < 0 {
		return result, errors.New("invalid crawl limits")
	}
	delay, err := db.RemainingPause(ctx)
	if err != nil {
		return result, err
	}
	for {
		job, err := db.Next(ctx)
		if err != nil {
			return result, err
		}
		if job == nil {
			result.Exhausted = true
			return result, nil
		}
		if opts.MaxSteps > 0 && result.Steps >= opts.MaxSteps {
			return result, nil
		}
		if delay > 0 {
			if opts.OnWait != nil {
				opts.OnWait(delay)
			}
			select {
			case <-ctx.Done():
				return result, ctx.Err()
			case <-time.After(delay):
			}
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.Steps++
		delay = 0
		err = step(ctx, src, db, *job, opts.PageSize)
		switch {
		case err == nil:
		case ctx.Err() != nil:
			return result, ctx.Err()
		case errors.Is(err, ErrNotPublic), tgerr.Is(err, "USERNAME_INVALID",
			"USERNAME_NOT_OCCUPIED", "INVITE_HASH_EMPTY", "INVITE_HASH_INVALID",
			"INVITE_HASH_EXPIRED", "CHANNEL_INVALID", "CHANNEL_PRIVATE",
			"CHAT_ID_INVALID", "PEER_ID_INVALID", "CHAT_ADMIN_REQUIRED"):
			if err := db.Skip(ctx, *job); err != nil {
				return result, err
			}
		default:
			wait, limited := tgerr.AsFloodWait(err)
			if !limited {
				// An unknown error must not silently shrink the frontier.
				return result, err
			}
			delay = wait + time.Second
			if err := db.Pause(ctx, delay); err != nil {
				return result, err
			}
		}
	}
}

func step(ctx context.Context, src Source, db Archive, job Job, limit int) error {
	if job.LinkID != 0 {
		peer, err := src.Resolve(ctx, job.Link)
		if err != nil {
			return err
		}
		return db.ResolveLink(ctx, job, peer)
	}
	page, err := src.History(ctx, job.Peer, job.Offset, limit)
	if err != nil {
		return err
	}
	if !page.Done && (page.NextOffset <= 0 || (job.Offset > 0 && page.NextOffset >= job.Offset)) {
		return errors.New("history cursor did not decrease")
	}
	return db.SavePage(ctx, job, page)
}
