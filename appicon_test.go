package main

import (
	"bytes"
	"encoding/json"
	"image/png"
	"path/filepath"
	"testing"

	"pgregory.net/rapid"

	"github.com/elianiva/meiro/internal/settings"
)

func TestAppIconAssetsAreValidSquarePNGs(t *testing.T) {
	for _, opt := range appIcons {
		data, err := appIconPNG(opt.id)
		if err != nil {
			t.Fatalf("%s (%s): %v", opt.id, opt.file, err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s (%s): invalid PNG: %v", opt.id, opt.file, err)
		}
		if cfg.Width <= 0 || cfg.Width != cfg.Height {
			t.Fatalf("%s (%s): expected square PNG, got %dx%d", opt.id, opt.file, cfg.Width, cfg.Height)
		}
		if appIconPreview(opt.id) == nil {
			t.Fatalf("%s: preview decode returned nil", opt.id)
		}
	}
}

func TestChangeIconSettingSavesAndReloads(tb *testing.T) {
	rootUICheck(tb, func(t *rapid.T, r *rootUIRapidTB) {
		path := filepath.Join(tb.TempDir(), "settings.json")
		a := newTestApp(r)
		a.saver.Path = path
		a.router.Push("/settings")
		tt := newTester(r, a.view, 1000, 900)
		click(r, tt, "Search settings")
		tt.Type("change icon")
		tt.Frame()
		must(r, tt.HasText("Change icon"), "Change icon setting missing: %q", tt.Texts())

		picked := rapid.SampledFrom(appIcons).Draw(t, "icon")
		click(r, tt, picked.label)
		a.saver.Wait()

		must(r, a.settings.AppIcon == picked.id, "in-memory AppIcon = %q, want %q", a.settings.AppIcon, picked.id)
		must(r, settings.Load(path).AppIcon == picked.id, "saved AppIcon = %q, want %q", settings.Load(path).AppIcon, picked.id)

		other := rapid.SampledFrom(appIcons).Draw(t, "reload")
		next := a.settings
		next.AppIcon = other.id
		data, err := json.Marshal(next)
		must(r, err == nil, "marshal settings: %v", err)
		a.reloadSettings(data)
		must(r, a.settings.AppIcon == other.id, "reloaded AppIcon = %q, want %q", a.settings.AppIcon, other.id)
	})
}
