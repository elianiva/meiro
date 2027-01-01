package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/internal/tear"
	"github.com/elianiva/meiro/youtube"
)

// heldApp is the real app with each background job held until the model lets
// it finish, in any order, with or without a network.
type heldApp struct {
	*app
	jobs    []func()
	offline bool
	replies int
}

func (h *heldApp) RoundTrip(r *http.Request) (*http.Response, error) {
	if h.offline {
		return nil, errors.New("offline")
	}
	h.replies++
	song := func(format string, n int) string {
		return fmt.Sprintf(format, fmt.Sprintf("%d-%d", h.replies, n), h.replies, n)
	}
	reply := `{}`
	switch {
	case strings.HasSuffix(r.URL.Path, "/next"):
		const rec = `{"playlistPanelVideoRenderer":{"videoId":"rec-%s","title":{"runs":[{"text":"Rec %d %d"}]}}}`
		reply = `{"contents":{"playlistPanelRenderer":{"playlistId":"RD","contents":[` + song(rec, 1) + "," + song(rec, 2) + `]}}}`
	case strings.HasSuffix(r.URL.Path, "/browse"):
		const row = `{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"rest-%s"},"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Rest %d %d"}]}}}]}}`
		reply = `{"contents":{"musicPlaylistShelfContinuation":{"contents":[` + song(row, 1) + "," + song(row, 2) + `]}}}`
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
}

func (h *heldApp) finish(i int) {
	job := h.jobs[i]
	h.jobs = append(h.jobs[:i:i], h.jobs[i+1:]...)
	job()
}

func (h *heldApp) finishAll(t *tear.T) {
	for n := 0; len(h.jobs) > 0; n++ {
		if n == 500 {
			t.Fatal("background work starts more background work without end")
		}
		h.finish(0)
	}
}

func newHeldApp(t testing.TB) *heldApp {
	h := &heldApp{app: newTestApp(t)}
	a := h.app
	a.run = func(work func()) { h.jobs = append(h.jobs, work) }
	a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: h}})
	a.streams = audio.NewURLs(func(_ context.Context, id string) (string, time.Duration, error) {
		return "/nonexistent/" + id, 3 * time.Minute, nil
	})
	a.replaceAudioCache(nil)
	return h
}

// playbackModel presses the player's buttons at random while replies come in
// any order, late or not at all.
type playbackModel struct {
	*heldApp
	t *tear.T
	// chosen is the song that the user asked for, until they skip or it ends.
	chosen string
	// quiet says that the last action answered every reply, while something
	// played or was about to.
	quiet bool
	// before runs ahead of an action, and after follows it.
	before, after func(action string)
}

// choose notes what the user asked to hear. Meiro skips a blocked artist.
func (m *playbackModel) choose(song youtube.MusicItem) {
	m.chosen = song.VideoID
	if m.artistBlocks(song) {
		m.chosen = ""
	}
}

func (m *playbackModel) String() string {
	return fmt.Sprintf("queue %v at %d, current %q, player active %v, waiting for Up next %v, %d replies due", ids(m.queue.items()), m.queue.index(), m.current.Peek().VideoID, m.player.Active(), m.upNext.waiting, len(m.jobs))
}

// credited makes songs that each have an artist of their own.
func credited(names ...string) []youtube.MusicItem {
	songs := tracks(names...)
	for i := range songs {
		songs[i].Byline = &youtube.TrackByline{Parts: []youtube.BylinePart{{Text: "By " + names[i], BrowseID: "UC" + names[i]}}}
	}
	return songs
}

