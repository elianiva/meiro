package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"pgregory.net/rapid"

	"github.com/elianiva/meiro/youtube"
)

var libraryKinds = map[string][3]string{
	"album":    {"/album/MPREb_test", fakeAlbumPlaylist, "Deep Focus"},
	"playlist": {"/playlist/VLPL_video", fakePlaylist, "Road Trip"},
}

func libraryHoverCard(rt *rapid.T, tt *ui.Tester, title string) {
	r, ok := tt.Find(title)
	likeCheck(rt, ok, "no card %q: %q", title, tt.Texts())
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Frame()
	likeCheck(rt, tt.Click("More options for "+title) == nil, "the card menu of %q did not open: %q", title, tt.Texts())
	tt.Frame()
}

func TestSavingAndRemovingAnAlbumOrPlaylistRoundTrips(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a := likeApp(t, true)
	tt := newTester(t, a.view, 1000, 700)
	rapid.Check(t, func(rt *rapid.T) {
		kind, saved := rapid.SampledFrom([]string{"album", "playlist"}).Draw(rt, "kind"), rapid.Bool().Draw(rt, "saved")
		path, id, title := libraryKinds[kind][0], libraryKinds[kind][1], libraryKinds[kind][2]
		resetFakes()
		fakeLibrary.Store(id, saved)
		a.menu.close()
		a.router.Push(path)
		a.pages.Clear()
		a.reloadPage()
		tt.Advance(5 * time.Second)
		model := saved
		for step := range 2 {
			label := "Save to library"
			if model {
				label = "Remove from library"
			}
			likeCheck(rt, tt.HasText(label), "missing %q: %q", label, tt.Texts())
			likeCheck(rt, tt.Click(label) == nil, "click %q: %q", label, tt.Texts())
			tt.Frame()
			model = !model
			write := written()
			endpoint, toast, next := "/like/removelike", "Removed “"+title+"” from your library", "Save to library"
			if model {
				endpoint, toast, next = "/like/like", "Saved “"+title+"” to your library", "Remove from library"
			}
			likeCheck(rt, strings.HasSuffix(write.endpoint, endpoint) && writtenPlaylist() == id && likeWrites.Load() == int32(step+1) && fakeSaved(id) == model,
				"toggle wrote %q for %q (%d writes, saved %v), want id %q saved %v", write.endpoint, writtenPlaylist(), likeWrites.Load(), fakeSaved(id), id, model)
			likeCheck(rt, tt.HasText(toast) && tt.HasText(next), "after the toggle: %q, want %q and %q", tt.Texts(), toast, next)
			if model {
				libraryLoads.Store(0)
				a.router.Push("/library")
				tt.Frame()
				likeCheck(rt, libraryLoads.Load() == 1 && (kind != "album" || tt.HasText(title)) && tt.HasText("Liked Music"), "library page: %d loads, %q", libraryLoads.Load(), tt.Texts())
				a.router.Push(path)
				tt.Frame()
				likeCheck(rt, tt.HasText("Remove from library"), "the page forgot its saved state: %q", tt.Texts())
			}
		}
		likeCheck(rt, model == saved, "the round trip left %v, want %v", model, saved)
	})
}

func TestARejectedLibraryChangeIsTakenBack(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a := likeApp(t, true)
	tt := newTester(t, a.view, 1000, 700)
	rapid.Check(t, func(rt *rapid.T) {
		kind, saved := rapid.SampledFrom([]string{"album", "playlist"}).Draw(rt, "kind"), rapid.Bool().Draw(rt, "saved")
		path, id, title := libraryKinds[kind][0], libraryKinds[kind][1], libraryKinds[kind][2]
		resetFakes()
		refuseWrites.Store(true)
		fakeLibrary.Store(id, saved)
		a.menu.close()
		a.router.Push(path)
		a.pages.Clear()
		a.reloadPage()
		tt.Advance(5 * time.Second)
		held, run := []func(){}, a.run
		a.run = func(work func()) { held = append(held, work) }
		label, flipped, verb, action := "Save to library", "Remove from library", "save", true
		if saved {
			label, flipped, verb, action = "Remove from library", "Save to library", "remove", false
		}
		likeCheck(rt, tt.Click(label) == nil, "no %q in %q", label, tt.Texts())
		tt.Frame()
		likeCheck(rt, tt.HasText(flipped) && a.page.Peek().library.Saved == action && fakeSaved(id) == saved, "the button did not flip: %q, page %+v", tt.Texts(), a.page.Peek().library)
		likeCheck(rt, tt.Click(flipped) == nil, "no %q in %q", flipped, tt.Texts())
		tt.Frame()
		likeCheck(rt, len(held) == 1 && a.page.Peek().library.Saved == action, "a press while the write was out wrote again: %d held", len(held))
		a.run = run
		for _, work := range held {
			work()
		}
		tt.Frame()
		likeCheck(rt, likeWrites.Load() == 1 && tt.HasText(label) && a.page.Peek().library.Saved == saved && fakeSaved(id) == saved && tt.HasText("Could not "+verb+" “"+title+"”"),
			"the rejected %s left %q, page %+v, %d writes", verb, tt.Texts(), a.page.Peek().library, likeWrites.Load())
	})
}

