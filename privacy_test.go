package main

import (
	"path/filepath"
	"testing"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/sentry"
	"github.com/elianiva/meiro/internal/settings"
)

type pingRecorder struct {
	events []string
	props  []map[string]any
}

func (r *pingRecorder) capture(event string, properties map[string]any) error {
	r.events = append(r.events, event)
	r.props = append(r.props, properties)
	return nil
}

type crashRecorder struct {
	crashes []sentry.Crash
}

func (r *crashRecorder) capture(crash sentry.Crash) error {
	r.crashes = append(r.crashes, crash)
	return nil
}

func TestPrivacyAnswerMatchesTheEventAndSavedSettings(tb *testing.T) {
	path := filepath.Join(tb.TempDir(), "settings.json")
	tear.Check(tb, func(t *tear.T) {
		answer := tear.SampledFrom([]string{"No thanks", "Just ping", "Send details"}).Draw(t, "answer")
		a, r := newTestApp(tb), &pingRecorder{}
		a.capture, a.saver.Path = r.capture, path
		a.startPrivacy()
		tt := newTester(tb, a.view, 1000, 900)
		tt.Frame()
		if !a.privacy.ask.Peek() || len(r.events) != 0 || !tt.HasText("Send one anonymous ping?") || !tt.HasText("No thanks") || !tt.HasText("Just ping") || !tt.HasText("Send details") {
			t.Fatalf("first run ask=%v events=%v texts=%q", a.privacy.ask.Peek(), r.events, tt.Texts())
		}
		if err := tt.Click(answer); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		send, details := answer != "No thanks", answer == "Send details"
		wantEvents := 0
		if send {
			wantEvents = 1
		}
		if len(r.events) != wantEvents || (send && r.events[0] != "install") || (send && details != (len(r.props[0]) == 3)) {
			t.Fatalf("answer %q sent %v with %v", answer, r.events, r.props)
		}
		if details && (r.props[0]["os"] == nil || r.props[0]["arch"] == nil || r.props[0]["version"] == nil) {
			t.Fatalf("details lack os, arch or version: %v", r.props[0])
		}
		if a.privacy.ask.Peek() || a.settings.UsagePing == nil || *a.settings.UsagePing != send || a.settings.UsagePingDetails != details || a.settings.UsagePingSent != send {
			t.Fatalf("answer %q saved %+v", answer, a.settings)
		}
		a.saver.Wait()
		next := newTestApp(tb)
		next.settings, next.capture = settings.Load(path), r.capture
		next.startPrivacy()
		if next.privacy.ask.Peek() || len(r.events) != wantEvents || next.settings.UsagePing == nil || *next.settings.UsagePing != send || next.settings.UsagePingDetails != details || next.settings.UsagePingSent != send {
			t.Fatalf("second launch asked %v, sent %v, loaded %+v", next.privacy.ask.Peek(), r.events, next.settings)
		}
	})
}

func TestBuildWithNoKeysAsksNothing(tb *testing.T) {
	tear.Check(tb, func(t *tear.T) {
		a := newTestApp(tb)
		a.capture, a.sendCrash = nil, nil
		if ping := tear.SampledFrom([]int{-1, 0, 1}).Draw(t, "ping"); ping >= 0 {
			on := ping == 1
			a.settings.UsagePing = &on
		}
		a.settings.UsagePingSent = tear.Bool().Draw(t, "sent")
		a.startPrivacy()
		if a.privacy.ask.Peek() {
			t.Fatal("a build that cannot send asked")
		}
		a.router.Push("/settings")
		tt := newTester(tb, a.view, 1000, 900)
		tt.Frame()
		if tt.HasText("Anonymous ping") || tt.HasText("Crash reports") {
			t.Fatalf("a build that cannot send shows the privacy card: %q", tt.Texts())
		}
	})
}

func TestCrashReportsFollowTheSwitch(tb *testing.T) {
	tear.Check(tb, func(t *tear.T) {
		a, r := newTestApp(tb), &crashRecorder{}
		a.sendCrash = r.capture
		on := tear.Bool().Draw(t, "on")
		a.settings.CrashReports = on
		a.crashed("loading a thing", "boom", []byte("goroutine 1 [running]"), false)
		if a.crash.Peek().reported != on || (len(r.crashes) == 1) != on {
			t.Fatalf("reported=%v crashes=%v, want on=%v", a.crash.Peek().reported, r.crashes, on)
		}
		if !on {
			return
		}
		if got := r.crashes[0]; got.Where != "loading a thing" || got.Message != "boom" {
			t.Fatalf("report = %+v", got)
		}
		tt := newTester(tb, a.view, 1000, 900)
		tt.Frame()
		if !tt.HasText("Crash reports are on") || !tt.HasText("to Sentry") {
			t.Fatalf("the crash dialog does not say the report was sent: %q", tt.Texts())
		}
	})
}

func TestPrivacyCardControlsBothMessages(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		pings := &pingRecorder{}
		a.capture, a.sendCrash = pings.capture, (&crashRecorder{}).capture
		a.settings.UsagePing = new(bool)
		a.router.Push("/settings")
		tt := newTester(t, a.view, 1000, 900)
		tt.Frame()
		if err := tt.Click("Search settings"); err != nil {
			t.Fatal(err)
		}
		tt.Type("telemetry")
		tt.Frame()
		if !tt.HasText("Anonymous ping") || !tt.HasText("Crash reports") {
			t.Fatalf("the privacy card is missing: %q", tt.Texts())
		}
		if err := tt.Click("Anonymous install ping"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if len(pings.events) != 1 || pings.events[0] != "install" || !a.settings.UsagePingSent || a.settings.UsagePingDetails || !tt.HasText("Sent") || !tt.HasText("ping only") {
			t.Fatalf("turning the ping on sent %v, sent=%v details=%v, card=%q", pings.events, a.settings.UsagePingSent, a.settings.UsagePingDetails, tt.Texts())
		}
		if err := tt.Click("Send crash reports"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !a.settings.CrashReports {
			t.Error("the crash report switch did not turn on")
		}
		if err := tt.Click("Send crash reports"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.settings.CrashReports {
			t.Error("the crash report switch did not turn off")
		}
	})
}
