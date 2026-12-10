package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"

	"github.com/elianiva/meiro/internal/credits"
	"github.com/elianiva/meiro/internal/lyrics"
	"github.com/elianiva/meiro/internal/playstate"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

func TestDankLyricsComeBeforeYouTubeMusic(t *testing.T) {
	a := newTestApp(t)
	a.lyricsSource = func(context.Context, lyrics.Query) (lyrics.Result, error) {
		return lyrics.Result{
			Source: "Better Lyrics",
			Synced: []lyrics.Line{
				{At: 0, Text: "first words", Words: []lyrics.Word{{At: 0, Text: "first "}, {At: time.Second, Text: "words"}}},
				{At: 30 * time.Second, Text: "second words", Words: []lyrics.Word{{At: 30 * time.Second, Text: "second "}, {At: 31 * time.Second, Text: "words"}}},
			},
		}, nil
	}
	a.queue.restore(playstate.State{Items: tracks("a"), Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	tt := newTester(t, a.miniPlayer, miniWidth, miniHeight)
	a.setMiniShown(true)
	tt.Frame()
	if err := tt.Click("Lyrics"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("first words") {
		t.Fatalf("the lyrics are %q", tt.Texts())
	}
	if err := tt.Click("Where these lyrics come from"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Better Lyrics") {
		t.Fatalf("the source is not named: %q", tt.Texts())
	}
}

func TestTheNextTracksLyricsArePrefetched(t *testing.T) {
	a := newTestApp(t)
	var asked []lyrics.Query
	a.lyricsSource = func(_ context.Context, q lyrics.Query) (lyrics.Result, error) {
		asked = append(asked, q)
		return lyrics.Result{}, nil
	}
	a.queue.restore(playstate.State{Items: tracks("a", "b"), Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	a.prefetchNextLyrics()
	if len(asked) != 1 || asked[0].Title != "Track b" {
		t.Fatalf("prefetched %#v", asked)
	}
}

func TestStartingATrackPrefetchesTheNext(t *testing.T) {
	a := newTestApp(t)
	var asked []string
	a.lyricsSource = func(_ context.Context, q lyrics.Query) (lyrics.Result, error) {
		asked = append(asked, q.Title)
		return lyrics.Result{}, nil
	}
	q := tracks("a", "b")
	a.play(q[0], q)
	if len(asked) != 1 || asked[0] != "Track b" {
		t.Fatalf("prefetched %v", asked)
	}
}

func TestPrefetchSkipsTheLastTrackAndEpisodes(t *testing.T) {
	for _, items := range [][]youtube.MusicItem{
		tracks("a"),
		{{VideoID: "a", Title: "Track a", Kind: youtube.KindTrack}, {VideoID: "b", Title: "Episode b", Kind: youtube.KindEpisode}},
	} {
		a := newTestApp(t)
		asked := 0
		a.lyricsSource = func(context.Context, lyrics.Query) (lyrics.Result, error) {
			asked++
			return lyrics.Result{}, nil
		}
		a.queue.restore(playstate.State{Items: items, Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		a.prefetchNextLyrics()
		if asked != 0 {
			t.Fatalf("%v prefetched %d times", items, asked)
		}
	}
}

func TestLyricsAreLookedUpAgainOnceTheLengthIsKnown(t *testing.T) {
	a := newTestApp(t)
	var asked []time.Duration
	a.lyricsSource = func(_ context.Context, q lyrics.Query) (lyrics.Result, error) {
		asked = append(asked, q.Duration)
		if q.Duration == 0 {
			return lyrics.Result{}, nil
		}
		return lyrics.Result{Source: "Better Lyrics", Synced: []lyrics.Line{{At: 0, Text: "word timed", Words: []lyrics.Word{{At: 0, Text: "word timed"}}}}}, nil
	}
	a.queue.restore(playstate.State{Items: tracks("a"), Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	a.total.Set(0)
	a.loadLyrics()
	if len(asked) != 1 || asked[0] != 0 || a.nowPlaying.lyrics.footer != "Source: YouTube Music" {
		t.Fatalf("the first lookup asked for %v and found %q", asked, a.nowPlaying.lyrics.footer)
	}
	a.total.Set(212 * time.Second)
	a.refreshLyrics()
	if len(asked) != 2 || asked[1] != 212*time.Second {
		t.Fatalf("the second lookup asked for %v", asked)
	}
	if len(a.nowPlaying.lyrics.synced) != 1 || a.nowPlaying.lyrics.footer != "Source: Better Lyrics" {
		t.Fatalf("the lyrics are %#v from %q", a.nowPlaying.lyrics.synced, a.nowPlaying.lyrics.footer)
	}
	a.refreshLyrics()
	a.loadLyrics()
	if len(asked) != 2 {
		t.Fatalf("the lyrics were asked for %v", asked)
	}
}

func TestLyricsUseTheArtistKnownForTheTrack(t *testing.T) {
	a := newTestApp(t)
	var asked lyrics.Query
	a.lyricsSource = func(_ context.Context, q lyrics.Query) (lyrics.Result, error) {
		asked = q
		return lyrics.Result{}, nil
	}
	a.queue.restore(playstate.State{Items: []youtube.MusicItem{{VideoID: "song", Title: "E85", Kind: youtube.KindTrack, Duration: "2:34"}}, Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	a.scrobble.credits.Put("song", credits.Credits{Artist: "Don Toliver", Album: "OCTANE"})
	a.total.Set(154 * time.Second)
	a.loadLyrics()
	if asked.Artist != "Don Toliver" || asked.Album != "OCTANE" || asked.Duration != 154*time.Second {
		t.Fatalf("the lyrics were looked up as %+v", asked)
	}
}

func TestTheSungLineSitsInTheMiddleOfTheLyrics(t *testing.T) {
	a := newTestApp(t)
	lines := make([]lyrics.Line, 10)
	for i := range lines {
		lines[i] = lyrics.Line{At: time.Duration(i) * 6 * time.Second, Text: fmt.Sprintf("line %d", i)}
	}
	a.lyricsSource = func(context.Context, lyrics.Query) (lyrics.Result, error) {
		return lyrics.Result{Synced: lines}, nil
	}
	a.queue.restore(playstate.State{Items: tracks("a"), Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	a.total.Set(4 * time.Minute)
	a.resumeID, a.scrub = a.current.Peek().VideoID, 24
	a.nowPlaying.tab.Set(tabLyrics)
	tt := newTester(t, a.miniPlayer, miniWidth, miniHeight)
	a.setMiniShown(true)
	a.sync()
	for range 4 {
		tt.Frame()
	}
	tt.Advance(time.Second)
	sung, ok := tt.Find(lines[4].Text)
	if !ok {
		t.Fatalf("the line being sung is not shown: %q", tt.Texts())
	}
	modes, ok := tt.Find("Synced lyrics")
	if !ok {
		t.Fatalf("the lyrics have no switch: %q", tt.Texts())
	}
	footer, ok := tt.Find("Open Meiro")
	if !ok {
		t.Fatalf("the mini player has no buttons: %q", tt.Texts())
	}
	middle := (modes.Y + modes.H + footer.Y) / 2
	if got := sung.Y + sung.H/2; got < middle-32 || got > middle+32 {
		t.Fatalf("the sung line is at %.0f, not in the middle of the lyrics at %.0f", got, middle)
	}
}

func TestTheMiniPlayerFollowsTheLyricsWhileNowPlayingShowsThemToo(t *testing.T) {
	a := newTestApp(t)
	lines := make([]lyrics.Line, 30)
	for i := range lines {
		lines[i] = lyrics.Line{At: time.Duration(i) * 6 * time.Second, Text: fmt.Sprintf("line %d", i)}
	}
	a.lyricsSource = func(context.Context, lyrics.Query) (lyrics.Result, error) {
		return lyrics.Result{Synced: lines}, nil
	}
	a.queue.restore(playstate.State{Items: tracks("a"), Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	a.total.Set(4 * time.Minute)
	a.resumeID, a.scrub = a.current.Peek().VideoID, 24
	main := newTester(t, a.view, 1400, 900)
	main.Frame()
	a.openPlayer(tabLyrics, false)
	for range 40 {
		main.Frame()
	}
	mini := newTester(t, a.miniPlayer, miniWidth, miniHeight)
	a.setMiniShown(true)
	a.sync()
	play := func(d time.Duration) {
		for range int(d / (16 * time.Millisecond)) {
			main.Advance(16 * time.Millisecond)
			main.Frame()
			mini.Advance(16 * time.Millisecond)
			mini.Frame()
		}
	}
	play(time.Second)
	if _, ok := main.Find(lines[4].Text); !ok {
		t.Fatalf("Now Playing shows no lyrics: %q", main.Texts())
	}
	for _, at := range []float64{60, 102, 150} {
		a.scrub = at
		a.sync()
		play(time.Second)
		line := lines[int(at/6)].Text
		sung, ok := mini.Find(line)
		modes, okModes := mini.Find("Synced lyrics")
		footer, okFooter := mini.Find("Open Meiro")
		if !ok || !okModes || !okFooter {
			t.Fatalf("at %vs the mini player lost %q or its controls: %q", at, line, mini.Texts())
		}
		middle := (modes.Y + modes.H + footer.Y) / 2
		if got := sung.Y + sung.H/2; got < middle-32 || got > middle+32 {
			t.Fatalf("at %vs the mini player shows %q at %.0f, not in the middle of its lyrics at %.0f", at, line, got, middle)
		}
		sung, ok = main.Find(line)
		modes, okModes = main.Find("Synced lyrics")
		if !ok || !okModes {
			t.Fatalf("at %vs Now Playing lost %q or its switch: %q", at, line, main.Texts())
		}
		middle = (modes.Y + modes.H + 900 - pageGutter) / 2
		if got := sung.Y + sung.H/2; got < middle-32 || got > middle+32 {
			t.Fatalf("at %vs Now Playing shows %q at %.0f, not in the middle of its lyrics at %.0f", at, line, got, middle)
		}
	}
}

func TestTheOpeningLyricStartsNearTheLyricsControls(t *testing.T) {
	a := newTestApp(t)
	a.lyricsSource = func(context.Context, lyrics.Query) (lyrics.Result, error) {
		return lyrics.Result{Synced: []lyrics.Line{
			{At: 0, Text: "opening line"},
			{At: 5 * time.Second, Text: "next line"},
		}}, nil
	}
	a.queue.restore(playstate.State{Items: tracks("a"), Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	a.total.Set(3 * time.Minute)
	a.nowPlaying.tab.Set(tabLyrics)
	tt := newTester(t, a.miniPlayer, miniWidth, miniHeight)
	a.setMiniShown(true)
	for range 4 {
		tt.Frame()
	}
	opening, ok := tt.Find("opening line")
	if !ok {
		t.Fatalf("the opening lyric is missing: %q", tt.Texts())
	}
	mode, ok := tt.Find("Synced lyrics")
	if !ok {
		t.Fatalf("the lyrics mode controls are missing: %q", tt.Texts())
	}
	gap := opening.Y - (mode.Y + mode.H)
	if gap < 0 || gap > 40 {
		t.Fatalf("the opening lyric is %.0f DIPs below the lyrics controls, want at most 40", gap)
	}
}

func TestEarlyLyricsStayAtTheTopUntilTheSungLineReachesTheMiddle(t *testing.T) {
	a := newTestApp(t)
	lines := make([]lyrics.Line, 30)
	for i := range lines {
		lines[i] = lyrics.Line{At: 10*time.Second + time.Duration(i)*5*time.Second, Text: fmt.Sprintf("line %d", i)}
	}
	a.lyricsSource = func(context.Context, lyrics.Query) (lyrics.Result, error) {
		return lyrics.Result{Synced: lines}, nil
	}
	a.queue.restore(playstate.State{Items: tracks("a"), Index: 0, RecStart: -1})
	a.current.Set(a.queue.current())
	a.total.Set(4 * time.Minute)
	a.resumeID, a.scrub = a.current.Peek().VideoID, 2
	a.nowPlaying.tab.Set(tabLyrics)
	tt := newTester(t, a.miniPlayer, miniWidth, miniHeight)
	a.setMiniShown(true)
	a.sync()
	play := func(at float64) {
		a.scrub = at
		a.sync()
		for range 30 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	middle := func() float32 {
		modes, _ := tt.Find("Synced lyrics")
		footer, _ := tt.Find("Open Meiro")
		return (modes.Y + modes.H + footer.Y) / 2
	}

	play(15.5)
	first, _ := tt.Find("line 0")
	sung, _ := tt.Find("line 1")
	modes, _ := tt.Find("Synced lyrics")
	if gap := first.Y - (modes.Y + modes.H); gap < 0 || gap > 40 {
		t.Fatalf("on the second line the first lyric is %.0f DIPs below the controls, want at most 40", gap)
	}
	if got := sung.Y + sung.H/2; got > middle()-32 {
		t.Fatalf("the second line is centered at %.0f, want it above the middle %.0f", got, middle())
	}

	play(70.5)
	sung, _ = tt.Find("line 12")
	if got := sung.Y + sung.H/2; got < middle()-32 || got > middle()+32 {
		t.Fatalf("line 12 is at %.0f once the lyrics reach the middle, want it at %.0f", got, middle())
	}
}

func TestLyricWordsLightAsTheyAreSung(t *testing.T) {
	sc := m3.New(m3.Config{}, true).Scheme
	line := lyrics.Line{At: 0, Text: "one two three", Words: []lyrics.Word{
		{At: 0, Text: "one "},
		{At: time.Second, Text: "two "},
		{At: 2 * time.Second, Text: "three"},
	}}
	spans := lyricWords(line, time.Second, sc.OnSurface)
	if len(spans) != 3 || spans[0].Text != "one " || spans[1].Text != "two " || spans[2].Text != "three" {
		t.Fatalf("the words are %#v", spans)
	}
	if spans[0].Style != s.TextColor(sc.OnSurface) || spans[1].Style != s.TextColor(sc.OnSurface) {
		t.Fatalf("the words sung are not lit: %#v", spans)
	}
	if spans[2].Style == s.TextColor(sc.OnSurface) {
		t.Fatalf("the word still to come is lit: %#v", spans)
	}
}
