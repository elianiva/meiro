package youtube

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func TestAuthorizationHashesTheOriginTheRequestGoesTo(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		host := rapid.StringMatching(`[a-z][a-z0-9]{0,8}\.youtube\.com`).Draw(t, "host")
		base := rapid.SampledFrom([]string{"https://" + host, "https://" + host + "/prefix"}).Draw(t, "base")
		endpoint := rapid.SampledFrom([]string{"browse", "next", "search", "account/accounts_list", "like/like"}).Draw(t, "endpoint")
		auth, _ := NewCookieAuth("SAPISID=secret", CookieOptions{})
		var sent, sentOrigin, sentXOrigin string
		client := NewClient(Options{BaseURL: base, CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			sent, sentOrigin, sentXOrigin = r.Header.Get("Authorization"), r.Header.Get("Origin"), r.Header.Get("X-Origin")
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
		})}})
		if _, err := client.execute(context.Background(), endpoint, map[string]any{}); err != nil {
			t.Fatalf("execute(%q): %v", endpoint, err)
		}
		timestamp, _ := strconv.ParseInt(strings.SplitN(strings.TrimPrefix(sent, "SAPISIDHASH "), "_", 2)[0], 10, 64)
		digest := sha1.Sum([]byte(fmt.Sprintf("%d secret https://%s", timestamp, host)))
		want := fmt.Sprintf("SAPISIDHASH %d_%s", timestamp, hex.EncodeToString(digest[:]))
		if sentOrigin != "https://"+host || sentXOrigin != "https://"+host || sent != want {
			t.Fatalf("origin %q x-origin %q auth %q, want origin %q and %q", sentOrigin, sentXOrigin, sent, "https://"+host, want)
		}
	})
}

func TestAuthorizationIncludesAllPresentSAPISIDHashesAndXOrigin(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		hasBase := rapid.Bool().Draw(t, "hasBase")
		has1P := rapid.Bool().Draw(t, "has1P")
		has3P := rapid.Bool().Draw(t, "has3P")
		if !hasBase && !has1P && !has3P {
			hasBase = true
		}
		baseVal := rapid.StringMatching(`[a-z0-9]{4,10}`).Draw(t, "baseVal")
		val1P := rapid.StringMatching(`[a-z0-9]{4,10}`).Draw(t, "val1P")
		val3P := rapid.StringMatching(`[a-z0-9]{4,10}`).Draw(t, "val3P")
		var cookieParts []string
		type wantEntry struct{ scheme, val string }
		var wantEntries []wantEntry
		if hasBase {
			cookieParts = append(cookieParts, "SAPISID="+baseVal)
			wantEntries = append(wantEntries, wantEntry{"SAPISIDHASH", baseVal})
		}
		if has1P {
			cookieParts = append(cookieParts, "__Secure-1PAPISID="+val1P)
			wantEntries = append(wantEntries, wantEntry{"SAPISID1PHASH", val1P})
		}
		if has3P {
			cookieParts = append(cookieParts, "__Secure-3PAPISID="+val3P)
			wantEntries = append(wantEntries, wantEntry{"SAPISID3PHASH", val3P})
		}
		auth, err := NewCookieAuth(strings.Join(cookieParts, "; "), CookieOptions{})
		if err != nil {
			t.Fatalf("NewCookieAuth failed: %v", err)
		}
		const origin = "https://music.youtube.com"
		var sentAuth, sentXOrigin string
		client := NewClient(Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			sentAuth, sentXOrigin = r.Header.Get("Authorization"), r.Header.Get("X-Origin")
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
		})}})
		if _, err := client.execute(context.Background(), "browse", map[string]any{}); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if sentXOrigin != origin {
			t.Fatalf("X-Origin = %q, want %q", sentXOrigin, origin)
		}
		tokens := strings.Fields(sentAuth)
		if len(tokens) != len(wantEntries)*2 {
			t.Fatalf("Authorization = %q, want %d hash entries", sentAuth, len(wantEntries))
		}
		var ts string
		for i, entry := range wantEntries {
			gotScheme := tokens[i*2]
			gotTS, gotHash, ok := strings.Cut(tokens[i*2+1], "_")
			if !ok || gotScheme != entry.scheme {
				t.Fatalf("entry %d = %q %q, want %q", i, gotScheme, tokens[i*2+1], entry.scheme)
			}
			if ts == "" {
				ts = gotTS
			} else if gotTS != ts {
				t.Fatalf("mismatched timestamps: %q vs %q", gotTS, ts)
			}
			sum := sha1.Sum([]byte(ts + " " + entry.val + " " + origin))
			if gotHash != hex.EncodeToString(sum[:]) {
				t.Fatalf("entry %s hash = %q, want %x", entry.scheme, gotHash, sum)
			}
		}
	})
}

