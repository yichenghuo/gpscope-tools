// Package telegram adapts Telegram's read-only discovery and history RPCs.
package telegram

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/gotd/td/tg"

	"gpscope/internal/crawl"
	"gpscope/internal/discovery"
)

// API is the complete set of RPCs used by the crawler after authentication.
type API interface {
	ContactsResolveUsername(context.Context, *tg.ContactsResolveUsernameRequest) (*tg.ContactsResolvedPeer, error)
	MessagesCheckChatInvite(context.Context, string) (tg.ChatInviteClass, error)
	MessagesGetHistory(context.Context, *tg.MessagesGetHistoryRequest) (tg.MessagesMessagesClass, error)
}

type Client struct {
	api         API
	keepRaw     bool
	interval    time.Duration
	nextRequest time.Time
}

func New(api API, keepRaw bool, interval time.Duration) *Client {
	return &Client{api: api, keepRaw: keepRaw, interval: interval}
}

// The single worker paces all discovery RPCs, including identity rechecks.
func (c *Client) wait(ctx context.Context) error {
	if delay := time.Until(c.nextRequest); delay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	c.nextRequest = time.Now().Add(c.interval)
	return ctx.Err()
}

// Resolve never joins a chat. An invitation preview without a concrete public
// channel cannot supply an identity or an access hash for history requests.
func (c *Client) Resolve(ctx context.Context, link discovery.Link) (crawl.Peer, error) {
	if err := c.wait(ctx); err != nil {
		return crawl.Peer{}, err
	}
	var channel *tg.Channel
	switch link.Kind {
	case discovery.Username:
		found, err := c.api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: link.Value})
		if err != nil {
			return crawl.Peer{}, err
		}
		target, ok := found.Peer.(*tg.PeerChannel)
		if !ok {
			return crawl.Peer{}, crawl.ErrNotPublic
		}
		for _, chat := range found.Chats {
			if ch, ok := chat.(*tg.Channel); ok && ch.ID == target.ChannelID {
				channel = ch
				break
			}
		}
	case discovery.Invite:
		invite, err := c.api.MessagesCheckChatInvite(ctx, link.Value)
		if err != nil {
			return crawl.Peer{}, err
		}
		switch v := invite.(type) {
		case *tg.ChatInviteAlready:
			channel, _ = v.Chat.(*tg.Channel)
		case *tg.ChatInvitePeek:
			channel, _ = v.Chat.(*tg.Channel)
		}
	default:
		return crawl.Peer{}, errors.New("unsupported Telegram link kind")
	}
	return publicPeer(channel)
}

func publicPeer(channel *tg.Channel) (crawl.Peer, error) {
	if channel == nil || channel.ID <= 0 || channel.Min || channel.AccessHash == 0 {
		return crawl.Peer{}, crawl.ErrNotPublic
	}
	name := publicUsername(channel)
	if name == "" {
		return crawl.Peer{}, crawl.ErrNotPublic
	}
	kind := "broadcast"
	if channel.Megagroup {
		kind = "megagroup"
	}
	return crawl.Peer{
		ID: channel.ID, AccessHash: channel.AccessHash, Username: name,
		Title: channel.Title, Kind: kind,
	}, nil
}

// Left is normal for a reader who has never joined a public channel.
func publicUsername(ch *tg.Channel) string {
	if ch.Restricted || ch.Monoforum || (!ch.Broadcast && !ch.Megagroup) {
		return ""
	}
	if ch.Username != "" {
		return strings.ToLower(ch.Username)
	}
	for _, alias := range ch.Usernames {
		if alias.Active && alias.Username != "" {
			return strings.ToLower(alias.Username)
		}
	}
	return ""
}

func (c *Client) History(ctx context.Context, peer crawl.Peer, offset, limit int) (crawl.Page, error) {
	if err := c.wait(ctx); err != nil {
		return crawl.Page{}, err
	}
	response, err := c.api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{
		Peer:     &tg.InputPeerChannel{ChannelID: peer.ID, AccessHash: peer.AccessHash},
		OffsetID: offset, Limit: limit,
	})
	if err != nil {
		return crawl.Page{}, err
	}
	history, ok := response.AsModified()
	if !ok {
		// We never send a cache hash, so NotModified cannot prove exhaustion.
		return crawl.Page{}, errors.New("unexpected unmodified history response")
	}
	var page crawl.Page
	for _, chat := range history.GetChats() {
		switch ch := chat.(type) {
		case *tg.ChannelForbidden:
			if ch.ID == peer.ID {
				return crawl.Page{}, crawl.ErrNotPublic
			}
		case *tg.Channel:
			if ch.ID != peer.ID {
				continue
			}
			if ch.Restricted || ch.Monoforum || (!ch.Min && publicUsername(ch) == "") {
				return crawl.Page{}, crawl.ErrNotPublic
			}
			if current, err := publicPeer(ch); err == nil {
				page.Peer = &current
			}
		}
	}
	messages := history.GetMessages()
	if len(messages) == 0 {
		page.Done, page.NextOffset = true, offset
		return page, nil
	}
	// A stored access hash may still work after a channel becomes private.
	// If this response lacks full metadata, confirm the saved username still
	// resolves publicly to this exact channel before processing the page.
	if page.Peer == nil {
		if peer.Username == "" {
			return crawl.Page{}, crawl.ErrNotPublic
		}
		current, err := c.Resolve(ctx, discovery.Link{Kind: discovery.Username, Value: peer.Username})
		if err != nil {
			return crawl.Page{}, err
		}
		if current.ID != peer.ID {
			return crawl.Page{}, crawl.ErrNotPublic
		}
		page.Peer = &current
	}
	for _, value := range messages {
		// Even an empty placeholder can be the oldest ID in this page.
		if id := value.GetID(); id > 0 && (page.NextOffset == 0 || id < page.NextOffset) {
			page.NextOffset = id
		}
		msg, ok := value.AsNotEmpty()
		if !ok {
			continue
		}
		dest, ok := msg.GetPeerID().(*tg.PeerChannel)
		if !ok || dest.ChannelID != peer.ID || msg.GetID() <= 0 {
			return crawl.Page{}, errors.New("unexpected message in channel history")
		}
		record, err := parseMessage(msg, c.keepRaw)
		if err != nil {
			return crawl.Page{}, err
		}
		page.Messages = append(page.Messages, record)
	}
	if page.NextOffset == 0 || (offset > 0 && page.NextOffset >= offset) {
		return crawl.Page{}, errors.New("history cursor did not decrease")
	}
	return page, nil
}