func (m *playbackModel) actions() []tear.Action {
	a, songs := m.app, credited("a", "b", "c")
	var out []tear.Action
	add := func(weight int, name string, do func()) {
		out = append(out, tear.Action{Name: name, Weight: weight, Do: func() {
			m.quiet = false
			if m.before != nil {
				m.before(name)
			}
			do()
			if m.after != nil {
				m.after(name)
			}
		}})
	}
	press := func(weight int, name string, do func()) { add(weight, name, a.on(do)) }
	press(1, "shuffle", func() { a.setShuffle(!a.shuffle.Peek()) })
	press(1, "auto-play", func() { a.setAutoPlay(!a.settings.AutoPlay) })
	press(1, "repeat", a.cycleRepeat)
	press(1, "skip disliked", func() { a.settings.AutoSkipDisliked = !a.settings.AutoSkipDisliked })
	for i, song := range songs {
		press(1, "play "+song.VideoID, func() {
			a.playFrom(song, songs, i, youtube.UpNextOptions{}, "")
			m.choose(song)
		})
	}
	press(1, "play a long playlist", func() {
		a.playFromWithContinuation(songs[0], songs, 0, youtube.UpNextOptions{}, "", "rest")
		m.choose(songs[0])
	})
	if id, name := a.current.Peek().PrimaryArtist(); id != "" && !a.settings.ArtistBlocked(id) {
		press(1, "block artist of the song playing", func() { a.blockArtist(id, name); m.chosen = "" })
	}
	for _, b := range a.settings.BlockedArtists {
		press(1, "unblock "+b.ID, func() { a.unblockArtist(b.ID) })
	}
	if a.queue.len() > 0 {
		press(3, "next", func() { a.advance(); m.chosen = "" })
		press(2, "previous", func() { a.previous(); m.choose(a.queue.current()) })
		press(1, "add to queue", func() { m.replies++; a.enqueue(tracks(fmt.Sprintf("added-%d", m.replies))[0], false) })
		press(1, "clear", a.clearUpcoming)
		if a.player.Active() && !a.starting() {
			press(3, "song ends", func() { a.trackEnded(); m.chosen = "" })
		}
		for i := range a.queue.len() {
			if i == a.queue.index() {
				continue
			}
			press(1, fmt.Sprintf("remove row %d", i), func() { a.removeFromQueue(i) })
			press(1, fmt.Sprintf("dislike row %d", i), func() { a.setLike(a.queue.at(i).VideoID, youtube.Disliked) })
			if id, name := a.queue.at(i).PrimaryArtist(); id != "" && !a.settings.ArtistBlocked(id) {
				press(1, fmt.Sprintf("block artist of row %d", i), func() { a.blockArtist(id, name) })
			}
			press(1, fmt.Sprintf("play row %d", i), func() { a.start(a.queue.moveTo(i)); m.choose(a.queue.current()) })
		}
	}
	if len(m.jobs) > 0 {
		all := func(offline bool) func() {
			return func() {
				m.quiet = a.upNext.waiting || a.player.Active() || a.starting()
				m.offline = offline
				m.finishAll(m.t)
				m.offline = false
			}
		}
		add(4, "every reply", all(false))
		add(2, "every reply, offline", all(true))
		for i := range m.jobs {
			add(1, fmt.Sprintf("reply %d", i), func() { m.finish(i) })
		}
	}
	return out
}

func checkPlayback(t *testing.T, setup func(m *playbackModel) (check func())) {
	tear.Check(t, func(t *tear.T) {
		m := &playbackModel{t: t, heldApp: newHeldApp(t)}
		t.Cleanup(func() { m.jobs = nil; m.player.Stop() })
		t.Model(14, m.actions, setup(m))
	})
}

// The song that the user chose plays until they skip it or it ends.
func TestPlaybackModelKeepsTheChosenSong(t *testing.T) {
	checkPlayback(t, func(m *playbackModel) func() {
		stale := false
		m.before = func(string) { stale = m.upNext.waiting && m.chosen != "" }
		m.after = func(action string) {
			if !strings.Contains(action, "reply") || m.chosen == "" || m.current.Peek().VideoID == m.chosen {
				return
			}
			m.t.KnownBug(stale, "late-reply-skips-chosen-song", "the user chose %s, and %q moved on: %s", m.chosen, action, m)
			m.t.Fatalf("the user chose %s, and %q moved on: %s", m.chosen, action, m)
		}
		return func() {}
	})
}

// Playback goes on while the queue has a song to play.
func TestPlaybackModelDoesNotStopEarly(t *testing.T) {
	checkPlayback(t, func(m *playbackModel) func() {
		waited, failed, played := false, false, false
		m.before = func(action string) {
			waited, failed = m.upNext.waiting, strings.HasSuffix(action, "offline")
			// A reply has no reason to stop what plays.
			played = m.player.Active() && strings.Contains(action, "reply")
		}
		return func() {
			_, more := m.queue.nextEligible(m.settings.AutoPlay, m.repeat.Peek(), m.settings.AutoSkipDisliked)
			if !more || !m.quiet || m.player.Active() {
				return
			}
			m.t.KnownBug(waited && failed, "failed-up-next-strands-added-song", "playback stopped: %s", m)
			m.t.KnownBug(played, "canceled-start-stops-new-song", "playback stopped: %s", m)
			m.t.Fatalf("playback stopped with songs left to play: %s", m)
		}
	})
}

// What plays is what Meiro shows.
func TestPlaybackModelShowsWhatPlays(t *testing.T) {
	checkPlayback(t, func(m *playbackModel) func() {
		return func() {
			if m.quiet && m.player.Active() && m.playing.videoID != m.current.Peek().VideoID {
				m.t.Fatalf("%s plays: %s", m.playing.videoID, m)
			}
			if m.queue.len() > 0 && m.current.Peek().VideoID != "" && m.queue.current().VideoID != m.current.Peek().VideoID {
				m.t.KnownBug(m.playErr.Peek() == blockedReason, "blocked-songs-split-queue-and-player", "the queue is at %s: %s", m.queue.current().VideoID, m)
				m.t.Fatalf("the queue is at %s: %s", m.queue.current().VideoID, m)
			}
		}
	})
}

