// Package crawl walks public Telegram channels and supergroups from supplied seeds.
package crawl

import (
	"context"
	"errors"
	"time"

	"gpscope/internal/discovery"
)

// ErrNotPublic also covers invites without a verifiable public peer identity.
var ErrNotPublic = errors.New("no accessible public channel or supergroup")

// Telegram uses the channel ID namespace for both broadcasts and supergroups.
// AccessHash is scoped to the authorized Telegram account.
type Peer struct {
	ID, AccessHash        int64
	Username, Title, Kind string
}

type Message struct {
	ID               int
	SentAt           time.Time
	EditDate         *time.Time
	GroupedID        int64
	SenderPeerKind   string
	SenderTelegramID int64
	PostAuthor       string
	Text             string
	Pinned           bool
	ContentHash      []byte
	RawTL            []byte
	Links            []discovery.Link
}

type Page struct {
	Peer       *Peer
	Messages   []Message
	NextOffset int
	Done       bool
}

type Source interface {
	Resolve(context.Context, discovery.Link) (Peer, error)
	History(ctx context.Context, peer Peer, offset, limit int) (Page, error)
}
