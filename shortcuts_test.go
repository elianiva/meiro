package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/keymap"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/youtube"
)

func TestDefaultShortcutsNavigate(t *testing.T) {
	a := newTestApp(t)
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	for _, k := range []struct {
		mods ui.Modifiers
		key  ui.Key
		path string
	}{
		{ui.Cmd, ui.KeyComma, "/settings"},
		{ui.Cmd, ui.Key3, "/library"},
		{ui.Cmd, ui.Key2, "/explore"},
		{ui.Cmd, ui.KeyF, "/search"},
		{ui.Cmd, ui.Key1, "/home"},
	} {
		tt.Key(k.mods, k.key)
		tt.Frame()
		if got := a.router.Path(); got != k.path {
			t.Errorf("%v+%v opened %s, want %s", k.mods, k.key, got, k.path)
		}
	}
}

func TestVolumeShortcuts(t *testing.T) {
	a := newTestApp(t)
	tt := newTester(t, a.view, 1000, 700)
	a.setVolume(50)
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyI)
	if a.volume != 55 {
		t.Errorf("volume up: %v", a.volume)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyO)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyO)
	if a.volume != 45 {
		t.Errorf("volume down: %v", a.volume)
	}
}

func TestRecordingANewShortcut(t *testing.T) {
	a := newTestApp(t)
	a.router.Push("/settings")
	tt := newTester(t, a.view, 1000, 5400)
	tt.Frame()
	label := keymap.Binding{Cmd: true, Key: ui.KeyK}.Label(keymap.OS()) + " / " + keymap.Binding{Cmd: true, Key: ui.KeyF}.Label(keymap.OS())
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.keyboard.recording != keymap.Search || !tt.HasText("Press the new keys…") {
		t.Fatalf("not recording: %q", tt.Texts())
	}

	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()
	if a.keyboard.recording != keymap.Search || a.router.Path() != "/settings" || len(a.settings.Shortcuts) != 0 {
		t.Fatalf("a taken key was accepted: %+v", a.settings.Shortcuts)
	}
	if !tt.HasText(keymap.Binding{Cmd: true, Key: ui.KeyComma}.Label(keymap.OS()) + " is already Settings.") {
		t.Errorf("no explanation: %q", tt.Texts())
	}

	tt.Key(ui.Cmd|ui.Shift, ui.KeyY)
	tt.Frame()
	if a.keyboard.recording != "" || a.settings.Shortcuts["search"] != "Shift+Cmd+Y" {
		t.Fatalf("not kept: %q %v", a.keyboard.recording, a.settings.Shortcuts)
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if a.router.Path() != "/settings" {
		t.Errorf("the old key still searches: %s", a.router.Path())
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyY)
	tt.Frame()
	if a.router.Path() != "/search" {
		t.Errorf("the new key opened %s", a.router.Path())
	}

	a.router.Push("/settings")
	tt.Frame()
	if err := tt.Click("Reset all"); err != nil {
		t.Fatal(err)
	}
	if len(a.settings.Shortcuts) != 0 || a.keyMap().Label(keymap.Search, "linux") != "Ctrl+K" {
		t.Errorf("not reset: %v", a.settings.Shortcuts)
	}
}

func TestEscapeCancelsRecording(t *testing.T) {
	a := newTestApp(t)
	a.router.Push("/settings")
	tt := newTester(t, a.view, 1000, 5400)
	tt.Frame()
	a.startRecording(keymap.Mute)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.keyboard.recording != "" || len(a.settings.Shortcuts) != 0 {
		t.Errorf("recording %q, shortcuts %v", a.keyboard.recording, a.settings.Shortcuts)
	}
}

func TestHoldingTheModifierShowsTheKeysOverTheControls(t *testing.T) {
	for _, mods := range []ui.Modifiers{ui.Ctrl, ui.Super} {
		a := newTestApp(t)
		a.settings.Shortcuts = map[string]string{"settings": "Cmd+Shift+P", "next": "Cmd+J"}
		a.keyboard.hintDelay = 0
		a.current.Set(tracks("a")[0])
		tt := newTester(t, a.view, 1000, 700)
		tt.Frame()
		for _, hint := range []string{"P", "J"} {
			if hasTextExactly(tt, hint) {
				t.Fatalf("%q shows with no key held", hint)
			}
		}
		tt.HoldModifiers(mods)
		tt.Frame()
		if hasTextExactly(tt, "Space") {
			t.Error("the overlay advertises Space even though it does not use the held modifier")
		}
		for _, hint := range []string{"P", "1", "2", "3", "J", "R"} {
			if !hasTextExactly(tt, hint) {
				t.Errorf("holding %v: no %q over its control: %q", mods, hint, tt.Texts())
			}
		}
		tt.HoldModifiers(0)
		tt.Frame()
		if hasTextExactly(tt, "P") {
			t.Error("the keys stay after the modifier is up")
		}
	}
}

func hasTextExactly(tt *ui.Tester, want string) bool {
	return slices.Contains(tt.Texts(), want)
}

func tabTo(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	for range 160 {
		if tt.Focused(label) {
			return
		}
		tt.Key(0, ui.KeyTab)
	}
	t.Fatalf("Tab never reached %q", label)
}

func TestKeyboardMenusKeepFocusAndRunActions(t *testing.T) {
	for _, item := range []struct {
		path, title, first, last, link string
	}{
		{"/album/MPREb_test", "Album Track One", "Play next", "Copy", "https://music.youtube.com/watch?v=vid-3"},
		{"/home", "Deep Focus", "Open album", "Copy link", "https://music.youtube.com/browse/MPREb_test"},
	} {
		t.Run(item.title, func(t *testing.T) {
			a := newTestApp(t)
			a.router.Push(item.path)
			tt := newTester(t, a.view, 1000, 700)
			tt.Frame()
			tabTo(t, tt, item.title)
			tt.Key(0, ui.KeyTab)
			menu := "More options for " + item.title
			if !tt.Focused(menu) {
				t.Fatal("Tab lost the menu button")
			}
			tt.Key(ui.Shift, ui.KeyTab)
			if !tt.Focused(item.title) {
				t.Fatal("Shift+Tab lost the item")
			}
			tt.Key(0, ui.KeyTab)
			tt.Key(0, ui.KeyEnter)
			if !tt.Focused(item.first) {
				t.Fatal("the menu did not focus its first action")
			}
			tt.Key(ui.Cmd, ui.KeyComma)
			if a.router.Path() != item.path {
				t.Fatal("a background shortcut ran while the menu was open")
			}
			tt.Key(0, ui.KeyEnd)
			if !tt.Focused(item.last) {
				t.Fatal("End did not focus the last menu action")
			}
			tt.Key(0, ui.KeyEnter)
			if item.last == "Copy" {
				if err := tt.Click("Copy link"); err != nil {
					t.Fatal(err)
				}
			}
			if a.menu.open.Peek() || tt.Clipboard() != item.link || !tt.Focused(menu) {
				t.Fatalf("copy: %q, open: %v, focus restored: %v", tt.Clipboard(), a.menu.open.Peek(), tt.Focused(menu))
			}
			tt.Key(ui.Shift, ui.KeyTab)
			tt.Key(ui.Shift, ui.KeyF10)
			if !tt.Focused(item.first) {
				t.Fatal("Shift+F10 did not open the item's menu")
			}
			tt.Key(0, ui.KeyEscape)
			if a.menu.open.Peek() || !tt.Focused(item.title) {
				t.Fatal("Escape did not return to the item")
			}
			if item.path == "/home" {
				tt.Key(0, ui.KeyTab)
				tt.Key(0, ui.KeyTab)
				if !tt.Focused("Play Deep Focus") {
					t.Fatal("Tab did not reach the card's play button")
				}
				tt.Key(0, ui.KeyEnter)
				if a.current.Peek().VideoID != "vid-3" || a.router.Path() != "/home" {
					t.Fatal("Enter did not play the album from its card")
				}
			}
		})
	}
}

func TestKeyboardSuggestionMenuReturnsToTheSearch(t *testing.T) {
	a := newTestApp(t)
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("yor")
	tabTo(t, tt, "Suggested Song")
	tt.Key(ui.Shift, ui.KeyF10)
	if !tt.Focused("Play next") {
		t.Fatal("the suggestion's menu did not take focus")
	}
	tt.Key(0, ui.KeyEscape)
	if a.menu.open.Peek() || !tt.Focused("Suggested Song") || !a.search.suggestOpen.Peek() {
		t.Fatal("Escape did not return to the search suggestion")
	}
}

func TestKeyboardPlayerTabsAndQueue(t *testing.T) {
	a, _ := playbackApp(t)
	a.current.Set(tracks("a")[0])
	a.queue.replace(a.current.Peek(), tracks("a", "b", "c"), 0, "Keyboard test")
	tt := newTester(t, a.view, 1280, 800)
	tt.Frame()
	tabTo(t, tt, "Up next")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(time.Second)
	tabTo(t, tt, "Up next")
	for _, step := range []struct {
		key   ui.Key
		tab   panelTab
		label string
	}{{ui.KeyRight, tabLyrics, "Lyrics"}, {ui.KeyEnd, tabRelated, "Related"}, {ui.KeyHome, tabQueue, "Up next"}} {
		tt.Key(0, step.key)
		if a.nowPlaying.tab.Peek() != step.tab || !tt.Focused(step.label) {
			t.Fatalf("%v did not select and focus %s", step.key, step.label)
		}
	}
	tabTo(t, tt, "Track a")
	tt.Key(0, ui.KeyHome)
	tt.Key(0, ui.KeyDown)
	tt.Key(ui.Shift, ui.KeyF10)
	if !tt.Focused("Play next") {
		t.Fatal("the selected queue track's menu did not take focus")
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyDown)
	if !tt.Focused("Remove from queue") {
		t.Fatal("Down did not reach Remove from queue")
	}
	tt.Key(0, ui.KeyEnter)
	if a.queue.len() != 2 || a.queue.at(1).VideoID != "c" {
		t.Fatal("keyboard did not remove only Track b")
	}
	tt.Key(0, ui.KeyEnd)
	tt.Key(0, ui.KeyEnter)
	if a.current.Peek().VideoID != "c" {
		t.Fatal("Enter did not play the selected queue track")
	}
}

func TestKeyboardVolumeIsSaved(t *testing.T) {
	const width = 1280
	a := newTestApp(t)
	a.current.Set(tracks("a")[0])
	a.setVolume(37)
	a.saver.Path = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(t, a.view, width, 700)
	tt.Frame()
	tabTo(t, tt, "Volume")
	tt.Key(0, ui.KeyLeft)
	a.saver.Wait()
	if a.volume != 36 || settings.Load(a.saver.Path).Volume != 36 {
		t.Fatalf("width %d: keyboard volume was not applied and saved", width)
	}
	tt.Key(0, ui.KeyTab)
	if tt.Focused("Volume") {
		t.Fatalf("width %d: Tab could not leave Volume", width)
	}
}

func TestKeyboardOpensTheCoverMenu(t *testing.T) {
	a := newTestApp(t)
	a.router.Push("/album/MPREb_test")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	tabTo(t, tt, "More options for Deep Focus")
	tt.Key(0, ui.KeyEnter)
	if !a.menu.open.Peek() || !tt.Focused("Start radio") {
		t.Fatal("Enter on the cover did not open its menu")
	}
}

func TestSpacePlaysAndPausesAfterAClick(t *testing.T) {
	a, _ := playbackApp(t)
	a.router.Push("/album/MPREb_test")
	tt := newTester(t, a.view, 1000, 4000)
	tt.Frame()
	if err := tt.Click("Album Track One"); err != nil {
		t.Fatal(err)
	}
	untilPlaying(t, a, tt)

	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !a.player.Paused() {
		t.Fatal("Space pressed the row the click focused instead of pausing")
	}
	tt.Key(0, ui.KeySpace)
	untilPlaying(t, a, tt)

	if err := tt.Click("Repeat"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	repeated := a.repeat.Peek()
	tt.Key(0, ui.KeyEnter)
	answerSearch(t, a, tt)
	if a.repeat.Peek() == repeated {
		t.Fatal("Enter no longer presses the control the click focused")
	}

	a.router.Push("/settings")
	tt.Frame()
	if err := tt.Click("Equaliser on"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.EQOn {
		t.Fatal("clicking the equaliser switch did not turn it on")
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !a.player.Paused() || !a.settings.EQOn {
		t.Fatal("Space did not pause playback without toggling the focused switch")
	}
	tt.Key(0, ui.KeySpace)
	untilPlaying(t, a, tt)
	if !a.settings.EQOn {
		t.Fatal("Space toggled the focused switch while resuming playback")
	}

	a.router.Push("/search")
	tt.Frame()
	if err := tt.Click(searchPlaceholder); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	tt.Type(" ")
	tt.Frame()
	if a.search.query.Peek() != " " || a.player.Paused() {
		t.Fatal("Space was not typed into the search field or affected playback")
	}
}

func untilPlaying(t *testing.T, a *app, tt *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !a.player.Playing() && time.Now().Before(deadline) {
		a.update(a.poll)
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if !a.player.Playing() {
		t.Fatal("the track did not start")
	}
}

func typeInSearch(t *testing.T, a *app, query string) *ui.Tester {
	t.Helper()
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	if err := tt.Click(searchPlaceholder); err != nil {
		t.Fatal(err)
	}
	tt.Type(query)
	answerSuggestions(t, a, tt)
	return tt
}

func pressKeys(tt *ui.Tester, keys ...ui.Key) {
	for _, key := range keys {
		tt.Key(0, key)
	}
}

func wantSearched(t *testing.T, a *app, query string) {
	t.Helper()
	if n := searches.Load(); n != 1 || a.search.submitted != query || a.search.query.Peek() != query {
		t.Fatalf("searched %d times for %q, the field reads %q; want one search for %q", n, a.search.submitted, a.search.query.Peek(), query)
	}
	if a.current.Peek().VideoID != "" {
		t.Errorf("a search played %q", a.current.Peek().VideoID)
	}
}

func TestArrowKeysChooseASearchSuggestion(t *testing.T) {
	down, up := ui.KeyDown, ui.KeyUp
	for _, tc := range []struct {
		name   string
		keys   []ui.Key
		search string
		path   string
		video  string
	}{
		{name: "down picks the first query", keys: []ui.Key{down}, search: "Yorushika"},
		{name: "down walks the queries in order", keys: []ui.Key{down, down}, search: "Yorushika songs"},
		{name: "down crosses the separator to the items", keys: []ui.Key{down, down, down}, path: "/artist/UCyorushika"},
		{name: "up picks the last item", keys: []ui.Key{up}, video: "vid-suggest"},
		{name: "up walks back", keys: []ui.Key{up, up}, path: "/artist/UCyorushika"},
		{name: "up from the first query returns to the text", keys: []ui.Key{down, up}, search: "yor"},
		{name: "down past the last item returns to the text", keys: []ui.Key{down, down, down, down, down}, search: "yor"},
		{name: "down from the text starts over", keys: []ui.Key{up, down, down}, search: "Yorushika"},
		{name: "no arrow searches the text", search: "yor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestApp(t)
			a.router.Push("/explore")
			searches.Store(0)
			tt := typeInSearch(t, a, "yor")
			if !tt.HasText("Yorushika songs") || !tt.HasText("Suggested Song") {
				t.Fatalf("the panel is missing: %q", tt.Texts())
			}
			pressKeys(tt, tc.keys...)
			if !tt.Focused(searchPlaceholder) || a.search.query.Peek() != "yor" || searches.Load() != 0 {
				t.Fatalf("the arrows moved the focus, edited the text or searched: field %q, %d searches", a.search.query.Peek(), searches.Load())
			}
			tt.Key(0, ui.KeyEnter)
			answerSearch(t, a, tt)
			switch {
			case tc.search != "":
				wantSearched(t, a, tc.search)
				if r, _ := a.route(); r.id != routeSearch {
					t.Errorf("the search left the app on %q", a.path())
				}
			case tc.path != "":
				if !strings.HasPrefix(a.path(), tc.path) || searches.Load() != 0 {
					t.Errorf("Enter opened %q with %d searches, want %q", a.path(), searches.Load(), tc.path)
				}
			case tc.video != "":
				if a.current.Peek().VideoID != tc.video || searches.Load() != 0 {
					t.Errorf("Enter played %q with %d searches, want %q", a.current.Peek().VideoID, searches.Load(), tc.video)
				}
			}
			if tc.search == "" && a.search.suggestOpen.Peek() {
				t.Error("the panel stayed open after an item was chosen")
			}
		})
	}
}

func TestSearchSuggestionKeysLeaveTheFieldItsKeys(t *testing.T) {
	t.Run("escape closes the panel and keeps the text", func(t *testing.T) {
		a := newTestApp(t)
		searches.Store(0)
		tt := typeInSearch(t, a, "yor")
		pressKeys(tt, ui.KeyDown, ui.KeyEscape)
		if a.search.suggestOpen.Peek() || tt.HasText("Yorushika songs") || a.search.query.Peek() != "yor" || !tt.Focused(searchPlaceholder) {
			t.Fatalf("Escape left the panel open %v, the field %q, focused %v", a.search.suggestOpen.Peek(), a.search.query.Peek(), tt.Focused(searchPlaceholder))
		}
		pressKeys(tt, ui.KeyDown, ui.KeyEnter)
		answerSearch(t, a, tt)
		wantSearched(t, a, "yor")
	})
	t.Run("typing forgets the highlight", func(t *testing.T) {
		a := newTestApp(t)
		searches.Store(0)
		tt := typeInSearch(t, a, "yor")
		pressKeys(tt, ui.KeyDown, ui.KeyDown)
		tt.Type("u")
		answerSuggestions(t, a, tt)
		if !tt.HasText("Yorushika songs") {
			t.Fatalf("the new answer is missing: %q", tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		answerSearch(t, a, tt)
		wantSearched(t, a, "yoru")
	})
	t.Run("home and end still move the caret", func(t *testing.T) {
		a := newTestApp(t)
		searches.Store(0)
		tt := typeInSearch(t, a, "yor")
		pressKeys(tt, ui.KeyDown, ui.KeyHome)
		tt.Type("x")
		pressKeys(tt, ui.KeyEnd, ui.KeyLeft)
		tt.Type("y")
		tt.Frame()
		if a.search.query.Peek() != "xyoyr" {
			t.Fatalf("the field reads %q, want %q", a.search.query.Peek(), "xyoyr")
		}
		tt.Key(0, ui.KeyEnter)
		answerSearch(t, a, tt)
		wantSearched(t, a, "xyoyr")
	})
	t.Run("modified arrows leave the highlight", func(t *testing.T) {
		a := newTestApp(t)
		searches.Store(0)
		tt := typeInSearch(t, a, "yor")
		for _, mods := range []ui.Modifiers{ui.Shift, ui.Ctrl, ui.Alt} {
			tt.Key(mods, ui.KeyDown)
			tt.Key(mods, ui.KeyUp)
			tt.Key(mods, ui.KeyDown)
		}
		tt.Key(0, ui.KeyEnter)
		answerSearch(t, a, tt)
		wantSearched(t, a, "yor")
	})
	t.Run("the arrows act only in the field", func(t *testing.T) {
		a := newTestApp(t)
		searches.Store(0)
		tt := typeInSearch(t, a, "yor")
		tt.Key(0, ui.KeyTab)
		if tt.Focused(searchPlaceholder) {
			t.Fatal("Tab kept the focus in the field")
		}
		pressKeys(tt, ui.KeyDown, ui.KeyDown)
		tt.Key(ui.Shift, ui.KeyTab)
		if !tt.Focused(searchPlaceholder) {
			t.Fatal("Shift+Tab did not return to the field")
		}
		tt.Key(0, ui.KeyEnter)
		answerSearch(t, a, tt)
		wantSearched(t, a, "yor")
	})
	t.Run("a click still chooses what it is on", func(t *testing.T) {
		a := newTestApp(t)
		searches.Store(0)
		tt := typeInSearch(t, a, "yor")
		pressKeys(tt, ui.KeyDown)
		if err := tt.Click("Yorushika songs"); err != nil {
			t.Fatal(err)
		}
		answerSearch(t, a, tt)
		wantSearched(t, a, "Yorushika songs")
	})
	t.Run("a hidden item is skipped", func(t *testing.T) {
		a := newTestApp(t)
		a.settings.ExcludeAIGenerated = true
		a.rememberAIDisclosure("vid-suggest", youtube.AIAlteredOrGenerated)
		searches.Store(0)
		tt := typeInSearch(t, a, "yor")
		if tt.HasText("Suggested Song") || !tt.HasText("16M monthly audience") {
			t.Fatalf("the panel shows the hidden song, or not the artist: %q", tt.Texts())
		}
		pressKeys(tt, ui.KeyUp, ui.KeyEnter)
		tt.Frame()
		if !strings.HasPrefix(a.path(), "/artist/UCyorushika") || a.current.Peek().VideoID != "" {
			t.Fatalf("Up and Enter opened %q and played %q, want the artist", a.path(), a.current.Peek().VideoID)
		}
	})
	t.Run("no suggestions", func(t *testing.T) {
		s := &switchable{mode: "empty"}
		a := stateApp(t, s, false)
		tt := typeInSearch(t, a, "yor")
		pressKeys(tt, ui.KeyDown, ui.KeyUp, ui.KeyDown)
		if a.search.query.Peek() != "yor" || !tt.Focused(searchPlaceholder) {
			t.Fatalf("the arrows changed the field to %q", a.search.query.Peek())
		}
		tt.Key(0, ui.KeyEnter)
		answerSearch(t, a, tt)
		if a.search.submitted != "yor" {
			t.Fatalf("Enter searched %q, want the text typed", a.search.submitted)
		}
	})
}

func TestCommandPaletteRunsActionsAndShowsTheBoundKey(t *testing.T) {
	a := newTestApp(t)
	a.settings.Shortcuts = map[string]string{"explore": "Shift+Cmd+Y"}
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()

	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Frame()
	if !a.palette.Open.Peek() || !tt.HasText("Previous track") {
		t.Fatalf("the palette did not list the actions: %q", tt.Texts())
	}
	if tt.HasText("Command palette") {
		t.Errorf("the palette lists commands that do nothing here: %q", tt.Texts())
	}
	tt.Type("expl")
	tt.Frame()
	if !tt.HasText(keymap.Binding{Cmd: true, Mods: ui.Shift, Key: ui.KeyY}.Label(keymap.OS())) || tt.HasText("Previous track") {
		t.Fatalf("the search did not narrow to Explore with its own key: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	answerSearch(t, a, tt)
	if a.palette.Open.Peek() || a.router.Path() != "/explore" {
		t.Fatalf("Enter did not run Explore: open=%v path=%s", a.palette.Open.Peek(), a.router.Path())
	}
}
