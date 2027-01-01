package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/lastfm"
	"github.com/elianiva/meiro/internal/playstate"
	"github.com/elianiva/meiro/internal/tear"
	"github.com/elianiva/meiro/youtube"
)

type roundTrips func(*http.Request) (*http.Response, error)

func (f roundTrips) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Each downloaded song has its file, and no file outlives its song, also after
// a restart and while downloads end out of order.
func TestDownloadsModelKeepsFilesAndListTogether(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		h := newHeldApp(t)
		old := http.DefaultClient.Transport
		t.Cleanup(func() { http.DefaultClient.Transport = old })
		http.DefaultClient.Transport = roundTrips(func(*http.Request) (*http.Response, error) {
			if h.offline {
				return nil, errors.New("offline")
			}
			return &http.Response{StatusCode: http.StatusOK, ContentLength: 5, Header: http.Header{"Content-Type": {"audio/webm"}}, Body: io.NopCloser(strings.NewReader("audio"))}, nil
		})
		dir := filepath.Join(t.TempDir(), "Downloads")
		t.Cleanup(func() { h.jobs = nil; h.downloads.writer.Wait() })
		h.openDownloads(dir)
		typed := func(names ...string) []youtube.MusicItem {
			songs := tracks(names...)
			for i := range songs {
				songs[i].Kind = youtube.KindTrack
			}
			return songs
		}
		albums := map[string][]youtube.MusicItem{"MPREb_1": typed("a", "b"), "MPREb_2": typed("b", "c")}
		d := &h.downloads
		removed := map[string]bool{}
		show := func() string {
			files, _ := filepath.Glob(filepath.Join(dir, "*.webm"))
			return fmt.Sprintf("%d songs, %d albums, %d files, %d pending, %d jobs", len(d.lib.Songs), len(d.lib.Collections), len(files), len(d.pending), len(h.jobs))
		}
		t.Model(14, func() []tear.Action {
			var out []tear.Action
			add := func(weight int, name string, do func()) {
				out = append(out, tear.Action{Name: name, Weight: weight, Do: do})
			}
			for _, song := range typed("a", "b", "c") {
				add(1, "download "+song.VideoID, func() { h.downloadSong(song) })
				add(1, "remove "+song.VideoID, func() { removed[song.VideoID] = true; h.removeDownload(song.VideoID) })
			}
			for _, id := range []string{"MPREb_1", "MPREb_2"} {
				add(2, "download "+id, func() {
					h.downloadCollection(youtube.MusicItem{BrowseID: id, Title: id, Kind: youtube.KindAlbum}, albums[id])
				})
				add(2, "remove "+id, func() {
					for _, song := range albums[id] {
						removed[song.VideoID] = true
					}
					h.removeCollectionDownload(id)
				})
			}
			for i := range h.jobs {
				add(2, fmt.Sprintf("finish %d", i), func() { h.finish(i) })
				add(1, fmt.Sprintf("fail %d", i), func() { h.offline = true; h.finish(i); h.offline = false })
			}
			add(3, "finish all", func() { h.finishAll(t) })
			add(1, "restart", func() { h.finishAll(t); d.writer.Wait(); h.openDownloads(dir) })
			return out
		}, func() {
			wanted := d.lib.CollectionTracks()
			for _, s := range d.lib.Songs {
				must(t, s.Single || wanted[s.Item.VideoID], "%s belongs to nothing: %s", s.Item.VideoID, show())
			}
			if len(h.jobs) > 0 {
				return
			}
			must(t, len(d.pending) == 0 && d.active == nil && len(d.queue) == 0 && d.release == nil, "nothing runs, but downloads wait: %s", show())
			for _, s := range d.lib.Songs {
				_, err := os.Stat(filepath.Join(dir, s.File))
				t.KnownBug(err != nil && removed[s.Item.VideoID], "late-removal-deletes-new-download", "%s has no file: %s", s.Item.VideoID, show())
				must(t, err == nil, "%s has no file: %s", s.Item.VideoID, show())
			}
			files, _ := filepath.Glob(filepath.Join(dir, "*.webm"))
			must(t, len(files) == len(d.lib.Songs), "files without a song: %s", show())
		})
	})
}

