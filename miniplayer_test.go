package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/artwork"
	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/lyrics"
	"github.com/elianiva/meiro/internal/playstate"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/youtube"
)

func (r *rootUITrialTB) openNotch(tt *ui.Tester, a *app) {
	click(r, tt, "Open notch lyrics")
	b := a.notch.bounds()
	tt.Resize(float32(b.Width), float32(b.Height))
	tt.Advance(time.Second)
}

func TestTrayIconsFollowPlatform(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		goos := tear.SampledFrom([]string{"windows", "darwin", "linux", "freebsd"}).Draw(t, "goos")
		mark := tear.SampledFrom([]settings.TrayMark{settings.TrayMarkWordmark, settings.TrayMarkOMark}).Draw(t, "mark")
		want := "tray-wordmark.png"
		if goos == "windows" {
			want = "icon.png"
		} else if (goos == "darwin" || goos == "linux") && mark == settings.TrayMarkOMark {
			want = "tray-o-mark.png"
		}
		must(r, trayIconName(goos, mark) == want, "trayIconName(%q, %q) = %q, want %q", goos, mark, trayIconName(goos, mark), want)
		must(r, trayIconTemplate(goos) == (goos != "windows"), "trayIconTemplate(%q) wrong", goos)
	})
}

func TestTrayMenuOpensRequestedWindow(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		var opened []string
		menu := linuxTrayMenu(func() { opened = append(opened, "mini") }, func() { opened = append(opened, "main") })
		items := menu.Items()
		var want []string
		for _, c := range tear.SliceOfN(tear.IntRange(0, 1), 1, 6).Draw(t, "clicks") {
			items[c].Click(items[c], nil)
			label := "mini"
			if c == 1 {
				label = "main"
			}
			want = append(want, label)
		}
		must(r, slices.Equal(opened, want), "tray menu opened %v, want %v", opened, want)
	})
}

func TestMiniPlayerQueueAndControlsFollowQueue(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		n := tear.IntRange(2, 5).Draw(t, "tracks")
		index := tear.IntRange(0, n-2).Draw(t, "index")
		items := make([]youtube.MusicItem, n)
		for i := range items {
			items[i] = youtube.MusicItem{
				VideoID: fmt.Sprintf("t%d", i), Title: fmt.Sprintf("Track %d", i),
				Duration: fmt.Sprintf("%d:%02d", 2+i, tear.IntRange(0, 59).Draw(t, fmt.Sprintf("second%d", i))),
			}
		}
		a := newTestApp(r)
		tt := newTester(r, a.miniPlayer, miniWidth, miniHeight)
		a.queue.restore(playstate.State{Items: items, Index: index, RecStart: -1})
		a.current.Set(a.queue.current())
		a.setMiniShown(true)
		a.sync()
		tt.Frame()
		must(r, tt.HasText(items[index].Title) && !tt.HasText("Nothing playing"), "playing %q not shown: %q", items[index].Title, tt.Texts())
		must(r, tt.HasText(fmt.Sprintf("%d up next", n-index-1)), "queue length label missing: %q", tt.Texts())
		for i, item := range items {
			if i == index {
				continue
			}
			row, rowOK := tt.Find(item.Title)
			length, lenOK := tt.Find(item.Duration)
			must(r, rowOK && lenOK && row.X+row.W-(length.X+length.W) <= 10, "length %q not against %q edge: %+v %+v", item.Duration, item.Title, row, length)
		}
		hover := items[index+1]
		row, _ := tt.Find(hover.Title)
		tt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
		tt.Frame()
		menu, menuOK := tt.Find("More options for " + hover.Title)
		must(r, menuOK && row.X+row.W-(menu.X+menu.W) <= 10, "hovering %q shows no right-edge menu: %+v", hover.Title, menu)
		a.run = func(func()) {}
		click(r, tt, "Next")
		tt.Frame()
		must(r, a.current.Peek().VideoID == items[index+1].VideoID && tt.HasText(items[index+1].Title), "Next moved to %q, shown %q", a.current.Peek().VideoID, tt.Texts())
	})
}

// Every window that opens the queue starts at the song playing, whichever
// windows showed it before: the mini player is a new window each time.
func TestEachQueueListOpensAtPlayingSong(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		n := tear.IntRange(30, 80).Draw(t, "tracks")
		index := tear.IntRange(10, n-2).Draw(t, "index")
		items := make([]youtube.MusicItem, n)
		for i := range items {
			items[i] = youtube.MusicItem{VideoID: fmt.Sprintf("t%d", i), Title: fmt.Sprintf("Track %02d.", i), Duration: "3:00"}
		}
		a := newTestApp(r)
		a.queue.restore(playstate.State{Items: items, Index: index, RecStart: -1})
		a.current.Set(a.queue.current())
		a.sync()
		for window := range tear.IntRange(2, 4).Draw(t, "windows") {
			a.setMiniShown(true)
			tt := newTester(r, a.miniPlayer, miniWidth, miniHeight)
			tt.Frame()
			tt.Frame()
			row, ok := tt.Find(items[index+1].Title)
			must(r, ok && row.Y >= 0 && row.Y+row.H <= miniHeight, "window %d does not show the song after the playing one (%d): %+v %q", window, index, row, tt.Texts())
			a.setMiniShown(false)
		}
	})
}

func TestPlaybackSpeedMenuFollowsChoice(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		speeds := []float64{0.5, 0.8, 1, 1.2, 1.5, 1.8, 2, 2.5, 3}
		choice := tear.SampledFrom(speeds).Draw(t, "speed")
		kind := youtube.KindTrack
		if tear.Bool().Draw(t, "episode") {
			kind = youtube.KindEpisode
		}
		a := newTestApp(r)
		item := youtube.MusicItem{VideoID: "a", Title: "Track a", Kind: kind}
		a.queue.restore(playstate.State{Items: []youtube.MusicItem{item}, Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		tt := newTester(r, a.miniPlayer, miniWidth, miniHeight)
		tt.Frame()
		click(r, tt, "Playback speed: 1×")
		tt.Frame()
		click(r, tt, "Playback speed")
		tt.Frame()
		must(r, tt.HasText("Normal") && tt.HasText("2×"), "speed menu lacks choices: %q", tt.Texts())
		label := "Normal"
		if choice != 1 {
			label = strconv.FormatFloat(choice, 'f', -1, 64) + "×"
		}
		click(r, tt, label)
		tt.Frame()
		if kind == youtube.KindEpisode {
			must(r, a.settings.PodcastSpeed == choice && a.settings.MusicSpeed == 0, "episode speed = %v/%v, want %v", a.settings.PodcastSpeed, a.settings.MusicSpeed, choice)
		} else {
			must(r, a.settings.MusicSpeed == choice && a.settings.PodcastSpeed == 0, "track speed = %v/%v, want %v", a.settings.MusicSpeed, a.settings.PodcastSpeed, choice)
		}
		must(r, tt.HasText("Playback speed: "+strconv.FormatFloat(choice, 'f', -1, 64)+"×"), "overflow button does not name new speed: %q", tt.Texts())
	})
}

