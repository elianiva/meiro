package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"pgregory.net/rapid"

	"github.com/elianiva/meiro/internal/keymap"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/youtube"
)

func shortcutTester(rt *rapid.T, r *mcpRapidTB, a *app, w, h float32) *ui.Tester {
	tt := ui.NewTester(a.view, w, h)
	r.Cleanup(func() {
		a.player.Stop()
		if u := tt.Untracked(); len(u) > 0 {
			rt.Errorf("signals read outside a binding: %v", u)
		}
		if s := tt.StaticEffects(); len(s) > 0 {
			rt.Errorf("effects that read no signal: %v", s)
		}
		for _, w := range tt.OwnedWrites() {
			if w = "/" + w; !strings.HasSuffix(w, "/playerbar.go:23") && !strings.HasSuffix(w, "/ui/command/command.go:223") {
				rt.Errorf("signals written in a body, effect, memo or binding: %s", w)
			}
		}
	})
	return tt
}

func tabTo(t rapid.TB, tt *ui.Tester, label string) {
	t.Helper()
	for range 160 {
		if tt.Focused(label) {
			return
		}
		tt.Key(0, ui.KeyTab)
	}
	t.Fatalf("Tab never reached %q", label)
}

func pressKeys(tt *ui.Tester, keys ...ui.Key) {
	for _, key := range keys {
		tt.Key(0, key)
	}
}

func TestDefaultShortcutsNavigate(t *testing.T) {
	routes := []struct {
		mods ui.Modifiers
		key  ui.Key
		path string
	}{{ui.Cmd, ui.KeyComma, "/settings"}, {ui.Cmd, ui.Key3, "/library"}, {ui.Cmd, ui.Key2, "/explore"}, {ui.Cmd, ui.KeyF, "/search"}, {ui.Cmd, ui.KeyK, "/search"}, {ui.Cmd, ui.Key1, "/home"}}
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		k := rapid.SampledFrom(routes).Draw(rt, "shortcut")
		a := r.newApp()
		tt := shortcutTester(rt, r, a, 1000, 700)
		tt.Frame()
		tt.Key(k.mods, k.key)
		tt.Frame()
		mcpRequire(rt, a.router.Path() == k.path, "%v+%v opened %s, want %s", k.mods, k.key, a.router.Path(), k.path)
	})
}

func TestVolumeShortcutsClamp(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		start := rapid.IntRange(0, 100).Draw(rt, "start")
		steps := rapid.SliceOfN(rapid.SampledFrom([]ui.Key{ui.KeyI, ui.KeyO}), 0, 12).Draw(rt, "steps")
		a := r.newApp()
		a.setVolume(float64(start))
		tt := shortcutTester(rt, r, a, 1000, 700)
		tt.Frame()
		want := start
		for _, key := range steps {
			tt.Key(ui.Cmd|ui.Shift, key)
			if key == ui.KeyI {
				want = min(want+5, 100)
			} else {
				want = max(want-5, 0)
			}
		}
		mcpRequire(rt, a.volume == float64(want), "volume from %d after %v = %v, want %d", start, steps, a.volume, want)
	})
}

