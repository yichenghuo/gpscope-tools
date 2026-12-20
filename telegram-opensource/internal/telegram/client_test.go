package telegram

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"gpscope/internal/crawl"
	"gpscope/internal/discovery"
)

type fakeAPI struct {
	found   tg.ContactsResolvedPeer
	invite  tg.ChatInviteClass
	history tg.MessagesMessagesClass
}

func (f *fakeAPI) ContactsResolveUsername(context.Context, *tg.ContactsResolveUsernameRequest) (*tg.ContactsResolvedPeer, error) {
	return &f.found, nil
}

func (f *fakeAPI) MessagesCheckChatInvite(context.Context, string) (tg.ChatInviteClass, error) {
	return f.invite, nil
}

func (f *fakeAPI) MessagesGetHistory(context.Context, *tg.MessagesGetHistoryRequest) (tg.MessagesMessagesClass, error) {
	return f.history, nil
}

func TestResolveOnlyPublicChannels(t *testing.T) {
	channel := &tg.Channel{ID: 7, AccessHash: 15, Megagroup: true, Left: true,
		Usernames: []tg.Username{{Username: "inactive_example"}, {Username: "Example_Group", Active: true}}}
	api := &fakeAPI{found: tg.ContactsResolvedPeer{
		Peer:  &tg.PeerChannel{ChannelID: 7},
		Chats: []tg.ChatClass{&tg.Channel{ID: 3, Broadcast: true, Username: "other_example", AccessHash: 4}, channel},
	}}
	client := New(api, false, 0)
	name := discovery.Link{Kind: discovery.Username, Value: "example_group"}
	target, err := client.Resolve(t.Context(), name)
	if err != nil || target.ID != 7 || target.Username != name.Value || target.Kind != "megagroup" {
		t.Fatalf("unexpected target %v, %v", target, err)
	}
	api.found.Peer = &tg.PeerUser{UserID: 7}
	if _, err := client.Resolve(t.Context(), name); !errors.Is(err, crawl.ErrNotPublic) {
		t.Fatalf("user resolved as channel: %v", err)
	}
	invite := discovery.Link{Kind: discovery.Invite, Value: "ExampleOnly"}
	api.invite = &tg.ChatInvitePeek{Chat: channel}
	if got, err := client.Resolve(t.Context(), invite); err != nil || got != target {
		t.Fatalf("unexpected invite target %v, %v", got, err)
	}
	for _, value := range []tg.ChatInviteClass{
		&tg.ChatInvite{Title: "Example"},
		&tg.ChatInviteAlready{Chat: &tg.Channel{ID: 7, AccessHash: 15, Megagroup: true}},
		&tg.ChatInvitePeek{Chat: &tg.Channel{ID: 7, AccessHash: 15, Broadcast: true, Username: "example_only", Min: true}},
	} {
		api.invite = value
		if _, err := client.Resolve(t.Context(), invite); !errors.Is(err, crawl.ErrNotPublic) {
			t.Fatalf("unexpected invite result for %T: %v", value, err)
		}
	}
}