func TestGoToArtistFromMiniPlayerOpensArtistPage(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		artists := []struct{ id, name string }{{fakeArtist, "Aurora Vale"}, {"UCguest", "Guest Artist"}}
		artist := artists[tear.IntRange(0, len(artists)-1).Draw(t, "artist")]
		title := fmt.Sprintf("Album Track %d", tear.IntRange(1, 999).Draw(t, "title"))
		a := newTestApp(r)
		track := youtube.MusicItem{VideoID: "vid-3", BrowseID: artist.id, Kind: youtube.KindTrack, Title: title, Subtitle: artist.name, Duration: "3:42"}
		a.queue.restore(playstate.State{Items: []youtube.MusicItem{track}, Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		a.setMiniShown(true)
		main := newTester(r, a.view, 1000, 700)
		main.Frame()
		mini := newTester(r, a.miniPlayer, miniWidth, miniHeight)
		mini.Frame()
		more, ok := mini.Find("More options for " + title)
		must(r, ok, "queue row has no menu: %q", mini.Texts())
		mini.MoveTo(ui.Point{X: more.X + more.W/2, Y: more.Y + more.H/2})
		mini.Frame()
		click(r, mini, "More options for "+title)
		mini.Frame()
		must(r, mini.HasText("Go to artist"), "track menu lacks Go to artist: %q", mini.Texts())
		click(r, mini, "Go to artist")
		mini.Frame()
		main.Frame()
		must(r, a.path() == "/artist/"+artist.id && !a.nowPlaying.miniOpen.Peek(), "Go to artist opened %q, mini open=%v", a.path(), a.nowPlaying.miniOpen.Peek())
		must(r, main.HasText(artist.name) && main.HasText("Artist Track"), "artist page missing: %q", main.Texts())
	})
}

func TestCloseChoiceUpdatesMenuBarAndPersists(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		type answer struct{ toTray, remember bool }
		path := filepath.Join(r.TempDir(), "settings.json")
		a := newTestApp(r)
		a.saver.Path = path
		a.settings.ShowTray = false
		a.settings.CloseToTray = nil
		wantTray := false
		savedTray := settings.Defaults().ShowTray
		var wantRemember, savedRemember *bool
		same := func(got, want *bool) bool {
			return got == nil && want == nil || got != nil && want != nil && *got == *want
		}
		for _, ans := range tear.SliceOfN(tear.SampledFrom([]answer{{true, false}, {true, true}, {false, false}, {false, true}}), 1, 4).Draw(t, "answers") {
			must(r, a.answerClose(ans.toTray, ans.remember) == ans.toTray, "answerClose(%+v) returned wrong", ans)
			if ans.toTray {
				wantTray = runtime.GOOS != "darwin"
			}
			if ans.remember {
				v := ans.toTray
				wantRemember = &v
			}
			if ans.toTray || ans.remember {
				savedTray, savedRemember = wantTray, wantRemember
			}
			a.saver.Wait()
			saved := settings.Load(path)
			must(r, a.settings.ShowTray == wantTray && saved.ShowTray == savedTray && same(a.settings.CloseToTray, wantRemember) && same(saved.CloseToTray, savedRemember),
				"after %+v memory tray=%v close=%v, saved tray=%v close=%v", ans, a.settings.ShowTray, a.settings.CloseToTray, saved.ShowTray, saved.CloseToTray)
			wantEnabled := wantTray
			if runtime.GOOS == "darwin" {
				wantEnabled = !a.notchEnabled()
			}
			must(r, a.trayEnabled() == wantEnabled, "after %+v trayEnabled=%v, want %v", ans, a.trayEnabled(), wantEnabled)
		}
	})
}

func TestRelatedTabFollowsGeneratedEntry(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		a := newTestApp(r)
		a.settings.AutoPlay = false
		if tear.Bool().Draw(t, "episode") {
			item := youtube.MusicItem{VideoID: "ep-related", Title: "Reality Checking Productivity", Kind: youtube.KindEpisode}
			a.queue.restore(playstate.State{Items: []youtube.MusicItem{item}, Index: 0, RecStart: -1})
			a.current.Set(a.queue.current())
			tt := newTester(r, a.miniPlayer, miniWidth, miniHeight)
			a.setMiniShown(true)
			tt.Frame()
			click(r, tt, "Related")
			tt.Frame()
			must(r, tt.HasText("Another Deep Episode"), "related episodes missing: %q", tt.Texts())
			return
		}
		entry := tear.SampledFrom([]string{"First Related Song", "Mixed Playlist", "Second Related Song"}).Draw(t, "entry")
		item := youtube.MusicItem{VideoID: "song-mixed", Title: "Playing Song", Kind: youtube.KindTrack}
		a.queue.restore(playstate.State{Items: []youtube.MusicItem{item}, Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		tt := newTester(r, a.miniPlayer, miniWidth, miniHeight)
		a.setMiniShown(true)
		tt.Frame()
		click(r, tt, "Related")
		tt.Advance(slideTime)
		a.run = func(func()) {}
		click(r, tt, entry)
		switch entry {
		case "Mixed Playlist":
			must(r, a.path() == "/playlist/VLPL_songs" && a.current.Peek().VideoID == "song-mixed", "playlist went to %q, playing %q", a.path(), a.current.Peek().VideoID)
		default:
			wantID := "mixed-1"
			if entry == "Second Related Song" {
				wantID = "mixed-2"
			}
			must(r, slices.Equal(ids(a.queue.items()[:a.queue.limit(false)]), []string{"mixed-1", "mixed-2"}) && a.queue.source() == "Related" && a.current.Peek().VideoID == wantID,
				"playing %q queued %v from %q, current %q", entry, ids(a.queue.items()), a.queue.source(), a.current.Peek().VideoID)
		}
	})
}