// A play leaves the outbox only when the service took it, refused it alone, or
// it was the oldest of too many.
func TestOutboxModelLosesNoPlay(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		box, now, made := &lastfm.Outbox{}, time.Unix(1_800_000_000, 0), 0
		trimmed, taken, refused := map[string]bool{}, map[string]bool{}, map[string]bool{}
		sending, trimmedWhileSending := false, false
		play := func() {
			if box.Len() == lastfm.MaxPending {
				trimmed[box.Batch(now)[0].Title] = true
				trimmedWhileSending = trimmedWhileSending || sending
			}
			made++
			box.Add(lastfm.Scrobble{Track: lastfm.Track{Artist: "x", Title: strconv.Itoa(made), Duration: time.Minute}, Started: now})
		}
		for range tear.SampledFrom([]int{0, 1, lastfm.MaxBatch + 1, lastfm.MaxPending - 1, lastfm.MaxPending}).Draw(t, "waiting") {
			play()
		}
		// The service is asked on a goroutine, and its answer is an action.
		asked, answers, ended := make(chan []string), make(chan error), make(chan struct{})
		rejected, transient := errors.New("rejected"), errors.New("transient")
		ctx, cancel := context.WithCancel(context.Background())
		var batch []string
		wait := func() {
			select {
			case batch = <-asked:
			case <-ended:
				batch, sending = nil, false
			}
		}
		answer := func(err error) { answers <- err; wait() }
		t.Cleanup(func() {
			cancel()
			for sending {
				answer(context.Canceled)
			}
		})
		send := func(_ context.Context, plays []lastfm.Scrobble) error {
			titles := make([]string, len(plays))
			for i, p := range plays {
				titles[i] = p.Title
			}
			asked <- titles
			return <-answers
		}
		t.Model(14, func() []tear.Action {
			out := []tear.Action{{Name: "play", Weight: 2, Do: play}}
			if !sending {
				return append(out, tear.Action{Name: "send", Weight: 2, Do: func() {
					sending = true
					go func() {
						_ = deliver(ctx, send, func(error) bool { return false }, func(err error) bool { return errors.Is(err, transient) }, box, func() time.Time { return now }, func(context.Context, time.Duration) error { return nil })
						ended <- struct{}{}
					}()
					wait()
				}})
			}
			return append(out,
				tear.Action{Name: "accept", Weight: 3, Do: func() {
					for _, title := range batch {
						must(t, !taken[title], "play %s was sent again after the service took it", title)
						taken[title] = true
					}
					answer(nil)
				}},
				tear.Action{Name: "reject", Weight: 2, Do: func() {
					if len(batch) == 1 {
						refused[batch[0]] = true
					}
					answer(rejected)
				}},
				tear.Action{Name: "time out", Do: func() { answer(transient) }},
				tear.Action{Name: "go offline", Weight: 2, Do: func() {
					for sending {
						answer(transient)
					}
				}})
		}, func() {
			if sending {
				return
			}
			known := len(trimmed) + len(refused)
			for title := range taken {
				if !trimmed[title] {
					known++
				}
			}
			gone := made - box.Len()
			t.KnownBug(gone > known && trimmedWhileSending, "full-outbox-drops-unsent-play", "%d plays left the outbox, and %d had a reason to", gone, known)
			must(t, gone <= known, "%d plays left the outbox, and %d had a reason to", gone, known)
		})
	})
}

