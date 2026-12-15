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
	"testing"

	"pgregory.net/rapid"
)

func TestAuthorizationHashesTheOriginTheRequestGoesTo(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		host := rapid.StringMatching(`[a-z][a-z0-9]{0,8}\.youtube\.com`).Draw(t, "host")
		base := rapid.SampledFrom([]string{"https://" + host, "https://" + host + "/prefix"}).Draw(t, "base")
		endpoint := rapid.SampledFrom([]string{"browse", "next", "search", "account/accounts_list", "like/like"}).Draw(t, "endpoint")
		auth, _ := NewCookieAuth("SAPISID=secret", CookieOptions{})
		var sent, sentOrigin string
		client := NewClient(Options{BaseURL: base, CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			sent, sentOrigin = r.Header.Get("Authorization"), r.Header.Get("Origin")
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
		})}})
		if _, err := client.execute(context.Background(), endpoint, map[string]any{}); err != nil {
			t.Fatalf("execute(%q): %v", endpoint, err)
		}
		timestamp, _ := strconv.ParseInt(strings.SplitN(strings.TrimPrefix(sent, "SAPISIDHASH "), "_", 2)[0], 10, 64)
		digest := sha1.Sum([]byte(fmt.Sprintf("%d secret https://%s", timestamp, host)))
		want := fmt.Sprintf("SAPISIDHASH %d_%s", timestamp, hex.EncodeToString(digest[:]))
		if sentOrigin != "https://"+host || sent != want {
			t.Fatalf("origin %q auth %q, want origin %q and %q", sentOrigin, sent, "https://"+host, want)
		}
	})
}