func TestHistory(t *testing.T) {
	peer := crawl.Peer{ID: 7, AccessHash: 15}
	dest := &tg.PeerChannel{ChannelID: peer.ID}
	history := &tg.MessagesChannelMessages{
		Chats: []tg.ChatClass{&tg.Channel{ID: 7, Broadcast: true, AccessHash: 15, Username: "example_new"}},
		Messages: []tg.MessageClass{
			&tg.Message{ID: 8, PeerID: dest, Message: "@Example_Next site", Post: true, Pinned: true,
				Entities: []tg.MessageEntityClass{&tg.MessageEntityTextURL{Offset: 14, Length: 4, URL: "https://t.me/+ExampleOnly"}},
				ReplyMarkup: &tg.ReplyInlineMarkup{Rows: []tg.KeyboardButtonRow{{Buttons: []tg.KeyboardButtonClass{
					&tg.KeyboardButtonURL{Text: "Go", URL: "https://t.me/example_button"},
				}}}},
			},
			&tg.MessageService{ID: 6, PeerID: dest, Action: &tg.MessageActionPinMessage{}},
			&tg.MessageEmpty{ID: 5},
		},
	}
	client := New(&fakeAPI{history: history}, false, 0)
	page, err := client.History(t.Context(), peer, 10, 100)
	if err != nil || page.Done || page.NextOffset != 5 || len(page.Messages) != 2 || page.Peer == nil || page.Peer.Username != "example_new" {
		t.Fatalf("unexpected page %+v, %v", page, err)
	}
	got := page.Messages[0]
	want := []discovery.Link{
		{Kind: discovery.Username, Value: "example_next"},
		{Kind: discovery.Invite, Value: "ExampleOnly"},
		{Kind: discovery.Username, Value: "example_button"},
	}
	if !slices.Equal(got.Links, want) || got.SenderTelegramID != 7 || !got.Pinned || got.RawTL != nil {
		t.Fatalf("unexpected message %+v", got)
	}
	if _, err := client.History(t.Context(), peer, 5, 100); err == nil {
		t.Fatal("accepted a stalled cursor")
	}
	history.Messages = nil
	if page, err := client.History(t.Context(), peer, 5, 100); err != nil || !page.Done {
		t.Fatalf("empty page did not finish: %v", err)
	}
	history.Chats = []tg.ChatClass{&tg.Channel{ID: 7, Broadcast: true}}
	if _, err := client.History(t.Context(), peer, 5, 100); !errors.Is(err, crawl.ErrNotPublic) {
		t.Fatalf("accepted a newly private channel: %v", err)
	}
}

func TestMessageVersions(t *testing.T) {
	doc := &tg.Document{ID: 42}
	msg := &tg.Message{ID: 2, PeerID: &tg.PeerChannel{ChannelID: 7}, FromID: &tg.PeerUser{UserID: 9},
		Message: "example", Media: &tg.MessageMediaDocument{Document: doc}}
	parse := func(raw bool) crawl.Message {
		t.Helper()
		m, err := parseMessage(msg, raw)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	first := parse(true)
	var restored tg.Message
	if err := restored.Decode(&bin.Buffer{Buf: first.RawTL}); err != nil || restored.Message != msg.Message {
		t.Fatalf("cannot decode stored message: %v", err)
	}
	msg.Views++
	doc.FileReference = []byte("new")
	if len(first.ContentHash) != 32 || !bytes.Equal(first.ContentHash, parse(false).ContentHash) {
		t.Fatal("unstable message content hash")
	}
	doc.ID++
	changed := parse(false)
	if bytes.Equal(first.ContentHash, changed.ContentHash) {
		t.Fatal("missed document replacement")
	}
	msg.EditDate = 123
	if bytes.Equal(changed.ContentHash, parse(false).ContentHash) {
		t.Fatal("missed edit")
	}
}

func TestHistoryRechecksMissingChannel(t *testing.T) {
	peer := crawl.Peer{ID: 7, AccessHash: 123, Username: "example_group"}
	msg := &tg.Message{ID: 1, PeerID: &tg.PeerChannel{ChannelID: peer.ID}}
	channel := &tg.Channel{ID: 8, Username: peer.Username, AccessHash: 456, Megagroup: true}
	api := &fakeAPI{
		history: &tg.MessagesChannelMessages{Messages: []tg.MessageClass{msg}},
		found: tg.ContactsResolvedPeer{
			Peer: &tg.PeerChannel{ChannelID: channel.ID}, Chats: []tg.ChatClass{channel},
		},
	}
	client := New(api, false, 0)
	if _, err := client.History(t.Context(), peer, 0, 100); !errors.Is(err, crawl.ErrNotPublic) {
		t.Fatalf("accepted a reassigned username, %v", err)
	}
	channel.ID = peer.ID
	api.found.Peer = &tg.PeerChannel{ChannelID: channel.ID}
	page, err := client.History(t.Context(), peer, 0, 100)
	if err != nil || page.Peer == nil || page.Peer.AccessHash != 456 || len(page.Messages) != 1 {
		t.Fatalf("failed to verify the original peer, %v", err)
	}
}
