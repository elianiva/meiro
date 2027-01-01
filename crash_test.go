package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"
)

func TestAPanicWhileDrawingShowsTheCrashDialog(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		msg := tear.StringMatching(`boom [a-z]{1,12}`).Draw(t, "message")
		a := newTestApp(r)
		a.logsDir = "/logs"
		var opened []string
		a.openPath = func(path string) error { opened = append(opened, path); return nil }
		boom := true
		tt := ui.NewTester(func() {
			a.guard(func() {
				if boom {
					panic(msg + " Cookie: SAPISID=hunter2")
				}
				a.view()
			})
		}, 1000, 900)
		r.must(tt.HasText("Meiro hit a problem") && tt.HasText(msg), "no crash dialog for %q: %q", msg, tt.Texts())
		r.must(tt.Click("Copy details") == nil, "no copy button: %q", tt.Texts())
		copied := tt.Clipboard()
		r.must(strings.Contains(copied, msg) && strings.Contains(copied, "goroutine") && !strings.Contains(copied, "hunter2"), "copied details for %q: %q", msg, copied)
		r.must(tt.Click("Open logs") == nil && len(opened) == 1 && opened[0] == "/logs", "opened %v", opened)
		boom = false
		a.router.Push("/settings")
		r.must(tt.Click("Continue") == nil, "no Continue button: %q", tt.Texts())
		r.must(a.crash.Peek() == nil && !tt.HasText("Meiro hit a problem") && a.path() == routeByID(routeHome).path(""), "Continue left crash=%v path=%q", a.crash.Peek(), a.path())
	})
}

func TestAPanicInBackgroundWorkShowsTheCrashDialog(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		msg := tear.StringMatching(`work [a-z]{1,12}`).Draw(t, "message")
		where := tear.StringMatching(`[a-z]{1,8} work`).Draw(t, "where")
		a := newTestApp(r)
		tt := newTester(r, a.view, 1000, 900)
		func() {
			defer a.recoverBackground(where)
			panic(msg)
		}()
		tt.Frame()
		r.must(tt.HasText("Meiro hit a problem") && tt.HasText(msg) && a.crash.Peek() != nil && !a.crash.Peek().inView, "background panic %q (%s): crash %+v texts %q", msg, where, a.crash.Peek(), tt.Texts())
		r.must(tt.Click("Copy details") == nil, "no copy button: %q", tt.Texts())
		copied := tt.Clipboard()
		r.must(strings.Contains(copied, msg) && strings.Contains(copied, "goroutine"), "background details for %q: %q", msg, copied)
		r.must(tt.Click("Continue") == nil, "no Continue button: %q", tt.Texts())
		r.must(a.crash.Peek() == nil && !tt.HasText("Meiro hit a problem"), "Continue left the crash open: %q", tt.Texts())
	})
}
