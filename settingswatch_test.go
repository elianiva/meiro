package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/keymap"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

func watchedSettings(t interface {
	Helper()
	Fatalf(string, ...any)
}, path string, s settings.Settings,
) {
	t.Helper()
	data, err := json.MarshalIndent(s, "", "  ")
	if err == nil {
		err = os.WriteFile(path, data, 0o600)
	}
	if err != nil {
		t.Fatalf("writing settings: %v", err)
	}
}

func TestSettingsWatcherNoticesChangesToWatchedFiles(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		dir := t.TempDir()
		settingsPath, colorsPath := filepath.Join(dir, "settings.json"), filepath.Join(dir, "colors.json")
		scrobbleMust(rt, os.WriteFile(settingsPath, []byte(`{}`), 0o600) == nil && os.WriteFile(colorsPath, []byte(`{}`), 0o600) == nil, "seeding the watched files")
		changed := make(chan struct{}, 10)
		watcher, err := newSettingsWatcher(dir, "settings.json", 5*time.Millisecond, func() { changed <- struct{}{} }, "colors.json")
		scrobbleMust(rt, err == nil, "watching settings: %v", err)
		stop, done := make(chan struct{}), make(chan error, 1)
		go func() { done <- watcher.run(stop) }()
		rt.Cleanup(func() { close(stop); err := <-done; scrobbleMust(t, err == nil, "watching settings: %v", err) })
		switch action := rapid.SampledFrom([]string{"atomic", "other", "remove"}).Draw(rt, "action"); action {
		case "atomic":
			tmp := filepath.Join(dir, "settings.json.tmp")
			seed := "#" + rapid.StringMatching(`[0-9a-f]{6}`).Draw(rt, "seed")
			scrobbleMust(rt, os.WriteFile(tmp, []byte(`{"seed":"`+seed+`"}`), 0o600) == nil && os.Rename(tmp, settingsPath) == nil, "atomic write")
			select {
			case <-changed:
			case <-time.After(2 * time.Second):
				rt.Fatal("the watcher did not notice the atomic settings write")
			}
		case "other":
			name := "other-" + rapid.StringMatching(`[a-z]{3,8}`).Draw(rt, "name") + ".json"
			scrobbleMust(rt, os.WriteFile(filepath.Join(dir, name), []byte(`{}`), 0o600) == nil, "writing %s", name)
			select {
			case <-changed:
				rt.Fatalf("%s triggered the settings watcher", name)
			case <-time.After(30 * time.Millisecond):
			}
		case "remove":
			scrobbleMust(rt, os.Remove(colorsPath) == nil, "removing colors.json")
			select {
			case <-changed:
			case <-time.After(2 * time.Second):
				rt.Fatal("the watcher did not notice colors.json go")
			}
		}
	})
}

func TestSettingsFileChangesWaitForAWholeFile(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		a := newTestApp(t)
		a.saver.Path = path
		a.settings = settings.Defaults()
		a.settings.Seed = "#6750a4"
		watchedSettings(rt, path, a.settings)
		a.settingsSeen, _ = os.ReadFile(path)
		next := a.settings
		seed := "#" + rapid.StringMatching(`[0-9a-f]{6}`).Draw(rt, "seed")
		if seed == "#6750a4" {
			seed = "#d81b78"
		}
		next.Seed = seed
		data, _ := json.MarshalIndent(next, "", "  ")
		cut := rapid.IntRange(1, len(data)-1).Draw(rt, "cut")
		scrobbleMust(rt, os.WriteFile(path, data[:cut], 0o600) == nil, "writing a partial file")
		a.checkSettings()
		scrobbleMust(rt, a.settings.Seed == "#6750a4", "a half-written file changed the settings: %q", a.settings.Seed)
		watchedSettings(rt, path, next)
		a.checkSettings()
		scrobbleMust(rt, a.settings.Seed == seed, "the whole file did not apply: %q, want %q", a.settings.Seed, seed)
	})
}

func TestSettingsFileChangesLeaveAPendingAppWriteAlone(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		a := newTestApp(t)
		a.saver.Path = path
		a.settings = settings.Defaults()
		watchedSettings(rt, path, a.settings)
		a.settingsSeen, _ = os.ReadFile(path)
		kept := "#" + rapid.StringMatching(`[0-9a-f]{6}`).Draw(rt, "kept")
		next := a.settings
		next.Seed = "#" + rapid.StringMatching(`[0-9a-f]{6}`).Draw(rt, "next")
		if next.Seed == kept {
			next.Seed = "#abcdef"
		}
		a.settings.Seed = kept
		a.saveSettings()
		scrobbleMust(rt, a.saver.Pending(), "the save is not pending")
		watchedSettings(rt, path, next)
		a.checkSettings()
		scrobbleMust(rt, a.settings.Seed == kept, "the file overrode a pending app write: %q", a.settings.Seed)
		a.saver.Wait()
	})
}

