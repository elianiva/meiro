package main

import (
	"fmt"
	"log"
	"runtime"
	"runtime/debug"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/applog"
	"github.com/elianiva/meiro/internal/report"
	"github.com/elianiva/meiro/internal/sentry"
	"github.com/elianiva/meiro/m3"
)

type crashState struct {
	open           *ui.Signal[bool]
	where, message string
	details        string
	reported       bool
	inView         bool
}

func (a *app) recoverMain(where string) {
	if v := recover(); v != nil {
		a.crashed(where, v, debug.Stack(), false)
	}
}

func (a *app) recoverBackground(where string) {
	if v := recover(); v != nil {
		stack := debug.Stack()
		a.update(func() { a.crashed(where, v, stack, false) })
	}
}

func (a *app) guarded(where string, fn func()) {
	defer a.recoverBackground(where)
	fn()
}

// frame is the window's content: the view, guarded. A panic while the
// view is made shows the crash dialog in its place; a panic in a region
// built later is caught by a.built, and shows it over the window.
func (a *app) frame() { a.guard(a.view) }

func (a *app) guard(build func()) {
	defer func() {
		if v := recover(); v != nil {
			a.crashed("drawing the window", v, debug.Stack(), true)
			if !a.crashShown {
				a.crashShown = true
				if a.th == nil {
					a.openTheme(ui.Current(), false)
				}
				a.crashRegion()
			}
		}
	}()
	build()
}

func (a *app) crashed(where string, v any, stack []byte, inView bool) {
	message := fmt.Sprint(v)
	details := applog.Redact(crashDetails(where, message, stack))
	log.Printf("panic while %s: %s\n%s", where, message, stack)
	if d := a.crash.Peek(); d != nil {
		d.inView = d.inView || inView
		return
	}
	a.crash.Set(&crashState{
		open: ui.NewSignal(true), where: where, inView: inView,
		message: applog.Redact(message), details: details,
		reported: a.reportCrash(sentry.Crash{Where: where, Message: message, Details: details, Stack: string(stack)}),
	})
}

func crashDetails(where, message string, stack []byte) string {
	return fmt.Sprintf("%s\nPanic while %s: %s\n\n%s", buildLine(), where, message, stack)
}

func buildLine() string {
	version := (report.Info{App: mygo.App.Version()}).Version()
	return fmt.Sprintf("Meiro %s on %s/%s, %s", version, runtime.GOOS, runtime.GOARCH, runtime.Version())
}

// crashRegion shows the crash dialog while a.crash is set. The dialog is
// made for each crash, so its signal is the crash's own.
func (a *app) crashRegion() {
	region(a, "the crash dialog", a.crash.Get, func(*crashState) { a.crashDialog() })
}

func (a *app) crashDialog() {
	c := ui.Current()
	d := a.crash.Peek()
	if d == nil {
		return
	}
	sc := m3.Live()
	// Escape or the scrim closes the dialog through its signal.
	ui.Watch(d.open.Get, func(open, _ bool) {
		if !open {
			a.dismissCrash()
			a.sync()
		}
	})
	m3.Dialog(d.open, 520, func() {
		m3.EmphasizedText(m3.HeadlineSmall, "Meiro hit a problem")
		m3.Text(m3.BodyMedium, "Something went wrong while "+d.where+". The details are in the log. Copying them helps when you report the problem.").
			Style(s.TextColor(sc.OnSurfaceVariant))
		if d.reported {
			m3.Text(m3.BodyMedium, "Crash reports are on, so Meiro sent this report to Sentry.").Style(s.TextColor(sc.OnSurfaceVariant))
		}
		ui.Column().Style(s.Padding(12, 16), s.Radius(m3.Large), s.Background(sc.SurfaceContainerHighest)).Children(func() {
			m3.Text(m3.BodyMedium, d.message).Style(s.TextColor(sc.OnSurface), s.MaxLines(4))
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			m3.Button(m3.ButtonSpec{Label: "Copy details", Kind: m3.TextOnly, Key: "copy-crash", OnClick: func() {
				c.Clipboard().SetText(d.details)
				c.Toast("Details copied")
			}})
			m3.Button(m3.ButtonSpec{Label: "Open logs", Kind: m3.TextOnly, Disabled: a.logsDir == "", Key: "open-crash-logs", OnClick: a.openLogs})
			m3.Button(m3.ButtonSpec{Label: "Continue", Key: "dismiss-crash", OnClick: func() {
				a.dismissCrash()
				a.sync()
			}})
		})
	})
}

func (a *app) dismissCrash() {
	d := a.crash.Peek()
	if d == nil {
		return
	}
	a.crash.Set(nil)
	d.open.Set(false)
	if d.inView {
		a.navigate(routeHome)
	}
}
