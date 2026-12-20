// Package discovery normalizes Telegram references before peer resolution.
package discovery

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

const (
	Username = "username"
	Invite   = "invite"
)

// Link identifies an unresolved reference. Several links can lead to one peer.
type Link struct {
	Kind  string
	Value string
}

var (
	usernamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,31}$`)
	invitePattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{5,128}$`)
	digits          = regexp.MustCompile(`^[0-9]+$`)
	errInvalid      = errors.New("expected one Telegram username or link")

	// Consume other URLs as a unit so their paths, userinfo and query strings
	// cannot introduce spurious mentions. Keep whole identifiers for length checks.
	reference = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_.+/@%?=#&-])(` +
		`(?:[a-z][a-z0-9+.-]*://|tg:(?:resolve|join)\?|(?:www\.)?(?:t\.me|telegram\.(?:me|dog))/)` +
		`[a-z0-9._~:/?#@!$&*+=%-]*|@[a-z0-9_]+)`)
)

// Extract finds mentions and links in message text or a hidden hyperlink target.
// It returns each normalized reference once in order of first appearance.
func Extract(text string) []Link {
	seen := make(map[Link]bool)
	var links []Link
	for _, match := range reference.FindAllStringSubmatch(text, -1) {
		raw := strings.TrimRight(match[1], ".!?:")
		link, err := ParseSeed(raw)
		if err == nil && !seen[link] {
			seen[link] = true
			links = append(links, link)
		}
	}
	return links
}

// ParseSeed accepts a single bare username, @mention, web link or deep link.
// Errors deliberately omit the input, which may contain a private invite.
func ParseSeed(s string) (Link, error) {
	s = strings.TrimSpace(s)
	if !strings.ContainsAny(s, "/:") {
		return username(strings.TrimPrefix(s, "@"))
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return Link{}, errInvalid
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "tg:") && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil || u.RawPath != "" {
		return Link{}, errInvalid
	}
	switch u.Scheme {
	case "tg":
		return deepLink(u)
	case "https", "http":
		switch strings.TrimPrefix(strings.ToLower(u.Host), "www.") {
		case "t.me", "telegram.me", "telegram.dog":
			return webLink(u.Path)
		}
	}
	return Link{}, errInvalid
}

func deepLink(u *url.URL) (Link, error) {
	if u.Path != "" {
		return Link{}, errInvalid
	}
	action := u.Host
	if action == "" {
		action = u.Opaque // tg:join?invite=...
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err == nil {
		switch strings.ToLower(action) {
		case "join":
			if len(q["invite"]) == 1 {
				return invite(q.Get("invite"))
			}
		case "resolve":
			if len(q["domain"]) == 1 {
				return username(q.Get("domain"))
			}
		}
	}
	return Link{}, errInvalid
}

func webLink(path string) (Link, error) {
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(path, "/"), "/"), "/")
	if len(parts) == 1 && strings.HasPrefix(parts[0], "+") {
		hash := parts[0][1:]
		if digits.MatchString(hash) { // Phone-number link.
			return Link{}, errInvalid
		}
		return invite(hash)
	}
	switch strings.ToLower(parts[0]) {
	case "joinchat":
		if len(parts) == 2 {
			return invite(parts[1])
		}
		return Link{}, errInvalid
	case "s":
		parts = parts[1:] // Public web preview.
	case "addemoji", "addlist", "addstickers", "addtheme", "boost", "confirmphone",
		"contact", "giftcode", "invoice", "login", "msg_url", "proxy", "setlanguage",
		"share", "socks":
		return Link{}, errInvalid
	}
	// Accept a peer, a post, or a post in a forum topic.
	if len(parts) < 1 || len(parts) > 3 {
		return Link{}, errInvalid
	}
	for _, id := range parts[1:] {
		if !digits.MatchString(id) {
			return Link{}, errInvalid
		}
	}
	return username(parts[0])
}

func username(s string) (Link, error) {
	if !usernamePattern.MatchString(s) {
		return Link{}, errInvalid
	}
	return Link{Kind: Username, Value: strings.ToLower(s)}, nil
}

func invite(hash string) (Link, error) {
	if !invitePattern.MatchString(hash) {
		return Link{}, errInvalid
	}
	return Link{Kind: Invite, Value: hash}, nil
}