func TestSettingsFileChangesApplyWithoutARestart(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "settings.json")
		a := newTestApp(t)
		a.saver.Path = path
		a.settings = settings.Defaults()
		a.settings.Channel, a.settings.AccountIndex, a.settings.AccountEmail, a.settings.SignInSource, a.settings.LastFMUser = "channel-1", 2, "me@example.test", "firefox", "neo"
		cacheDir := filepath.Join(dir, "cache")
		a.settings.CacheDirectory = cacheDir
		watchedSettings(rt, path, a.settings)
		a.settingsSeen, _ = os.ReadFile(path)
		current := youtube.MusicItem{VideoID: "current", Title: "Current"}
		ai := youtube.MusicItem{VideoID: "ai", Title: "AI", AIDisclosure: youtube.AIAlteredOrGenerated}
		a.settings.AutoPlay = false
		a.queue.replace(current, []youtube.MusicItem{current, ai}, 0, "Album")
		a.current.Set(current)
		next := a.settings
		next.Seed, next.Mode = "#d81b78", rapid.SampledFrom([]string{"light", "dark"}).Draw(rt, "mode")
		next.Volume = float64(rapid.IntRange(0, 100).Draw(rt, "volume"))
		next.EQOn = rapid.Bool().Draw(rt, "eq")
		next.EQBands = []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
		next.Crossfade = true
		next.CrossfadeSeconds = rapid.IntRange(1, 12).Draw(rt, "crossfade")
		next.Shortcuts = map[string]string{"playPause": rapid.SampledFrom([]string{"Shift+Cmd+K", "Ctrl+P", "Alt+X"}).Draw(rt, "key")}
		next.ShowTray = rapid.Bool().Draw(rt, "tray")
		next.NotifyTrack = rapid.Bool().Draw(rt, "notify")
		next.WavyProgress = rapid.Bool().Draw(rt, "wavy")
		next.AutoSkipDisliked = rapid.Bool().Draw(rt, "skip")
		next.ExcludeAIGenerated = rapid.Bool().Draw(rt, "ai")
		next.Dynamic = rapid.Bool().Draw(rt, "dynamic")
		next.Matugen = rapid.Bool().Draw(rt, "matugen")
		next.Channel, next.AccountIndex, next.AccountEmail, next.SignInSource, next.LastFMUser = "channel-2", 0, "other@example.test", "chrome", "someone-else"
		next.CacheDirectory = filepath.Join(dir, "other-cache")
		watchedSettings(rt, path, next)
		a.keyMap() // the reload must drop the map made from the old shortcuts
		a.checkSettings()
		wantTray := next.ShowTray && runtime.GOOS != "darwin"
		wantNotify := next.NotifyTrack && runtime.GOOS != "darwin"
		scrobbleMust(rt, a.settings.Seed == next.Seed && a.settings.Mode == next.Mode, "theme settings did not reload: %+v", a.settings)
		scrobbleMust(rt, a.settings.Channel == "channel-1" && a.settings.AccountIndex == 2 && a.settings.AccountEmail == "me@example.test" && a.settings.SignInSource == "firefox" && a.settings.LastFMUser == "neo" && a.settings.CacheDirectory == cacheDir, "account settings changed from the file: %+v", a.settings)
		scrobbleMust(rt, a.settings.ShowTray == wantTray && a.settings.NotifyTrack == wantNotify && a.settings.WavyProgress == next.WavyProgress && a.settings.AutoSkipDisliked == next.AutoSkipDisliked && a.settings.ExcludeAIGenerated == next.ExcludeAIGenerated && a.settings.Dynamic == next.Dynamic && a.settings.Matugen == next.Matugen, "reloaded settings = %+v, want %+v", a.settings, next)
		scrobbleMust(rt, runtime.GOOS == "darwin" || a.trayEnabled() == wantTray, "tray enabled = %t, want %t", a.trayEnabled(), wantTray)
		scrobbleMust(rt, a.volume == next.Volume && math.Abs(a.player.Volume()-next.Volume/100) <= 0.001, "volume = %v / %v, want %v", a.volume, a.player.Volume(), next.Volume)
		scrobbleMust(rt, a.settings.EQOn == next.EQOn && slices.Equal(a.eqApplied[:], next.EQBands), "eq on = %t, applied bands = %v, want %t and %v", a.settings.EQOn, a.eqApplied, next.EQOn, next.EQBands)
		scrobbleMust(rt, a.player.Crossfade() == time.Duration(next.CrossfadeSeconds)*time.Second, "crossfade = %v, want %ds", a.player.Crossfade(), next.CrossfadeSeconds)
		playPause, _ := a.keyMap().Primary(keymap.PlayPause)
		wantKey, ok := keymap.Parse(next.Shortcuts["playPause"])
		scrobbleMust(rt, ok && playPause == wantKey, "play/pause is on %s, want %s", playPause, wantKey)
		present := a.queue.find("ai") >= 0
		scrobbleMust(rt, present != next.ExcludeAIGenerated && a.current.Peek().VideoID == "current", "AI-marked track present = %t, current %s", present, a.current.Peek().VideoID)
		var shown m3.Scheme
		tt := newTester(t, func() {
			a.openTheme(ui.Current(), true)
			ui.Box().Style(style.Width(10), style.Height(10), style.Background(func() style.Color { shown = a.scheme(); return shown.Primary }))
		}, 100, 100)
		tt.Frame()
		tt.Advance(time.Second)
		scrobbleMust(rt, shown.Primary == m3.New(a.settings.Theme(uiFont), next.Mode == "dark").Scheme.Primary, "primary = %v, want the new seed's", shown.Primary)
	})
}

