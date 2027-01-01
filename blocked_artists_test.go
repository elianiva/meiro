package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/youtube"
)

func TestBlockedArtistsFilterAlbumsAndPlayback(tb *testing.T) {
	path := filepath.Join(tb.TempDir(), "settings.json")
	artists := []string{"UC0", "UC1", "UC2"}
	a, r := playbackApp(tb)
	a.saver.Path = path
	tear.Check(tb, func(t *tear.T) {
		blocked := tear.SliceOfNDistinct(tear.SampledFrom(artists), 1, len(artists)-1, func(id string) string { return id }).Draw(t, "blocked")
		blockedSet := func(id string) bool { return slices.Contains(blocked, id) }
		free := slices.DeleteFunc(slices.Clone(artists), blockedSet)[0]
		bad := blocked[0]
		featured := youtube.MusicItem{VideoID: "featured", Title: "Featured", BrowseID: free, Byline: &youtube.TrackByline{Parts: []youtube.BylinePart{{Text: "Good", BrowseID: free}, {Text: " & "}, {Text: "Bad", BrowseID: bad}}}}
		tracks := []youtube.MusicItem{{VideoID: "bad", Title: "Blocked Song", BrowseID: bad}, featured}
		for range tear.IntRange(0, 4).Draw(t, "more") {
			tracks = append(tracks, youtube.MusicItem{VideoID: fmt.Sprintf("t%d", len(tracks)), Title: fmt.Sprintf("Track %d", len(tracks)), BrowseID: tear.SampledFrom(artists).Draw(t, "primary")})
		}
		a.settings.BlockedArtists = nil
		for _, id := range blocked {
			a.blockArtist(id, "Artist "+id)
		}
		var visible []youtube.MusicItem
		for _, item := range tracks {
			id, _ := item.PrimaryArtist()
			if a.excludesItem(item) != blockedSet(id) {
				t.Fatalf("%s primary %s excluded=%v, blocked=%v", item.VideoID, id, a.excludesItem(item), blocked)
			}
			if !blockedSet(id) {
				visible = append(visible, item)
			}
		}
		if len(a.visibleItems(tracks)) != len(visible) || a.excludesItem(featured) {
			t.Fatalf("visible=%v want %v", ids(a.visibleItems(tracks)), ids(visible))
		}
		a.play(tracks[0], tracks)
		if a.current.Peek().VideoID != featured.VideoID || r.asked("bad") || !r.asked(featured.VideoID) {
			t.Fatalf("current=%q resolved=%v; want featured to play", a.current.Peek().VideoID, r.ids)
		}
		for _, item := range a.queue.items()[a.queue.index():] {
			if a.excludesItem(item) {
				t.Fatalf("blocked song left in the queue: %v", ids(a.queue.items()))
			}
		}
		a.unblockArtist(bad)
		a.saver.Wait()
		if a.excludesItem(tracks[0]) || len(a.visibleItems([]youtube.MusicItem{tracks[0]})) != 1 {
			t.Fatal("unblocking did not restore the song")
		}
		for _, artist := range settings.Load(path).BlockedArtists {
			if artist.ID == bad {
				t.Fatal("unblocked artist is still saved")
			}
		}
	})
}

func TestOnlyMusicDetailPagesKeepBlockedSongs(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		for _, r := range routes {
			want := r.id == routeAlbum || r.id == routePlaylist || r.id == routeArtist
			if r.keepsBlockedSongs() != want {
				t.Fatalf("%s keeps=%v, want %v", r.pattern, r.keepsBlockedSongs(), want)
			}
		}
	})
}

func TestBlockedSongsStayGreyedOnAnAlbumAndPlaybackSkipsThem(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		resetFakes()
		a, r := playbackApp(t)
		a.settings.BlockedArtists = []settings.BlockedArtist{{ID: "UCbad", Name: "Bad Artist"}}
		a.router.Push("/album/MPREb_blocked")
		tt := newTester(t, a.view, 1000, 900)
		mustShow(t, tt, "Blocked Song", "Feature Song", "Good Song")
		if err := tt.Click("Blocked Song"); err != nil {
			t.Fatal(err)
		}
		if a.current.Peek().VideoID != "feature-song" || r.asked("bad-song") || !r.asked("feature-song") {
			t.Fatalf("current=%s resolved=%v; want the blocked song skipped", a.current.Peek().VideoID, r.ids)
		}
	})
}

func TestBlockArtistFromASongMenuAndSettings(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, _ := playbackApp(t)
		a.router.Push("/album/MPREb_blocked")
		tt := newTester(t, a.view, 1000, 1400)
		openTrackMenu(t, tt, "Good Song")
		if err := tt.Click("Block artist"); err != nil {
			t.Fatal(err)
		}
		if !a.settings.ArtistBlocked("UCgood") {
			t.Fatalf("the menu did not block the artist: %v", a.settings.BlockedArtists)
		}
		openTrackMenu(t, tt, "Good Song")
		if !tt.HasText("Unblock artist") {
			t.Fatalf("the song menu does not offer to unblock: %q", tt.Texts())
		}
		b := newTestApp(t)
		b.settings = a.settings
		b.router.Push("/settings")
		st := newTester(t, b.view, 1000, 1400)
		st.Frame()
		if err := st.Click("Search settings"); err != nil {
			t.Fatal(err)
		}
		st.Type("blocked artists")
		mustShow(t, st, "Good Artist")
		if err := st.Click("Unblock"); err != nil {
			t.Fatal(err)
		}
		if len(b.settings.BlockedArtists) != 0 || !st.HasText("No blocked artists.") {
			t.Fatalf("the artist was not unblocked: %v %q", b.settings.BlockedArtists, st.Texts())
		}
	})
}
