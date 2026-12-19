package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"pgregory.net/rapid"

	"github.com/elianiva/meiro/youtube"
)

type likeRapidTB struct {
	testing.TB
	rt *rapid.T
}

func (b likeRapidTB) Cleanup(f func())                  { b.rt.Cleanup(f) }
func (b likeRapidTB) Helper()                           { b.rt.Helper() }
func (b likeRapidTB) Fatal(args ...any)                 { b.rt.Fatal(args...) }
func (b likeRapidTB) Fatalf(format string, args ...any) { b.rt.Fatalf(format, args...) }
func (b likeRapidTB) Errorf(format string, args ...any) { b.rt.Errorf(format, args...) }
func likeCheck(rt *rapid.T, ok bool, format string, args ...any) {
	if !ok {
		rt.Fatalf(format, args...)
	}
}

func likeApp(t testing.TB, signedIn bool) *app {
	a := newTestApp(t)
	a.settings.AutoPlay = false
	t.Cleanup(a.player.Stop)
	if signedIn {
		auth, err := youtube.NewCookieAuth("SAPISID=test", youtube.CookieOptions{})
		if err != nil {
			t.Fatal(err)
		}
		a.account.session.Set(&session{client: a.account.newClient(auth), cookie: "SAPISID=test"})
	}
	return a
}

