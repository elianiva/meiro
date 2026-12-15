package main

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"pgregory.net/rapid"
)

func hoverRow(rt *rapid.T, tt *ui.Tester, title string) ui.Rect {
	row, ok := tt.Find(title)
	likeCheck(rt, ok, "no row %q: %q", title, tt.Texts())
	tt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	tt.Frame()
	return row
}

func swipeRowGesture(tt *ui.Tester, row ui.Rect, dx float32, mods ui.Modifiers) {
	x, y := row.X+row.W/2, row.Y+row.H/2
	tt.Press(ui.Point{X: x, Y: y}, mods)
	tt.Frame()
	for _, step := range []float32{dx / 4, dx / 2, dx} {
		tt.MoveTo(ui.Point{X: x + step, Y: y})
		tt.Frame()
	}
	tt.Release(ui.Point{X: x + dx, Y: y})
	tt.Frame()
}

func swipeSongRow(t testing.TB, a *app) *ui.Tester {
	playing := tracks("a")
	a.current.Set(playing[0])
	a.queue.replace(playing[0], playing, 0, "")
	a.router.Push("/playlist/VLPL_metadata")
	tt := newTester(t, a.view, 800, 600)
	tt.Frame()
	return tt
}

func swipeQueueRow(t testing.TB, a *app) *ui.Tester {
	queue := tracks("a", "b", "c")
	a.current.Set(queue[0])
	a.queue.replace(queue[0], queue, 0, "")
	tt := newTester(t, a.view, 1180, 850)
	tt.Frame()
	a.nowPlaying.playerShown = true
	a.openPlayer(tabQueue, false)
	a.sync()
	tt.Frame()
	return tt
}

func TestASongRowAddsItsTrackToTheQueue(t *testing.T) {
	a := likeApp(t, false)
	tt := swipeSongRow(t, a)
	rapid.Check(t, func(rt *rapid.T) {
		swipe := rapid.Bool().Draw(rt, "swipe")
		dx := float32(rapid.IntRange(swipeCommit, swipeReach).Draw(rt, "distance")) * rapid.SampledFrom([]float32{-1, 1}).Draw(rt, "direction")
		playing := tracks("a")
		a.current.Set(playing[0])
		a.queue.replace(playing[0], playing, 0, "")
		a.swipeMods = 0
		tt.HoldModifiers(0)
		tt.Advance(5 * time.Second)
		row := hoverRow(rt, tt, "Linked Track")
		if swipe {
			swipeRowGesture(tt, row, dx, 0)
		} else {
			likeCheck(rt, tt.Click("Add Linked Track to queue") == nil, "no add button: %q", tt.Texts())
			tt.Frame()
		}
		likeCheck(rt, slices.Equal(ids(a.queue.items()), []string{"a", "linked-track"}) && a.current.Peek().VideoID == "a" && tt.HasText("Added Linked Track to the queue"),
			"queue %v, current %q, texts %q", ids(a.queue.items()), a.current.Peek().VideoID, tt.Texts())
	})
}

func TestAFullSwipeOnAQueueRowRemovesIt(t *testing.T) {
	a := likeApp(t, false)
	tt := swipeQueueRow(t, a)
	rapid.Check(t, func(rt *rapid.T) {
		button := rapid.Bool().Draw(rt, "button")
		dx := float32(rapid.IntRange(swipeCommit, swipeReach).Draw(rt, "distance")) * rapid.SampledFrom([]float32{-1, 1}).Draw(rt, "direction")
		mods := rapid.SampledFrom([]ui.Modifiers{0, ui.Shift}).Draw(rt, "mods")
		queue := tracks("a", "b", "c")
		a.current.Set(queue[0])
		a.queue.replace(queue[0], queue, 0, "")
		tt.HoldModifiers(0)
		tt.Advance(5 * time.Second)
		row := hoverRow(rt, tt, "Track b")
		if button {
			likeCheck(rt, tt.Click("Remove Track b from queue") == nil, "no remove button: %q", tt.Texts())
			tt.Frame()
		} else {
			a.swipeMods = mods
			if mods != 0 {
				tt.HoldModifiers(mods)
			}
			swipeRowGesture(tt, row, dx, mods)
			tt.HoldModifiers(0)
		}
		likeCheck(rt, slices.Equal(ids(a.queue.items()), []string{"a", "c"}) && tt.HasText("Removed Track b from the queue"), "queue %v, texts %q", ids(a.queue.items()), tt.Texts())
	})
}

func TestAShortSwipeLeavesTheQueueAlone(t *testing.T) {
	a := likeApp(t, false)
	tt := swipeSongRow(t, a)
	rapid.Check(t, func(rt *rapid.T) {
		dx := float32(rapid.IntRange(4, swipeCommit-1).Draw(rt, "distance")) * rapid.SampledFrom([]float32{-1, 1}).Draw(rt, "direction")
		playing := tracks("a")
		a.current.Set(playing[0])
		a.queue.replace(playing[0], playing, 0, "")
		a.swipeMods = 0
		tt.HoldModifiers(0)
		tt.Advance(5 * time.Second)
		row := hoverRow(rt, tt, "Linked Track")
		swipeRowGesture(tt, row, dx, 0)
		likeCheck(rt, slices.Equal(ids(a.queue.items()), []string{"a"}), "a short swipe of %v left the queue holding %v", dx, ids(a.queue.items()))
	})
}

