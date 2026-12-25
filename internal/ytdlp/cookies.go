package ytdlp

import (
	"strconv"
	"strings"
	"time"
)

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

// IsMusicCookie reports whether a browser sends the cookie to the root of
// YouTube Music.
func IsMusicCookie(domain, path string) bool {
	return musicCookieSpecificity(domain) > 0 && (path == "" || path == "/")
}

type cookieSlot struct {
	index int
	spec  int
}

// CookieHeader builds a Cookie header for YouTube Music. Of two cookies with
// one name, the one for the more specific domain wins.
type CookieHeader struct {
	pairs []string
	seen  map[string]cookieSlot
}

func (h *CookieHeader) Add(domain, path, name, value string) {
	if !IsMusicCookie(domain, path) || name == "" {
		return
	}
	if h.seen == nil {
		h.seen = make(map[string]cookieSlot)
	}
	spec := musicCookieSpecificity(domain)
	pair := name + "=" + value
	if prev, ok := h.seen[name]; ok {
		if spec >= prev.spec {
			h.pairs[prev.index] = pair
			h.seen[name] = cookieSlot{index: prev.index, spec: spec}
		}
		return
	}
	h.seen[name] = cookieSlot{index: len(h.pairs), spec: spec}
	h.pairs = append(h.pairs, pair)
}

func (h *CookieHeader) String() string { return strings.Join(h.pairs, "; ") }

func parseNetscapeCookies(text string, now time.Time) string {
	var header CookieHeader
	for line := range strings.SplitSeq(text, "\n") {
		// Trimming also cuts the last tab of a cookie with an empty value, so
		// the field count below skips it.
		line = strings.TrimPrefix(strings.TrimSpace(line), "#HttpOnly_")
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 7 {
			continue
		}
		if expiry, err := strconv.ParseInt(fields[4], 10, 64); err == nil && expiry > 0 && time.Unix(expiry, 0).Before(now) {
			continue
		}
		header.Add(fields[0], fields[2], fields[5], fields[6])
	}
	return header.String()
}