func TestEpisodeAndTrackLyricsPanels(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		a := newTestApp(r)
		if tear.Bool().Draw(t, "episode") {
			var opened []string
			a.openURL = func(link string) error { opened = append(opened, link); return nil }
			item := youtube.MusicItem{VideoID: "ep-1", Title: "Reality Checking Productivity", Kind: youtube.KindEpisode}
			a.queue.restore(playstate.State{Items: []youtube.MusicItem{item}, Index: 0, RecStart: -1})
			a.current.Set(a.queue.current())
			tt := newTester(r, a.miniPlayer, miniWidth, miniHeight)
			a.setMiniShown(true)
			tt.Frame()
			must(r, tt.HasText("Details"), "episode lacks Details tab: %q", tt.Texts())
			click(r, tt, "Details")
			tt.Advance(slideTime)
			must(r, tt.HasText("3.7K views • Oct 26, 2026") && tt.HasText("Reality Checking Productivity") && tt.HasText("Deep Questions") && tt.HasText("4:26 Time blocking"), "details missing: %q", tt.Texts())
			click(r, tt, "4:26")
			must(r, a.seekTarget == 266*time.Second, "chapter seeks to %v", a.seekTarget)
			click(r, tt, "https://example.com/deep")
			must(r, slices.Equal(opened, []string{"https://example.com/deep-full"}), "link opened %v", opened)
			return
		}
		outcome := tear.SampledFrom([]string{"both", "static", "empty", "failure"}).Draw(t, "outcome")
		static := tear.Bool().Draw(t, "static")
		a.settings.StaticLyrics = static
		calls := 0
		a.lyricsSource = func(context.Context, lyrics.Query) (lyrics.Result, error) {
			calls++
			switch outcome {
			case "both":
				return lyrics.Result{Plain: "first words\nsecond words", Synced: []lyrics.Line{{At: 0, Text: "first words"}, {At: 30 * time.Second, Text: "second words"}}}, nil
			case "static":
				return lyrics.Result{Plain: "Words without timestamps"}, nil
			case "empty":
				return lyrics.Result{}, nil
			default:
				if calls == 1 {
					return lyrics.Result{}, errors.New("lyrics: 503 Service Unavailable")
				}
				return lyrics.Result{Synced: []lyrics.Line{{At: 0, Text: "first words"}}}, nil
			}
		}
		item := youtube.MusicItem{VideoID: "a", Title: "Track a", Kind: youtube.KindTrack, Duration: "3:00"}
		a.queue.restore(playstate.State{Items: []youtube.MusicItem{item}, Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		tt := newTester(r, a.miniPlayer, miniWidth, miniHeight)
		a.setMiniShown(true)
		tt.Frame()
		click(r, tt, "Lyrics")
		tt.Advance(slideTime)
		switch outcome {
		case "both":
			must(r, static == tt.HasText("first words\nsecond words") && static || !static && tt.HasText("first words") && tt.HasText("Synced lyrics"), "lyrics view wrong for static=%v: %q", static, tt.Texts())
			click(r, tt, "Synced lyrics")
			tt.Frame()
			must(r, a.settings.StaticLyrics == !static, "Synced lyrics did not flip StaticLyrics from %v", static)
			_, first := tt.Find("first words")
			_, second := tt.Find("second words")
			must(r, !static == tt.HasText("first words\nsecond words") && static == (first && second), "toggled lyrics view wrong: %q", tt.Texts())
		case "static":
			must(r, tt.HasText("Words without timestamps"), "plain lyrics missing: %q", tt.Texts())
		case "empty":
			must(r, tt.HasText("No lyrics for this song."), "empty lyrics not reported: %q", tt.Texts())
		default:
			must(r, tt.HasText("Couldn't load lyrics. Try again in a moment.") && !tt.HasText("No lyrics for this song."), "failure confused with no lyrics: %q", tt.Texts())
			a.loadPanel()
			tt.Frame()
			must(r, calls == 2 && tt.HasText("first words"), "retry made %d calls, showed %q", calls, tt.Texts())
		}
	})
}

func notchTestApp(t testing.TB) *app {
	t.Helper()
	a, _ := playbackApp(t)
	a.notch.cutout.Set(mygo.Rectangle{X: -900, Y: -900, Width: 180, Height: 32})
	q := tracks("a", "b")
	for i := range q {
		q[i].Duration = "0:50"
	}
	a.queue.restore(playstate.State{Items: q, Index: 0, RecStart: -1})
	a.current.Set(q[0])
	a.total.Set(50 * time.Second)
	a.resumeID = "a"
	return a
}

type redArt struct{ R, G, B uint8 }

func (a redArt) RoundTrip(request *http.Request) (*http.Response, error) {
	r, g, b := a.R, a.G, a.B
	if r == 0 && g == 0 && b == 0 {
		r = 220
	}
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = r, g, b, 255
	}
	var body bytes.Buffer
	if err := png.Encode(&body, img); err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(&body), Request: request}, nil
}

// artFlag stands for the thumbnail cache's callback, which runs on a worker: a test wakes the art topic with pump.
type artFlag struct{ ready atomic.Bool }

func (f *artFlag) loaded() { f.ready.Store(true) }
func (f *artFlag) pump(a *app) {
	if f.ready.Swap(false) {
		a.update(func() { a.touch(a.t.art) })
	}
}

func TestArtworkColourDrivesTheme(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		palette := []redArt{{R: 220, G: 20, B: 20}, {R: 20, G: 20, B: 220}, {R: 30, G: 200, B: 30}, {R: 230, G: 210, B: 20}}
		tint := palette[tear.IntRange(0, len(palette)-1).Draw(t, "colour")]
		mainWindow := tear.Bool().Draw(t, "main")
		a := newTestApp(r)
		var art artFlag
		a.thumbs = artwork.New(&http.Client{Transport: tint}, art.loaded)
		a.settings.Dynamic = true
		a.queue.restore(playstate.State{Items: tracks("a"), Index: 0, RecStart: -1})
		a.current.Set(a.queue.current())
		a.editCurrent(func(c *youtube.MusicItem) { c.Thumbnail = "https://lh3.googleusercontent.com/cover=w544-h544" })
		view, width, height := a.miniPlayer, float32(miniWidth), float32(miniHeight)
		if mainWindow {
			view, width, height = a.view, 1000, 700
		}
		tt := newTester(r, view, width, height)
		deadline := time.Now().Add(3 * time.Second)
		for !a.theme.dynamicOK && time.Now().Before(deadline) {
			art.pump(a)
			tt.Frame()
			time.Sleep(5 * time.Millisecond)
		}
		colour := a.theme.dynamic
		must(r, a.theme.dynamicOK, "artwork colour was never taken")
		near := func(got, want uint8) bool { return int(got) >= int(want)-4 && int(got) <= int(want)+4 }
		must(r, near(colour.R, tint.R) && near(colour.G, tint.G) && near(colour.B, tint.B), "cover %+v gave colour %+v", tint, colour)
		if !mainWindow {
			return
		}
		must(r, a.th.Peek().Seed == colour, "window resolved theme from %v, want %v", a.th.Peek().Seed, colour)
	})
}

