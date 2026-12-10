package main

import (
	"log"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/sentry"
	"github.com/elianiva/meiro/m3"
)

var posthogProjectKey, sentryProjectDSN string

func posthogKey() string {
	if posthogProjectKey != "" {
		return posthogProjectKey
	}
	return os.Getenv("MEIRO_POSTHOG_KEY")
}

func sentryDSN() string {
	if sentryProjectDSN != "" {
		return sentryProjectDSN
	}
	return os.Getenv("MEIRO_SENTRY_DSN")
}

const privacyURL = "https://github.com/elianiva/meiro#privacy"

type privacyState struct {
	ask     *ui.Signal[bool]
	sending bool
}

func (a *app) startPrivacy() {
	if a.capture == nil || a.settings.UsagePingSent {
		return
	}
	if a.settings.UsagePing == nil {
		a.privacy.ask.Set(true)
		return
	}
	if a.usagePingOn() {
		a.sendUsagePing()
	}
}

func (a *app) usagePingOn() bool {
	return a.settings.UsagePing != nil && *a.settings.UsagePing
}

func (a *app) answerUsagePing(details bool) {
	on := true
	a.settings.UsagePing, a.settings.UsagePingDetails = &on, details
	a.saveSettings()
	a.sendUsagePing()
}

func (a *app) declineUsagePing() {
	off := false
	a.settings.UsagePing, a.settings.UsagePingDetails = &off, false
	a.saveSettings()
}

func (a *app) setUsagePing(on bool) {
	a.settings.UsagePing = &on
	if !on {
		a.settings.UsagePingDetails = false
	}
	a.saveSettings()
	if on {
		a.sendUsagePing()
	}
}

func (a *app) sendUsagePing() {
	capture := a.capture
	if capture == nil || a.settings.UsagePingSent || a.privacy.sending || !a.usagePingOn() {
		return
	}
	var properties map[string]any
	if a.settings.UsagePingDetails {
		properties = map[string]any{"os": runtime.GOOS, "arch": runtime.GOARCH, "version": appVersion()}
	}
	a.privacy.sending = true
	spawn(a, func() error {
		return capture("install", properties)
	}, func(err error) {
		a.privacy.sending = false
		if err != nil {
			log.Printf("sending the install ping: %v", err)
			return
		}
		a.settings.UsagePingSent = true
		a.saveSettings()
	})
}

func appVersion() string {
	if version := mygo.App.Version(); version != "" {
		return version
	}
	return "development"
}

func (a *app) reportCrash(crash sentry.Crash) bool {
	send := a.sendCrash
	if send == nil || !a.settings.CrashReports {
		return false
	}
	a.run(func() {
		if err := send(crash); err != nil {
			log.Printf("sending a crash report: %v", err)
		}
	})
	return true
}

// privacyDialog asks about the install ping while a.privacy.ask is set.
// The dialog is made once per theme: its signal follows a.privacy.ask,
// and answers it when the dialog is closed any other way.
func (a *app) privacyDialog() {
	sc := m3.Live()
	open := ui.NewSignal(false)
	ui.Watch(func() bool { return a.privacy.ask.Get() }, func(ask, _ bool) { open.Set(ask) })
	ui.Watch(open.Get, func(v, _ bool) {
		if !v && a.privacy.ask.Peek() {
			a.on(func() {
				a.privacy.ask.Set(false)
				a.declineUsagePing()
			})()
		}
	})
	answer := func(fn func()) func() {
		return func() {
			a.on(func() {
				a.privacy.ask.Set(false)
				fn()
			})()
			open.Set(false)
		}
	}
	m3.Dialog(open, 520, func() {
		m3.EmphasizedText(m3.HeadlineSmall, "Send one anonymous ping?")
		m3.Text(m3.BodyMedium, "One message, so I know how many people use Meiro. Nothing is sent unless you choose.").Style(s.TextColor(sc.OnSurfaceVariant))
		m3.Text(m3.BodyMedium, "Send details adds your OS, architecture and the Meiro version. Just ping sends only a random ID.").Style(s.TextColor(sc.OnSurfaceVariant))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			m3.Button(m3.ButtonSpec{Label: "No thanks", Kind: m3.TextOnly, Key: "decline-usage-ping", OnClick: answer(a.declineUsagePing)})
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				m3.Button(m3.ButtonSpec{Label: "Just ping", Kind: m3.TextOnly, Key: "ping-without-details", OnClick: answer(func() { a.answerUsagePing(false) })})
				m3.Button(m3.ButtonSpec{Label: "Send details", Key: "ping-with-details", OnClick: answer(func() { a.answerUsagePing(true) })})
			})
		})
	})
}

type pingKey struct{ sent, details bool }

func (a *app) privacyCard() {
	if a.capture == nil && a.sendCrash == nil {
		return
	}
	sc := m3.Live()
	ping := settingSignal(a, a.usagePingOn, a.setUsagePing)
	details := settingSignal(a, func() bool { return a.settings.UsagePingDetails }, func(on bool) {
		a.settings.UsagePingDetails = on
		a.saveSettings()
	})
	crashes := settingSignal(a, func() bool { return a.settings.CrashReports }, func(on bool) {
		a.settings.CrashReports = on
		a.saveSettings()
	})
	a.settingsCard("Privacy", m3.IconShield, func() {
		if a.capture != nil {
			region(a, "the anonymous ping", func() pingKey {
				a.t.settings.Get()
				return pingKey{a.settings.UsagePingSent, a.settings.UsagePingSent && a.settings.UsagePingDetails}
			}, func(k pingKey) {
				ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
					body := "One message on first run, so I know how many people use Meiro. It carries a random ID and nothing about you."
					if k.sent {
						body = "Sent, ping only. It carried a random ID and nothing about you."
						if k.details {
							body = "Sent with the OS, architecture and Meiro version. It carried nothing else."
						}
					}
					settingLabel("Anonymous ping", body).Style(s.Grow(1))
					if k.sent {
						ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
							ui.Icon(m3.IconCheck).Style(s.FontSize(20), s.TextColor(sc.Primary))
							m3.Text(m3.LabelLarge, "Sent").Style(s.TextColor(sc.Primary))
						})
						return
					}
					m3.Switch(ping, "Anonymous install ping")
				})
			})
			region(a, "the system details", func() bool {
				a.t.settings.Get()
				return a.usagePingOn() && !a.settings.UsagePingSent
			}, func(show bool) {
				if show {
					settingSwitchRow("System details", "Include the OS, architecture and Meiro version with the ping, so I can see which builds people run.", "Include system details", details)
				}
			})
		}
		if a.sendCrash != nil {
			settingSwitchRow("Crash reports", "When Meiro crashes, send the details to Sentry. Passwords, cookies and web addresses are removed first. Off unless you turn it on.", "Send crash reports", crashes)
		}
		ui.Row().Style(s.Gap(16), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			m3.Button(m3.ButtonSpec{Label: "What is sent", Kind: m3.TextOnly, Key: "privacy-learn-card", OnClick: a.on(a.openPrivacy)})
		})
	})
}

func (a *app) openPrivacy() {
	spawn(a, func() error { return a.openURL(privacyURL) }, func(err error) {
		if err != nil {
			a.say("Could not open the privacy page: " + err.Error())
		}
	})
}
