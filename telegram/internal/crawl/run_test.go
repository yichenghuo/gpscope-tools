package crawl

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/tgerr"

	"gpscope/internal/discovery"
)

// Only resolution is expected in these tests. Unexpected history or commit
// calls fail the test through the unimplemented embedded interfaces.
type pendingLink struct {
	Archive
	Source
	err     error
	skipped bool
	wait    time.Duration
}

func (l *pendingLink) Next(context.Context) (*Job, error) {
	if l.skipped {
		return nil, nil
	}
	return &Job{LinkID: 1}, nil
}

func (l *pendingLink) Resolve(context.Context, discovery.Link) (Peer, error) {
	return Peer{}, l.err
}

func (l *pendingLink) Skip(context.Context, Job) error {
	l.skipped = true
	return nil
}

func (l *pendingLink) Pause(_ context.Context, d time.Duration) error {
	l.wait = d
	return nil
}

func (l *pendingLink) RemainingPause(context.Context) (time.Duration, error) {
	return l.wait, nil
}

func TestWaitAndResume(t *testing.T) {
	link := &pendingLink{err: tgerr.New(420, "FLOOD_WAIT_300")}
	opts := Options{PageSize: 1, MaxSteps: 1}
	result, err := Run(t.Context(), link, link, opts)
	if err != nil || result.Exhausted || link.wait < 300*time.Second {
		t.Fatalf("wait was lost, result=%+v wait=%v err=%v", result, link.wait, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts.OnWait = func(d time.Duration) { cancel() }
	result, err = Run(ctx, link, link, opts)
	if !errors.Is(err, context.Canceled) || result.Steps != 0 {
		t.Fatal("resume issued a request before the pause expired")
	}
}

func TestResolutionFailures(t *testing.T) {
	opts := Options{PageSize: 10, MaxSteps: 1}
	link := &pendingLink{err: errors.New("connection lost")}
	if _, err := Run(t.Context(), link, link, opts); !errors.Is(err, link.err) || link.skipped {
		t.Fatal("unexpected error discarded a pending link")
	}
	link.err = tgerr.New(400, "USERNAME_NOT_OCCUPIED")
	if result, err := Run(t.Context(), link, link, opts); err != nil || !result.Exhausted {
		t.Fatal("invalid username prevented exhaustion")
	}
}