func TestNotchSettingsPersistAndFollowPlatform(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		showNotch, available := tear.Bool().Draw(t, "showNotch"), tear.Bool().Draw(t, "notchAvailable")
		closePref := tear.IntRange(0, 2).Draw(t, "close")
		showTray := tear.Bool().Draw(t, "showTray")
		a := notchTestApp(r)
		path := filepath.Join(r.TempDir(), "settings.json")
		a.saver.Path, a.settings.ShowNotch, a.settings.ShowTray = path, showNotch, showTray
		var wantClose *bool
		if closePref != 0 {
			v := closePref == 2
			wantClose, a.settings.CloseToTray = &v, &v
		}
		if !available {
			a.notch.cutout.Set(mygo.Rectangle{})
		}
		a.saveSettings()
		a.saver.Wait()
		saved := settings.Load(path)
		same := func(got, want *bool) bool {
			return got == nil && want == nil || got != nil && want != nil && *got == *want
		}
		must(r, saved.ShowNotch == showNotch && same(saved.CloseToTray, wantClose), "saved notch=%v close=%v, want %v/%v", saved.ShowNotch, saved.CloseToTray, showNotch, wantClose)
		restored := notchTestApp(r)
		restored.settings = saved
		if !available {
			restored.notch.cutout.Set(mygo.Rectangle{})
		}
		must(r, restored.notchEnabled() == (showNotch && available), "restored notchEnabled=%v, want %v", restored.notchEnabled(), showNotch && available)
		wantTray := saved.ShowTray
		if runtime.GOOS == "darwin" {
			wantTray = !restored.notchEnabled()
		}
		must(r, restored.trayEnabled() == wantTray, "restored trayEnabled=%v, want %v", restored.trayEnabled(), wantTray)
		a.notch.cutout.Set(mygo.Rectangle{X: -900, Y: -900, Width: 180, Height: 32})
		a.settings.ShowNotch = showNotch
		a.router.Push("/settings")
		tt := newTester(r, a.view, 1000, 900)
		if runtime.GOOS != "darwin" {
			click(r, tt, "Search settings")
			tt.Type("desktop")
			tt.Advance(time.Second)
			must(r, tt.HasText("Track notifications") && tt.HasText("Menu bar icon") && !tt.HasText("Keep running when closed") && !tt.HasText("Notch player"), "non-Mac desktop controls changed: %q", tt.Texts())
			if trayMarkSupported(runtime.GOOS) {
				must(r, a.settings.TrayMark == settings.TrayMarkWordmark && tt.HasText("Wordmark") && tt.HasText("O mark"), "tray choices/default wrong: %q", tt.Texts())
				choice := tear.SampledFrom([]string{"Wordmark", "O mark"}).Draw(t, "mark")
				click(r, tt, choice)
				a.saver.Wait()
				want := settings.TrayMarkWordmark
				if choice == "O mark" {
					want = settings.TrayMarkOMark
				}
				must(r, settings.Load(path).TrayMark == want, "clicking %q saved %q, want %q", choice, settings.Load(path).TrayMark, want)
			}
			tabTo(r, tt, "Menu bar icon")
			tt.Key(0, ui.KeyEnter)
			a.saver.Wait()
			want := !showTray
			must(r, a.settings.ShowTray == want && settings.Load(path).ShowTray == want && a.trayEnabled() == want, "Menu bar icon from %v gave memory=%v saved=%v tray=%v, want %v", showTray, a.settings.ShowTray, settings.Load(path).ShowTray, a.trayEnabled(), want)
			return
		}
		click(r, tt, "Search settings")
		tt.Type("notch")
		tt.Frame()
		must(r, tt.HasText("Notch player"), "notch setting disappeared: %q", tt.Texts())
		panel := newTester(r, a.notchView, 284, 38)
		if showNotch {
			click(r, panel, "Open notch lyrics")
		}
		click(r, tt, "Show notch player")
		a.saver.Wait()
		panel.Frame()
		want := !showNotch
		must(r, a.settings.ShowNotch == want && settings.Load(path).ShowNotch == want, "toggling notch saved memory=%v file=%v, want %v", a.settings.ShowNotch, settings.Load(path).ShowNotch, want)
		must(r, !a.notch.expanded.Peek() && panel.HasText("Open notch lyrics") == want, "notch toggle left expanded=%v panel=%q", a.notch.expanded.Peek(), panel.Texts())
		must(r, want || tt.HasText("The menu bar mini player is active. Turn on to use the MacBook notch."), "disabled notch does not explain fallback: %q", tt.Texts())
		must(r, a.trayEnabled() == !want, "trayEnabled=%v with showNotch=%v", a.trayEnabled(), want)
		restored = notchTestApp(r)
		restored.settings = settings.Load(path)
		must(r, restored.notchEnabled() == want && restored.trayEnabled() == !want && !restored.settings.NotifyTrack, "relaunch kept notch=%v tray=%v notify=%v", restored.notchEnabled(), restored.trayEnabled(), restored.settings.NotifyTrack)
		click(r, tt, "Show notch player")
		a.saver.Wait()
		panel.Frame()
		must(r, a.settings.ShowNotch == showNotch && settings.Load(path).ShowNotch == showNotch && panel.HasText("Open notch lyrics") == showNotch, "second toggle did not restore setting and panel")
	})
}

func TestNotchBackgroundChoiceFollowsAvailability(tb *testing.T) {
	if runtime.GOOS != "darwin" {
		tb.Skip("macOS notch close behavior")
	}
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		available := tear.Bool().Draw(t, "notchAvailable")
		a := notchTestApp(r)
		if !available {
			a.notch.cutout.Set(mygo.Rectangle{})
		}
		a.saver.Path = filepath.Join(r.TempDir(), "settings.json")
		a.router.Push("/settings")
		tt := newTester(r, a.view, 1000, 700)
		click(r, tt, "Search settings")
		tt.Type("desktop")
		tt.Advance(time.Second)
		click(r, tt, "Keep running in background")
		a.saver.Wait()
		saved := settings.Load(a.saver.Path)
		must(r, saved.CloseToTray != nil && *saved.CloseToTray != available, "background switch default wrong: %v (available=%v)", saved.CloseToTray, available)
		must(r, !saved.ShowTray && !saved.NotifyTrack && !a.settings.ShowTray && a.trayEnabled() != available, "background switch affected legacy settings: %+v", saved)
		a.settings = saved
		a.notch.cutout.Update(func(r mygo.Rectangle) mygo.Rectangle { r.Width = 180; return r })
		tt.Frame()
		click(r, tt, "Keep running in background")
		a.saver.Wait()
		saved = settings.Load(a.saver.Path)
		must(r, saved.CloseToTray != nil && *saved.CloseToTray == available, "second close choice saved %v, want %v", saved.CloseToTray, available)
		must(r, !saved.ShowTray && !saved.NotifyTrack && a.current.Peek().VideoID == "a" && !a.player.Playing(), "close behavior affected notifications or playback")
	})
}

