package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/credits"
	"github.com/elianiva/meiro/internal/lyrics"
	"github.com/elianiva/meiro/internal/playstate"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

func lyricLines(t *rapid.T, n int) ([]lyrics.Line, time.Duration) {
	start, step := time.Duration(rapid.IntRange(0, 10).Draw(t, "start"))*time.Second, time.Duration(rapid.IntRange(2, 9).Draw(t, "step"))*time.Second
	tag := rapid.IntRange(0, 1<<30).Draw(t, "tag")
	lines := make([]lyrics.Line, n)
	for i := range lines {
		lines[i] = lyrics.Line{At: start + time.Duration(i)*step, Text: fmt.Sprintf("line %d-%d", tag, i)}
	}
	return lines, step
}

func TestLyricsPrefetchSkipsTheLastTrackAndEpisodes(t *testing.T) {
	a := newTestApp(t)
	var asked []lyrics.Query
	a.lyricsSource = func(_ context.Context, q lyrics.Query) (lyrics.Result, error) {
		asked = append(asked, q)
		return lyrics.Result{}, nil
	}
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 5).Draw(t, "tracks")
		items := make([]youtube.MusicItem, n)
		for i := range items {
			kind := rapid.SampledFrom([]youtube.ItemKind{youtube.KindTrack, youtube.KindEpisode}).Draw(t, "kind")
			items[i] = youtube.MusicItem{VideoID: fmt.Sprintf("pf%d", i), Title: fmt.Sprintf("Track %d", i), Kind: kind}
		}
		index := rapid.IntRange(0, n-1).Draw(t, "index")
		asked = nil
		a.queue.restore(playstate.State{Items: items, Index: index, RecStart: -1})
		a.current.Set(a.queue.current())
		a.prefetchNextLyrics()
		next := index + 1
		want := next < n && !items[next].IsEpisode() && items[next].VideoID != items[index].VideoID
		if got := len(asked); (got == 1) != want || (want && asked[0].Title != items[next].Title) {
			t.Fatalf("prefetch from %d of %v: %+v, want next=%v", index, items, asked, want)
		}
		asked = nil
		pair := items[:min(n, 2)]
		a.play(pair[0], pair)
		want = len(pair) > 1 && !pair[1].IsEpisode() && pair[1].VideoID != pair[0].VideoID
		if got := len(asked); (got == 1) != want || (want && asked[0].Title != pair[1].Title) {
			t.Fatalf("playing %v: prefetched %+v, want next=%v", pair, asked, want)
		}
	})
}

