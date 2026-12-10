package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/youtube"
)

func afterAnimations(tt *ui.Tester) {
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); {
		tt.Frame()
	}
}

func openTrackMenu(t *testing.T, tt *ui.Tester, title string) {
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

func likeWrite() (endpoint, videoID string) {
	write, _ := lastLikeWrite.Load().(playlistWrite)
	target, _ := write.body["target"].(map[string]any)
	videoID, _ = target["videoId"].(string)
	return write.endpoint[strings.LastIndex(write.endpoint, "/like/"):], videoID
}

func TestLikingATrackFromItsMenu(t *testing.T) {
	resetFakes()
	a := signedInApp(t)
	a.router.Push("/album/MPREb_test")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()

	openTrackMenu(t, tt, "Album Track One")
	if !tt.HasText("Like") || tt.HasText("Unlike") {
		t.Fatalf("a track not known to be liked should offer Like: %q", tt.Texts())
	}
	if err := tt.Click("Like"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if endpoint, id := likeWrite(); endpoint != "/like/like" || id != "vid-3" || likeWrites.Load() != 1 {
		t.Fatalf("like wrote %s for %q (%d writes)", endpoint, id, likeWrites.Load())
	}
	if got := a.page.Peek().feed.sections[0].Items[0].Like; got != youtube.Liked {
		t.Fatalf("the page's track says %q after liking", got)
	}

	openTrackMenu(t, tt, "Album Track One")
	if !tt.HasText("Unlike") {
		t.Fatalf("a liked track should offer Unlike: %q", tt.Texts())
	}
	if err := tt.Click("Unlike"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if endpoint, id := likeWrite(); endpoint != "/like/removelike" || id != "vid-3" || likeWrites.Load() != 2 {
		t.Fatalf("unlike wrote %s for %q (%d writes)", endpoint, id, likeWrites.Load())
	}
	if got := a.page.Peek().feed.sections[0].Items[0].Like; got != youtube.Indifferent {
		t.Fatalf("the page's track says %q after unliking", got)
	}
}

func TestDislikeFromTrackMenu(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a := signedInApp(t)
	a.router.Push("/album/MPREb_test")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	openTrackMenu(t, tt, "Album Track One")
	if err := tt.Click("Dislike"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if endpoint, id := likeWrite(); endpoint != "/like/dislike" || id != "vid-3" || a.page.Peek().feed.sections[0].Items[0].Like != youtube.Disliked {
		t.Fatalf("dislike wrote %s for %s; status %v", endpoint, id, a.page.Peek().feed.sections[0].Items[0].Like)
	}
	openTrackMenu(t, tt, "Album Track One")
	if err := tt.Click("Like"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if endpoint, _ := likeWrite(); endpoint != "/like/like" || a.page.Peek().feed.sections[0].Items[0].Like != youtube.Liked {
		t.Fatalf("like did not replace dislike: %s", endpoint)
	}
	openTrackMenu(t, tt, "Album Track One")
	if err := tt.Click("Dislike"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	openTrackMenu(t, tt, "Album Track One")
	if err := tt.Click("Remove dislike"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if endpoint, _ := likeWrite(); endpoint != "/like/removelike" || a.page.Peek().feed.sections[0].Items[0].Like != youtube.Indifferent {
		t.Fatalf("remove dislike failed: %s", endpoint)
	}
	refuseWrites.Store(true)
	openTrackMenu(t, tt, "Album Track One")
	if err := tt.Click("Dislike"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.page.Peek().feed.sections[0].Items[0].Like != youtube.Indifferent || !tt.HasText("Could not dislike “Album Track One”") {
		t.Fatalf("rejected dislike was not reverted: %q", tt.Texts())
	}
}

func TestAutoSkipDislikedFromPlaylist(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a, _ := playbackApp(t)
	a.account.session.Set(signedInApp(t).account.session.Peek())
	a.settings.AutoSkipDisliked = true
	a.router.Push("/playlist/VLPL_songs")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	openTrackMenu(t, tt, "Meteorite")
	if err := tt.Click("Dislike"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Ameiro"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Next"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.current.Peek().VideoID != "song-three" {
		t.Fatalf("next played %q instead of skipping the disliked song", a.current.Peek().VideoID)
	}
}

func TestSignedOutHasNoLike(t *testing.T) {
	resetFakes()
	a, _ := playbackApp(t)
	a.router.Push("/album/MPREb_test")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	openTrackMenu(t, tt, "Album Track One")
	if tt.HasText("Like") || tt.HasText("Add to playlist") == false {
		t.Fatalf("the signed-out menu should have no Like, and its other items: %q", tt.Texts())
	}
	tt.CloseMenu()
	if err := tt.Click("Album Track One"); err != nil {
		t.Fatal(err)
	}
	a.openPlayer(tabQueue, false)
	a.update(a.poll)
	a.sync()
	afterAnimations(tt)
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, "Like ") || strings.HasPrefix(text, "Unlike ") {
			t.Fatalf("the signed-out player has a heart: %q", text)
		}
	}
	a.toggleLike(a.current.Peek())
	if likeWrites.Load() != 0 {
		t.Fatalf("a signed-out like wrote %d times", likeWrites.Load())
	}
}

func TestThePlayerHeartShowsWhatYouTubeSaid(t *testing.T) {
	resetFakes()
	fakeLikeState.Store("LIKE")
	t.Cleanup(resetFakes)
	a, _ := playbackApp(t)
	a.settings.AutoPlay = true
	a.account.session.Set(signedInApp(t).account.session.Peek())
	a.router.Push("/album/MPREb_test")
	tt := newTester(t, a.view, 1000, 800)
	tt.Frame()
	if err := tt.Click("Album Track One"); err != nil {
		t.Fatal(err)
	}
	a.openPlayer(tabQueue, false)
	a.update(a.poll)
	a.sync()
	afterAnimations(tt)
	if !tt.HasText("Unlike Album Track One") {
		t.Fatalf("the player did not show the like /next reported: %q", tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Unlike Album Track One"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if endpoint, id := likeWrite(); endpoint != "/like/removelike" || id != "vid-3" {
		t.Fatalf("the heart wrote %s for %q", endpoint, id)
	}
	if !tt.HasText("Like Album Track One") || a.current.Peek().Like != youtube.Indifferent {
		t.Fatalf("the heart did not follow the write: %q, %q", a.current.Peek().Like, tt.Texts())
	}
}

func TestARejectedLikeIsTakenBack(t *testing.T) {
	resetFakes()
	refuseWrites.Store(true)
	t.Cleanup(resetFakes)
	a, _ := playbackApp(t)
	a.account.session.Set(signedInApp(t).account.session.Peek())
	a.router.Push("/album/MPREb_test")
	tt := newTester(t, a.view, 1000, 800)
	tt.Frame()
	if err := tt.Click("Album Track One"); err != nil {
		t.Fatal(err)
	}
	a.openPlayer(tabQueue, false)
	a.update(a.poll)
	a.sync()
	afterAnimations(tt)

	var held []func()
	run := a.run
	a.run = func(work func()) { held = append(held, work) }
	if err := tt.Click("Like Album Track One"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Unlike Album Track One") || a.current.Peek().Like != youtube.Liked {
		t.Fatalf("the heart did not fill at once: %q %q", a.current.Peek().Like, tt.Texts())
	}
	if err := tt.Click("Unlike Album Track One"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(held) != 1 || a.current.Peek().Like != youtube.Liked {
		t.Fatalf("a second press while the first was out: %d writes held, like %d", len(held), a.current.Peek().Like)
	}
	a.run = run
	for _, work := range held {
		work()
	}
	tt.Frame()
	if likeWrites.Load() != 1 {
		t.Fatalf("writes = %d", likeWrites.Load())
	}
	if !tt.HasText("Like Album Track One") || tt.HasText("Unlike Album Track One") || a.current.Peek().Like != youtube.LikeUnknown {
		t.Fatalf("the heart stayed filled after a rejection: %q %q", a.current.Peek().Like, tt.Texts())
	}
	if !tt.HasText("Could not like “Album Track One”") {
		t.Fatalf("the failure was not announced: %q", tt.Texts())
	}
}

func TestDislikingTheCurrentSongSkipsToTheNext(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a, _ := playbackApp(t)
	a.account.session.Set(signedInApp(t).account.session.Peek())
	q := tracks("a", "b", "c")
	a.play(q[0], q)
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()

	a.toggleRating(q[2], youtube.Disliked)
	if a.current.Peek().VideoID != "a" {
		t.Fatalf("disliking another song moved playback to %q", a.current.Peek().VideoID)
	}
	a.toggleRating(a.current.Peek(), youtube.Disliked)
	tt.Frame()
	if a.current.Peek().VideoID != "b" {
		t.Fatalf("disliking the playing song left %q playing", a.current.Peek().VideoID)
	}
	if got := a.queue.at(0).Like; got != youtube.Disliked {
		t.Fatalf("the skipped song reads %v, want Disliked", got)
	}
}

func TestDislikesSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	first, _ := playbackApp(t)
	first.playSave.writer.Path = path
	q := tracks("a", "b", "c")
	first.play(q[0], q)
	first.persistPlayback()
	first.playSave.writer.Wait()

	first.setLike("a", youtube.Disliked, false)
	first.setLike("c", youtube.Disliked, false)
	first.persistPlayback()
	first.playSave.writer.Wait()

	second, _ := playbackApp(t)
	second.restorePlayback(path)
	if got := second.current.Peek().Like; got != youtube.Disliked {
		t.Errorf("the restored current song reads %v, want Disliked", got)
	}
	likes := []youtube.LikeStatus{second.queue.at(0).Like, second.queue.at(1).Like, second.queue.at(2).Like}
	if !slices.Equal(likes, []youtube.LikeStatus{youtube.Disliked, youtube.LikeUnknown, youtube.Disliked}) {
		t.Errorf("restored ratings = %v", likes)
	}
}

func TestSigningInAgainAfterARestartKeepsRestoredDislikes(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a, _ := playbackApp(t)
	q := tracks("a", "b")
	a.play(q[0], q)
	a.setLike("b", youtube.Disliked, false)

	first := signedInApp(t).account.session.Peek()
	a.useSession(first, sessionSource{})
	if got := a.queue.at(1).Like; got != youtube.Disliked {
		t.Fatalf("restoring the session forgot the dislike: %v", got)
	}

	second := signedInApp(t).account.session.Peek()
	a.useSession(second, sessionSource{})
	if got := a.queue.at(1).Like; got != youtube.LikeUnknown {
		t.Fatalf("switching to another session kept the dislike: %v", got)
	}
}

func TestTheMiniPlayerLikesAndDislikesTheSong(t *testing.T) {
	resetFakes()
	t.Cleanup(resetFakes)
	a, _ := playbackApp(t)
	a.router.Push("/album/MPREb_test")
	tt := newTester(t, a.view, 1000, 800)
	tt.Frame()
	if err := tt.Click("Album Track One"); err != nil {
		t.Fatal(err)
	}
	mini := newTester(t, a.miniPlayer, miniWidth, miniHeight)
	if mini.HasText("Like Album Track One") || mini.HasText("Dislike Album Track One") {
		t.Fatalf("the signed-out mini player rates songs: %q", mini.Texts())
	}

	a.account.session.Set(signedInApp(t).account.session.Peek())
	mini.Frame()
	if !mini.HasText("Like Album Track One") || !mini.HasText("Dislike Album Track One") {
		t.Fatalf("the mini player has no like and dislike beside the song: %q", mini.Texts())
	}
	if err := mini.Click("Like Album Track One"); err != nil {
		t.Fatal(err)
	}
	mini.Frame()
	if endpoint, id := likeWrite(); endpoint != "/like/like" || id != "vid-3" {
		t.Fatalf("the mini player's heart wrote %s for %q", endpoint, id)
	}
	if !mini.HasText("Unlike Album Track One") || a.current.Peek().Like != youtube.Liked {
		t.Fatalf("the mini player's heart did not fill: %q %q", a.current.Peek().Like, mini.Texts())
	}
}
