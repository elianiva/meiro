package audio

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/elianiva/meiro/internal/tear"
)

// heldBody gives half of a song, and the rest once the model lets it.
type heldBody struct {
	r     *http.Request
	parts chan []byte
	rest  []byte
	tail  []byte
}

func (b *heldBody) Close() error { return nil }

func (b *heldBody) Read(p []byte) (int, error) {
	for len(b.rest) == 0 {
		select {
		case <-b.r.Context().Done():
			return 0, b.r.Context().Err()
		case part, ok := <-b.parts:
			if !ok {
				return 0, io.EOF
			}
			b.rest = part
		}
	}
	n := copy(p, b.rest)
	b.rest = b.rest[n:]
	return n, nil
}

type roundTrips func(*http.Request) (*http.Response, error)

func (f roundTrips) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Whatever plays, breaks off, is dropped or restarts, the folder holds whole
// songs that the cache knows, within its limit, and no forgotten parts.
func TestCacheModelKeepsItsFolderInOrder(t *testing.T) {
	old := http.DefaultClient.Transport
	defer func() { http.DefaultClient.Transport = old }()
	names := []string{"a", "b", "c"}
	whole := func(id string) []byte { return bytes.Repeat([]byte(id), 8) }
	synctest.Test(t, func(t *testing.T) {
		tear.Check(t, func(t *tear.T) {
			dir, limit := t.TempDir(), 2
			var open *heldBody
			http.DefaultClient.Transport = roundTrips(func(r *http.Request) (*http.Response, error) {
				data, from := whole(strings.Trim(r.URL.Path, "/")), 0
				if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from); err != nil || from >= len(data) {
					return nil, errors.New("no such range")
				}
				size := len(data)
				data = data[from:]
				open = &heldBody{r: r, parts: make(chan []byte, 1), rest: data[:len(data)/2], tail: data[len(data)/2:]}
				return &http.Response{StatusCode: http.StatusPartialContent, ContentLength: int64(len(data)), Body: open, Header: http.Header{"Content-Type": {"audio/webm"}, "Content-Range": {fmt.Sprintf("bytes %d-%d/%d", from, size-1, size)}}}, nil
			})
			c, err := openDir(dir, limit)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { c.Close() })
			t.Model(16, func() []tear.Action {
				var out []tear.Action
				add := func(weight int, name string, do func()) {
					out = append(out, tear.Action{Name: name, Weight: weight, Do: func() { do(); synctest.Wait() }})
				}
				for i, id := range names {
					for _, next := range names {
						add(1, "play "+id+" before "+next, func() {
							c.Want(id, next)
							c.Add(id, "https://media.test/"+id)
							c.Add(next, "https://media.test/"+next)
						})
					}
					add(1, "drop "+id, func() {
						if path, ok := c.Get(id); ok {
							c.Drop(id, path)
						}
					})
					add(1, fmt.Sprintf("limit %d", i), func() { limit = i; c.SetLimit(i) })
				}
				if c.active != "" {
					add(6, "the rest arrives", func() { open.parts <- open.tail; close(open.parts) })
					add(2, "the connection breaks", func() { close(open.parts) })
				}
				add(1, "restart", func() {
					c.Close()
					if parts, _ := filepath.Glob(filepath.Join(dir, tempPrefix+"*")); len(parts) > 0 {
						t.Fatalf("closing the cache left %q", parts)
					}
					if c, err = openDir(dir, limit); err != nil {
						t.Fatal(err)
					}
				})
				return out
			}, func() {
				files, _ := filepath.Glob(filepath.Join(dir, "*.webm"))
				if len(files) != len(c.files) || len(files) > limit {
					t.Fatalf("%d files on disk and %d known, with a limit of %d", len(files), len(c.files), limit)
				}
				for _, id := range names {
					if f, ok := c.findLocked(id); ok {
						if data, _ := os.ReadFile(f.path); !bytes.Equal(data, whole(id)) {
							t.Fatalf("%s holds %q", id, data)
						}
					}
				}
				waiting, parts := len(c.queue), 0
				if c.active != "" {
					waiting++
					parts++
				}
				for _, d := range append([]pendingDownload{c.left}, c.queue...) {
					if d.dir != "" {
						parts++
					}
				}
				if len(c.pending) != waiting {
					t.Fatalf("%d songs count as pending, and %d are", len(c.pending), waiting)
				}
				if found, _ := filepath.Glob(filepath.Join(dir, tempPrefix+"*")); len(found) > parts {
					t.Fatalf("%d partial downloads on disk, and %d known", len(found), parts)
				}
			})
		})
	})
}