func TestNotchDisplayChangesRestoreTheMenuBarWithoutSaving(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("macOS desktop player selection")
		}
		a := notchTestApp(t)
		a.saver.Path = filepath.Join(t.TempDir(), "settings.json")
		keep := true
		a.settings.CloseToTray = &keep
		a.saveSettings()
		a.saver.Wait()
		before, err := os.ReadFile(a.saver.Path)
		must(t, err == nil, "reading settings: %v", err)
		a.router.Push("/settings")
		main := newTester(t, a.view, 1000, 900)
		click(t, main, "Search settings")
		main.Type("notch")
		panel := newTester(t, a.notchView, 284, 38)
		click(t, panel, "Open notch lyrics")
		a.setNotchCutout(mygo.Rectangle{})
		panel.Frame()
		main.Frame()
		must(t, a.trayEnabled() && !a.notch.expanded.Peek() && !a.notch.transitioning.Peek() && !panel.HasText("Notch panel"), "losing notched display did not switch to menu bar")
		must(t, main.HasText("The menu bar mini player is active until a display with a notch is available."), "unavailable display not explained in Settings")
		a.setNotchCutout(mygo.Rectangle{X: -1200, Y: -800, Width: 220, Height: 32})
		panel.Resize(324, 38)
		main.Frame()
		must(t, !a.trayEnabled() && panel.HasText("Open notch lyrics") && !a.notch.expanded.Peek(), "reconnecting display did not restore compact notch")
		a.saver.Wait()
		after, err := os.ReadFile(a.saver.Path)
		must(t, err == nil && bytes.Equal(before, after) && a.settings.ShowNotch && *a.closeToBackgroundChoice() && !a.settings.NotifyTrack, "display changes rewrote settings")
	})
}

func TestNotchKeepsPlayingAudio(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a, r := tonesApp(t, 600)
		r.url = func(string, int) (string, error) { return r.file, nil }
		a.notch.cutout.Set(mygo.Rectangle{Width: 180, Height: 32})
		a.saver.Path = filepath.Join(t.TempDir(), "settings.json")
		a.router.Push("/album/MPREb_test")
		main := newTester(t, a.view, 1000, 900)
		click(t, main, "Album Track One")
		pollUntil(t, a, "playing audio", func() bool { return a.player.Playing() && a.player.Position() > 0 })
		position, seek, resolves := a.player.Position(), a.seekVersion, r.count("vid-3")
		nt := newTester(t, a.notchView, 284, 38)
		click(t, nt, "Open notch lyrics")
		nt.Resize(480, 190)
		nt.Advance(300 * time.Millisecond)
		click(t, nt, "Open Now Playing")
		main.Frame()
		main.Advance(time.Second)
		nt.Advance(300 * time.Millisecond)
		must(t, main.HasText("Now playing") && main.HasText("Album Track One") && a.player.Playing() && a.player.Position() >= position &&
			a.current.Peek().VideoID == "vid-3" && a.seekVersion == seek && r.count("vid-3") == resolves && len(a.history.Peek()) == 1, "opening Now Playing interrupted, sought, or restarted audio")
		if runtime.GOOS != "darwin" {
			return
		}
		a.router.Push("/settings")
		main.Frame()
		click(t, main, "Search settings")
		main.Type("notch")
		click(t, main, "Show notch player")
		must(t, a.trayEnabled() && a.player.Playing() && a.player.Position() >= position && a.seekVersion == seek && r.count("vid-3") == resolves, "turning off notch interrupted audio")
		mini := newTester(t, a.miniPlayer, miniWidth, miniHeight)
		click(t, mini, "Pause")
		must(t, a.player.Paused(), "menu bar mini player did not pause audio")
		click(t, mini, "Play")
		click(t, main, "Show notch player")
		a.setNotchCutout(mygo.Rectangle{})
		must(t, a.trayEnabled() && a.player.Playing(), "losing display interrupted playback or hid fallback")
		a.setNotchCutout(mygo.Rectangle{Width: 180, Height: 32})
		must(t, !a.trayEnabled() && a.player.Playing() && a.player.Position() >= position && a.current.Peek().VideoID == "vid-3" && r.count("vid-3") == resolves && len(a.history.Peek()) == 1, "returning to notch interrupted audio")
		a.saver.Wait()
	})
}

func TestNotchArtworkIgnoresLatePreviousCover(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		oldRGB := [3]uint8{uint8(tear.IntRange(160, 240).Draw(t, "oldR")), uint8(tear.IntRange(0, 40).Draw(t, "oldG")), uint8(tear.IntRange(0, 40).Draw(t, "oldB"))}
		newRGB := [3]uint8{uint8(tear.IntRange(0, 30).Draw(t, "newR")), uint8(tear.IntRange(0, 50).Draw(t, "newG")), uint8(tear.IntRange(170, 240).Draw(t, "newB"))}
		a := notchTestApp(r)
		oldRequested, releaseOld := make(chan struct{}, 1), make(chan struct{})
		released := false
		release := func() {
			if !released {
				close(releaseOld)
				released = true
			}
		}
		var art artFlag
		var notified atomic.Int32
		a.thumbs.Close()
		a.thumbs = artwork.New(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/old.png" {
				oldRequested <- struct{}{}
				select {
				case <-releaseOld:
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			}
			rgb := newRGB
			if req.URL.Path == "/old.png" {
				rgb = oldRGB
			} else if req.URL.Path != "/new.png" {
				return noArtwork{}.RoundTrip(req)
			}
			return redArt{R: rgb[0], G: rgb[1], B: rgb[2]}.RoundTrip(req)
		})}, func() { notified.Add(1); art.loaded() })
		r.Cleanup(a.thumbs.Close)
		r.Cleanup(release)
		q := tracks("a", "b", "no-cover")
		q[0].Thumbnail, q[1].Thumbnail = "https://example.test/old.png", "https://example.test/new.png"
		a.queue.restore(playstate.State{Items: q, Index: 0, RecStart: -1})
		a.current.Set(q[0])
		tt := newTester(r, a.notchView, 284, 38)
		select {
		case <-oldRequested:
		case <-time.After(time.Second):
			t.Fatal("initial cover was not requested")
		}
		// A bitmap holds before artwork.notify runs, so wait for the notification
		// count too: the redraw only happens after the app hears of it.
		wait := func(thumb string, count int32) {
			deadline := time.Now().Add(3 * time.Second)
			for a.thumbs.Bitmap(thumb, 192) == nil || notified.Load() < count {
				art.pump(a)
				if time.Now().After(deadline) {
					t.Fatal("artwork was not loaded: " + thumb)
				}
				time.Sleep(5 * time.Millisecond)
			}
		}
		r.openNotch(tt, a)
		click(r, tt, "Next")
		wait(q[1].Thumbnail, 1)
		var blue color.RGBA
		var x, y int
		deadline := time.Now().Add(3 * time.Second)
		for {
			art.pump(a)
			tt.Advance(50 * time.Millisecond)
			if cover, found := tt.Find("Album cover"); found {
				x, y = int(cover.X+cover.W/2), int(cover.Y+cover.H/2)
				if px := tt.Image().RGBAAt(x, y); int(px.B) >= 150 && int(px.B) > int(px.R) && int(px.R) <= 60 {
					blue = px
					break
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("new song cover missing: %v (want %v)", tt.Image().RGBAAt(x, y), newRGB)
			}
			time.Sleep(5 * time.Millisecond)
		}
		must(r, a.current.Peek().VideoID == "b", "next did not play b: %q", a.current.Peek().VideoID)
		release()
		wait(q[0].Thumbnail, 2)
		art.pump(a)
		tt.Advance(50 * time.Millisecond)
		must(r, tt.Image().RGBAAt(x, y) == blue, "late old artwork replaced active cover: %v, want %v", tt.Image().RGBAAt(x, y), blue)
	})
}

