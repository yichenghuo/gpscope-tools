package telegram

import (
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"gpscope/internal/crawl"
	"gpscope/internal/discovery"
)

func parseMessage(msg tg.NotEmptyMessage, keepRaw bool) (crawl.Message, error) {
	record := crawl.Message{
		ID: msg.GetID(), SentAt: time.Unix(int64(msg.GetDate()), 0).UTC(),
	}
	var sender tg.PeerClass
	switch m := msg.(type) {
	case *tg.Message:
		sender = m.FromID
		if sender == nil && m.Post {
			sender = m.PeerID
		}
		record.Text, record.PostAuthor = m.Message, m.PostAuthor
		record.GroupedID, record.Pinned = m.GroupedID, m.Pinned
		if m.EditDate != 0 {
			date := time.Unix(int64(m.EditDate), 0).UTC()
			record.EditDate = &date
		}
		record.Links = messageLinks(m)
	case *tg.MessageService:
		sender = m.FromID
	}
	switch p := sender.(type) {
	case *tg.PeerUser:
		record.SenderPeerKind, record.SenderTelegramID = "user", p.UserID
	case *tg.PeerChat:
		record.SenderPeerKind, record.SenderTelegramID = "chat", p.ChatID
	case *tg.PeerChannel:
		record.SenderPeerKind, record.SenderTelegramID = "channel", p.ChannelID
	}
	hash, err := contentHash(msg, record)
	if err != nil {
		return crawl.Message{}, err
	}
	record.ContentHash = hash
	if keepRaw {
		// Encode only this message, never the history page's user directory.
		var raw bin.Buffer
		if err := msg.Encode(&raw); err != nil {
			return crawl.Message{}, err
		}
		record.RawTL = raw.Buf
	}
	return record, nil
}

func messageLinks(m *tg.Message) []discovery.Link {
	parts := []string{m.Message}
	for _, entity := range m.Entities {
		if link, ok := entity.(*tg.MessageEntityTextURL); ok {
			parts = append(parts, link.URL)
		}
	}
	if keyboard, ok := m.ReplyMarkup.(*tg.ReplyInlineMarkup); ok {
		for _, row := range keyboard.Rows {
			for _, button := range row.Buttons {
				if link, ok := button.(interface{ GetURL() string }); ok {
					parts = append(parts, link.GetURL())
				}
			}
		}
	}
	return discovery.Extract(strings.Join(parts, "\n"))
}

// Hash the stable content of a message within its (channel, message ID) key.
// Exclude changing view counts, reactions and photo or document file references.
func contentHash(msg tg.NotEmptyMessage, record crawl.Message) ([]byte, error) {
	var b bin.Buffer
	b.PutID(msg.TypeID())
	b.PutString(record.SenderPeerKind)
	b.PutLong(record.SenderTelegramID)
	switch m := msg.(type) {
	case *tg.Message:
		b.PutString(m.Message)
		b.PutString(m.PostAuthor)
		b.PutLong(m.GroupedID)
		b.PutBool(m.Pinned)
		b.PutInt(m.EditDate)
		b.PutInt(len(m.Entities))
		for _, entity := range m.Entities {
			if err := entity.Encode(&b); err != nil {
				return nil, err
			}
		}
		b.PutBool(m.ReplyMarkup != nil)
		if m.ReplyMarkup != nil {
			if err := m.ReplyMarkup.Encode(&b); err != nil {
				return nil, err
			}
		}
		if err := encodeMediaIdentity(&b, m.Media); err != nil {
			return nil, err
		}
	case *tg.MessageService:
		if m.Action == nil {
			return nil, errors.New("missing service action")
		}
		if err := m.Action.Encode(&b); err != nil {
			return nil, err
		}
	}
	digest := sha256.Sum256(b.Buf)
	return digest[:], nil
}

func encodeMediaIdentity(b *bin.Buffer, media tg.MessageMediaClass) error {
	if media == nil {
		return nil
	}
	var id int64
	switch v := media.(type) {
	case *tg.MessageMediaPhoto:
		if v.Photo != nil {
			id = v.Photo.GetID()
		}
	case *tg.MessageMediaDocument:
		if v.Document != nil {
			id = v.Document.GetID()
		}
	case *tg.MessageMediaWebPage:
		if page, ok := v.Webpage.(interface{ GetID() int64 }); ok {
			id = page.GetID()
		}
	case *tg.MessageMediaPoll:
		id = v.Poll.ID
	case *tg.MessageMediaGame:
		id = v.Game.ID
	default:
		return media.Encode(b)
	}
	b.PutID(media.TypeID())
	b.PutLong(id)
	return nil
}