func openTrackMenu(t testing.TB, tt *ui.Tester, title string) {
	t.Helper()
	row, ok := tt.Find(title)
	if !ok {
		t.Fatalf("no row %q: %q", title, tt.Texts())
	}
	tt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	tt.Frame()
	if err := tt.Click("More options for " + title); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

var (
	likeSong     = youtube.MusicItem{VideoID: "vid-3", Title: "Album Track One"}
	likeRated    = []youtube.LikeStatus{youtube.LikeUnknown, youtube.Indifferent, youtube.Liked, youtube.Disliked}
	likeActions  = map[youtube.LikeStatus][2]string{youtube.Liked: {"Like", "Unlike"}, youtube.Disliked: {"Dislike", "Remove dislike"}}
	likeEnds     = map[youtube.LikeStatus]string{youtube.Liked: "/like/like", youtube.Disliked: "/like/dislike", youtube.Indifferent: "/like/removelike"}
	likeVerbs    = map[[2]youtube.LikeStatus]string{{youtube.Liked, youtube.Indifferent}: "unlike", {youtube.Disliked, youtube.Indifferent}: "remove dislike from", {youtube.Liked, youtube.Liked}: "like", {youtube.Disliked, youtube.Disliked}: "dislike"}
	likeReported = []string{"LIKE", "DISLIKE", "INDIFFERENT"}
	likeStatuses = []youtube.LikeStatus{youtube.Liked, youtube.Disliked, youtube.Indifferent}
	likePlayer   = map[youtube.LikeStatus][2]string{youtube.Liked: {"Unlike Album Track One", "Dislike Album Track One"}, youtube.Disliked: {"Like Album Track One", "Remove dislike from Album Track One"}, youtube.Indifferent: {"Like Album Track One", "Dislike Album Track One"}}
)

func likeSurfaceApp(t testing.TB, signedIn bool, surface string) (*app, *ui.Tester) {
	a := likeApp(t, signedIn)
	a.current.Set(likeSong)
	a.queue.replace(likeSong, []youtube.MusicItem{likeSong}, 0, "")
	if surface == "menu" {
		a.router.Push("/album/MPREb_test")
	}
	view, w, h := a.view, float32(1000), float32(800)
	if surface == "mini" {
		view, w, h = a.miniPlayer, miniWidth, miniHeight
	}
	tt := newTester(t, view, w, h)
	tt.Frame()
	if surface == "heart" || surface == "player" {
		a.openPlayer(tabQueue, false)
		a.sync()
		tt.Frame()
	}
	return a, tt
}

func TestRatingControlsToggleBackToTheirStart(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	apps, testers := map[string]*app{}, map[string]*ui.Tester{}
	for _, surface := range []string{"menu", "heart", "mini"} {
		apps[surface], testers[surface] = likeSurfaceApp(t, true, surface)
	}
	rapid.Check(t, func(rt *rapid.T) {
		bt := likeRapidTB{t, rt}
		surface := rapid.SampledFrom([]string{"menu", "heart", "mini"}).Draw(rt, "surface")
		start := rapid.SampledFrom(likeRated).Draw(rt, "start")
		first := rapid.SampledFrom(likeRated[2:]).Draw(rt, "first")
		a, tt := apps[surface], testers[surface]
		resetFakes()
		a.menu.close()
		a.setLike("vid-3", start, false)
		tt.Advance(5 * time.Second)
		tt.Frame()
		model, writes := start, 0
		second := first
		if start == youtube.Liked || start == youtube.Disliked {
			second = start
		}
		for _, want := range []youtube.LikeStatus{first, second} {
			label := likeActions[want][0]
			if model == want {
				label = likeActions[want][1]
			}
			switch {
			case surface == "menu":
				openTrackMenu(bt, tt, "Album Track One")
			case label == "Remove dislike":
				label = "Remove dislike from Album Track One"
			default:
				label += " Album Track One"
			}
			likeCheck(rt, tt.Click(label) == nil, "no %q in %q", label, tt.Texts())
			tt.Frame()
			on := model == want
			model = want
			if on {
				model = youtube.Indifferent
			}
			write := written()
			target, _ := write.body["target"].(map[string]any)
			id, _ := target["videoId"].(string)
			writes++
			likeCheck(rt, write.endpoint[strings.LastIndex(write.endpoint, "/like/"):] == likeEnds[model] && id == "vid-3" && likeWrites.Load() == int32(writes) && a.current.Peek().Like == model,
				"want %v via %s, got %s for %q (%d writes), state %v", model, likeEnds[model], write.endpoint, id, likeWrites.Load(), a.current.Peek().Like)
		}
		want := start
		if want == youtube.LikeUnknown {
			want = youtube.Indifferent
		}
		likeCheck(rt, model == want && a.current.Peek().Like == want, "toggling %v and %v from %v left %v / %v, want %v", first, second, start, model, a.current.Peek().Like, want)
	})
}

func TestARejectedRatingChangeIsTakenBack(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a, tt := likeSurfaceApp(t, true, "menu")
	run := a.run
	rapid.Check(t, func(rt *rapid.T) {
		bt := likeRapidTB{t, rt}
		start := rapid.SampledFrom(likeRated).Draw(rt, "start")
		rating := rapid.SampledFrom(likeRated[2:]).Draw(rt, "rating")
		resetFakes()
		refuseWrites.Store(true)
		a.menu.close()
		a.setLike("vid-3", start, false)
		tt.Advance(5 * time.Second)
		tt.Frame()
		var held []func()
		a.run = func(work func()) { held = append(held, work) }
		openTrackMenu(bt, tt, "Album Track One")
		label := likeActions[rating][0]
		if start == rating {
			label = likeActions[rating][1]
		}
		likeCheck(rt, tt.Click(label) == nil, "no %q in %q", label, tt.Texts())
		tt.Frame()
		after := rating
		if start == rating {
			after = youtube.Indifferent
		}
		item := func() youtube.LikeStatus { return a.page.Peek().feed.sections[0].Items[0].Like }
		likeCheck(rt, item() == after, "%s left %v before the write answered, want %v", label, item(), after)
		openTrackMenu(bt, tt, "Album Track One")
		label = likeActions[rating][0]
		if after == rating {
			label = likeActions[rating][1]
		}
		likeCheck(rt, tt.Click(label) == nil, "no %q in %q", label, tt.Texts())
		tt.Frame()
		likeCheck(rt, len(held) == 1 && item() == after, "a press while the write was out changed %v with %d writes held", item(), len(held))
		a.run = run
		for _, work := range held {
			work()
		}
		tt.Frame()
		verb := likeVerbs[[2]youtube.LikeStatus{rating, after}]
		likeCheck(rt, likeWrites.Load() == 1 && item() == start && tt.HasText("Could not "+verb+" “Album Track One”"), "rejected %s left %v, %d writes, texts %q", label, item(), likeWrites.Load(), tt.Texts())
	})
}

func TestThePlayerHeartShowsWhatYouTubeReported(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a, tt := likeSurfaceApp(t, true, "heart")
	a.settings.AutoPlay = true
	rapid.Check(t, func(rt *rapid.T) {
		i := rapid.IntRange(0, 2).Draw(rt, "reported")
		resetFakes()
		fakeLikeState.Store(likeReported[i])
		want := likeStatuses[i]
		a.current.Set(likeSong)
		a.queue.replace(likeSong, []youtube.MusicItem{likeSong}, 0, "")
		a.setLike("vid-3", youtube.LikeUnknown, false)
		tt.Advance(5 * time.Second)
		a.resetUpNext(youtube.UpNextOptions{VideoID: "vid-3"})
		a.ensureUpNext()
		tt.Frame()
		labels := likePlayer[want]
		likeCheck(rt, a.current.Peek().Like == want && tt.HasText(labels[0]) && tt.HasText(labels[1]), "YouTube said %s, the player shows %v and %q", likeReported[i], a.current.Peek().Like, tt.Texts())
	})
}

func TestDislikingTheCurrentSongSkipsToTheNext(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a, _ := playbackApp(t)
	a.account.session.Set(signedInApp(t).account.session.Peek())
	rapid.Check(t, func(rt *rapid.T) {
		ids := rapid.SliceOfNDistinct(rapid.StringMatching(`[a-z]{1,3}`), 3, 5, func(s string) string { return s }).Draw(rt, "queue")
		q := tracks(ids...)
		other := rapid.IntRange(2, len(q)-1).Draw(rt, "other")
		a.play(q[0], q)
		a.toggleRating(q[other], youtube.Disliked)
		likeCheck(rt, a.current.Peek().VideoID == q[0].VideoID, "disliking %q moved playback to %q", q[other].VideoID, a.current.Peek().VideoID)
		a.toggleRating(a.current.Peek(), youtube.Disliked)
		likeCheck(rt, a.current.Peek().VideoID == q[1].VideoID && a.queue.at(0).Like == youtube.Disliked, "disliking %q left %q playing with %v", q[0].VideoID, a.current.Peek().VideoID, a.queue.at(0).Like)
	})
}

func TestRatingsSurviveARestartAndSigningInAgain(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		bt := likeRapidTB{t, rt}
		n := rapid.IntRange(2, 4).Draw(rt, "tracks")
		ids := []string{"a", "b", "c", "d"}[:n]
		mask := rapid.IntRange(1, 1<<n-1).Draw(rt, "disliked")
		want := make([]youtube.LikeStatus, n)
		byBit := []youtube.LikeStatus{youtube.LikeUnknown, youtube.Disliked}
		for i := range want {
			want[i] = byBit[(mask>>i)&1]
		}
		path := filepath.Join(bt.TempDir(), "playback.json")
		first := likeApp(bt, false)
		first.playSave.writer.Path = path
		q := tracks(ids...)
		first.current.Set(q[0])
		first.queue.replace(q[0], q, 0, "")
		for i, id := range ids {
			first.setLike(id, want[i], false)
		}
		first.persistPlayback()
		first.playSave.writer.Wait()
		second := likeApp(bt, false)
		second.restorePlayback(path)
		statuses := func() (out []youtube.LikeStatus) {
			for _, item := range second.queue.items() {
				out = append(out, item.Like)
			}
			return out
		}
		likeCheck(rt, second.current.Peek().Like == want[0] && slices.Equal(statuses(), want), "restored ratings %v (current %v), want %v", statuses(), second.current.Peek().Like, want)
		firstSignIn := likeApp(bt, true).account.session.Peek()
		secondSignIn := likeApp(bt, true).account.session.Peek()
		second.useSession(firstSignIn, sessionSource{})
		likeCheck(rt, slices.Equal(statuses(), want) && second.current.Peek().Like == want[0], "signing in again forgot restored ratings: %v want %v", statuses(), want)
		second.useSession(secondSignIn, sessionSource{})
		got := statuses()
		likeCheck(rt, slices.Equal(got, make([]youtube.LikeStatus, n)) && second.current.Peek().Like == youtube.LikeUnknown, "switching account kept ratings %v", got)
	})
}

