package main

import (
	"math"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/settings"
)

func zoomWindow(t testing.TB, a *app, w, h float32) (*ui.Tester, func() ui.Size) {
	var size ui.Reader[ui.Size]
	tt := newTester(t, func() { size = ui.Current().Size(); a.view() }, w, h)
	return tt, size.Peek
}

func TestZoomShortcutsScaleWithinClampedBounds(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		w, h := float32(tear.IntRange(600, 1600).Draw(t, "w")), float32(tear.IntRange(400, 1000).Draw(t, "h"))
		a := newTestApp(r)
		a.settings.Zoom = tear.SampledFrom([]int{settings.MinZoom, settings.DefaultZoom, settings.MaxZoom}).Draw(t, "zoom")
		tt, size := zoomWindow(r, a, w, h)
		tt.Frame()
		want := a.settings.Zoom
		check := func() {
			sz := size()
			if a.settings.Zoom != want || math.Abs(float64(sz.Width-w*100/float32(want))) > 0.5 || math.Abs(float64(sz.Height-h*100/float32(want))) > 0.5 {
				t.Fatalf("at %d%%: settings %d%%, content %vx%v", want, a.settings.Zoom, sz.Width, sz.Height)
			}
		}
		for _, key := range tear.Permutation([]string{"in", "out", "reset"}).Draw(t, "keys") {
			switch key {
			case "in":
				tt.Key(ui.Cmd, ui.KeyEqual)
				want = min(want+settings.ZoomStep, settings.MaxZoom)
			case "out":
				tt.Key(ui.Cmd, ui.KeyMinus)
				want = max(want-settings.ZoomStep, settings.MinZoom)
			case "reset":
				tt.Key(ui.Cmd, ui.Key0)
				want = settings.DefaultZoom
			}
			check()
		}
	})
}

func TestSettingsZoomButtonsStepTheSameScale(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		a := newTestApp(r)
		a.router.Push("/settings")
		tt := newTester(r, a.view, 1000, 1600)
		r.must(tt.Click("Search settings") == nil, "no settings search")
		tt.Type("theme")
		want := a.settings.Zoom
		if !tt.HasText(strconv.Itoa(want) + "%") {
			t.Fatalf("no zoom control: %q", tt.Texts())
		}
		for _, label := range tear.SliceOfN(tear.SampledFrom([]string{"Zoom in", "Zoom out"}), 1, 3).Draw(t, "clicks") {
			r.must(tt.Click(label) == nil, "no %s", label)
			want = min(max(want+map[string]int{"Zoom in": settings.ZoomStep, "Zoom out": -settings.ZoomStep}[label], settings.MinZoom), settings.MaxZoom)
			if a.settings.Zoom != want || !tt.HasText(strconv.Itoa(want)+"%") {
				t.Fatalf("after %s: zoom = %d%%, shown %q, want %d%%", label, a.settings.Zoom, tt.Texts(), want)
			}
		}
	})
}

func TestPageStartsBelowLinuxWindowButtons(tb *testing.T) {
	height := float32(titleBarHeight("linux"))
	if height < 40 || titleBarHeight("windows") != 0 {
		tb.Fatalf("title bar heights: linux %v, windows %v", titleBarHeight("linux"), titleBarHeight("windows"))
	}
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		w, h := float32(tear.IntRange(640, 1600).Draw(t, "w")), float32(tear.IntRange(480, 1000).Draw(t, "h"))
		tt, _ := zoomWindow(r, newTestApp(r), w, h)
		tt.SetTitleBar(ui.TitleBar{Height: height, Right: 105, Bottom: height})
		account, ok := tt.Find("Account")
		if !ok || account.Y < height {
			t.Fatalf("window %vx%v: Account at y=%v (%v), want below the %v px band", w, h, account.Y, ok, height)
		}
	})
}
