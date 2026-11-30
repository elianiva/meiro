package main

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/together"
	"github.com/elianiva/meiro/youtube"
)

func TestListenerFollowsTheHost(t *testing.T) {
	a, _ := tonesApp(t, 120)
	track := together.Track{VideoID: "dQw4w9WgXcQ", Title: "Never Gonna Give You Up", Artists: "Rick Astley"}
	next := together.Track{VideoID: "9bZkp7q19f0", Title: "Gangnam Style", Artists: "PSY"}
	later := together.Track{VideoID: "kJQP7kiw5Fk", Title: "Despacito", Artists: "Luis Fonsi"}
	host := func(playing bool, position float64, queue ...together.Track) {
		a.roomMessage(nil, together.Message{Type: "state", Playback: together.Playback{Track: &track, Queue: queue, Playing: playing, Position: position}}, nil)
	}
	near := func(seconds float64) bool { return math.Abs(a.player.Position().Seconds()-seconds) < 1 }
	upcoming := func() []string {
		var ids []string
		for i := a.queue.index + 1; i < a.queue.len(); i++ {
			ids = append(ids, a.queue.at(i).VideoID)
		}
		return ids
	}
	rest := []together.Track{{VideoID: "fJ9rUzIMcZQ"}, {VideoID: "hTWKbfoikeg"}, {VideoID: "YQHsXMglC9A"}}

	// The listener's own queue, shuffled, gives way to the room's, in the room's order.
	a.shuffle = true
	a.play(youtube.MusicItem{VideoID: "local000001"}, []youtube.MusicItem{{VideoID: "local000001"}, {VideoID: "local000002"}})
	host(true, 100, append([]together.Track{next, later}, rest...)...)
	if a.current.VideoID != track.VideoID || a.current.Title != track.Title || shownArtist(a.current) != track.Artists {
		t.Fatalf("current = %+v, want the host's track", a.current)
	}
	if got := upcoming(); !slices.Equal(got, queueIDs(append([]together.Track{next, later}, rest...))) {
		t.Fatalf("up next = %v, want the host's queue in order", got)
	}
	// The test player runs faster than real time, so check where the track starts.
	pollUntil(t, a, "the host's track to load", func() bool { return a.player.Playing() && !a.loading() })
	if at := a.player.Position().Seconds(); at < 99 || at > 110 {
		t.Fatalf("the track started at %.1fs, want the host's position, 100s", at)
	}

	// The host reorders its queue: the listener's queue follows without restarting the song.
	stream := a.stream.gen
	host(true, a.player.Position().Seconds(), later, next)
	if got := upcoming(); !slices.Equal(got, []string{later.VideoID, next.VideoID}) || a.current.VideoID != track.VideoID {
		t.Fatalf("after the host reordered: playing %s, up next %v", a.current.VideoID, got)
	}
	if a.stream.gen != stream {
		t.Fatal("a queue change restarted the song")
	}

	host(false, 80, later, next)
	pollUntil(t, a, "a pause at 80s", func() bool {
		a.followHost()
		return a.player.Paused() && !a.seeking.busy() && near(80)
	})

	a.roomMessage(nil, together.Message{Type: "ended"}, nil)
	if a.together.target != nil || a.together.err != "The host ended the room." {
		t.Fatalf("after the room ended: target %v, error %q", a.together.target, a.together.err)
	}
}

func TestHostSharesTheSongsItWillPlayNext(t *testing.T) {
	a, _ := playbackApp(t)
	a.settings.AutoPlay = true
	song := func(id string) youtube.MusicItem { return youtube.MusicItem{VideoID: id, Title: "Song " + id} }
	episode := youtube.MusicItem{VideoID: "episode0001", Title: "An episode", Kind: youtube.KindEpisode}
	q := []youtube.MusicItem{song("played00001"), song("current0001"), episode, song("bad"), song("next0000001")}
	for i := range together.MaxQueue + 5 {
		q = append(q, song(fmt.Sprintf("more%07d", i)))
	}
	a.playFrom(q[1], q, 1, youtube.UpNextOptions{}, "")

	p := a.hostPlayback()
	if p.Track == nil || p.Track.VideoID != "current0001" {
		t.Fatalf("track = %+v, want current0001", p.Track)
	}
	ids := queueIDs(p.Queue)
	if len(ids) != together.MaxQueue || ids[0] != "next0000001" || ids[1] != "more0000000" {
		t.Fatalf("queue = %d tracks starting %v, want %d starting with next0000001", len(ids), ids[:min(3, len(ids))], together.MaxQueue)
	}
	if slices.Contains(ids, "played00001") || slices.Contains(ids, "episode0001") || slices.Contains(ids, "bad") {
		t.Fatalf("queue %v holds a played track, an episode or a bad ID", ids)
	}
}

func TestHostSendsChangesAtOnceAndRepeatsTheRest(t *testing.T) {
	track := &together.Track{VideoID: "dQw4w9WgXcQ"}
	start := time.Now()
	room := togetherState{sent: together.Playback{Track: track, Playing: true, Position: 10}, sentAt: start}
	at := func(seconds float64) time.Time { return start.Add(time.Duration(seconds * float64(time.Second))) }

	for _, c := range []struct {
		name     string
		playback together.Playback
		now      time.Time
		want     bool
	}{
		{"playing on as expected", together.Playback{Track: track, Playing: true, Position: 13}, at(3), false},
		{"paused", together.Playback{Track: track, Playing: false, Position: 13}, at(3), true},
		{"sought ahead", together.Playback{Track: track, Playing: true, Position: 60}, at(3), true},
		{"stalled", together.Playback{Track: track, Playing: true, Position: 10}, at(3), true},
		{"another track", together.Playback{Track: &together.Track{VideoID: "9bZkp7q19f0"}, Playing: true, Position: 0}, at(1), true},
		{"queue changed", together.Playback{Track: track, Queue: []together.Track{{VideoID: "kJQP7kiw5Fk"}}, Playing: true, Position: 13}, at(3), true},
		{"nothing changed for a while", together.Playback{Track: track, Playing: true, Position: 15}, at(5), true},
	} {
		if got := room.due(c.playback, c.now); got != c.want {
			t.Errorf("%s: due = %v, want %v", c.name, got, c.want)
		}
	}
}
