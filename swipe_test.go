package main

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func hoverRow(t *testing.T, tt *ui.Tester, title string) ui.Rect {
	t.Helper()
	row, ok := tt.Find(title)
	if !ok {
		t.Fatalf("no row %q: %q", title, tt.Texts())
	}
	tt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	tt.Frame()
	return row
}

func swipeRowGesture(t *testing.T, a *app, tt *ui.Tester, row ui.Rect, dx float32) {
	t.Helper()
	a.swipeMods = 0
	x, y := row.X+row.W/2, row.Y+row.H/2
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.Frame()
	for _, step := range []float32{dx / 4, dx / 2, dx} {
		tt.MoveTo(ui.Point{X: x + step, Y: y})
		tt.Frame()
	}
	tt.Release(ui.Point{X: x + dx, Y: y})
	tt.Frame()
}

func dragRow(t *testing.T, tt *ui.Tester, row ui.Rect, dx float32) {
	t.Helper()
	x, y := row.X+row.W/2, row.Y+row.H/2
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: x + dx, Y: y})
	tt.Frame()
	tt.Release(ui.Point{X: x + dx, Y: y})
	tt.Frame()
}

func TestASongsRowAddsItsTrackToTheQueueFromItsButton(t *testing.T) {
	a, _ := playbackApp(t)
	playing := tracks("a")
	a.play(playing[0], playing)
	tt := open(t, a, "/playlist/VLPL_metadata")
	hoverRow(t, tt, "Linked Track")
	if err := tt.Click("Add Linked Track to queue"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "linked-track"}) {
		t.Fatalf("the queue holds %v", got)
	}
	if a.current.Peek().VideoID != "a" {
		t.Errorf("the button played %q", a.current.Peek().VideoID)
	}
	if !tt.HasText("Added Linked Track to the queue") {
		t.Errorf("the add said %q", tt.Texts())
	}
}

func TestAQueueRowRemovesItsTrackFromTheButton(t *testing.T) {
	a, _ := playbackApp(t)
	queue := tracks("a", "b", "c")
	a.play(queue[0], queue)
	tt := newTester(t, a.view, 1180, 850)
	a.openPlayer(tabQueue, false)
	a.sync()
	afterAnimations(tt)

	if _, ok := tt.Find("Remove Track a from queue"); ok {
		t.Fatal("the row of the track playing offers to remove it")
	}
	hoverRow(t, tt, "Track b")
	if err := tt.Click("Remove Track b from queue"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "c"}) {
		t.Fatalf("the queue holds %v", got)
	}
	if !tt.HasText("Removed Track b from the queue") {
		t.Errorf("the remove said %q", tt.Texts())
	}
}

func TestSwipingASongRowAddsItToTheQueue(t *testing.T) {
	a, _ := playbackApp(t)
	playing := tracks("a")
	a.play(playing[0], playing)
	tt := open(t, a, "/playlist/VLPL_metadata")
	row := hoverRow(t, tt, "Linked Track")
	swipeRowGesture(t, a, tt, row, 140)
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "linked-track"}) {
		t.Fatalf("the swipe left the queue holding %v", got)
	}
	if a.current.Peek().VideoID != "a" {
		t.Errorf("the swipe played %q", a.current.Peek().VideoID)
	}
}

func TestSwipingAQueueRowRemovesItFromTheQueue(t *testing.T) {
	for _, dx := range []float32{140, -140} {
		a, _ := playbackApp(t)
		queue := tracks("a", "b", "c")
		a.play(queue[0], queue)
		tt := newTester(t, a.view, 1180, 850)
		a.openPlayer(tabQueue, false)
		a.sync()
		afterAnimations(tt)
		row := hoverRow(t, tt, "Track b")
		swipeRowGesture(t, a, tt, row, dx)
		if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "c"}) {
			t.Fatalf("a swipe of %v left the queue holding %v", dx, got)
		}
		if !tt.HasText("Removed Track b from the queue") {
			t.Errorf("a swipe of %v said %q", dx, tt.Texts())
		}
	}
}

func TestAShortSwipeLeavesTheQueueAlone(t *testing.T) {
	a, _ := playbackApp(t)
	playing := tracks("a")
	a.play(playing[0], playing)
	tt := open(t, a, "/playlist/VLPL_metadata")
	row := hoverRow(t, tt, "Linked Track")
	swipeRowGesture(t, a, tt, row, swipeCommit/2)
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("a short swipe left the queue holding %v", got)
	}
}