func TestRecordingShortcutBindsAndCancels(t *testing.T) {
	free := []ui.Key{ui.KeyA, ui.KeyQ, ui.KeyT, ui.KeyU, ui.KeyV, ui.KeyW, ui.KeyX, ui.KeyY, ui.KeyZ}
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		a := r.newApp()
		a.router.Push("/settings")
		tt := shortcutTester(rt, r, a, 1000, 5400)
		tt.Frame()
		label := keymap.Binding{Cmd: true, Key: ui.KeyK}.Label(keymap.OS()) + " / " + keymap.Binding{Cmd: true, Key: ui.KeyF}.Label(keymap.OS())
		mcpRequire(rt, tt.Click(label) == nil, "record button missing")
		tt.Frame()
		mcpRequire(rt, a.keyboard.recording == keymap.Search && tt.HasText("Press the new keys…"), "not recording: %q", tt.Texts())
		if rapid.Bool().Draw(rt, "cancel") {
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			mcpRequire(rt, a.keyboard.recording == "" && len(a.settings.Shortcuts) == 0, "recording %q, shortcuts %v", a.keyboard.recording, a.settings.Shortcuts)
			tt.Key(ui.Cmd, ui.KeyK)
			tt.Frame()
			mcpRequire(rt, a.router.Path() == "/search", "Escape changed the old shortcut: %s", a.router.Path())
			return
		}
		taken := keymap.Binding{Cmd: true, Key: ui.KeyComma}
		tt.Key(taken.Modifiers(), taken.Key)
		tt.Frame()
		mcpRequire(rt, a.keyboard.recording == keymap.Search && a.router.Path() == "/settings" && len(a.settings.Shortcuts) == 0 && tt.HasText(taken.Label(keymap.OS())+" is already Settings."), "a taken key was accepted: %+v %q", a.settings.Shortcuts, tt.Texts())
		mods := rapid.SampledFrom([]ui.Modifiers{ui.Cmd, ui.Cmd | ui.Shift, ui.Cmd | ui.Alt}).Draw(rt, "mods")
		key := rapid.SampledFrom(free).Draw(rt, "key")
		tt.Key(mods, key)
		tt.Frame()
		want := keymap.Binding{Cmd: mods&ui.Cmd != 0, Mods: mods &^ ui.Cmd, Key: key}
		mcpRequire(rt, a.keyboard.recording == "" && a.settings.Shortcuts["search"] == want.String(), "not kept: %q %v", a.keyboard.recording, a.settings.Shortcuts)
		tt.Key(ui.Cmd, ui.KeyK)
		tt.Frame()
		mcpRequire(rt, a.router.Path() == "/settings", "old key still searches: %s", a.router.Path())
		tt.Key(mods, key)
		tt.Frame()
		mcpRequire(rt, a.router.Path() == "/search", "new key opened %s", a.router.Path())
		a.router.Push("/settings")
		tt.Frame()
		mcpRequire(rt, tt.Click("Reset all") == nil, "Reset all missing")
		tt.Frame()
		mcpRequire(rt, len(a.settings.Shortcuts) == 0, "not reset: %v", a.settings.Shortcuts)
		tt.Key(ui.Cmd, ui.KeyK)
		tt.Frame()
		mcpRequire(rt, a.router.Path() == "/search", "Reset all did not restore default: %s", a.router.Path())
	})
}

func TestHoldingModifierShowsKeyHints(t *testing.T) {
	hints := []string{"A", "B", "C", "D", "G", "H", "N", "Q", "T", "U", "V", "W", "X", "Y", "Z"}
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		mods := rapid.SampledFrom([]ui.Modifiers{ui.Ctrl, ui.Super}).Draw(rt, "mods")
		i := rapid.IntRange(0, len(hints)-1).Draw(rt, "first")
		j := rapid.IntRange(0, len(hints)-2).Draw(rt, "second")
		if j >= i {
			j++
		}
		h1, h2 := hints[i], hints[j]
		a := r.newApp()
		a.settings.Shortcuts = map[string]string{"settings": "Shift+Cmd+" + h1, "next": "Cmd+" + h2}
		a.keyboard.hintDelay = 0
		a.current.Set(tracks("a")[0])
		tt := shortcutTester(rt, r, a, 1000, 700)
		tt.Frame()
		mcpRequire(rt, !slices.Contains(tt.Texts(), h1) && !slices.Contains(tt.Texts(), h2), "keys show with no key held")
		tt.HoldModifiers(mods)
		tt.Frame()
		mcpRequire(rt, !slices.Contains(tt.Texts(), "Space"), "overlay advertises Space")
		for _, hint := range []string{h1, "1", "2", "3", h2, "R"} {
			mcpRequire(rt, slices.Contains(tt.Texts(), hint), "holding %v: no %q over its control: %q", mods, hint, tt.Texts())
		}
	})
}

