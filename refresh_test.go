package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"
)

func TestPullFromTheTopLoadsOnlyPastThreshold(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		a := newTestApp(r)
		a.router.Push("/home")
		tt := newTester(r, a.view, 1000, 700)
		homeLoads.Store(0)
		distance, loads := float32(0), int32(0)
		for _, step := range tear.SliceOfN(tear.IntRange(1, 2*pullRefresh), 1, 3).Draw(t, "pulls") {
			tt.Scroll(ui.Point{X: 500, Y: 300}, 0, -float32(step))
			distance += float32(step)
			if distance >= pullRefresh {
				distance, loads = 0, loads+1
			}
			if a.pull.distance != distance || homeLoads.Load() != loads || (distance > 0) != tt.HasText("Pull to refresh") {
				t.Fatalf("after pull %d: distance %v loads %d shown %v; want %v %d", step, a.pull.distance, homeLoads.Load(), tt.HasText("Pull to refresh"), distance, loads)
			}
		}
		tt.Advance(pullSettle)
		if a.pull.distance != 0 || tt.HasText("Pull to refresh") {
			t.Fatalf("the pull did not let go: %v", a.pull.distance)
		}
	})
}

func TestTouchpadPullHoldsUntilTheFingersLift(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		a := newTestApp(r)
		a.router.Push("/home")
		tt := newTester(r, a.view, 1000, 700)
		homeLoads.Store(0)
		at := ui.Point{X: 500, Y: 300}
		steps := tear.SliceOfN(tear.IntRange(1, pullRefresh/3), 1, 3).Draw(t, "moves")
		lift := tear.SampledFrom([]ui.ScrollPhase{ui.ScrollEnded, ui.ScrollCanceled}).Draw(t, "lift")
		tt.SendScroll(at, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan})
		pulled := 0
		for _, step := range steps {
			tt.SendScroll(at, ui.ScrollEvent{DY: -float32(step), Precise: true, Phase: ui.ScrollMoved})
			pulled += step
		}
		// The fingers rest on the touchpad for longer than a wheel's pull waits.
		tt.Advance(2 * pullSettle)
		if a.pull.distance != float32(pulled) || !tt.HasText("Pull to refresh") {
			t.Fatalf("resting fingers after %d: distance %v shown %v", pulled, a.pull.distance, tt.HasText("Pull to refresh"))
		}
		tt.SendScroll(at, ui.ScrollEvent{Precise: true, Phase: lift})
		if a.pull.distance != 0 || tt.HasText("Pull to refresh") || homeLoads.Load() != 0 {
			t.Fatalf("after the lift: distance %v shown %v loads %d", a.pull.distance, tt.HasText("Pull to refresh"), homeLoads.Load())
		}
	})
}

func TestScrollingBackToTheTopDoesNotLoad(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		a := newTestApp(r)
		a.router.Push("/home")
		tt := newTester(r, a.view, 1000, 300)
		homeLoads.Store(0)
		down := float32(tear.IntRange(200, 600).Draw(t, "down"))
		tt.Scroll(ui.Point{X: 500, Y: 150}, 0, down)
		if a.page.Peek().scroll.Y() <= 0 {
			t.Fatalf("a scroll of %v did not move the page", down)
		}
		tt.Scroll(ui.Point{X: 500, Y: 150}, 0, -down)
		if y := a.page.Peek().scroll.Y(); y != 0 || homeLoads.Load() != 0 || a.pull.distance != 0 {
			t.Fatalf("scroll back to top: Y=%v loads=%d pull=%v", y, homeLoads.Load(), a.pull.distance)
		}
	})
}

func TestRejectedPullsLeaveThePageAlone(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		path := tear.SampledFrom([]string{"/home", "/album/MPREb_test"}).Draw(t, "page")
		dy := float32(tear.IntRange(-2*pullRefresh, 2*pullRefresh).Draw(t, "dy"))
		mods := tear.SampledFrom([]ui.Modifiers{0, ui.Cmd, ui.Shift, ui.Shift | ui.Cmd}).Draw(t, "mods")
		a := newTestApp(r)
		a.router.Push(path)
		newTester(r, a.view, 1000, 700)
		homeLoads.Store(0)
		page := a.page.Peek()
		took := a.pullScroll(ui.ScrollEvent{DY: dy, Mods: mods})
		wantTook := path == "/home" && mods&ui.Shift == 0 && dy < 0
		wantDist, wantLoads := float32(0), int32(0)
		if wantTook && -dy >= pullRefresh {
			wantLoads = 1
		} else if wantTook {
			wantDist = -dy
		}
		if took != wantTook || a.pull.distance != wantDist || homeLoads.Load() != wantLoads || (wantLoads == 0 && a.page.Peek() != page) {
			t.Fatalf("%s DY=%v mods=%v: took %v distance %v loads %d page same %v; want %v %v %d", path, dy, mods, took, a.pull.distance, homeLoads.Load(), a.page.Peek() == page, wantTook, wantDist, wantLoads)
		}
	})
}