func TestSetCookieRotationUpdatesRequestsAndFiresCallback(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		status := rapid.SampledFrom([]int{http.StatusOK, http.StatusNoContent, http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError}).Draw(t, "status")
		rotatedVal := rapid.StringMatching(`[A-Za-z0-9]{6,14}`).Draw(t, "rotatedVal")
		hostOnlyVal := rapid.StringMatching(`[A-Za-z0-9]{6,14}`).Draw(t, "hostOnlyVal")
		newSAPISID := rapid.StringMatching(`[A-Za-z0-9]{6,14}`).Draw(t, "newSAPISID")
		domainCase := rapid.SampledFrom([]string{".youtube.com", "youtube.com", "music.youtube.com", "accounts.youtube.com", "www.youtube.com", "example.com"}).Draw(t, "domain")
		pathCase := rapid.SampledFrom([]string{"/", "", "/rotate"}).Draw(t, "path")
		reqHost := rapid.SampledFrom([]string{"music.youtube.com", "www.youtube.com"}).Draw(t, "reqHost")
		expired := rapid.Bool().Draw(t, "expired")
		deleted := rapid.Bool().Draw(t, "deleted")
		emptyVal := rapid.Bool().Draw(t, "emptyVal")

		var mu sync.Mutex
		var callbacks []string
		auth, err := NewCookieAuth("SAPISID=old; SIDCC=oldsidcc", CookieOptions{
			OnCookies: func(updated string) {
				mu.Lock()
				callbacks = append(callbacks, updated)
				mu.Unlock()
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		var secondCookie, secondAuth string
		call := 0
		base := "https://" + reqHost
		client := NewClient(Options{BaseURL: base, CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			call++
			h := make(http.Header)
			if call == 1 {
				c1 := &http.Cookie{Name: "SIDCC", Value: rotatedVal, Domain: domainCase, Path: pathCase}
				if emptyVal {
					c1.Value = ""
				}
				if expired {
					c1.Expires = time.Now().Add(-time.Hour)
				}
				if deleted {
					c1.MaxAge = -1
				}
				h.Add("Set-Cookie", c1.String())
				h.Add("Set-Cookie", (&http.Cookie{Name: "HOSTONLY", Value: hostOnlyVal, Path: "/"}).String())
				h.Add("Set-Cookie", (&http.Cookie{Name: "SAPISID", Value: newSAPISID, Domain: ".youtube.com", Path: "/"}).String())
			} else {
				secondCookie = r.Header.Get("Cookie")
				secondAuth = r.Header.Get("Authorization")
			}
			return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
		})}})
		_, _ = client.execute(context.Background(), "browse", map[string]any{})
		_, _ = client.execute(context.Background(), "browse", map[string]any{})

		ok2xx := status >= 200 && status < 300
		wantSIDCC := "oldsidcc"
		if ok2xx && !emptyVal && !expired && !deleted && (pathCase == "" || pathCase == "/") &&
			(domainCase == ".youtube.com" || domainCase == "youtube.com" || domainCase == "music.youtube.com") {
			wantSIDCC = rotatedVal
		}
		wantSAPISID := "old"
		if ok2xx {
			wantSAPISID = newSAPISID
		}
		if got := cookieValue(secondCookie, "SIDCC"); got != wantSIDCC {
			t.Fatalf("status=%d domain=%q path=%q expired=%t deleted=%t empty=%t: SIDCC = %q, want %q", status, domainCase, pathCase, expired, deleted, emptyVal, got, wantSIDCC)
		}
		if got := cookieValue(secondCookie, "SAPISID"); got != wantSAPISID {
			t.Fatalf("status=%d: SAPISID = %q, want %q", status, got, wantSAPISID)
		}
		wantHostOnly := ""
		if ok2xx && reqHost == "music.youtube.com" {
			wantHostOnly = hostOnlyVal
		}
		if got := cookieValue(secondCookie, "HOSTONLY"); got != wantHostOnly {
			t.Fatalf("status=%d reqHost=%q: HOSTONLY = %q, want %q", status, reqHost, got, wantHostOnly)
		}
		ts, _, _ := strings.Cut(strings.TrimPrefix(secondAuth, "SAPISIDHASH "), "_")
		wantSum := sha1.Sum([]byte(ts + " " + wantSAPISID + " " + base))
		if secondAuth != fmt.Sprintf("SAPISIDHASH %s_%x", ts, wantSum) {
			t.Fatalf("Authorization = %q, want hash for SAPISID=%q", secondAuth, wantSAPISID)
		}
		mu.Lock()
		cbCount := len(callbacks)
		var lastCB string
		if cbCount > 0 {
			lastCB = callbacks[cbCount-1]
		}
		mu.Unlock()
		if ok2xx {
			if cbCount != 1 || lastCB != secondCookie {
				t.Fatalf("callbacks=%v, want 1 callback with %q", callbacks, secondCookie)
			}
		} else if cbCount != 0 {
			t.Fatalf("non-2xx status=%d fired %d callbacks", status, cbCount)
		}
	})
}