func TestNotchLyricsFollowSeekingAndTrackChanges(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		seeks := tear.SliceOfN(tear.Bool(), 0, 3).Draw(t, "seeks")
		advance, back := tear.Bool().Draw(t, "advance"), tear.Bool().Draw(t, "back")
		a := notchTestApp(r)
		calls := 0
		words := []string{"first", "second", "third", "fourth", "fifth"}
		a.lyricsSource = func(_ context.Context, q lyrics.Query) (lyrics.Result, error) {
			calls++
			lines := make([]lyrics.Line, len(words))
			for i, w := range words {
				lines[i] = lyrics.Line{At: time.Duration(i) * 10 * time.Second, Text: q.Title + " " + w}
			}
			return lyrics.Result{Synced: lines}, nil
		}
		compact := a.notch.bounds()
		tt := newTester(r, a.notchView, float32(compact.Width), float32(compact.Height))
		must(r, calls == 0, "collapsed notch fetched lyrics")
		r.openNotch(tt, a)
		expanded := a.notch.bounds()
		must(r, tt.HasText("Track a first") && !tt.HasText("Track a fifth") && calls == 1, "initial lyrics %q calls %d", tt.Texts(), calls)
		apply := func(end bool) {
			word, opposite, key := "first", "fifth", ui.KeyHome
			if end {
				word, opposite, key = "fifth", "first", ui.KeyEnd
			}
			click(r, tt, "Notch position")
			tt.Frame()
			tt.Key(0, key)
			tt.Frame()
			title := "Track a"
			if a.queue.index() == 1 {
				title = "Track b"
			}
			must(r, tt.HasText(title+" "+word) && !tt.HasText(title+" "+opposite), "seek %v on %s failed: %q", end, title, tt.Texts())
		}
		for _, end := range seeks {
			apply(end)
		}
		if advance {
			click(r, tt, "Next")
			tt.Frame()
			must(r, a.current.Peek().VideoID == "b" && tt.HasText("Track b first") && !tt.HasText("Track a first"), "track change left stale lyrics: %q", tt.Texts())
			must(r, calls == 2, "lyrics fetched %d times, want once per song", calls)
			if back {
				click(r, tt, "Previous")
				tt.Frame()
				must(r, a.current.Peek().VideoID == "a" && tt.HasText("Track a first") && a.notch.expanded.Peek(), "Previous did not return to prior song in open panel")
			}
		}
		callsBeforeClose := calls
		click(r, tt, "Close notch lyrics from playback indicator")
		tt.Advance(time.Second)
		tt.Resize(float32(compact.Width), float32(compact.Height))
		must(r, !a.notch.expanded.Peek() && !tt.HasText("Track b first"), "indicator did not collapse lyrics")
		click(r, tt, "Open notch lyrics from playback indicator")
		tt.Resize(float32(expanded.Width), float32(expanded.Height))
		tt.Key(0, ui.KeyEscape)
		must(r, !a.notch.expanded.Peek() && calls == callsBeforeClose, "Escape or cached reopen failed")
	})
}

func TestNotchLyricsStatesAndTrackSwitch(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		outcome := tear.SampledFrom([]string{"static", "empty", "failure", "pending"}).Draw(t, "outcome")
		a := notchTestApp(r)
		calls := 0
		a.lyricsSource = func(_ context.Context, q lyrics.Query) (lyrics.Result, error) {
			calls++
			switch outcome {
			case "static":
				return lyrics.Result{Plain: "Words without timestamps"}, nil
			case "empty":
				return lyrics.Result{}, nil
			case "failure":
				if calls == 1 {
					return lyrics.Result{}, errors.New("offline")
				}
				return lyrics.Result{Synced: []lyrics.Line{{At: 0, Text: "Recovered lyrics"}}}, nil
			default:
				return lyrics.Result{Synced: []lyrics.Line{{At: 0, Text: q.Title + " lyrics"}}}, nil
			}
		}
		var drain func()
		if outcome == "pending" {
			drain = deferredRunner(a)
		}
		tt := newTester(r, a.notchView, 284, 38)
		r.openNotch(tt, a)
		if outcome == "pending" {
			must(r, tt.HasText("Loading lyrics"), "pending lyrics not loading: %q", tt.Texts())
			mini := newTester(r, a.miniPlayer, miniWidth, miniHeight)
			click(r, mini, "Next")
			drain()
			tt.Frame()
			must(r, tt.HasText("Track b lyrics") && !tt.HasText("Track a lyrics"), "superseded result applied: %q", tt.Texts())
			return
		}
		switch outcome {
		case "static":
			must(r, tt.HasText("Synced lyrics unavailable") && tt.HasText("Words without timestamps"), "static notch lyrics wrong: %q", tt.Texts())
		case "empty":
			must(r, tt.HasText("No lyrics for this song."), "empty notch lyrics wrong: %q", tt.Texts())
		default:
			must(r, tt.HasText("Couldn't load lyrics"), "failed notch lyrics wrong: %q", tt.Texts())
			click(r, tt, "Retry lyrics")
			tt.Frame()
			must(r, calls == 2 && tt.HasText("Recovered lyrics"), "retry made %d calls, showed %q", calls, tt.Texts())
		}
	})
}

func TestNotchIndicatorFollowsPlaybackStates(tb *testing.T) {
	tone := playbackTone(tb, 60)
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		states := tear.SliceOfN(tear.Bool(), 1, 4).Draw(t, "states")
		a := notchTestApp(r)
		a.streams = audio.NewURLs(func(context.Context, string) (string, time.Duration, error) { return tone, 3 * time.Second, nil })
		a.router.Push("/album/MPREb_test")
		main := newTester(r, a.view, 1000, 700)
		main.Frame()
		drain := deferredRunner(a)
		nt := newTester(r, a.notchView, 284, 38)
		click(r, main, "Album Track One")
		nt.Frame()
		must(r, nt.HasText("Buffering"), "pending stream has no buffering indicator")
		drain()
		deadline := time.Now().Add(5 * time.Second)
		for a.player.Position() == 0 && time.Now().Before(deadline) {
			a.update(a.poll)
			time.Sleep(5 * time.Millisecond)
		}
		a.sync()
		nt.Frame()
		must(r, a.player.Position() > 0 && nt.HasText("Playing") && len(a.history.Peek()) == 1, "real audio did not start: %v %q", a.player.Position(), nt.Texts())
		r.openNotch(nt, a)
		playing := true
		for _, desired := range states {
			if desired != playing {
				label := "Play"
				if playing {
					label = "Pause"
				}
				click(r, nt, label)
				nt.Frame()
				playing = desired
			}
			status, button := "Playing", "Pause"
			if !playing {
				status, button = "Paused", "Play"
			}
			must(r, a.player.Paused() == !playing && a.notch.expanded.Peek() && nt.HasText(status) && nt.HasText(button), "playing=%v paused=%v expanded=%v texts=%q", playing, a.player.Paused(), a.notch.expanded.Peek(), nt.Texts())
		}
	})
}