func TestSettingsFileChangesSwitchTheMacDesktopPlayer(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS desktop player selection")
	}
	a := notchTestApp(t)
	a.saver.Path = filepath.Join(t.TempDir(), "settings.json")
	watchedSettings(t, a.saver.Path, a.settings)
	a.settingsSeen, _ = os.ReadFile(a.saver.Path)
	panel := newTester(t, a.notchView, 284, 38)
	if err := panel.Click("Open notch lyrics"); err != nil {
		t.Fatal(err)
	}
	next := a.settings
	next.ShowNotch = false
	watchedSettings(t, a.saver.Path, next)
	a.checkSettings()
	panel.Frame()
	scrobbleMust(t, a.trayEnabled() && !a.notch.expanded.Peek() && !a.notch.transitioning.Peek() && !panel.HasText("Notch panel"), "editing showNotch did not replace the expanded notch")
	next.ShowNotch = true
	watchedSettings(t, a.saver.Path, next)
	a.checkSettings()
	panel.Frame()
	scrobbleMust(t, !a.trayEnabled() && panel.HasText("Open notch lyrics") && !a.notch.expanded.Peek(), "editing showNotch did not restore the compact notch")
	scrobbleMust(t, a.current.Peek().VideoID == "a" && !a.player.Playing() && !a.settings.NotifyTrack && !a.saver.Pending(), "reloading changed playback, banners or wrote the file")
}

func TestColorsFileThemesTheWindow(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		dir := t.TempDir()
		a := newTestApp(t)
		a.saver.Path = filepath.Join(dir, "settings.json")
		a.colorsPath = filepath.Join(dir, "colors.json")
		a.settings = settings.Defaults()
		a.settings.Seed, a.settings.Mode = "#6750a4", "dark"
		watchedSettings(rt, a.saver.Path, a.settings)
		a.settingsSeen, _ = os.ReadFile(a.saver.Path)
		derived := m3.New(a.settings.Theme(uiFont), true).Scheme
		primary := "#" + rapid.StringMatching(`[0-9a-f]{6}`).Draw(rt, "primary")
		surface := "#" + rapid.StringMatching(`[0-9a-f]{6}`).Draw(rt, "surface")
		file := `{"dark": {"primary": "` + primary + `", "on_primary": "#003910", "surface": "` + surface + `"}}`
		scrobbleMust(rt, os.WriteFile(a.colorsPath, []byte(file), 0o600) == nil, "writing colors.json")
		a.checkColors()
		var shown m3.Scheme
		tt := newTester(t, func() {
			a.openTheme(ui.Current(), true)
			ui.Box().Style(style.Width(10), style.Height(10), style.Background(func() style.Color { shown = a.scheme(); return shown.Primary }))
		}, 100, 100)
		show := func(mode string) m3.Scheme {
			a.settings.Mode = mode
			a.touch(a.t.settings)
			tt.Frame()
			tt.Advance(time.Second)
			return shown
		}
		scrobbleMust(rt, show("dark").Primary == derived.Primary, "primary = %v with the source not matugen, want %v", shown.Primary, derived.Primary)
		a.settings.Matugen = true
		got := show("dark")
		scrobbleMust(rt, got.Primary == style.Hex(primary) && got.Surface == style.Hex(surface), "colours did not apply: primary %v, surface %v", got.Primary, got.Surface)
		scrobbleMust(rt, got.Secondary == derived.Secondary, "a role the file leaves out changed: %v, want %v", got.Secondary, derived.Secondary)
		scrobbleMust(rt, show("light").Primary == m3.New(a.settings.Theme(uiFont), false).Scheme.Primary, "light primary used the dark colours")
		scrobbleMust(rt, os.WriteFile(a.colorsPath, []byte(`{"dark": {"primary": "#00e`), 0o600) == nil, "writing a partial colors.json")
		a.checkColors()
		scrobbleMust(rt, show("dark").Primary == style.Hex(primary), "a half-written file changed the colours")
		scrobbleMust(rt, os.Remove(a.colorsPath) == nil, "removing colors.json")
		a.checkColors()
		scrobbleMust(rt, show("dark").Primary == derived.Primary, "primary = %v after the file went, want %v", shown.Primary, derived.Primary)
	})
}

