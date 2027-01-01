package m3

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"
)

func TestDialogStaysInsideTheWindowAndScrollsToItsEnd(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		w, h := tear.Float32Range(240, 900).Draw(t, "width"), tear.Float32Range(160, 800).Draw(t, "height")
		width, content := tear.Float32Range(100, 700).Draw(t, "dialogWidth"), tear.SampledFrom([]float32{0, h * 2, h*3 + 200}).Draw(t, "content")
		open := ui.NewSignal(true)
		tt := ui.NewTester(func() {
			Provide(New(Config{}, false))
			Dialog(open, width, func() {
				ui.Text("first").Label("first")
				ui.Box().Style(s.Height(content)).Label("spacer")
				ui.Text("last").Label("last")
			})
		}, w, h)
		panel, ok := tt.Find("dialog-panel")
		if !ok || panel.X < 0 || panel.Y < 0 || panel.X+panel.W > w || panel.Y+panel.H > h || panel.H > h-dialogWindowMargin+1 {
			t.Fatalf("dialog panel %+v is not inside the %gx%g window", panel, w, h)
		}
		first, _ := tt.Find("first")
		last, _ := tt.Find("last")
		if last.Y+last.H <= panel.Y+panel.H {
			if first.Y < panel.Y || first.Y+first.H > panel.Y+panel.H {
				t.Fatalf("content that fits is clipped: %+v in %+v", first, panel)
			}
		} else {
			tt.Scroll(ui.Point{X: panel.X + panel.W/2, Y: panel.Y + panel.H/2}, 0, 10000)
			last, _ = tt.Find("last")
			first, _ = tt.Find("first")
			if last.Y < panel.Y || last.Y+last.H > panel.Y+panel.H || first.Y+first.H > panel.Y {
				t.Fatalf("scrolling did not reveal the dialog end: first %+v, last %+v, panel %+v", first, last, panel)
			}
		}
		noUntracked(t, tt)
	})
}

func TestDialogClosesFromScrimOrEscapeButNotPanel(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		w, h := tear.Float32Range(300, 700).Draw(t, "width"), tear.Float32Range(240, 600).Draw(t, "height")
		action := tear.IntRange(0, 2).Draw(t, "action")
		open := ui.NewSignal(true)
		tt := ui.NewTester(func() {
			Provide(New(Config{}, false))
			Dialog(open, 200, func() { ui.Text("inside").Label("inside") })
		}, w, h)
		panel, _ := tt.Find("dialog-panel")
		switch action {
		case 0:
			tt.Key(0, ui.KeyEscape)
		case 1:
			tt.ClickAt(ui.Point{X: 8, Y: 8})
		default:
			tt.ClickAt(ui.Point{X: panel.X + panel.W/2, Y: panel.Y + panel.H/2})
		}
		_, shown := tt.Find("inside")
		if open.Peek() != (action == 2) || shown != (action == 2) {
			t.Fatalf("action %d left open %v, shown %v", action, open.Peek(), shown)
		}
		noUntracked(t, tt)
	})
}

func noUntracked(t tear.TB, tt *ui.Tester) {
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
}