func TestLyricsUseTheCreditedArtistOnceTheLengthIsKnown(t *testing.T) {
	a := newTestApp(t)
	var asked []lyrics.Query
	seq := 0
	rapid.Check(t, func(t *rapid.T) {
		seq++
		id, title := fmt.Sprintf("lyric-%d", seq), rapid.StringMatching(`[A-Za-z]+`).Draw(t, "title")
		artist, album := rapid.StringMatching(`[A-Za-z]+ [A-Za-z]+`).Draw(t, "artist"), rapid.StringMatching(`[A-Za-z]+`).Draw(t, "album")
		known, line := time.Duration(rapid.IntRange(30, 600).Draw(t, "length"))*time.Second, rapid.StringMatching(`[a-z]+ [a-z]+`).Draw(t, "line")
		asked = nil
		a.queue.restore(playstate.State{Items: []youtube.MusicItem{{VideoID: id, Title: title}}, Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		a.scrobble.credits.Put(id, credits.Credits{Artist: artist, Album: album})
		a.total.Set(0)
		a.lyricsSource = func(_ context.Context, q lyrics.Query) (lyrics.Result, error) {
			asked = append(asked, q)
			if q.Duration <= 0 {
				return lyrics.Result{}, nil
			}
			return lyrics.Result{Source: "Better Lyrics", Synced: []lyrics.Line{{At: 0, Text: line}}}, nil
		}
		a.loadLyrics()
		a.total.Set(known)
		a.refreshLyrics()
		a.refreshLyrics()
		a.loadLyrics()
		want := []lyrics.Query{{Title: title, Artist: artist, Album: album}, {Title: title, Artist: artist, Album: album, Duration: known}}
		if len(asked) != 2 || asked[0] != want[0] || asked[1] != want[1] || len(a.nowPlaying.lyrics.synced) != 1 || a.nowPlaying.lyrics.footer != "Source: Better Lyrics" || a.nowPlaying.lyrics.err != "" {
			t.Fatalf("lookups %+v, want %+v; lyrics %#v from %q, error %q", asked, want, a.nowPlaying.lyrics.synced, a.nowPlaying.lyrics.footer, a.nowPlaying.lyrics.err)
		}
	})
}

func TestLyricsAskForTheLengthThePrefetchAskedFor(t *testing.T) {
	a := newTestApp(t)
	var asked []lyrics.Query
	a.lyricsSource = func(_ context.Context, q lyrics.Query) (lyrics.Result, error) {
		asked = append(asked, q)
		return lyrics.Result{Synced: []lyrics.Line{{Text: "line"}}}, nil
	}
	seq := 0
	rapid.Check(t, func(t *rapid.T) {
		seq++
		id := fmt.Sprintf("length-%d", seq)
		listed := time.Duration(rapid.IntRange(30, 600).Draw(t, "listed")) * time.Second
		playing := listed + time.Duration(rapid.IntRange(-20_000, 20_000).Draw(t, "off"))*time.Millisecond
		a.queue.restore(playstate.State{Items: []youtube.MusicItem{{VideoID: id + "-before", Title: "Before"}, {VideoID: id, Title: "Track", Artist: "Artist", Duration: clock(listed)}}, Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		asked = nil
		a.prefetchNextLyrics()
		a.current.Set(a.queue.at(1))
		a.total.Set(playing)
		a.loadLyrics()
		want := playing
		if (playing - listed).Abs() < 2*time.Second {
			want = listed // the same recording, so what the prefetch cached answers
		}
		if len(asked) != 2 || asked[0].Duration != listed || asked[1].Duration != want {
			t.Fatalf("listed %v, playing %v: asked %+v, want %v then %v", listed, playing, asked, listed, want)
		}
	})
}

func TestTimedLyricsShowWhileTheLookupGoesOn(t *testing.T) {
	a := newTestApp(t)
	a.setMiniShown(true)
	tt := newTester(t, a.miniPlayer, miniWidth, miniHeight)
	seq := 0
	rapid.Check(t, func(t *rapid.T) {
		seq++
		id := fmt.Sprintf("early-%d", seq)
		lines, step := lyricLines(t, rapid.IntRange(14, 24).Draw(t, "lines"))
		static, skipped, scrolled := rapid.Bool().Draw(t, "static"), rapid.Bool().Draw(t, "skipped"), rapid.Bool().Draw(t, "scrolled")
		late := rapid.IntRange(8, len(lines)-3).Draw(t, "line")
		// The better lyrics have their own words, and may split the lines
		// before the sung one another way.
		var better []lyrics.Line
		for i, line := range lines {
			text := "better " + line.Text
			better = append(better, lyrics.Line{At: line.At, Text: text, Words: []lyrics.Word{{At: line.At, Text: text}}})
			if i < late && rapid.Bool().Draw(t, "split") {
				better = append(better, lyrics.Line{At: line.At + step/2, Text: fmt.Sprintf("half %d", i)})
			}
		}
		a.settings.StaticLyrics = static
		a.touch(a.t.settings)
		a.queue.restore(playstate.State{Items: []youtube.MusicItem{{VideoID: id, Title: "Track"}, {VideoID: id + "-next", Title: "Next"}}, Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		a.total.Set(lines[len(lines)-1].At + step)
		a.resumeID, a.scrub = id, (lines[late].At + step/4).Seconds()
		centered := func(when, text string) {
			tt.Advance(time.Second)
			line, ok := tt.Find(text)
			mode, okMode := tt.Find("Synced lyrics")
			footer, okFooter := tt.Find("Open Meiro")
			if middle := (mode.Y + mode.H + footer.Y) / 2; !ok || !okMode || !okFooter || line.Y+line.H/2 < middle-32 || line.Y+line.H/2 > middle+32 {
				t.Fatalf("%s: %q is at %.0f, want it in the middle at %.0f: %q", when, text, line.Y+line.H/2, middle, tt.Texts())
			}
		}
		skip := func() {
			a.current.Set(a.queue.at(1))
			a.loadLyrics()
		}
		a.lyricsSource = func(ctx context.Context, q lyrics.Query) (lyrics.Result, error) {
			if q.Title != "Track" {
				return lyrics.Result{Synced: []lyrics.Line{{Text: "next song"}}}, nil
			}
			lyrics.Early(ctx, lyrics.Result{Source: "Early", Synced: lines})
			tt.Frame()
			if static {
				if tt.HasText(lines[0].Text) {
					t.Fatalf("static text showed before the lookup ended: %q", tt.Texts())
				}
			} else {
				centered("early", lines[late].Text)
				if scrolled {
					tt.Scroll(ui.Point{X: miniWidth / 2, Y: miniHeight / 2}, 0, -200)
					tt.Frame()
				}
			}
			if skipped {
				skip()
				lyrics.Early(ctx, lyrics.Result{Source: "Early", Synced: lines})
			}
			return lyrics.Result{Source: "Better", Synced: better}, nil
		}
		a.nowPlaying.tab.Set(tabLyrics)
		a.loadLyrics()
		a.sync()
		tt.Advance(time.Second)
		l := &a.nowPlaying.lyrics
		switch {
		case skipped:
			if !tt.HasText("next song") || len(l.synced) != 1 {
				t.Fatalf("lyrics of the skipped song replaced those of the next one: %q", tt.Texts())
			}
		case static:
			if l.text != lyrics.Text(better) || !tt.HasText(better[0].Text) {
				t.Fatalf("static text is not that of the better lyrics: %q", tt.Texts())
			}
		default:
			centered("upgraded", better[slices.IndexFunc(better, func(b lyrics.Line) bool { return b.At == lines[late].At })].Text)
			if l.footer != "Source: Better" {
				t.Fatalf("the lyrics name %q", l.footer)
			}
		}
	})
}

func TestTheSungLineCentersAndEarlyLinesStayAtTheTop(t *testing.T) {
	a := newTestApp(t)
	a.setMiniShown(true)
	tt := newTester(t, a.miniPlayer, miniWidth, miniHeight)
	seq := 0
	rapid.Check(t, func(t *rapid.T) {
		seq++
		lines, step := lyricLines(t, rapid.IntRange(5, 12).Draw(t, "lines"))
		source, id := fmt.Sprintf("%s %d", rapid.StringMatching(`[A-Za-z]+ [A-Za-z]+`).Draw(t, "source"), seq), fmt.Sprintf("center-%d", seq)
		a.queue.restore(playstate.State{Items: []youtube.MusicItem{{VideoID: id, Title: "Track"}}, Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		a.total.Set(lines[len(lines)-1].At + step)
		a.lyricsSource = func(context.Context, lyrics.Query) (lyrics.Result, error) {
			return lyrics.Result{Source: source, Synced: lines}, nil
		}
		a.nowPlaying.lyrics.explain.Set(false)
		a.nowPlaying.tab.Set(tabLyrics)
		a.resumeID, a.scrub = id, (lines[1].At + step/2).Seconds()
		a.loadLyrics()
		a.sync()
		tt.Advance(time.Second)
		first, okFirst := tt.Find(lines[0].Text)
		early, okEarly := tt.Find(lines[1].Text)
		mode, okMode := tt.Find("Synced lyrics")
		footer, okFooter := tt.Find("Open Meiro")
		if !okFirst || !okEarly || !okMode || !okFooter {
			t.Fatalf("early lyrics: first %v, second %v, controls %v %v: %q", okFirst, okEarly, okMode, okFooter, tt.Texts())
		}
		middle := (mode.Y + mode.H + footer.Y) / 2
		if gap := first.Y - (mode.Y + mode.H); gap < 0 || gap > 40 {
			t.Fatalf("on the second line the opening line is %.0f DIPs below the controls", gap)
		}
		if got := early.Y + early.H/2; got > middle-32 {
			t.Fatalf("the second line is centered at %.0f, want it above the middle %.0f", got, middle)
		}
		late := rapid.IntRange(4, len(lines)-1).Draw(t, "late")
		a.nowPlaying.miniLyricsFollow.reset()
		a.scrub = (lines[late].At + step/2).Seconds()
		a.sync()
		tt.Advance(time.Second)
		sung, okSung := tt.Find(lines[late].Text)
		mode, okMode = tt.Find("Synced lyrics")
		footer, okFooter = tt.Find("Open Meiro")
		if !okSung || !okMode || !okFooter {
			t.Fatalf("line %d is not shown with its controls: %q", late, tt.Texts())
		}
		if middle = (mode.Y + mode.H + footer.Y) / 2; sung.Y+sung.H/2 < middle-32 || sung.Y+sung.H/2 > middle+32 {
			t.Fatalf("line %d is at %.0f, want it in the middle at %.0f", late, sung.Y+sung.H/2, middle)
		}
		if err := tt.Click("Where these lyrics come from"); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText(source) {
			t.Fatalf("the source dialog does not name %q: %q", source, tt.Texts())
		}
	})
}

func TestTheMiniPlayerAndNowPlayingFollowTheSameLine(t *testing.T) {
	a := newTestApp(t)
	main := newTester(t, a.view, 1400, 900)
	mini := newTester(t, a.miniPlayer, miniWidth, miniHeight)
	seq := 0
	rapid.Check(t, func(t *rapid.T) {
		seq++
		lines, step := lyricLines(t, rapid.IntRange(14, 24).Draw(t, "lines"))
		id, late := fmt.Sprintf("same-%d", seq), rapid.IntRange(10, len(lines)-1).Draw(t, "line")
		a.queue.restore(playstate.State{Items: []youtube.MusicItem{{VideoID: id, Title: "Track"}}, Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		a.total.Set(lines[len(lines)-1].At + step)
		a.lyricsSource = func(context.Context, lyrics.Query) (lyrics.Result, error) { return lyrics.Result{Synced: lines}, nil }
		a.resumeID, a.scrub = id, (lines[late].At + step/2).Seconds()
		a.openPlayer(tabLyrics, false)
		a.setMiniShown(true)
		a.sync()
		main.Advance(time.Second)
		mini.Advance(time.Second)
		for i, tt := range []*ui.Tester{main, mini} {
			sung, ok := tt.Find(lines[late].Text)
			mode, okMode := tt.Find("Synced lyrics")
			if !ok || !okMode {
				t.Fatalf("window %d: line %d is not shown with its switch: %q", i, late, tt.Texts())
			}
			footer := float32(900 - pageGutter)
			if f, ok := tt.Find("Open Meiro"); ok {
				footer = f.Y
			}
			if middle := (mode.Y + mode.H + footer) / 2; sung.Y+sung.H/2 < middle-32 || sung.Y+sung.H/2 > middle+32 {
				t.Fatalf("window %d: line %d is at %.0f, want it in the middle at %.0f", i, late, sung.Y+sung.H/2, middle)
			}
		}
	})
}

func TestLyricWordsLightAsTheyAreSung(t *testing.T) {
	sc := m3.New(m3.Config{}, true).Scheme
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "words")
		words := make([]lyrics.Word, n)
		var at time.Duration
		for i := range words {
			at += time.Duration(rapid.IntRange(0, 2).Draw(t, "gap")) * time.Second
			words[i] = lyrics.Word{At: at, Text: fmt.Sprintf("w%d ", i)}
		}
		position := time.Duration(rapid.IntRange(0, int(at/time.Second)+2).Draw(t, "position")) * time.Second
		spans := lyricWords(lyrics.Line{At: 0, Text: "line", Words: words}, position, sc.OnSurface)
		lit := 0
		for i := range words {
			if words[i].At <= position {
				lit = i + 1
			}
		}
		if len(spans) != len(words) {
			t.Fatalf("%d spans for %d words", len(spans), len(words))
		}
		for i, span := range spans {
			if span.Text != words[i].Text || (span.Style == s.TextColor(sc.OnSurface)) != (i < lit) {
				t.Fatalf("word %d at %v, position %v: %q lit=%v, want %q lit=%v", i, words[i].At, position, span.Text, span.Style == s.TextColor(sc.OnSurface), words[i].Text, i < lit)
			}
		}
	})
}

func TestPlainLyricsNameTheirSource(t *testing.T) {
	client := youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: &switchable{mode: "empty"}}})
	rapid.Check(t, func(t *rapid.T) {
		source, text := rapid.StringMatching(`[A-Z][a-z]{2,8}`).Draw(t, "source"), rapid.StringMatching(`[a-z]{1,20}`).Draw(t, "text")
		lookup := func(context.Context, lyrics.Query) (lyrics.Result, error) {
			return lyrics.Result{Plain: text, Source: source}, nil
		}
		found, err := findLyrics(t.Context(), lookup, client, youtube.MusicItem{VideoID: "plain", Title: "Plain"}, time.Minute)
		if err != nil || found.text != text || found.footer != "Source: "+source {
			t.Fatalf("lyrics %q from %q (%v), want %q from %q", found.text, found.footer, err, text, source)
		}
	})
}