func TestASignedOutUserHasNoLikeControls(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	apps, testers := map[string]*app{}, map[string]*ui.Tester{}
	for _, surface := range []string{"menu", "player", "mini"} {
		apps[surface], testers[surface] = likeSurfaceApp(t, false, surface)
	}
	rapid.Check(t, func(rt *rapid.T) {
		bt := likeRapidTB{t, rt}
		surface := rapid.SampledFrom([]string{"menu", "player", "mini"}).Draw(rt, "surface")
		a, tt := apps[surface], testers[surface]
		resetFakes()
		a.menu.close()
		tt.Advance(5 * time.Second)
		tt.Frame()
		if surface == "menu" {
			openTrackMenu(bt, tt, "Album Track One")
			for _, label := range []string{"Like", "Unlike", "Dislike", "Remove dislike"} {
				likeCheck(rt, !tt.HasText(label), "a signed-out menu offers %q: %q", label, tt.Texts())
			}
			likeCheck(rt, tt.HasText("Add to playlist"), "the signed-out menu lost its other entries: %q", tt.Texts())
		} else {
			for _, text := range tt.Texts() {
				for _, prefix := range []string{"Like ", "Unlike ", "Dislike ", "Remove dislike "} {
					likeCheck(rt, !strings.HasPrefix(text, prefix), "a signed-out %s shows %q", surface, text)
				}
			}
		}
		a.toggleLike(likeSong)
		likeCheck(rt, likeWrites.Load() == 0, "a signed-out like wrote %d times", likeWrites.Load())
	})
}

