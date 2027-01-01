package m3

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"
)

func pixelAt(tt *ui.Tester, p ui.Point) color.RGBA {
	r, g, b, a := tt.Image().At(int(p.X), int(p.Y)).RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
}

func TestAThemeChangeUpdatesTheElementsInPlace(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		seed, mode := style.RGB(tear.Byte().Draw(t, "r"), tear.Byte().Draw(t, "g"), tear.Byte().Draw(t, "b")), tear.SampledFrom([]Mode{Light, Dark}).Draw(t, "mode")
		th := ui.NewSignal(New(Config{Seed: seed, Mode: mode}, false))
		builds := 0
		tt := ui.NewTester(func() { builds++; ProvideLive(th.Get); Button(ButtonSpec{Label: "Go", Key: "go", OnClick: func() {}}) }, 400, 300)
		r, _ := tt.Find("Go")
		at := ui.Point{X: r.X + r.W/2 - 20, Y: r.Y + r.H/2}
		before := pixelAt(tt, at)
		th.Set(New(Config{Seed: seed, Mode: map[Mode]Mode{Light: Dark, Dark: Light}[mode]}, true))
		tt.Advance(time.Second)
		got, want := pixelAt(tt, at), th.Peek().Scheme.Primary
		if style.RGB(got.R, got.G, got.B) != want || got == before || builds != 1 {
			t.Fatalf("theme change: pixel %v (was %v), want %v, builds %d", got, before, want, builds)
		}
		noUntracked(t, tt)
	})
}

func TestTheThemeOfAWindowGoesWithItsContent(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		shown, th := ui.NewSignal(true), New(Config{}, false)
		var c *ui.Context
		recorded := func() bool {
			activeMu.RLock()
			defer activeMu.RUnlock()
			_, ok := active[c]
			return ok
		}
		tt := ui.NewTester(func() {
			c = ui.Current()
			ui.DynamicOn(shown.Get, func(on bool) {
				if on {
					ProvideLive(func() *Theme { return th })
				}
			})
		}, 200, 200)
		tt.Frame()
		if !recorded() {
			t.Fatal("the window's theme is not recorded while its content shows it")
		}
		shown.Set(false)
		tt.Frame()
		if recorded() {
			t.Fatal("the window's theme stayed recorded after its content went")
		}
		noUntracked(t, tt)
	})
}

func TestFocusHoverAndRadiusSpringsFollowGeneratedTheme(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		mode, w := tear.SampledFrom([]Mode{Light, Dark}).Draw(t, "mode"), tear.Float32Range(180, 320).Draw(t, "width")
		selected, th := ui.NewSignal(false), New(Config{Mode: mode}, false)
		tt := ui.NewTester(func() {
			Provide(th)
			ui.Column().Children(func() {
				Button(ButtonSpec{Label: "Go", Key: "go", Kind: Tonal, OnClick: func() {}})
				ui.DynamicOn(selected.Get, func(sel bool) {
					IconButton(IconButtonSpec{Icon: IconPlay, Label: "x", Kind: FilledIcon, Toggle: true, Selected: sel, Key: "x", Size: Small40})
				})
			})
		}, w, 300)
		r, _ := tt.Find("Go")
		at := ui.Point{X: r.X + r.W/2 - 20, Y: r.Y + r.H/2}
		tt.Key(0, ui.KeyTab)
		tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		tt.Advance(time.Second)
		if got, focus := pixelAt(tt, at), StateFill(th.Scheme.SecondaryContainer, th.Scheme.OnSecondaryContainer, false, false, true); got != (color.RGBA{focus.R, focus.G, focus.B, 255}) {
			t.Fatalf("focused and hovered shows %v, want focus layer %v", got, focus)
		}
		ir, _ := tt.Find("x")
		corner := ui.Point{X: ir.X + ir.W/2 - 20 + 3.5, Y: ir.Y + ir.H/2 - 20 + 3.5}
		rest := pixelAt(tt, corner)
		selected.Set(true)
		tt.Frame()
		if got := pixelAt(tt, corner); got != rest {
			t.Fatalf("remade button starts from %v, want continuing from %v", got, rest)
		}
		tt.Advance(2 * time.Second)
		if got := pixelAt(tt, corner); got == rest {
			t.Fatal("the remade button never reached its other shape")
		}
	})
}

// A row that a list makes later follows the window's theme, whichever parts
// of the window came and went before.
func TestAThemeOutlivesTheOtherPartsOfTheWindow(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		th := New(Config{Seed: style.RGB(tear.Byte().Draw(t, "r"), tear.Byte().Draw(t, "g"), tear.Byte().Draw(t, "b")), Mode: Dark}, false)
		parts := make([]*ui.Signal[int], tear.IntRange(1, 4).Draw(t, "parts"))
		for i := range parts {
			parts[i] = ui.NewSignal(1)
		}
		row := ui.NewSignal(false)
		var c *ui.Context
		var got *Theme
		tt := ui.NewTester(func() {
			c = ui.Current()
			ProvideLive(func() *Theme { return th })
			ui.DynamicOn(row.Get, func(on bool) {
				if on {
					got = source()()
				}
			})
			for _, part := range parts {
				ui.DynamicOn(part.Get, func(build int) {
					if build > 0 {
						ProvideLive(func() *Theme { return th })
					}
				})
			}
		}, 200, 200)
		tt.Frame()
		for range tear.IntRange(0, 12).Draw(t, "changes") {
			part := tear.SampledFrom(parts).Draw(t, "part")
			if tear.Bool().Draw(t, "goes") {
				part.Set(0)
			} else {
				part.Set(part.Peek() + 1)
			}
			tt.Frame()
		}
		row.Set(true)
		tt.Frame()
		if got != th {
			t.Fatal("a row made later does not follow the window's theme")
		}
		shown, kept := 1, 0
		for _, part := range parts {
			shown += min(part.Peek(), 1)
		}
		for p := active[c]; p != nil; p = p.under {
			kept++
		}
		if kept != shown {
			t.Fatalf("the window keeps %d themes for %d parts", kept, shown)
		}
	})
}
