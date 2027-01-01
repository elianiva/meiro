package audio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestCacheFromDownloadToRestart(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		long := make([]byte, 2*downloadRange+3)
		for i := range long {
			long[i] = byte(i % 251)
		}
		media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/gone":
				http.Error(w, "expired", http.StatusForbidden)
			case "/long":
				if ranged := r.Header.Get("Range"); ranged == "" || strings.HasSuffix(ranged, "-") {
					http.Error(w, "ask for a range", http.StatusTooManyRequests)
					return
				}
				http.ServeContent(w, r, "long.webm", time.Time{}, bytes.NewReader(long))
			default:
				w.Header().Set("Content-Type", "audio/mp4")
				_, _ = w.Write([]byte("audio for " + r.URL.Path))
			}
		}))
		defer media.Close()

		root := t.TempDir()
		cache, _, err := Open(root, 2)
		if err != nil {
			t.Fatal(err)
		}
		cached := func(id string) bool { _, ok := cache.Get(id); return ok }
		waitCached := func(id string) {
			t.Helper()
			deadline := time.Now().Add(5 * time.Second)
			for !cached(id) {
				if time.Now().After(deadline) {
					t.Fatalf("%s was never cached", id)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}

		cache.Add("one", media.URL+"/one")
		waitCached("one")
		cache.Add("two", media.URL+"/two")
		waitCached("two")
		path, _ := cache.Get("two")
		if !strings.HasSuffix(path, ".m4a") {
			t.Errorf("a track served as audio/mp4 was kept as %q", path)
		}
		if data, _ := os.ReadFile(path); string(data) != "audio for /two" {
			t.Errorf("cached bytes = %q", data)
		}

		cache.Get("two")
		cache.Add("three", media.URL+"/three")
		waitCached("three")
		if cached("one") || !cached("two") {
			t.Errorf("eviction kept one=%v two=%v", cached("one"), cached("two"))
		}

		cache.Add("gone", media.URL+"/gone")
		cache.Close()
		if cached("gone") {
			t.Error("a refused download was cached")
		}

		again, _, err := Open(root, 2)
		if err != nil {
			t.Fatal(err)
		}
		defer again.Close()
		if _, ok := again.Get("three"); !ok {
			t.Error("the cache lost its files across a restart")
		}

		cache = again
		cache.Add("long", media.URL+"/long")
		waitCached("long")
		path, _ = cache.Get("long")
		if data, _ := os.ReadFile(path); !bytes.Equal(data, long) {
			t.Error("a track downloaded by ranges was not cached byte for byte")
		}

		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if cached("long") {
			t.Error("a file deleted from the folder still counts as cached")
		}
		cache.Add("long", media.URL+"/long")
		waitCached("long")
	})
}

// slowMedia serves one byte of a song a second.
type slowMedia struct {
	songs map[string]string

	mu     sync.Mutex
	silent string // the song whose next request gets no answer
	sent   map[string]int
}

func (m *slowMedia) state() (silent string, sent map[string]int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.silent, maps.Clone(m.sent)
}

func (m *slowMedia) RoundTrip(r *http.Request) (*http.Response, error) {
	id := r.URL.Query().Get("id")
	song := m.songs[id]
	m.mu.Lock()
	silent := m.silent == id
	if silent {
		m.silent = ""
	}
	m.mu.Unlock()
	if silent {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	var from int
	if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from); err != nil || from >= len(song) {
		return nil, errors.New("no such range")
	}
	return &http.Response{
		StatusCode:    http.StatusPartialContent,
		Header:        http.Header{"Content-Range": {fmt.Sprintf("bytes %d-%d/%d", from, len(song)-1, len(song))}},
		ContentLength: int64(len(song) - from),
		Body:          io.NopCloser(slowBody{r.Context(), m, id, strings.NewReader(song[from:])}),
	}, nil
}

type slowBody struct {
	ctx  context.Context
	from *slowMedia
	id   string
	rest *strings.Reader
}

func (b slowBody) Read(p []byte) (int, error) {
	if b.rest.Len() == 0 {
		return 0, io.EOF
	}
	select {
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	case <-time.After(time.Second):
		b.from.mu.Lock()
		b.from.sent[b.id]++
		b.from.mu.Unlock()
		return b.rest.Read(p[:1])
	}
}