func TestKeyboardMenusKeepFocusAndRunActions(t *testing.T) {
	items := []struct{ path, title, first, last, link string }{
		{"/album/MPREb_test", "Album Track One", "Play next", "Copy", "https://music.youtube.com/watch?v=vid-3"},
		{"/home", "Deep Focus", "Open album", "Copy link", "https://music.youtube.com/browse/MPREb_test"},
	}
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		item := rapid.SampledFrom(items).Draw(rt, "item")
		a := r.newApp()
		a.router.Push(item.path)
		tt := shortcutTester(rt, r, a, 1000, 700)
		tt.Frame()
		tabTo(rt, tt, item.title)
		tt.Key(0, ui.KeyTab)
		menu := "More options for " + item.title
		mcpRequire(rt, tt.Focused(menu), "Tab lost the menu button")
		tt.Key(ui.Shift, ui.KeyTab)
		mcpRequire(rt, tt.Focused(item.title), "Shift+Tab lost the item")
		pressKeys(tt, ui.KeyTab, ui.KeyEnter)
		mcpRequire(rt, tt.Focused(item.first), "menu did not focus its first action")
		tt.Key(ui.Cmd, ui.KeyComma)
		mcpRequire(rt, a.router.Path() == item.path, "background shortcut ran while menu open")
		tt.Key(0, ui.KeyEnd)
		mcpRequire(rt, tt.Focused(item.last), "End did not focus last menu action")
		tt.Key(0, ui.KeyEnter)
		if item.last == "Copy" {
			mcpRequire(rt, tt.Click("Copy link") == nil, "Copy link missing")
		}
		mcpRequire(rt, !a.menu.open.Peek() && tt.Clipboard() == item.link && tt.Focused(menu), "copy: %q, open %v, focus %v", tt.Clipboard(), a.menu.open.Peek(), tt.Focused(menu))
		tt.Key(ui.Shift, ui.KeyTab)
		tt.Key(ui.Shift, ui.KeyF10)
		mcpRequire(rt, tt.Focused(item.first), "Shift+F10 did not open menu")
		tt.Key(0, ui.KeyEscape)
		mcpRequire(rt, !a.menu.open.Peek() && tt.Focused(item.title), "Escape did not return to item")
		if item.path == "/home" {
			pressKeys(tt, ui.KeyTab, ui.KeyTab)
			mcpRequire(rt, tt.Focused("Play Deep Focus"), "Tab did not reach card play button")
			tt.Key(0, ui.KeyEnter)
			mcpRequire(rt, a.current.Peek().VideoID == "vid-3" && a.router.Path() == "/home", "Enter did not play album from card")
		}
	})
}

func TestKeyboardPlayerTabsAndQueue(t *testing.T) {
	tabs := []struct {
		key   ui.Key
		tab   panelTab
		label string
	}{{ui.KeyRight, tabLyrics, "Lyrics"}, {ui.KeyEnd, tabRelated, "Related"}, {ui.KeyHome, tabQueue, "Up next"}}
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		step := rapid.SampledFrom(tabs).Draw(rt, "tab")
		a, _ := r.playback()
		a.current.Set(tracks("a")[0])
		a.queue.replace(a.current.Peek(), tracks("a", "b", "c"), 0, "Keyboard test")
		tt := shortcutTester(rt, r, a, 1280, 800)
		tt.Frame()
		tabTo(rt, tt, "Up next")
		tt.Key(0, ui.KeyEnter)
		tt.Advance(time.Second)
		tabTo(rt, tt, "Up next")
		tt.Key(0, step.key)
		mcpRequire(rt, a.nowPlaying.tab.Peek() == step.tab && tt.Focused(step.label), "%v did not select and focus %s", step.key, step.label)
		tt.Key(0, ui.KeyHome)
		tabTo(rt, tt, "Track a")
		pressKeys(tt, ui.KeyHome, ui.KeyDown)
		tt.Key(ui.Shift, ui.KeyF10)
		mcpRequire(rt, tt.Focused("Play next"), "queue track menu did not take focus")
		pressKeys(tt, ui.KeyDown, ui.KeyDown, ui.KeyDown)
		mcpRequire(rt, tt.Focused("Remove from queue"), "Down did not reach Remove from queue")
		tt.Key(0, ui.KeyEnter)
		mcpRequire(rt, a.queue.len() == 2 && a.queue.at(1).VideoID == "c", "keyboard did not remove only Track b")
		pressKeys(tt, ui.KeyEnd, ui.KeyEnter)
		mcpRequire(rt, a.current.Peek().VideoID == "c", "Enter did not play selected queue track")
	})
}

