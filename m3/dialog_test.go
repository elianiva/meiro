package m3

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestDialogScrollsPastTheWindow(t *testing.T) {
	open := ui.NewSignal(true)
	const window = 300
	tt := ui.NewTester(func() {
		Provide(New(Config{}, false))
		Dialog(open, 400, func() {
			ui.Text("first").Label("first")
			ui.Box().Style(s.Height(600)).Label("spacer")
			ui.Text("last").Label("last")
		})
	}, 500, window)
	tt.Frame()

	panel, ok := tt.Find("dialog-panel")
	if !ok || panel.Y < 0 || panel.Y+panel.H > window {
		t.Fatalf("the dialog is not inside the window: %+v", panel)
	}
	if last, ok := tt.Find("last"); ok && last.Y < panel.Y+panel.H {
		t.Fatalf("the end of the dialog is already in view, at %+v, so nothing scrolls", last)
	}

	tt.Scroll(ui.Point{X: panel.X + panel.W/2, Y: panel.Y + panel.H/2}, 0, 2000)
	tt.Frame()
	last, ok := tt.Find("last")
	if !ok || last.Y < panel.Y || last.Y+last.H > panel.Y+panel.H {
		t.Fatalf("scrolling did not bring the end into the dialog: ok=%v last %+v panel %+v", ok, last, panel)
	}
	first, _ := tt.Find("first")
	if first.Y+first.H > panel.Y {
		t.Fatalf("scrolling left the start of the dialog in view, at %+v", first)
	}
	noUntracked(t, tt)
}

func TestDialogFitsATallWindow(t *testing.T) {
	open := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		Provide(New(Config{}, false))
		Dialog(open, 400, func() {
			ui.Text("only").Label("only")
		})
	}, 500, 400)
	tt.Frame()

	panel, ok := tt.Find("dialog-panel")
	only, shown := tt.Find("only")
	if !ok || !shown || only.Y < panel.Y || only.Y+only.H > panel.Y+panel.H {
		t.Fatalf("a short dialog hides its content: panel %+v only %+v", panel, only)
	}
	if panel.H > 200 {
		t.Fatalf("a short dialog takes the window's height, %+v", panel)
	}
	noUntracked(t, tt)
}

func TestDialogClosesFromTheScrimAndEscape(t *testing.T) {
	for _, close := range []func(*ui.Tester){
		func(tt *ui.Tester) { tt.Key(0, ui.KeyEscape) },
		func(tt *ui.Tester) { tt.ClickAt(ui.Point{X: 8, Y: 8}) },
	} {
		open := ui.NewSignal(true)
		tt := ui.NewTester(func() {
			Provide(New(Config{}, false))
			Dialog(open, 200, func() {
				ui.Text("inside").Label("inside")
			})
		}, 500, 400)
		tt.Frame()
		close(tt)
		tt.Frame()
		tt.Frame()
		if open.Peek() {
			t.Fatal("the dialog stayed open")
		}
		if _, ok := tt.Find("inside"); ok {
			t.Fatal("the dialog still shows after it closed")
		}
	}

	open := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		Provide(New(Config{}, false))
		Dialog(open, 200, func() {
			ui.Text("inside").Label("inside")
		})
	}, 500, 400)
	tt.Frame()
	panel, _ := tt.Find("dialog-panel")
	tt.ClickAt(ui.Point{X: panel.X + panel.W/2, Y: panel.Y + panel.H/2})
	tt.Frame()
	if !open.Peek() {
		t.Fatal("a press on the panel closed the dialog")
	}
	noUntracked(t, tt)
}

func noUntracked(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
}