func TestNotchCoverOpensNowPlaying(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		keyboard, queueWasOpen := tear.Bool().Draw(t, "keyboard"), tear.Bool().Draw(t, "queueWasOpen")
		a := notchTestApp(r)
		a.router.Push("/home")
		main := newTester(r, a.view, 1000, 700)
		if queueWasOpen {
			click(r, main, "Up next")
			main.Advance(time.Second)
			must(r, a.nowPlaying.queueOnly.Peek(), "precondition: main window did not open queue")
		}
		wasOpen, wasQueue := a.nowPlaying.open.Peek(), a.nowPlaying.queueOnly.Peek()
		nt := newTester(r, a.notchView, 284, 38)
		click(r, nt, "Open notch lyrics")
		nt.Resize(480, 190)
		nt.Advance(140 * time.Millisecond)
		cover, found := nt.Find("Open Now Playing")
		must(r, found && cover.W == 76 && cover.H == 76 && a.nowPlaying.open.Peek() == wasOpen && a.nowPlaying.queueOnly.Peek() == wasQueue, "compact cover wrong: %v %+v", found, cover)
		nt.Advance(300 * time.Millisecond)
		click(r, nt, "Notch position")
		nt.Key(0, ui.KeyEnd)
		position, seek := a.playbackPosition(), a.seekVersion
		if keyboard {
			tabTo(r, nt, "Open Now Playing")
			nt.Key(0, ui.KeyEnter)
		} else {
			click(r, nt, "Open Now Playing")
		}
		must(r, a.nowPlaying.open.Peek() && !a.nowPlaying.queueOnly.Peek() && !a.nowPlaying.closing.Peek() && !a.notch.expanded.Peek() && a.notch.transitioning.Peek() && a.notch.bounds().Height == 190, "cover did not open Now Playing and begin collapsing")
		main.Frame()
		main.Advance(time.Second)
		nt.Advance(300 * time.Millisecond)
		bounds := a.notch.bounds()
		nt.Resize(float32(bounds.Width), float32(bounds.Height))
		must(r, main.HasText("Now playing") && main.HasText("Track a") && main.HasText("Play") && bounds.Width == 284 && bounds.Height == 38 && !nt.HasText("Open Now Playing"), "main or compact notch wrong: %+v %q", bounds, main.Texts())
		must(r, !a.player.Playing() && a.playbackPosition() == position && a.seekVersion == seek && a.current.Peek().VideoID == "a" && a.queue.index() == 0 && len(a.queue.items()) == 2 && a.router.Path() == "/home", "cover navigation changed playback or page")
	})
}

func TestNotchOpenMeiroCollapsesWithoutChangingPlayback(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		keyboard := tear.Bool().Draw(t, "keyboard")
		const cutoutWidth = 180
		a := notchTestApp(r)
		a.router.Push("/home")
		a.notch.cutout.Update(func(r mygo.Rectangle) mygo.Rectangle { r.Width = cutoutWidth; return r })
		calls := 0
		a.lyricsSource = func(context.Context, lyrics.Query) (lyrics.Result, error) {
			calls++
			return lyrics.Result{Synced: []lyrics.Line{{At: 0, Text: "Keep these lyrics"}}}, nil
		}
		bounds := a.notch.bounds()
		tt := newTester(r, a.notchView, float32(bounds.Width), float32(bounds.Height))
		must(r, !tt.HasText("Open Meiro"), "main-window button appeared in compact notch")
		click(r, tt, "Open notch lyrics")
		bounds = a.notch.bounds()
		tt.Resize(float32(bounds.Width), float32(bounds.Height))
		tt.Advance(300 * time.Millisecond)
		click(r, tt, "Notch position")
		tt.Key(0, ui.KeyEnd)
		position, seekVersion := a.playbackPosition(), a.seekVersion
		if keyboard {
			tabTo(r, tt, "Open Meiro")
			tt.Key(0, ui.KeyEnter)
		} else {
			click(r, tt, "Open Meiro")
		}
		must(r, !a.notch.expanded.Peek() && a.notch.transitioning.Peek(), "opening Meiro did not start animated collapse")
		tt.Advance(280 * time.Millisecond)
		bounds = a.notch.bounds()
		tt.Resize(float32(bounds.Width), float32(bounds.Height))
		must(r, bounds.Width == cutoutWidth+2*notchWing && bounds.Height == 38 && !a.notch.transitioning.Peek() && !tt.HasText("Open Meiro") && !tt.HasText("Keep these lyrics") && !tt.HasText("Next"), "opening Meiro left expanded notch: %+v", bounds)
		must(r, a.current.Peek().VideoID == "a" && !a.player.Playing() && a.playbackPosition() == position && a.seekVersion == seekVersion && calls == 1 && !a.nowPlaying.open.Peek() && a.router.Path() == "/home", "opening Meiro changed playback, page, or lyrics")
	})
}

func TestNotchProgressSeeksWithoutInterferenceFromTheMainPlayer(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := notchTestApp(t)
		a.lyricsSource = func(context.Context, lyrics.Query) (lyrics.Result, error) {
			return lyrics.Result{Synced: []lyrics.Line{{At: 0, Text: "Opening line"}, {At: 10 * time.Second, Text: "Middle line"}, {At: 40 * time.Second, Text: "Last line"}}}, nil
		}
		tt := newTester(t, a.notchView, 284, 38)
		click(t, tt, "Open notch lyrics")
		bounds := a.notch.bounds()
		tt.Resize(float32(bounds.Width), float32(bounds.Height))
		tt.Advance(time.Second)
		mini := newTester(t, a.miniPlayer, miniWidth, miniHeight)
		slider, found := tt.Find("Notch position")
		must(t, found, "notch seek control is missing")
		x, y := slider.X+slider.W/2, slider.Y+slider.H/2
		tt.Press(ui.Point{X: x, Y: y}, 0)
		mini.Frame()
		must(t, a.notch.scrubbing && a.seekVersion == 0, "main player ended notch drag or sought before release")
		tt.Release(ui.Point{X: x, Y: y})
		tt.Advance(time.Second)
		must(t, !a.notch.scrubbing && a.seekVersion != 0 && a.playbackPosition() == 25*time.Second && tt.HasText("0:25"), "notch did not seek on release: %v %q", a.playbackPosition(), tt.Texts())
		must(t, tt.HasText("Opening line") && tt.HasText("Middle line") && tt.HasText("Last line"), "adjacent lyrics not visible")
		tabTo(t, tt, "Notch position")
		tt.Key(0, ui.KeyEnd)
		tt.Advance(time.Second)
		must(t, a.playbackPosition() == 50*time.Second && tt.HasText("Last line") && !tt.HasText("Opening line"), "End did not seek and follow lyrics")
		tt.Key(0, ui.KeyHome)
		tt.Advance(time.Second)
		must(t, a.playbackPosition() == 0 && tt.HasText("Opening line") && !tt.HasText("Last line"), "Home did not seek back")
	})
}