func TestKeyboardVolumeIsSaved(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		start := rapid.IntRange(0, 100).Draw(rt, "start")
		steps := rapid.SliceOfN(rapid.SampledFrom([]ui.Key{ui.KeyLeft, ui.KeyRight}), 1, 4).Draw(rt, "steps")
		a := r.newApp()
		a.current.Set(tracks("a")[0])
		path := r.TempDir() + "/settings.json"
		a.saver.Path = path
		a.setVolume(float64(start))
		a.saveSettings()
		a.saver.Wait()
		tt := shortcutTester(rt, r, a, 1280, 700)
		tt.Frame()
		tabTo(rt, tt, "Volume")
		want := start
		for _, key := range steps {
			tt.Key(0, key)
			if key == ui.KeyLeft {
				want = max(want-1, 0)
			} else {
				want = min(want+1, 100)
			}
		}
		a.saver.Wait()
		mcpRequire(rt, a.volume == float64(want) && settings.Load(path).Volume == float64(want), "volume %v, saved %v, want %d", a.volume, settings.Load(path).Volume, want)
		tt.Key(0, ui.KeyTab)
		mcpRequire(rt, !tt.Focused("Volume"), "Tab could not leave Volume")
	})
}

func TestSpaceTogglesPlaybackAfterClick(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		scenario := rapid.SampledFrom([]int{1, 2}).Draw(rt, "scenario")
		a, _ := r.playback()
		tt := shortcutTester(rt, r, a, 1000, 4000)
		untilPlaying := func() {
			deadline := time.Now().Add(5 * time.Second)
			for !a.player.Playing() && time.Now().Before(deadline) {
				a.update(a.poll)
				tt.Frame()
				time.Sleep(10 * time.Millisecond)
			}
			mcpRequire(rt, a.player.Playing(), "the track did not start")
		}
		a.play(tracks("a")[0], tracks("a"))
		untilPlaying()
		switch scenario {
		case 1:
			a.router.Push("/album/MPREb_test")
			tt.Frame()
			mcpRequire(rt, tt.Click("Repeat") == nil, "Repeat missing")
			tt.Frame()
			repeated := a.repeat.Peek()
			tt.Key(0, ui.KeySpace)
			tt.Frame()
			mcpRequire(rt, a.player.Paused() && a.repeat.Peek() == repeated, "Space toggled focused control instead of pausing")
			tt.Key(0, ui.KeySpace)
			untilPlaying()
			mcpRequire(rt, a.repeat.Peek() == repeated, "Space toggled focused control while resuming")
			tt.Key(0, ui.KeyEnter)
			answerSearch(r, a, tt)
			mcpRequire(rt, a.repeat.Peek() != repeated, "Enter no longer presses click-focused control")
		case 2:
			a.router.Push("/settings")
			tt.Frame()
			mcpRequire(rt, tt.Click("Equaliser on") == nil, "Equaliser switch missing")
			tt.Frame()
			mcpRequire(rt, a.settings.EQOn, "clicking switch did not turn EQ on")
			tt.Key(0, ui.KeySpace)
			tt.Frame()
			mcpRequire(rt, a.player.Paused() && a.settings.EQOn, "Space toggled focused switch while pausing")
			tt.Key(0, ui.KeySpace)
			untilPlaying()
			mcpRequire(rt, a.settings.EQOn, "Space toggled focused switch while resuming")
		}
	})
}

