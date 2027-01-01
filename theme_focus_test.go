package main

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"
)

func TestThemeChangeKeepsFocusTextScrollAndGlide(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		seeds := tear.SliceOfNDistinct(tear.StringMatching(`#[0-9a-f]{6}`), 2, 2, func(s string) string { return s }).Draw(t, "seeds")
		fromMode, toMode := tear.SampledFrom([]string{"light", "dark", "system"}).Draw(t, "fromMode"), tear.SampledFrom([]string{"light", "dark", "system"}).Draw(t, "toMode")
		dy := float32(tear.IntRange(60, 300).Draw(t, "scroll"))
		a := newTestApp(r)
		a.settings.Seed, a.settings.Mode = seeds[0], fromMode
		a.router.Push("/settings")
		tt := newTester(r, a.view, 1000, 700)
		if err := tt.Click("Search settings"); err != nil {
			t.Fatal(err)
		}
		tt.Type("colour")
		tt.Wheel(ui.Point{X: 600, Y: 400}, 0, dy, true, 0)
		scroll, text, field := a.page.Peek().scroll.Y(), a.settingsSearch.query.Peek(), a.settingsSearch.field
		if scroll == 0 || !field.Focused() {
			t.Fatalf("settings pre-state: scroll %v focused %v", scroll, field.Focused())
		}
		before := a.scheme().Primary
		a.settings.Seed, a.settings.Mode = seeds[1], toMode
		a.saveSettings()
		tt.Advance(100 * time.Millisecond)
		mid, target := a.scheme().Primary, a.th.Peek().Scheme.Primary
		tt.Advance(themeGlide)
		diff := int(max(before.R, target.R)-min(before.R, target.R)) + int(max(before.G, target.G)-min(before.G, target.G)) + int(max(before.B, target.B)-min(before.B, target.B))
		if before != target && diff > 12 && (mid == before || mid == target) {
			t.Fatalf("colours did not glide: %v -> %v -> %v", before, mid, target)
		}
		if a.scheme().Primary != target || a.settingsSearch.field != field || !field.Focused() || a.settingsSearch.query.Peek() != text || a.page.Peek().scroll.Y() != scroll {
			t.Fatalf("theme change lost focus/text/scroll: field same %v focused %v text %q scroll %v, want %q %v", a.settingsSearch.field == field, field.Focused(), a.settingsSearch.query.Peek(), a.page.Peek().scroll.Y(), text, scroll)
		}
	})
}

func TestFocusLayerBeatsHover(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		seed := tear.StringMatching(`#[0-9a-f]{6}`).Draw(t, "seed")
		mode := tear.SampledFrom([]string{"light", "dark", "system"}).Draw(t, "mode")
		rows := tear.Permutation([]int{0, 1}).Draw(t, "rows")
		a := newTestApp(r)
		a.settings.Seed, a.settings.Mode = seed, mode
		a.router.Push("/home")
		tt := newTester(r, a.view, 1000, 700)
		if err := tt.Focus(searchPlaceholder); err != nil {
			t.Fatal(err)
		}
		tt.Type("daft")
		answerSuggestions(tb, a, tt)
		q := a.search.suggestions.Queries
		if len(q) < 2 {
			t.Fatalf("want two suggestions, have %v", q)
		}
		for range rows[0] + 1 {
			tt.Key(0, ui.KeyDown)
		}
		at := func(i int, hover bool) color.RGBA {
			r, ok := tt.Find(q[i])
			if !ok {
				t.Fatalf("no %q: %q", q[i], tt.Texts())
			}
			if hover {
				tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
			} else {
				tt.MoveTo(ui.Point{X: 990, Y: 690})
			}
			return tt.Image().RGBAAt(int(r.X)+6, int(r.Y+r.H/2))
		}
		focus, both, hover := at(rows[0], false), at(rows[0], true), at(rows[1], true)
		if focus == hover || both != focus {
			t.Fatalf("%s %s: focus %v, both %v, hover %v", seed, mode, focus, both, hover)
		}
	})
}