// With shuffle on, starting a list does not play it in its order.
func TestPlaybackModelShufflesWhatStarts(t *testing.T) {
	checkPlayback(t, func(m *playbackModel) func() {
		again := false
		m.before = func(action string) {
			again = m.loading() && strings.HasSuffix(action, " "+m.current.Peek().VideoID)
		}
		m.after = func(action string) {
			if id, ok := strings.CutPrefix(action, "play "); !ok || !m.shuffle.Peek() || !slices.Contains([]string{"a", "b", "c"}, id) || len(m.queue.data().shuffleKept) > 0 || m.queue.len() < 2 {
				return
			}
			m.t.KnownBug(again, "double-click-loses-shuffle", "%q plays in list order: %s", action, m)
			m.t.Fatalf("shuffle is on, and %q plays in list order: %s", action, m)
		}
		return func() {}
	})
}

// A song by a blocked artist does not play.
func TestPlaybackModelSkipsBlockedArtists(t *testing.T) {
	checkPlayback(t, func(m *playbackModel) func() {
		return func() {
			if m.player.Active() && len(m.jobs) == 0 && m.artistBlocks(m.current.Peek()) {
				m.t.Fatalf("a blocked song plays: %s", m)
			}
		}
	})
}

// The shuffle button tells how the queue plays, also when a playlist that was
// to play shuffled does not open.
func TestShuffleButtonMatchesTheQueue(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		h := newHeldApp(t)
		t.Cleanup(h.player.Stop)
		songs := tracks("a", "b", "c", "d")
		h.on(func() { h.play(songs[0], songs) })()
		h.finishAll(t)
		list := youtube.MusicItem{BrowseID: "VLPLx", Title: "List", Kind: youtube.KindPlaylist}
		shuffle := tear.Bool().Draw(t, "shuffle")
		h.on(func() { h.playCollection(list, "card", shuffle) })()
		h.offline = tear.Bool().Draw(t, "offline")
		h.finishAll(t)
		ordered := len(h.queue.data().shuffleKept) == 0
		t.KnownBug(h.offline && shuffle && h.shuffle.Peek() && ordered, "failed-shuffle-leaves-shuffle-on", "shuffle is on, and the queue is %v", ids(h.queue.items()))
		if h.shuffle.Peek() && ordered {
			t.Fatalf("shuffle is on, and the queue is %v", ids(h.queue.items()))
		}
	})
}

// Pages of Up next that hold only blocked songs do not end playback while a
// later page has a song to play.
func TestUpNextPassesPagesOfBlockedSongs(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		h := newHeldApp(t)
		t.Cleanup(func() { h.jobs = nil; h.player.Stop() })
		h.settings.BlockedArtists = []settings.BlockedArtist{{ID: "UCblocked", Name: "Blocked"}}
		blocked, page := tear.IntRange(0, 2).Draw(t, "blocked pages"), 0
		h.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: roundTrips(func(r *http.Request) (*http.Response, error) {
			if !strings.HasSuffix(r.URL.Path, "/next") {
				return h.RoundTrip(r)
			}
			page++
			by, next := "UCfree", ""
			if page <= blocked {
				by, next = "UCblocked", fmt.Sprintf(`,"continuations":[{"nextRadioContinuationData":{"continuation":"page %d"}}]`, page+1)
			}
			panel := fmt.Sprintf(`{"playlistId":"RD","contents":[{"playlistPanelVideoRenderer":{"videoId":"rec-%d","title":{"runs":[{"text":"Rec %d"}]},"longBylineText":{"runs":[{"text":"Artist","navigationEndpoint":{"browseEndpoint":{"browseId":"%s","browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":"MUSIC_PAGE_TYPE_ARTIST"}}}}}]}}}]%s}`, page, page, by, next)
			key := "contents"
			if page > 1 {
				key = "continuationContents"
			}
			reply := fmt.Sprintf(`{%q:{"playlistPanelRenderer":%s,"playlistPanelContinuation":%s}}`, key, panel, panel)
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
		})}})
		song := credited("a")[0]
		h.on(func() { h.playFrom(song, nil, 0, youtube.UpNextOptions{}, "") })()
		early := tear.Bool().Draw(t, "the song ends before the reply")
		if !early {
			h.finishAll(t)
		}
		h.on(h.advance)()
		h.finishAll(t)
		if h.current.Peek().VideoID == song.VideoID || !h.player.Active() {
			t.KnownBug(early && blocked > 0, "blocked-first-page-stops-playback", "page %d was not asked for", page+1)
			t.Fatalf("after %d pages of %d blocked ones: queue %v, current %s, waiting %v", page, blocked, ids(h.queue.items()), h.current.Peek().VideoID, h.upNext.waiting)
		}
	})
}
