package youtube

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestRetryAfterPausesForZeroOrInvalidValues(t *testing.T) {
	now := time.Now()
	for value, want := range map[string]time.Duration{
		"5":  5 * time.Second,
		"0":  time.Minute,
		"":   time.Minute,
		"-1": time.Minute,
		"x":  time.Minute,
	} {
		if got := retryAfter(value, now); got != want {
			t.Errorf("retryAfter(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestPrivateReadsAreNotTreatedAsRefusedWrites(t *testing.T) {
	auth, err := NewCookieAuth("SAPISID=test", CookieOptions{})
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(Options{
		CookieAuth: auth,
		HTTPClient: &http.Client{Transport: playlistResponse(`{"error":{"code":400}}`)},
	})
	ctx := PrivateRequest(context.Background())
	if _, err := client.execute(ctx, "browse", map[string]any{}); errors.Is(err, ErrCollectionWriteRefused) {
		t.Fatal("a private read was reported as a refused write")
	}
	if _, err := client.execute(ctx, "playlist/create", map[string]any{}); !errors.Is(err, ErrCollectionWriteRefused) {
		t.Fatalf("a refused private write returned %v", err)
	}
}