func TestADragWithoutTheModifierLeavesTheQueueAlone(t *testing.T) {
	a := likeApp(t, false)
	tt := swipeQueueRow(t, a)
	rapid.Check(t, func(rt *rapid.T) {
		dx := float32(rapid.IntRange(swipeCommit, swipeReach+40).Draw(rt, "distance")) * rapid.SampledFrom([]float32{-1, 1}).Draw(rt, "direction")
		modifier := rapid.SampledFrom([]ui.Modifiers{0, ui.Ctrl, ui.Alt}).Draw(rt, "modifier")
		queue := tracks("a", "b", "c")
		a.current.Set(queue[0])
		a.queue.replace(queue[0], queue, 0, "")
		tt.HoldModifiers(0)
		tt.Advance(5 * time.Second)
		row := hoverRow(rt, tt, "Track b")
		if modifier != 0 {
			tt.HoldModifiers(modifier)
		}
		x, y := row.X+row.W/2, row.Y+row.H/2
		tt.Press(ui.Point{X: x, Y: y}, modifier)
		tt.Frame()
		tt.MoveTo(ui.Point{X: x + dx, Y: y})
		tt.Frame()
		tt.Release(ui.Point{X: x + dx, Y: y})
		tt.Frame()
		tt.HoldModifiers(0)
		likeCheck(rt, slices.Equal(ids(a.queue.items()), []string{"a", "b", "c"}), "a plain drag of %v left the queue holding %v", dx, ids(a.queue.items()))
	})
}

func TestARowStaysHoveredWhileItsMenuIsOpen(t *testing.T) {
	a := likeApp(t, false)
	tt := open(t, a, "/playlist/VLPL_metadata")
	rapid.Check(t, func(rt *rapid.T) {
		title := rapid.SampledFrom([]string{"Linked Track", "Unlinked Track"}).Draw(rt, "row")
		a.menu.close()
		tt.Advance(5 * time.Second)
		hoverRow(rt, tt, title)
		likeCheck(rt, tt.Click("More options for "+title) == nil, "no menu button: %q", tt.Texts())
		tt.Frame()
		_, button := tt.Find("Add " + title + " to queue")
		likeCheck(rt, tt.HasText("Play next") && button, "the row lost its buttons while its menu is open: %q", tt.Texts())
	})
}

func TestAMenuNearTheEdgeEndsInsideTheWindow(t *testing.T) {
	a := likeApp(t, false)
	tt := open(t, a, "/playlist/VLPL_metadata")
	rapid.Check(t, func(rt *rapid.T) {
		title := rapid.SampledFrom([]string{"Linked Track", "Unlinked Track"}).Draw(rt, "row")
		width := rapid.IntRange(900, 1200).Draw(rt, "width")
		a.menu.close()
		tt.Advance(5 * time.Second)
		tt.Resize(float32(width), 700)
		hoverRow(rt, tt, title)
		button, ok := tt.Find("More options for " + title)
		likeCheck(rt, ok, "no menu button: %q", tt.Texts())
		likeCheck(rt, tt.Click("More options for "+title) == nil, "the menu did not open: %q", tt.Texts())
		tt.Frame()
		item, ok := tt.Find("Play next")
		likeCheck(rt, ok, "the menu is not open: %q", tt.Texts())
		got := item.X + item.W + 8
		likeCheck(rt, got == button.X+button.W && item.X >= 0 && got <= float32(width), "the menu ends at %v, its button at %v in a %d wide window", got, button.X+button.W, width)
	})
}

func TestALetGoSwipeCarriesThePointersSpeedIntoTheSpringBack(t *testing.T) {
	a := likeApp(t, false)
	a.swipeMods = 0
	var sw *swiper
	var swipe func(ui.PointerEvent)
	tt := newTester(t, func() {
		a.openTheme(ui.Current(), true)
		sw = newSwiper()
		swipe = a.swipeRow(ui.Box(), ui.ButtonBase(), sw, swipeRowOptions{key: "row", padding: 8}, func() {})
	}, 220, 60)
	tt.Frame()
	rapid.Check(t, func(rt *rapid.T) {
		dx := float32(rapid.IntRange(20, swipeCommit-1).Draw(rt, "distance"))
		fast := rapid.Bool().Draw(rt, "fast")
		x := float32(100)
		swipe(ui.PointerEvent{Kind: ui.PointerPress, Window: ui.Point{X: x}})
		for _, step := range []float32{dx / 4, dx / 2, dx} {
			swipe(ui.PointerEvent{Kind: ui.PointerMove, Window: ui.Point{X: x + step}})
			tt.Frame()
		}
		if !fast {
			tt.Advance(300 * time.Millisecond)
		}
		swipe(ui.PointerEvent{Kind: ui.PointerRelease, Window: ui.Point{X: x + dx}})
		released, furthest := sw.x.Peek(), sw.x.Peek()
		for range 30 {
			tt.Frame()
			furthest = max(furthest, sw.x.Peek())
		}
		tt.Advance(2 * time.Second)
		likeCheck(rt, released == dx, "the row had slid %v at release, want %v", released, dx)
		likeCheck(rt, fast == (furthest > released+1), "fast=%v went back from %v to %v", fast, released, furthest)
		likeCheck(rt, sw.x.Peek() == 0, "the row rests %v from its place", sw.x.Peek())
	})
}