func TestStartingPlaybackSkipsDislikedSongs(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a, _ := playbackApp(t)
	a.settings.AutoSkipDisliked = true
	q := tracks("first", "second", "third")
	q[0].Like = youtube.Disliked

	a.playShelf(row{queue: q})
	if got := a.queue.current().VideoID; got != "second" {
		t.Fatalf("a shelf started with %q instead of the first song that is not disliked", got)
	}

	for range 100 {
		seed, ok := a.pickSeed(q)
		if !ok || seed.VideoID == "first" {
			t.Fatalf("a radio seed was %q (ok %v), a disliked song", seed.VideoID, ok)
		}
		start, shuffled := drawFirst(q, a.startable)
		if start < 1 || shuffled[0].VideoID == "first" || len(shuffled) != len(q) {
			t.Fatalf("a shuffle started with %q from index %d", shuffled[0].VideoID, start)
		}
	}

	all := tracks("x", "y")
	all[0].Like, all[1].Like = youtube.Disliked, youtube.Disliked
	if _, ok := a.pickSeed(all); ok {
		t.Fatal("a seed was drawn although every song is disliked")
	}
	if start, _ := drawFirst(all, a.startable); start != -1 || a.firstStartable(all) != -1 {
		t.Fatal("a start was chosen although every song is disliked")
	}

	a.settings.AutoSkipDisliked = false
	if got := a.firstStartable(q); got != 0 {
		t.Fatalf("with Auto-skip off the first song is %d, not 0", got)
	}
}