func suggestionTester(rt *rapid.T, r *mcpRapidTB, a *app, query string) *ui.Tester {
	tt := shortcutTester(rt, r, a, 1000, 700)
	tt.Frame()
	mcpRequire(rt, tt.Click(searchPlaceholder) == nil, "search field missing")
	tt.Type(query)
	answerSuggestions(r, a, tt)
	return tt
}

func requireSearched(rt *rapid.T, a *app, query string) {
	mcpRequire(rt, searches.Load() == 1 && a.search.submitted == query && a.search.query.Peek() == query && a.current.Peek().VideoID == "", "searched %d times for %q, field %q; want one search for %q", searches.Load(), a.search.submitted, a.search.query.Peek(), query)
}

func TestArrowKeysChooseASuggestion(t *testing.T) {
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		scenario := rapid.SampledFrom([]int{0, 1, 2, 3, 6, 7, 8}).Draw(rt, "case")
		searches.Store(0)
		if scenario == 8 {
			a := r.newApp()
			a.router.Push("/search")
			tt := shortcutTester(rt, r, a, 1000, 700)
			tt.Frame()
			tt.Key(ui.Cmd, ui.KeyK)
			tt.Type("yor")
			answerSuggestions(r, a, tt)
			tabTo(rt, tt, "Suggested Song")
			tt.Key(ui.Shift, ui.KeyF10)
			mcpRequire(rt, tt.Focused("Play next"), "suggestion menu did not take focus")
			tt.Key(0, ui.KeyEscape)
			mcpRequire(rt, !a.menu.open.Peek() && tt.Focused("Suggested Song") && a.search.suggestOpen.Peek(), "Escape did not return to suggestion")
			return
		}
		a := r.newApp()
		if scenario == 0 {
			a.router.Push("/explore")
		}
		if scenario == 7 {
			sw := &switchable{mode: "empty"}
			makeClient := func(auth *youtube.CookieAuth) *youtube.Client {
				return youtube.NewClient(youtube.Options{APIKey: "test", HTTPClient: &http.Client{Transport: sw}, CookieAuth: auth})
			}
			a.account.newClient, a.account.public = makeClient, makeClient(nil)
		}
		if scenario == 6 {
			a.settings.ExcludeAIGenerated = true
			a.rememberAIDisclosure("vid-suggest", youtube.AIAlteredOrGenerated)
		}
		tt := suggestionTester(rt, r, a, "yor")
		submit := func(query string) {
			tt.Key(0, ui.KeyEnter)
			answerSearch(r, a, tt)
			requireSearched(rt, a, query)
		}
		switch scenario {
		case 0:
			keys := rapid.SliceOfN(rapid.SampledFrom([]ui.Key{ui.KeyDown, ui.KeyUp}), 0, 6).Draw(rt, "keys")
			mcpRequire(rt, tt.HasText("Yorushika songs") && tt.HasText("Suggested Song"), "panel missing: %q", tt.Texts())
			slot := 0
			for _, key := range keys {
				tt.Key(0, key)
				if key == ui.KeyDown {
					slot = (slot + 1) % 5
				} else {
					slot = (slot + 4) % 5
				}
			}
			mcpRequire(rt, tt.Focused(searchPlaceholder) && a.search.query.Peek() == "yor" && searches.Load() == 0, "arrows moved focus, edited text or searched")
			tt.Key(0, ui.KeyEnter)
			answerSearch(r, a, tt)
			switch {
			case slot < 3:
				requireSearched(rt, a, []string{"yor", "Yorushika", "Yorushika songs"}[slot])
			case slot == 3:
				mcpRequire(rt, strings.HasPrefix(a.path(), "/artist/UCyorushika") && searches.Load() == 0, "Enter opened %q", a.path())
			default:
				mcpRequire(rt, a.current.Peek().VideoID == "vid-suggest" && searches.Load() == 0, "Enter played %q", a.current.Peek().VideoID)
			}
			mcpRequire(rt, slot < 3 || !a.search.suggestOpen.Peek(), "panel stayed open after item chosen")
		case 1:
			pressKeys(tt, ui.KeyDown, ui.KeyEscape)
			mcpRequire(rt, !a.search.suggestOpen.Peek() && !tt.HasText("Yorushika songs") && a.search.query.Peek() == "yor" && tt.Focused(searchPlaceholder), "Escape left panel %v, field %q", a.search.suggestOpen.Peek(), a.search.query.Peek())
			tt.Key(0, ui.KeyDown)
			submit("yor")
		case 2:
			pressKeys(tt, ui.KeyDown, ui.KeyDown)
			tt.Type("u")
			answerSuggestions(r, a, tt)
			mcpRequire(rt, tt.HasText("Yorushika songs"), "new answer missing: %q", tt.Texts())
			submit("yoru")
		case 3:
			pressKeys(tt, ui.KeyDown, ui.KeyHome)
			tt.Type("x")
			pressKeys(tt, ui.KeyEnd, ui.KeyLeft)
			tt.Type("y")
			tt.Frame()
			mcpRequire(rt, a.search.query.Peek() == "xyoyr", "field reads %q, want xyoyr", a.search.query.Peek())
			submit("xyoyr")
		case 6:
			mcpRequire(rt, !tt.HasText("Suggested Song") && tt.HasText("16M monthly audience"), "panel shows hidden song, or not artist: %q", tt.Texts())
			tt.Key(0, ui.KeyUp)
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			mcpRequire(rt, strings.HasPrefix(a.path(), "/artist/UCyorushika") && a.current.Peek().VideoID == "", "Up+Enter opened %q and played %q", a.path(), a.current.Peek().VideoID)
		case 7:
			pressKeys(tt, ui.KeyDown, ui.KeyUp, ui.KeyDown)
			mcpRequire(rt, a.search.query.Peek() == "yor" && tt.Focused(searchPlaceholder), "arrows changed field to %q", a.search.query.Peek())
			tt.Key(0, ui.KeyEnter)
			answerSearch(r, a, tt)
			mcpRequire(rt, a.search.submitted == "yor", "Enter searched %q, want typed text", a.search.submitted)
		}
	})
}

