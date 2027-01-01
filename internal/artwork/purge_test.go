package artwork

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestPurgeDropsArtworkUntilAskedAgain(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		var source bytes.Buffer
		if err := png.Encode(&source, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
			t.Fatal(err)
		}
		fetches := 0
		client := &http.Client{Transport: notificationTransport(func(*http.Request) (*http.Response, error) {
			fetches++
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(source.Bytes())), Header: make(http.Header)}, nil
		})}
		landed := make(chan struct{}, 4)
		cache := New(client, func() { landed <- struct{}{} })
		t.Cleanup(cache.Close)
		const url = "https://lh3.googleusercontent.com/cover=w544-h544"
		wait := func() {
			select {
			case <-landed:
			case <-time.After(5 * time.Second):
				t.Fatal("the cover never landed")
			}
		}

		cache.Bitmap(url, 64)
		wait()
		if cache.Bitmap(url, 64) == nil {
			t.Fatal("the cover did not land in the cache")
		}
		cache.Purge()
		cache.mu.Lock()
		bitmaps, held, sources, sourceHeld := len(cache.bitmaps), cache.held, len(cache.sources), cache.sourceHeld
		cache.mu.Unlock()
		if bitmaps != 0 || held != 0 || sources != 0 || sourceHeld != 0 {
			t.Fatalf("after Purge the cache holds %d bitmaps (%d bytes) and %d sources (%d bytes), want nothing", bitmaps, held, sources, sourceHeld)
		}
		if cache.Bitmap(url, 64) != nil {
			t.Fatal("a purged cover is still drawn")
		}
		wait()
		if cache.Bitmap(url, 64) == nil || fetches != 2 {
			t.Fatalf("the cover came back after %d fetches, want it fetched again once", fetches)
		}
	})
}
