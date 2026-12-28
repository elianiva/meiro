package youtube

import (
	"cmp"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

type CookieOptions struct {
	AccountIndex   int
	OnBehalfOfUser string
}

type cookieState struct {
	mu        sync.RWMutex
	cookie    string
	onCookies func(string)
}

type CookieAuth struct {
	state          *cookieState
	accountIndex   int
	onBehalfOfUser string
}

const redactedCookieAuth = "youtube.CookieAuth(<redacted>)"

func (CookieAuth) String() string { return redactedCookieAuth }

func (CookieAuth) GoString() string { return redactedCookieAuth }

func (CookieAuth) LogValue() slog.Value { return slog.StringValue(redactedCookieAuth) }

func NewCookieAuth(cookie string, options CookieOptions) (*CookieAuth, error) {
	cookie = strings.TrimSpace(cookie)
	if cookie == "" || strings.ContainsAny(cookie, "\r\n") {
		return nil, errors.New("youtube: cookie header is empty or invalid")
	}
	sapisid := cookieValue(cookie, "SAPISID")
	sapisid1p := cookieValue(cookie, "__Secure-1PAPISID")
	sapisid3p := cookieValue(cookie, "__Secure-3PAPISID")
	if sapisid == "" && sapisid1p == "" && sapisid3p == "" {
		return nil, errors.New("youtube: cookie header must contain SAPISID")
	}
	return &CookieAuth{
		state:          &cookieState{cookie: cookie},
		accountIndex:   options.AccountIndex,
		onBehalfOfUser: options.OnBehalfOfUser,
	}, nil
}

func (auth *CookieAuth) Cookie() string {
	auth.state.mu.RLock()
	defer auth.state.mu.RUnlock()
	return auth.state.cookie
}

// SessionSecret is the cookie that stays the same as long as a sign-in to
// Google lasts, while others change by the hour. Hash it before keeping it.
func (auth *CookieAuth) SessionSecret() string {
	cookie := auth.Cookie()
	return cmp.Or(cookieValue(cookie, "SAPISID"), cookieValue(cookie, "__Secure-1PAPISID"), cookieValue(cookie, "__Secure-3PAPISID"))
}

func (auth *CookieAuth) SetOnCookies(fn func(string)) {
	auth.state.mu.Lock()
	auth.state.onCookies = fn
	auth.state.mu.Unlock()
}

type cookiePair struct {
	name  string
	value string
}

func parseCookiePairs(cookie string) []cookiePair {
	var pairs []cookiePair
	for part := range strings.SplitSeq(cookie, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !ok || key == "" {
			continue
		}
		pairs = append(pairs, cookiePair{name: key, value: value})
	}
	return pairs
}

func validCookieUpdate(name, value string) bool {
	return name != "" && value != "" &&
		!strings.ContainsAny(name, "\r\n;") &&
		!strings.ContainsAny(value, "\r\n;")
}

func isMusicCookieHost(host string) bool {
	host = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(host), "."))
	return host == "youtube.com" || host == "music.youtube.com"
}

func (auth *CookieAuth) absorb(resp *http.Response, now time.Time) {
	reqHost := ""
	if resp.Request != nil && resp.Request.URL != nil {
		reqHost = strings.ToLower(resp.Request.URL.Hostname())
	}
	var updates []cookiePair
	for _, c := range resp.Cookies() {
		if !validCookieUpdate(c.Name, c.Value) {
			continue
		}
		if c.MaxAge < 0 || (!c.Expires.IsZero() && !c.Expires.After(now)) {
			continue
		}
		if c.Path != "" && c.Path != "/" {
			continue
		}
		host := c.Domain
		if host == "" {
			host = reqHost
		}
		if !isMusicCookieHost(host) {
			continue
		}
		updates = append(updates, cookiePair{name: c.Name, value: c.Value})
	}
	auth.mergePairs(updates)
}

func (auth *CookieAuth) MergeHeader(header string) {
	var updates []cookiePair
	for _, pair := range parseCookiePairs(header) {
		if validCookieUpdate(pair.name, pair.value) {
			updates = append(updates, pair)
		}
	}
	auth.mergePairs(updates)
}

func (auth *CookieAuth) mergePairs(updates []cookiePair) {
	if len(updates) == 0 {
		return
	}
	st := auth.state
	st.mu.Lock()
	pairs := parseCookiePairs(st.cookie)
	index := make(map[string]int, len(pairs))
	for i, pair := range pairs {
		index[pair.name] = i
	}
	changed := false
	for _, upd := range updates {
		if i, ok := index[upd.name]; ok {
			if pairs[i].value != upd.value {
				pairs[i].value = upd.value
				changed = true
			}
			continue
		}
		index[upd.name] = len(pairs)
		pairs = append(pairs, upd)
		changed = true
	}
	if !changed {
		st.mu.Unlock()
		return
	}
	parts := make([]string, len(pairs))
	for i, pair := range pairs {
		parts[i] = pair.name + "=" + pair.value
	}
	updated := strings.Join(parts, "; ")
	st.cookie = updated
	cb := st.onCookies
	st.mu.Unlock()
	if cb != nil {
		cb(updated)
	}
}

func cookieValue(cookie, name string) string {
	for _, pair := range parseCookiePairs(cookie) {
		if pair.name == name {
			return strings.Trim(pair.value, `"`)
		}
	}
	return ""
}

func (auth *CookieAuth) authorization(at time.Time, origin string) string {
	cookie := auth.Cookie()
	timestamp := at.Unix()
	var parts []string
	for _, entry := range [3]struct{ scheme, value string }{
		{"SAPISIDHASH", cookieValue(cookie, "SAPISID")},
		{"SAPISID1PHASH", cookieValue(cookie, "__Secure-1PAPISID")},
		{"SAPISID3PHASH", cookieValue(cookie, "__Secure-3PAPISID")},
	} {
		if entry.value == "" {
			continue
		}
		input := fmt.Sprintf("%d %s %s", timestamp, entry.value, origin)
		digest := sha1.Sum([]byte(input))
		parts = append(parts, fmt.Sprintf("%s %d_%s", entry.scheme, timestamp, hex.EncodeToString(digest[:])))
	}
	return strings.Join(parts, " ")
}