func TestASignedOutUserHasNoLibraryButtons(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a := likeApp(t, false)
	tt := newTester(t, a.view, 1000, 700)
	rapid.Check(t, func(rt *rapid.T) {
		target := libraryKinds[rapid.SampledFrom([]string{"album", "playlist"}).Draw(rt, "kind")]
		resetFakes()
		a.router.Push(target[0])
		a.pages.Clear()
		a.reloadPage()
		tt.Advance(5 * time.Second)
		likeCheck(rt, !tt.HasText("Save to library") && !tt.HasText("Remove from library"), "a signed-out %s offers the library: %q", target[0], tt.Texts())
		a.toggleLibrary(youtube.LibraryState{ID: target[1]}, target[2])
		likeCheck(rt, likeWrites.Load() == 0, "a signed-out save wrote %d times", likeWrites.Load())
	})
}

func TestRemovingACardFromTheLibraryUpdatesTheLibrary(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a := likeApp(t, true)
	tt := newTester(t, a.view, 1180, 850)
	rapid.Check(t, func(rt *rapid.T) {
		cards := [][2]string{{"Deep Focus", fakeAlbumPlaylist}, {"Hype", "PLhype"}}
		target := rapid.SampledFrom(cards).Draw(rt, "card")
		other := cards[0]
		if other == target {
			other = cards[1]
		}
		resetFakes()
		fakeLibrary.Store(fakeAlbumPlaylist, true)
		a.menu.close()
		a.router.Push("/library")
		a.pages.Clear()
		a.reloadPage()
		tt.Advance(5 * time.Second)
		libraryHoverCard(rt, tt, target[0])
		likeCheck(rt, tt.HasText("Remove from library"), "a saved card's menu should offer to remove it: %q", tt.Texts())
		likeCheck(rt, tt.Click("Remove from library") == nil, "no remove entry: %q", tt.Texts())
		tt.Frame()
		write := written()
		likeCheck(rt, strings.HasSuffix(write.endpoint, "/like/removelike") && writtenPlaylist() == target[1], "removing wrote %q for %q", write.endpoint, writtenPlaylist())
		tt.Frame()
		likeCheck(rt, !slices.Contains(tt.Texts(), target[0]) && slices.Contains(tt.Texts(), other[0]) && tt.HasText("Removed “"+target[0]+"” from your library"), "the library page still shows the card taken out or lost another: %q", tt.Texts())
		libraryHoverCard(rt, tt, "car radio")
		likeCheck(rt, !tt.HasText("Remove from library") && !tt.HasText("Save to library"), "a card without a toggle offers the library: %q", tt.Texts())
	})
}

func TestAddingASongRefreshesThePlaylist(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a := likeApp(t, true)
	tt := newTester(t, a.view, 1000, 850)
	rapid.Check(t, func(rt *rapid.T) {
		cached, outcome := rapid.Bool().Draw(rt, "cached"), rapid.SampledFrom([]string{"added", "refused", "duplicate"}).Draw(rt, "outcome")
		resetFakes()
		refuseWrites.Store(outcome == "refused")
		duplicateWrites.Store(outcome == "duplicate")
		a.menu.close()
		a.addToPlaylist.Set(nil)
		a.router.Push("/playlist/VLPLhype")
		a.pages.Clear()
		a.reloadPage()
		tt.Advance(5 * time.Second)
		likeCheck(rt, len(a.page.Peek().playable) == 0, "the playlist should start empty: %+v", a.page.Peek().playable)
		if cached {
			a.router.Push("/playlist/VLPL_songs")
			tt.Frame()
		}
		libraryHoverCard(rt, tt, "Suggestion One")
		for _, label := range []string{"Add to playlist", "Add to Hype"} {
			likeCheck(rt, tt.Click(label) == nil, "no %q in %q", label, tt.Texts())
			tt.Frame()
		}
		write := written()
		likeCheck(rt, strings.HasSuffix(write.endpoint, "/browse/edit_playlist") && write.body["playlistId"] == "PLhype", "write = %#v", write)
		if cached {
			likeCheck(rt, len(a.page.Peek().playable) == 3, "adding to Hype changed the other playlist: %d songs", len(a.page.Peek().playable))
			a.router.Push("/playlist/VLPLhype")
			tt.Frame()
		}
		added := outcome == "added"
		want := 0
		if added {
			want = 1
		}
		likeCheck(rt, hypeSongAdded.Load() == added && len(a.page.Peek().playable) == want && (!added || a.page.Peek().playable[0].VideoID == "suggestion-one"), "%s add left %v and %+v", outcome, hypeSongAdded.Load(), a.page.Peek().playable)
	})
}