func TestColourSourceSwitchesBetweenFixedArtworkAndMatugen(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		a := newTestApp(t)
		a.router.Push("/settings")
		tt := newTester(t, a.view, 1000, 1400)
		tt.Frame()
		scrobbleMust(rt, tt.HasText("Violet") && tt.HasText("Palette"), "the fixed source did not show the colour and palette pickers")
		var dynamic, matugen bool
		for _, click := range rapid.SliceOfN(rapid.SampledFrom([]string{"Matugen", "Artwork", "Fixed"}), 1, 8).Draw(rt, "clicks") {
			scrobbleMust(rt, tt.Click(click) == nil, "clicking %q", click)
			tt.Frame()
			dynamic, matugen = click == "Artwork", click == "Matugen"
			scrobbleMust(rt, a.settings.Dynamic == dynamic && a.settings.Matugen == matugen, "after %q: dynamic=%v matugen=%v", click, a.settings.Dynamic, a.settings.Matugen)
			scrobbleMust(rt, tt.HasText("Palette") != matugen && tt.HasText("Violet") != (dynamic || matugen), "after %q: pickers shown = %t, %t", click, tt.HasText("Palette"), tt.HasText("Violet"))
		}
	})
}

func TestSystemModeFollowsTheSystemAppearance(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		a := newTestApp(t)
		a.settings.Seed, a.settings.Mode = "#6750a4", "system"
		var shown m3.Scheme
		tt := newTester(t, func() {
			a.openTheme(ui.Current(), true)
			ui.Box().Style(style.Width(10), style.Height(10), style.Background(func() style.Color { shown = a.scheme(); return shown.Surface }))
		}, 100, 100)
		tt.Frame()
		tt.Advance(time.Second)
		light, dark := m3.New(a.settings.Theme(uiFont), false).Scheme, m3.New(a.settings.Theme(uiFont), true).Scheme
		scrobbleMust(rt, shown.Surface == light.Surface, "surface = %v in the light appearance, want %v", shown.Surface, light.Surface)
		mode, systemDark := "system", false
		for _, op := range rapid.SliceOfN(rapid.SampledFrom([]string{"light", "dark", "system", "toggle-dark"}), 1, 5).Draw(rt, "ops") {
			if op == "toggle-dark" {
				systemDark = !systemDark
			} else {
				mode = op
				a.settings.Mode = mode
				a.touch(a.t.settings)
			}
			tt.SetDark(systemDark)
			tt.Frame()
			if op == "toggle-dark" && mode == "system" {
				tt.Advance(100 * time.Millisecond)
				scrobbleMust(rt, shown.Surface != light.Surface && shown.Surface != dark.Surface, "surface = %v: it did not glide between %v and %v", shown.Surface, light.Surface, dark.Surface)
			}
			tt.Advance(time.Second)
			wantDark := mode == "dark" || (mode == "system" && systemDark)
			want := m3.New(a.settings.Theme(uiFont), wantDark).Scheme
			scrobbleMust(rt, shown.Surface == want.Surface && shown.Primary == want.Primary, "after %s: surface %v, primary %v, want %v and %v", op, shown.Surface, shown.Primary, want.Surface, want.Primary)
		}
	})
}

func TestPlaybackSettingSwitchesPersist(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		toggle := rapid.SampledFrom([]struct{ search, click string }{{"auto skip disliked", "Skip disliked songs"}, {"wavy progress", "Use wavy progress bar"}}).Draw(rt, "toggle")
		a := newTestApp(t)
		a.saver.Path = filepath.Join(t.TempDir(), "settings.json")
		a.router.Push("/settings")
		tt := newTester(t, a.view, 1000, 900)
		tt.Frame()
		scrobbleMust(rt, tt.Click("Search settings") == nil, "opening settings search")
		tt.Type(toggle.search)
		tt.Frame()
		auto := toggle.search == "auto skip disliked"
		scrobbleMust(rt, auto && !a.settings.AutoSkipDisliked || !auto && a.settings.WavyProgress, "the switch does not start at its default")
		scrobbleMust(rt, tt.Click(toggle.click) == nil, "clicking %q", toggle.click)
		a.saver.Wait()
		saved := settings.Load(a.saver.Path)
		scrobbleMust(rt, auto && a.settings.AutoSkipDisliked && saved.AutoSkipDisliked || !auto && !a.settings.WavyProgress && !saved.WavyProgress, "the setting was not switched and saved")
	})
}