// A restart keeps the queue and what plays next.
func TestRestartModelKeepsWhatPlaysNext(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		m := &queueModel{t: t, q: newQueueData()}
		list := []youtube.MusicItem{m.song("a", "user"), m.song("b", "user"), m.song("c", "user")}
		m.q.replace(list[0], list, 0, "Album")
		path := filepath.Join(t.TempDir(), "playback.json")
		t.Model(10, func() []tear.Action {
			// A restart ends the shuffle, and TestQueueModel covers it.
			return slices.DeleteFunc(m.actions(), func(a tear.Action) bool { return a.Name == "shuffle" })
		}, func() {
			w := playstate.Writer{Path: path}
			w.Save(m.q.state(time.Second))
			w.Wait()
			back := &queueModel{q: newQueueData()}
			back.q.restore(playstate.Load(path))
			must(t, slices.Equal(ids(back.q.items), ids(m.q.items)) && back.q.index == m.q.index, "a restart made %s of %s", back, m)
			for _, auto := range []bool{true, false} {
				i, ok := m.q.next(auto, repeatOff)
				j, ok2 := back.q.next(auto, repeatOff)
				// The same song is in the queue twice, once from each side.
				queued := false
				for _, item := range m.q.items {
					queued = queued || strings.HasPrefix(item.PlaylistSetID, "user") && slices.ContainsFunc(m.q.items, func(other youtube.MusicItem) bool {
						return other.VideoID == item.VideoID && strings.HasPrefix(other.PlaylistSetID, "rec")
					})
				}
				t.KnownBug((i != j || ok != ok2) && queued, "restart-forgets-queued-recommendation", "after a restart next is %d, not %d", j, i)
				must(t, i == j && ok == ok2, "Auto-play %v: next is row %d (%v), and after a restart row %d (%v): %s, then %s", auto, i, ok, j, ok2, m, back)
			}
		})
	})
}

// However the replies arrive, Meiro ends with the rating the account has.
func TestRatingModelEndsAsTheAccount(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		h := newHeldApp(t)
		t.Cleanup(func() { h.jobs = nil; h.player.Stop() })
		server := youtube.Indifferent
		signIn(t, h.app)
		client := youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: roundTrips(func(r *http.Request) (*http.Response, error) {
			status, reply := http.StatusOK, likeResponse
			switch {
			case h.offline:
				status, reply = http.StatusBadRequest, rejectedResponse
			case strings.HasSuffix(r.URL.Path, "/like/like"):
				server = youtube.Liked
			case strings.HasSuffix(r.URL.Path, "/like/dislike"):
				server = youtube.Disliked
			case strings.HasSuffix(r.URL.Path, "/like/removelike"):
				server = youtube.Indifferent
			default:
				reply = `{}`
			}
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
		})}, CookieAuth: h.account.session.Peek().client.CookieAuth()})
		h.account.session.Set(&session{client: client})
		songs := tracks("a", "b", "c")
		for i := range songs {
			songs[i].Like = youtube.Indifferent
		}
		h.settings.AutoPlay = false
		h.queue.replace(songs[0], songs, 0, "")
		h.current.Set(songs[0])
		t.Model(12, func() []tear.Action {
			out := []tear.Action{
				{Name: "like", Weight: 2, Do: func() { h.toggleRating(h.current.Peek(), youtube.Liked) }},
				{Name: "dislike", Weight: 2, Do: func() { h.toggleRating(h.current.Peek(), youtube.Disliked) }},
				{Name: "like in the queue", Do: func() { h.toggleRating(h.queue.at(0), youtube.Liked) }},
			}
			for i := range h.jobs {
				out = append(out, tear.Action{Name: fmt.Sprintf("accept %d", i), Weight: 2, Do: func() { h.finish(i) }},
					tear.Action{Name: fmt.Sprintf("refuse %d", i), Do: func() { h.offline = true; h.finish(i); h.offline = false }})
			}
			return out
		}, func() {
			shown, queued := h.current.Peek().Like, h.queue.at(0).Like
			must(t, shown == queued, "the player shows %v, and the queue %v", shown, queued)
			must(t, len(h.jobs) > 0 || shown == server, "Meiro shows %v, and the account has %v", shown, server)
		})
	})
}
