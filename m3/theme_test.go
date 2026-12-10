package m3

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func pixelAt(tt *ui.Tester, p ui.Point) color.RGBA {
	r, g, b, a := tt.Image().At(int(p.X), int(p.Y)).RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
}

func TestAThemeChangeUpdatesTheElementsInPlace(t *testing.T) {
	th := ui.NewSignal(New(Config{Mode: Light}, false))
	builds := 0
	tt := ui.NewTester(func() {
		builds++
		ProvideLive(th.Get)
		ui.Column().Children(func() {
			Button(ButtonSpec{Label: "Go", Key: "go", OnClick: func() {}})
			Text(BodyMedium, "text")
		})
	}, 400, 300)
	tt.Frame()
	r, ok := tt.Find("Go")
	if !ok {
		t.Fatal("no button")
	}
	at := ui.Point{X: r.X + r.W/2 - 20, Y: r.Y + r.H/2}
	light := pixelAt(tt, at)
	th.Set(New(Config{Mode: Dark}, true))
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	dark := pixelAt(tt, at)
	if light == dark {
		t.Fatalf("the button kept its color %v after the theme changed", light)
	}
	if want := th.Peek().Scheme.Primary; style.RGB(dark.R, dark.G, dark.B) != want {
		t.Fatalf("the button shows %v, want the new primary %v", dark, want)
	}
	if builds != 1 {
		t.Fatalf("the view was made %d times, want once: a theme change remakes nothing", builds)
	}
	noUntracked(t, tt)
}

func TestKeyboardFocusWinsOverHoverInTheStateLayer(t *testing.T) {
	tt := ui.NewTester(func() {
		Provide(New(Config{Mode: Light}, false))
		ui.Column().Children(func() {
			Button(ButtonSpec{Label: "Go", Key: "go", Kind: Tonal, OnClick: func() {}})
		})
	}, 400, 300)
	tt.Frame()
	r, _ := tt.Find("Go")
	at := ui.Point{X: r.X + r.W/2 - 20, Y: r.Y + r.H/2}
	sc := &New(Config{Mode: Light}, false).Scheme
	hover := StateFill(sc.SecondaryContainer, sc.OnSecondaryContainer, true, false, false)
	focus := StateFill(sc.SecondaryContainer, sc.OnSecondaryContainer, false, false, true)
	if hover == focus {
		t.Skip("hover and focus layers look the same")
	}
	tt.Key(0, ui.KeyTab)
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Advance(time.Second)
	tt.Frame()
	if got := pixelAt(tt, at); got != (color.RGBA{focus.R, focus.G, focus.B, 255}) {
		t.Fatalf("focused and hovered shows %v, want the focus layer %v (hover is %v)", got, focus, hover)
	}
}

func TestAButtonMadeAnewKeepsItsRadiusSpring(t *testing.T) {
	selected := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		Provide(New(Config{Mode: Light}, false))
		ui.Column().Children(func() {
			ui.DynamicOn(selected.Get, func(sel bool) {
				IconButton(IconButtonSpec{Icon: IconPlay, Label: "x", Kind: FilledIcon, Toggle: true, Selected: sel, Key: "x", Size: Small40})
			})
		})
	}, 200, 200)
	tt.Frame()
	tt.Advance(2 * time.Second)
	r, _ := tt.Find("x")
	// 40 wide, round: a point near the corner of its box is outside it.
	corner := ui.Point{X: r.X + r.W/2 - 20 + 3.5, Y: r.Y + r.H/2 - 20 + 3.5}
	rest := pixelAt(tt, corner)
	selected.Set(true)
	tt.Frame()
	if got := pixelAt(tt, corner); got != rest {
		t.Fatalf("the remade button starts from its target shape (%v at the corner) instead of going on from the round one (%v)", got, rest)
	}
	tt.Advance(2 * time.Second)
	if got := pixelAt(tt, corner); got == rest {
		t.Fatal("the remade button never reached its squarer shape")
	}
}
