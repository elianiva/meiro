package main

import (
	"math"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/settings"
)

type contentSize struct{ w, h float32 }

func sizedWindow(t *testing.T, a *app, w, h float32) (*ui.Tester, func() contentSize) {
	t.Helper()
	var size ui.Reader[ui.Size]
	tt := newTester(t, func() {
		size = ui.Current().Size()
		a.view()
	}, w, h)
	return tt, func() contentSize {
		sz := size.Peek()
		return contentSize{sz.Width, sz.Height}
	}
}

func TestZoomShortcutsScaleTheWindow(t *testing.T) {
	a := newTestApp(t)
	tt, size := sizedWindow(t, a, 1000, 700)
	tt.Frame()
	if got := size(); got != (contentSize{1000, 700}) {
		t.Fatalf("unzoomed content = %v, want 1000x700", got)
	}

	tt.Key(ui.Cmd, ui.KeyEqual)
	tt.Frame()
	if a.settings.Zoom != 110 {
		t.Fatalf("zoom in kept %d%%, want 110%%", a.settings.Zoom)
	}
	want := contentSize{1000 / 1.1, 700 / 1.1}
	if got := size(); math.Abs(float64(got.w-want.w)) > 0.5 || math.Abs(float64(got.h-want.h)) > 0.5 {
		t.Errorf("zoomed content = %v, want %v", got, want)
	}

	tt.Key(ui.Cmd, ui.KeyMinus)
	tt.Frame()
	if a.settings.Zoom != settings.DefaultZoom {
		t.Errorf("zoom out kept %d%%, want %d%%", a.settings.Zoom, settings.DefaultZoom)
	}

	tt.Key(ui.Cmd, ui.KeyMinus)
	tt.Frame()
	if a.settings.Zoom != 90 {
		t.Errorf("zoom out kept %d%%, want 90%%", a.settings.Zoom)
	}

	tt.Key(ui.Cmd, ui.Key0)
	tt.Frame()
	if got := size(); got != (contentSize{1000, 700}) {
		t.Errorf("after reset the content = %v, want 1000x700", got)
	}

	a.settings.Zoom = settings.MaxZoom
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEqual)
	tt.Frame()
	if a.settings.Zoom != settings.MaxZoom {
		t.Errorf("zoom in went past the end to %d%%", a.settings.Zoom)
	}
}

func TestSettingsZoomButtonsChangeTheInterface(t *testing.T) {
	a := newTestApp(t)
	a.router.Push("/settings")
	tt, _ := sizedWindow(t, a, 1000, 4000)
	tt.Frame()
	if !tt.HasText(strconv.Itoa(settings.DefaultZoom) + "%") {
		t.Fatalf("no zoom control: %q", tt.Texts())
	}

	if err := tt.Click("Zoom in"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.Zoom != 110 {
		t.Fatalf("zoomed to %d%%, want 110%%", a.settings.Zoom)
	}
	if !tt.HasText("110%") {
		t.Errorf("the control does not show the new zoom: %q", tt.Texts())
	}

	if err := tt.Click("Zoom out"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.Zoom != settings.DefaultZoom {
		t.Errorf("zoomed back to %d%%, want %d%%", a.settings.Zoom, settings.DefaultZoom)
	}
}

// On Linux the page keeps clear of GTK's window buttons over the band the
// window gives them (issue #350): GTK 4.22 with Breeze measured that band
// 4 px tall, and the page then covered and cut the buttons.
func TestPageStartsBelowLinuxWindowButtons(t *testing.T) {
	height := float32(titleBarHeight("linux"))
	if height < 40 {
		t.Fatalf("Linux title bar is %v px, too short for Breeze's 46 px window buttons", height)
	}
	if got := titleBarHeight("windows"); got != 0 {
		t.Fatalf("Windows title bar height = %d, want 0 (MyGo's own)", got)
	}
	a := newTestApp(t)
	tt, _ := sizedWindow(t, a, 1000, 700)
	tt.SetTitleBar(ui.TitleBar{Height: height, Right: 105, Bottom: height})
	tt.Frame()
	account, ok := tt.Find("Account")
	if !ok {
		t.Fatal("no Account button in the top bar")
	}
	if account.Y < height {
		t.Fatalf("the top bar's Account button starts at y=%v, under the %v px band of the window buttons", account.Y, height)
	}
}