func TestCommandPaletteRunsActionsAndShowsBoundKey(t *testing.T) {
	actions := []struct {
		action      keymap.Action
		query, path string
	}{{keymap.Explore, "expl", "/explore"}, {keymap.Home, "home", "/home"}, {keymap.Library, "libr", "/library"}, {keymap.Settings, "sett", "/settings"}}
	free := []ui.Key{ui.KeyA, ui.KeyQ, ui.KeyT, ui.KeyU, ui.KeyV, ui.KeyW, ui.KeyX, ui.KeyY, ui.KeyZ}
	mcpCheck(t, func(rt *rapid.T, r *mcpRapidTB) {
		item := rapid.SampledFrom(actions).Draw(rt, "action")
		binding := keymap.Binding{Cmd: true, Mods: ui.Shift, Key: rapid.SampledFrom(free).Draw(rt, "key")}
		a := r.newApp()
		a.settings.Shortcuts = map[string]string{string(item.action): binding.String()}
		tt := shortcutTester(rt, r, a, 1000, 700)
		tt.Frame()
		tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
		tt.Frame()
		mcpRequire(rt, a.palette.Open.Peek() && tt.HasText("Previous track"), "palette listing wrong: %q", tt.Texts())
		tt.Type(item.query)
		tt.Frame()
		mcpRequire(rt, tt.HasText(binding.Label(keymap.OS())) && !tt.HasText("Previous track"), "search did not narrow to %s with key: %q", item.action, tt.Texts())
		tt.Key(0, ui.KeyEnter)
		answerSearch(r, a, tt)
		mcpRequire(rt, !a.palette.Open.Peek() && a.router.Path() == item.path, "Enter did not run %s: open=%v path=%s", item.action, a.palette.Open.Peek(), a.router.Path())
	})
}