func TestADragWithoutTheModifierLeavesTheQueueAlone(t *testing.T) {
	a, _ := playbackApp(t)
	queue := tracks("a", "b", "c")
	a.play(queue[0], queue)
	tt := newTester(t, a.view, 1180, 850)
	a.openPlayer(tabQueue, false)
	a.sync()
	afterAnimations(tt)
	row := hoverRow(t, tt, "Track b")
	dragRow(t, tt, row, 140)
	if got := ids(a.queue.items()); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("a plain drag left the queue holding %v", got)
	}
}

func TestARowStaysHoveredWhileItsMenuIsOpen(t *testing.T) {
	a, _ := playbackApp(t)
	tt := open(t, a, "/playlist/VLPL_metadata")
	hoverRow(t, tt, "Linked Track")
	if err := tt.Click("More options for Linked Track"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Play next") {
		t.Fatalf("the menu is not open: %q", tt.Texts())
	}
	if _, ok := tt.Find("Add Linked Track to queue"); !ok {
		t.Errorf("the row lost its buttons while its menu is open: %q", tt.Texts())
	}
}

func TestAMenuNearTheEdgeEndsWhereItsButtonEnds(t *testing.T) {
	a, _ := playbackApp(t)
	tt := open(t, a, "/playlist/VLPL_metadata")
	hoverRow(t, tt, "Linked Track")
	button, ok := tt.Find("More options for Linked Track")
	if !ok {
		t.Fatalf("no menu button: %q", tt.Texts())
	}
	if err := tt.Click("More options for Linked Track"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	item, ok := tt.Find("Play next")
	if !ok {
		t.Fatalf("the menu is not open: %q", tt.Texts())
	}
	// The items are 8 inside the panel, 232 wide.
	if got, want := item.X+item.W+8, button.X+button.W; got != want {
		t.Errorf("the menu ends at %v, its button at %v", got, want)
	}
}

func TestALetGoSwipeCarriesThePointersSpeedIntoTheSpringBack(t *testing.T) {
	for _, fast := range []bool{true, false} {
		letGoSwipe(t, fast)
	}
}

// letGoSwipe lets go of a short swipe, fast (the pointer still moving) or
// after it has rested a while, and checks the spring back.
func letGoSwipe(t *testing.T, fast bool) {
	t.Helper()
	a, _ := playbackApp(t)
	playing := tracks("a")
	a.play(playing[0], playing)
	tt := open(t, a, "/playlist/VLPL_metadata")
	row := hoverRow(t, tt, "Linked Track")
	a.swipeMods = 0
	// How far the row has slid: the width of the strip it uncovers.
	fill := a.scheme().SecondaryContainer
	slid := func() float32 {
		img := tt.Image()
		y := int(row.Y+row.H/2) - 12 // above the glyph
		first, last := -1, -1
		for px := int(row.X); px < int(row.X+row.W)/2; px++ {
			c := img.RGBAAt(px, y)
			if max(int(c.R)-int(fill.R), int(fill.R)-int(c.R)) <= 2 && max(int(c.B)-int(fill.B), int(fill.B)-int(c.B)) <= 2 {
				if first < 0 {
					first = px
				}
				last = px
			}
		}
		if first < 0 {
			return 0
		}
		return float32(last - first + 1)
	}
	x, y := row.X+row.W/2, row.Y+row.H/2
	tt.Press(ui.Point{X: x, Y: y}, 0)
	for _, step := range []float32{20, 40, 60, 80} {
		tt.MoveTo(ui.Point{X: x + step, Y: y})
	}
	if !fast {
		tt.Advance(300 * time.Millisecond)
	}
	tt.Release(ui.Point{X: x + 80, Y: y})
	released, furthest := slid(), float32(0)
	for range 30 {
		furthest = max(furthest, slid())
		tt.Frame()
	}
	tt.Advance(2 * time.Second)
	if released < 80 {
		t.Fatalf("the row had slid %v at release, want a swipe of about 80 and its strip's padding", released)
	}
	if fast && furthest <= released+1 {
		t.Errorf("the row only went back from %v (furthest %v): a fast release keeps going the way the pointer went", released, furthest)
	}
	if !fast && furthest > released+1 {
		t.Errorf("a release at rest still moved on, from %v to %v", released, furthest)
	}
	if got := slid(); got > 0 {
		t.Errorf("the row rests %v from its place", got)
	}
}