// Whatever the listener left before, the song that plays now gets the whole
// connection until it is on disk, then the next one does, and nothing else.
func TestTheCurrentSongDownloadsFirst(t *testing.T) {
	defer func(old http.RoundTripper) { http.DefaultClient.Transport = old }(http.DefaultClient.Transport)
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		tear.Check(t, func(t *tear.T) {
			ids := []string{"a", "b", "c", "d"}[:tear.IntRange(2, 4).Draw(t, "songs")]
			media := &slowMedia{songs: map[string]string{}, sent: map[string]int{}}
			for _, id := range ids {
				media.songs[id] = strings.Repeat(id+"123456789", 20)[:tear.IntRange(1, 60).Draw(t, "length of "+id)]
			}
			media.silent = tear.SampledFrom([]string{"", "", "", "", "a", "b"}).Draw(t, "silent")
			hangs := media.silent != ""
			http.DefaultClient.Transport = media
			dir, err := os.MkdirTemp(root, "")
			if err != nil {
				t.Fatal(err)
			}
			cache, err := openDir(dir, len(ids))
			if err != nil {
				t.Fatal(err)
			}
			cached := func(id string) bool {
				path, ok := cache.Get(id)
				if data, _ := os.ReadFile(path); ok && string(data) != media.songs[id] {
					t.Fatalf("%s holds %q", id, data)
				}
				return ok
			}
			for range tear.IntRange(1, 40).Draw(t, "plays") {
				current, next := tear.SampledFrom(ids).Draw(t, "current"), tear.SampledFrom(append(ids, "")).Draw(t, "next")
				for _, id := range tear.Permutation([]string{current, next}).Draw(t, "order") {
					if id != "" {
						cache.Add(id, "https://media.test/?id="+id) // the next one's URL may come first
					}
				}
				cache.Want(current, next)
				synctest.Wait()
				silent, before := media.state()
				one, both := len(media.songs[current]), len(media.songs[current])+len(media.songs[next])
				heard := tear.OneOf(tear.IntRange(0, one), tear.IntRange(0, one), tear.Just(one), tear.Just(both), tear.IntRange(one, both+90)).Draw(t, "seconds heard")
				time.Sleep(time.Duration(heard)*time.Second + time.Millisecond)
				synctest.Wait()
				_, sent := media.state()
				for _, id := range ids {
					if id != current && id != next && sent[id] != before[id] {
						t.Fatalf("%s downloads while %s plays before %s", id, current, next)
					}
				}
				if hangs {
					hangs = silent != "" || heard <= int(stallTimeout.Seconds())
					continue
				}
				if heard >= one && !cached(current) {
					t.Fatalf("%s is not on disk after %d s", current, heard)
				}
				if next != "" && heard >= both && !cached(next) {
					t.Fatalf("%s, next after %s, is not on disk after %d s", next, current, heard)
				}
				if len(ids) == 2 && sent[current] > one {
					t.Fatalf("%s started over: %d of %d bytes", current, sent[current], one)
				}
			}
			cache.Close()
			if parts, _ := filepath.Glob(filepath.Join(dir, tempPrefix+"*")); len(parts) > 0 {
				t.Fatalf("closing the cache left %q", parts)
			}
		})
	})
}

func TestURLsShareOneResolve(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		var calls atomic.Int32
		release := make(chan struct{})
		urls := NewURLs(func(_ context.Context, videoID string) (string, time.Duration, error) {
			calls.Add(1)
			<-release
			if videoID == "bad" {
				return "", 0, context.DeadlineExceeded
			}
			return "https://media.test/" + videoID, time.Minute, nil
		})
		done := make(chan string, 2)
		for range 2 {
			go func() {
				url, _, _ := urls.Get(context.Background(), "a")
				done <- url
			}()
		}
		time.Sleep(20 * time.Millisecond)
		close(release)
		if first, second := <-done, <-done; first != "https://media.test/a" || first != second {
			t.Fatalf("got %q and %q", first, second)
		}
		if calls.Load() != 1 {
			t.Errorf("two requests resolved %d times", calls.Load())
		}
		_, _, _ = urls.Get(context.Background(), "bad")
		_, _, _ = urls.Get(context.Background(), "bad")
		if calls.Load() != 3 {
			t.Errorf("a failed resolve was remembered: %d resolves", calls.Load())
		}
	})
}

func TestURLsCancelAbandonedResolve(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		stopped := make(chan string, 2)
		urls := NewURLs(func(ctx context.Context, videoID string) (string, time.Duration, error) {
			<-ctx.Done()
			stopped <- videoID
			return "", 0, ctx.Err()
		})
		first, cancelFirst := context.WithCancel(context.Background())
		second, cancelSecond := context.WithCancel(context.Background())
		for _, ctx := range []context.Context{first, second} {
			go func() { _, _, _ = urls.Get(ctx, "a") }()
		}
		time.Sleep(20 * time.Millisecond)
		cancelFirst()
		select {
		case <-stopped:
			t.Fatal("a resolve with a request still waiting was stopped")
		case <-time.After(50 * time.Millisecond):
		}
		cancelSecond()
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("an abandoned resolve was not stopped")
		}
	})
}

func TestURLsResolveAgainBeforeTheURLExpires(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		// Whole minutes keep each case clear of the boundaries.
		hasExpire := tear.Bool().Draw(t, "hasExpire")
		expiresIn := time.Duration(tear.IntRange(-60, 600).Filter(func(m int) bool { return m != 10 }).Draw(t, "expiresInMinutes")) * time.Minute
		age := time.Duration(tear.IntRange(0, 600).Filter(func(m int) bool { return m != 30 }).Draw(t, "ageMinutes")) * time.Minute
		stream := "https://media.test/a?id=1"
		if hasExpire {
			stream += fmt.Sprintf("&expire=%d", time.Now().Add(expiresIn).Unix())
		}
		var calls int
		urls := NewURLs(func(context.Context, string) (string, time.Duration, error) {
			calls++
			return stream, time.Minute, nil
		})
		if _, _, err := urls.Get(context.Background(), "a"); err != nil {
			t.Fatal(err)
		}
		urls.mu.Lock()
		urls.entries["a"].at = time.Now().Add(-age)
		urls.mu.Unlock()
		_, _, _ = urls.Get(context.Background(), "a")
		want := 1
		if hasExpire && expiresIn < expiryMargin || !hasExpire && age > urlTTL {
			want = 2
		}
		if calls != want {
			t.Fatalf("expire=%t in %s, resolved %s ago: %d resolves, want %d", hasExpire, expiresIn, age, calls, want)
		}
	})
}
