package cookies

import (
	"context"
	"regexp"
	"strings"
)

type Store interface {
	Load(ctx context.Context) (string, error)
	Save(ctx context.Context, cookie string) error
	Delete(ctx context.Context) error
}

func Header(pasted string) string {
	text := strings.TrimSpace(pasted)
	if at := cookieName.FindStringIndex(text); at != nil {
		text = text[at[1]:]
	}
	text = strings.TrimSpace(text)
	if i := strings.IndexAny(text, "'\"\n"); i >= 0 {
		text = text[:i]
	}
	return strings.TrimSpace(text)
}

var cookieName = regexp.MustCompile(`(?i)cookie:`)

func musicCookieSpecificity(rawDomain string) int {
	domain := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(rawDomain), "."))
	switch domain {
	case "music.youtube.com":
		return 2
	case "youtube.com":
		return 1
	default:
		return 0
	}
}

func isRootCookiePath(path string) bool {
	return path == "" || path == "/"
}

type cookieSlot struct {
	index int
	spec  int
}

type cookieHeaderBuilder struct {
	pairs []string
	seen  map[string]cookieSlot
}

func (b *cookieHeaderBuilder) add(domain, path, name, value string) {
	spec := musicCookieSpecificity(domain)
	if spec == 0 || !isRootCookiePath(path) || name == "" {
		return
	}
	if b.seen == nil {
		b.seen = make(map[string]cookieSlot)
	}
	pair := name + "=" + value
	if prev, ok := b.seen[name]; ok {
		if spec >= prev.spec {
			b.pairs[prev.index] = pair
			b.seen[name] = cookieSlot{index: prev.index, spec: spec}
		}
		return
	}
	b.seen[name] = cookieSlot{index: len(b.pairs), spec: spec}
	b.pairs = append(b.pairs, pair)
}

func (b *cookieHeaderBuilder) string() string {
	return strings.Join(b.pairs, "; ")
}
