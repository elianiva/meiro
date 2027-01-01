package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
	"github.com/elianiva/meiro/youtube"
)

// queueModel edits a queue at random. Each entry has a PlaylistSetID that says
// who added it, "user" or "rec", and tells two entries of one song apart.
type queueModel struct {
	t        *tear.T
	q        queueData
	n        int
	shuffled bool
	// fresh keeps every song in the queue once.
	fresh bool
	// before runs ahead of an action, and after gets its name and whether it
	// was meant to change the song playing.
	before func()
	after  func(action string, goes bool)
}

func (m *queueModel) song(id, by string) youtube.MusicItem {
	m.n++
	return youtube.MusicItem{VideoID: id, Title: id, Artist: id, Duration: "3:00", PlaylistSetID: by + strconv.Itoa(m.n)}
}

func (m *queueModel) String() string {
	out := make([]string, len(m.q.items))
	for i, item := range m.q.items {
		out[i] = item.VideoID + "/" + item.PlaylistSetID
	}
	return fmt.Sprintf("%v at %d, recommendations from %d, play next %q", out, m.q.index, m.q.recStart, m.q.playNext)
}

func (m *queueModel) actions() []tear.Action {
	q := &m.q
	var out []tear.Action
	add := func(name string, goes bool, do func()) {
		out = append(out, tear.Action{Name: name, Do: func() {
			if m.before != nil {
				m.before()
			}
			do()
			if m.after != nil {
				m.after(name, goes)
			}
		}})
	}
	add("recommend", false, func() {
		id := "g" + strconv.Itoa(m.n)
		q.appendGenerated([]youtube.MusicItem{m.song(id, "rec"), m.song(id+"x", "rec")})
	})
	add("shuffle", false, func() {
		if m.shuffled = !m.shuffled; m.shuffled {
			q.shuffleQueue()
		} else {
			q.restoreQueue()
		}
	})
	add("add new", false, func() { q.insert(m.song("x"+strconv.Itoa(m.n), "user"), false, true) })
	add("play new next", false, func() { q.insert(m.song("x"+strconv.Itoa(m.n), "user"), true, true) })
	for i, item := range q.items {
		at := fmt.Sprintf(" %d", i)
		if !m.fresh {
			add("add again"+at, false, func() { q.insert(m.song(item.VideoID, "user"), false, true) })
			add("play again next"+at, false, func() { q.insert(m.song(item.VideoID, "user"), true, true) })
		}
		add("go to"+at, true, func() { q.moveTo(i) })
		if i != q.index {
			add("remove"+at, false, func() { q.remove(i) })
		}
		if i+1 < len(q.items) {
			add("move down"+at, false, func() { q.shift(i, 1) })
		}
	}
	return out
}

func checkQueue(t *testing.T, fresh bool, setup func(m *queueModel) (check func())) {
	tear.Check(t, func(t *tear.T) {
		m := &queueModel{t: t, q: newQueueData(), fresh: fresh}
		list := []youtube.MusicItem{m.song("a", "user"), m.song("b", "user"), m.song("c", "user"), m.song("d", "user")}
		m.q.replace(list[0], list, 0, "Album")
		t.Model(12, m.actions, setup(m))
	})
}

func TestQueueModelNextGoesToTheNextRow(t *testing.T) {
	checkQueue(t, true, func(m *queueModel) func() {
		return func() {
			next, ok := m.q.next(true, repeatOff)
			if ok != (m.q.remaining() > 0) || ok && next != m.q.index+1 {
				m.t.Fatalf("Next goes to row %d (%v): %s", next, ok, m)
			}
		}
	})
}

// The song that the user asked to play next stays next while shuffle turns on
// or off and while the rest of a shuffled playlist loads.
func TestShuffleKeepsTheSongToPlayNext(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		list := tracks("a", "b", "c", "d", "e")
		q := newQueue()
		start := tear.IntRange(0, len(list)-1).Draw(t, "start")
		q.replace(list[start], list, start, "Mix")
		on, want := false, ""
		check := func(action string) {
			next, ok := q.next(false, repeatOff)
			queueFail(t, want != "" && (!ok || q.at(next).VideoID != want), "after %s, %v at %d does not play %s next", action, ids(q.items()), q.index(), want)
		}
		for i := range 8 {
			switch action := tear.SampledFrom([]string{"shuffle", "play next", "rest"}).Draw(t, "action"); action {
			case "shuffle":
				if on = !on; on {
					q.shuffleQueue()
				} else {
					q.restoreQueue()
				}
				check(action)
			case "play next":
				want = "next" + strconv.Itoa(i)
				q.insert(tracks(want)[0], true, false)
				check(action)
			case "rest":
				q.appendPlaylist(tracks("p"+strconv.Itoa(i), "q"+strconv.Itoa(i)), on)
				if on {
					check(action)
				}
			}
		}
	})
}

func TestQueueModelEditsKeepTheSongPlaying(t *testing.T) {
	checkQueue(t, false, func(m *queueModel) func() {
		playing := ""
		m.before = func() { playing = m.q.current().PlaylistSetID }
		m.after = func(action string, goes bool) {
			now := m.q.current()
			if goes || now.PlaylistSetID == playing {
				return
			}
			m.t.Fatalf("%s moved the song playing from %s: %s", action, playing, m)
		}
		return func() {}
	})
}

// With Auto-play off, the songs the user queued still play.
func TestQueueModelKeepsChosenSongsOutOfTheRecommendations(t *testing.T) {
	checkQueue(t, false, func(m *queueModel) func() {
		return func() {
			for i := m.q.index + 1; i < len(m.q.items); i++ {
				item := m.q.items[i]
				if i < m.q.limit(false) || !strings.HasPrefix(item.PlaylistSetID, "user") {
					continue
				}
				m.t.Fatalf("row %d counts as a recommendation: %s", i, m)
			}
		}
	})
}

// No edit loses a song or adds one, and the list keeps its bounds.
func TestQueueModelLosesNoSongs(t *testing.T) {
	checkQueue(t, false, func(m *queueModel) func() {
		var was []string
		sets := func() []string {
			out := make([]string, len(m.q.items))
			for i, item := range m.q.items {
				out[i] = item.PlaylistSetID
			}
			slices.Sort(out)
			return out
		}
		m.before = func() { was = sets() }
		m.after = func(action string, _ bool) {
			verb, _, _ := strings.Cut(action, " ")
			grows := map[string]int{"recommend": 2, "add": 1, "play": 1, "remove": -1}[verb]
			now := sets()
			if len(now) != len(was)+grows {
				m.t.Fatalf("%s left %d songs of %d: %s", action, len(now), len(was), m)
			}
			if grows >= 0 {
				for _, set := range was {
					if !slices.Contains(now, set) {
						m.t.Fatalf("%s lost %s: %s", action, set, m)
					}
				}
			}
		}
		return func() {
			if m.q.index < 0 || m.q.index >= len(m.q.items) || m.q.recStart != noRecommendations && (m.q.recStart <= m.q.index || m.q.recStart > len(m.q.items)) {
				m.t.Fatalf("out of bounds: %s", m)
			}
			for row := range m.q.rows() {
				if i, ok := m.q.trackAt(row); ok && m.q.rowOf(i) != row {
					m.t.Fatalf("row %d is song %d, which is row %d: %s", row, i, m.q.rowOf(i), m)
				}
			}
		}
	})
}