func TestNotchAutoCollapseFollowsPointerAndReopening(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := notchTestApp(t)
		nt := newTester(t, a.notchView, 284, 38)
		click(t, nt, "Open notch lyrics")
		nt.Resize(480, 190)
		nt.Advance(300 * time.Millisecond)
		nt.MoveTo(ui.Point{X: 240, Y: 60})
		nt.Advance(5 * time.Second)
		must(t, a.notch.expanded.Peek(), "hovering inside notch collapsed it")
		nt.MoveTo(ui.Point{X: 500, Y: 230})
		nt.Advance(1900 * time.Millisecond)
		must(t, a.notch.expanded.Peek(), "notch collapsed before two seconds")
		nt.MoveTo(ui.Point{X: 300, Y: 100})
		nt.Advance(3 * time.Second)
		must(t, a.notch.expanded.Peek(), "returning did not cancel deadline")
		nt.MoveTo(ui.Point{X: 500, Y: 230})
		nt.Advance(1900 * time.Millisecond)
		must(t, a.notch.expanded.Peek(), "second departure reused expired deadline")
		nt.Key(0, ui.KeyEscape)
		nt.Advance(300 * time.Millisecond)
		nt.Resize(284, 38)
		click(t, nt, "Open notch lyrics")
		nt.Resize(480, 190)
		nt.Advance(300 * time.Millisecond)
		nt.MoveTo(ui.Point{X: 500, Y: 230})
		nt.Advance(1900 * time.Millisecond)
		must(t, a.notch.expanded.Peek(), "old deadline closed reopened notch")
		nt.Advance(100 * time.Millisecond)
		must(t, !a.notch.expanded.Peek() && a.notch.transitioning.Peek() && a.notch.bounds().Height == 190, "deadline did not start closing animation")
		nt.Advance(280 * time.Millisecond)
		bounds := a.notch.bounds()
		nt.Resize(float32(bounds.Width), float32(bounds.Height))
		must(t, bounds.Width == 284 && bounds.Height == 38 && !a.notch.transitioning.Peek() && !nt.HasText("Next"), "auto-collapse left expanded panel")
		must(t, a.current.Peek().VideoID == "a" && !a.player.Playing() && a.playbackPosition() == 0 && !a.nowPlaying.open.Peek(), "auto-collapse changed playback or main player")
	})
}

func TestNotchAutoCollapseWaitsForInteraction(t *testing.T) {
	open := func(t testing.TB) (*app, *ui.Tester) {
		t.Helper()
		a := notchTestApp(t)
		nt := newTester(t, a.notchView, 284, 38)
		click(t, nt, "Open notch lyrics")
		nt.Resize(480, 190)
		nt.Advance(300 * time.Millisecond)
		return a, nt
	}
	for _, mode := range []string{"drag", "keyboard"} {
		t.Run(mode, func(t *testing.T) {
			tear.Check(t, func(t *tear.T) {
				a, nt := open(t)
				if mode == "keyboard" {
					nt.MoveTo(ui.Point{X: 500, Y: 230})
					nt.Advance(time.Second)
					tabTo(t, nt, "Notch position")
					nt.Key(0, ui.KeyRight)
					nt.Advance(3 * time.Second)
					must(t, a.notch.expanded.Peek() && a.seekVersion != 0, "keyboard seeking collapsed notch or stopped working")
					nt.SetFocused(false)
				} else {
					slider, _ := nt.Find("Notch position")
					nt.Press(ui.Point{X: slider.X + slider.W/2, Y: slider.Y + slider.H/2}, 0)
					nt.MoveTo(ui.Point{X: 500, Y: 230})
					nt.Advance(3 * time.Second)
					must(t, a.notch.expanded.Peek() && a.notch.scrubbing && a.seekVersion == 0, "drag ended or sought before release")
					nt.Release(ui.Point{X: 500, Y: 230})
					must(t, !a.notch.scrubbing && a.seekVersion != 0, "pointer release did not commit seek")
				}
				nt.Advance(1900 * time.Millisecond)
				must(t, a.notch.expanded.Peek(), "interaction did not grant fresh two-second delay")
				nt.Advance(100 * time.Millisecond)
				must(t, !a.notch.expanded.Peek(), "notch did not collapse after interaction ended")
			})
		})
	}
}

func TestNotchCompactWingsCompleteHeldClicks(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		const label = "Open notch lyrics"
		a := notchTestApp(t)
		nt := newTester(t, a.notchView, 284, 38)
		for range 3 {
			nt.SetFocused(false)
			r, ok := nt.Find(label)
			must(t, ok, "compact wing disappeared after collapsing")
			x, y := r.X+r.W/2, r.Y+r.H/2
			nt.Press(ui.Point{X: x, Y: y}, 0)
			nt.SetFocused(true)
			nt.Advance(500 * time.Millisecond)
			must(t, !a.notch.expanded.Peek(), "press opened notch before release")
			nt.Release(ui.Point{X: 142, Y: 19})
			must(t, !a.notch.expanded.Peek(), "cancelled press opened notch")
			nt.SetFocused(false)
			nt.Press(ui.Point{X: x, Y: y}, 0)
			nt.SetFocused(true)
			nt.Advance(500 * time.Millisecond)
			nt.Release(ui.Point{X: x + 1, Y: y})
			must(t, a.notch.expanded.Peek(), "held click did not expand notch on release")
			nt.Resize(480, 190)
			nt.Advance(300 * time.Millisecond)
			nt.Key(0, ui.KeyEscape)
			nt.Advance(300 * time.Millisecond)
			nt.Resize(284, 38)
			must(t, !a.notch.expanded.Peek() && !a.notch.transitioning.Peek() && a.current.Peek().VideoID == "a" && !a.player.Playing(), "collapse changed playback or left transition")
		}
	})
}
