package main

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A change of the theme recolours what is on screen in place: the fields
// keep their focus and text, the page its scroll, and the colours glide.
func TestThemeChangeKeepsFocusTextAndScrollAndGlides(t *testing.T) {
	a := newTestApp(t)
	a.router.Push("/home")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()

	if err := tt.Focus(searchPlaceholder); err != nil {
		t.Fatal(err)
	}
	tt.Type("daft")
	tt.Frame()
	if !tt.Focused(searchPlaceholder) {
		t.Fatal("the search field is not focused before the change")
	}
	before := a.scheme().Primary
	field := a.searchField

	a.settings.Seed = "#d81b78"
	a.saveSettings()
	tt.Advance(100 * time.Millisecond)
	mid := a.scheme().Primary
	if mid == before || mid == a.th.Peek().Scheme.Primary {
		t.Fatalf("the colours did not glide: before %v, mid %v, target %v", before, mid, a.th.Peek().Scheme.Primary)
	}
	tt.Advance(themeGlide)
	if a.scheme().Primary != a.th.Peek().Scheme.Primary {
		t.Fatal("the glide did not reach the target")
	}
	if a.searchField != field {
		t.Fatal("the search field was made anew")
	}
	if !tt.Focused(searchPlaceholder) || a.search.query.Peek() != "daft" {
		t.Fatalf("the search field lost its focus or text: focused %v, text %q", tt.Focused(searchPlaceholder), a.search.query.Peek())
	}

	a.router.Push("/settings")
	for range 3 {
		tt.Frame()
	}
	if err := tt.Click("Search settings"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Type("colour")
	tt.Frame()
	tt.Wheel(ui.Point{X: 600, Y: 400}, 0, 120, true, 0)
	tt.Frame()
	scroll := a.page.Peek().scroll.Y()
	text := a.settingsSearch.query.Peek()
	settingsField := a.settingsSearch.field

	a.settings.Seed = "#1b78d8"
	a.settings.Mode = "dark"
	a.saveSettings()
	tt.Advance(themeGlide / 2)
	tt.Advance(themeGlide)

	if a.settingsSearch.field != settingsField {
		t.Fatal("the settings field was made anew")
	}
	if !a.settingsSearch.field.Focused() || a.settingsSearch.query.Peek() != text {
		t.Fatalf("the settings field lost its focus or text: focused %v, text %q want %q", a.settingsSearch.field.Focused(), a.settingsSearch.query.Peek(), text)
	}
	if got := a.page.Peek().scroll.Y(); got != scroll {
		t.Fatalf("the settings page scroll moved from %v to %v", scroll, got)
	}
}

// A highlighted suggestion with the pointer over it shows the focus layer
// (10%), not the hover layer (8%), as before MyGo 1.0.
func TestFocusLayerBeatsHover(t *testing.T) {
	a := newTestApp(t)
	a.router.Push("/home")
	tt := newTester(t, a.view, 1000, 700)
	tt.Frame()
	if err := tt.Focus(searchPlaceholder); err != nil {
		t.Fatal(err)
	}
	tt.Type("daft")
	answerSuggestions(t, a, tt)
	queries := a.search.suggestions.Queries
	if len(queries) < 2 {
		t.Fatalf("want two suggestions, have %v", queries)
	}
	tt.Key(0, ui.KeyDown)
	afterAnimations(tt)
	pixel := func(label string, hover bool) color.RGBA {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q: %q", label, tt.Texts())
		}
		if hover {
			tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		} else {
			tt.MoveTo(ui.Point{X: 990, Y: 690})
		}
		afterAnimations(tt)
		return tt.Image().RGBAAt(int(r.X)+6, int(r.Y+r.H/2))
	}
	focus := pixel(queries[0], false)
	both := pixel(queries[0], true)
	hover := pixel(queries[1], true)
	if focus == hover {
		t.Fatalf("the focus layer %v and the hover layer %v look alike", focus, hover)
	}
	if both != focus {
		t.Errorf("a highlighted row under the pointer shows %v, want the focus layer %v (hover is %v)", both, focus, hover)
	}
}
