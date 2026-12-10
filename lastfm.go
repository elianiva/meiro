package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/lastfm"
	"github.com/elianiva/meiro/m3"
)

type lastFMKey struct {
	configured, connecting bool
	user                   string
	reconnect              bool
	queued                 int
	err                    string
}

func (a *app) lastFMCard() {
	s := &a.scrobble
	sc := m3.Live()
	a.settingsCard("Last.fm", m3.IconMusicNote, func() {
		region(a, "the Last.fm settings", func() lastFMKey {
			a.t.lastfm.Get()
			a.t.settings.Get()
			return lastFMKey{s.client.Configured(), s.connect.busy(), a.settings.LastFMUser, s.reconnect, s.outbox.Len(), s.connectErr}
		}, func(k lastFMKey) {
			ui.Column().Style(style.Gap(22)).Children(func() {
				switch {
				case !k.configured:
					settingLabel("Scrobbling", "This build of Meiro has no Last.fm application key, so it cannot connect to Last.fm.")
				case k.connecting:
					ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
						settingLabel("Waiting for approval", "Approve Meiro on the Last.fm page that opened in your browser. Meiro connects as soon as you do, and never sees your Last.fm password.").Style(style.Grow(1))
						m3.LoadingIndicator(40, false)
						m3.Button(m3.ButtonSpec{Label: "Cancel", Kind: m3.Outlined, Size: m3.Medium56, Key: "lastfm-cancel", OnClick: a.on(a.cancelLastFMConnect)})
					})
				case k.user == "":
					ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
						settingLabel("Scrobbling", "Send the tracks you listen to, and what is playing now, to your Last.fm profile.").Style(style.Grow(1))
						m3.Button(m3.ButtonSpec{Label: "Connect Last.fm", Kind: m3.Filled, Size: m3.Medium56, Key: "lastfm-connect", OnClick: a.on(a.connectLastFM)})
					})
				default:
					a.lastFMConnected(k)
				}
				if k.err != "" {
					m3.Text(m3.BodyMedium, k.err).Style(style.TextColor(sc.Error), style.MaxLines(3))
				}
			})
		})
	})
}

func (a *app) lastFMConnected(k lastFMKey) {
	sc := m3.Live()
	scrobbling := settingSignal(a, func() bool { return !a.settings.LastFMPaused }, func(on bool) { a.setLastFMPaused(!on) })
	ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
		body := "Plays are sent to Last.fm after you have listened to them for long enough."
		if k.queued > 0 {
			body += fmt.Sprintf(" %d waiting to be sent.", k.queued)
		}
		settingLabel("Connected as "+k.user, body).Style(style.Grow(1))
		m3.Button(m3.ButtonSpec{Label: "Disconnect", Kind: m3.Tonal, Size: m3.Medium56, Key: "lastfm-disconnect", OnClick: a.on(a.disconnectLastFM)})
	})
	if k.reconnect {
		ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
			ui.Icon(m3.IconError).Style(style.FontSize(24), style.TextColor(sc.Error))
			settingLabel("Connect again", "Last.fm no longer accepts this connection. Plays wait on this device until you reconnect.").Style(style.Grow(1))
			m3.Button(m3.ButtonSpec{Label: "Reconnect", Kind: m3.Filled, Size: m3.Medium56, Key: "lastfm-reconnect", OnClick: a.on(a.connectLastFM)})
		})
	}
	ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
		settingLabel("Scrobble plays", "Turn off to pause scrobbling without disconnecting.").Style(style.Grow(1))
		m3.Switch(scrobbling, "Scrobble to Last.fm")
	})
}

func (a *app) connectLastFM() {
	s := &a.scrobble
	if !s.client.Configured() || s.connect.busy() {
		return
	}
	s.connectErr = ""
	client := s.client
	defer a.touch(a.t.lastfm)
	startTask(a, &s.connect, scrobbleCallTimeout, func(ctx context.Context) (string, error) {
		return client.Token(ctx)
	}, func(token string, err error) {
		defer a.touch(a.t.lastfm)
		if err != nil {
			s.connectErr = "Could not reach Last.fm: " + firstLine(err.Error())
			return
		}
		if err := a.openURL(client.AuthURL(token)); err != nil {
			s.connectErr = "Could not open the browser: " + firstLine(err.Error())
			return
		}
		a.awaitApproval(client, token)
	})
}

func (a *app) awaitApproval(client *lastfm.Client, token string) {
	s := &a.scrobble
	sleep := a.sleep
	defer a.touch(a.t.lastfm)
	startTask(a, &s.connect, connectTimeout, func(ctx context.Context) (lastfm.Session, error) {
		for {
			session, err := client.Session(ctx, token)
			if err == nil || (!lastfm.NotApproved(err) && !lastfm.Transient(err)) {
				return session, err
			}
			if err := sleep(ctx, approvalPoll); err != nil {
				return lastfm.Session{}, err
			}
		}
	}, func(session lastfm.Session, err error) {
		defer a.touch(a.t.lastfm)
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			s.connectErr = "Last.fm was not approved in time. Try connecting again."
		case err != nil:
			s.connectErr = "Last.fm did not connect: " + firstLine(err.Error())
		default:
			a.finishConnect(session)
		}
	})
}

func (a *app) finishConnect(session lastfm.Session) {
	s := &a.scrobble
	store := s.store
	spawn(a, func() error {
		if store.Path == "" {
			return os.ErrNotExist
		}
		return store.Save(context.Background(), session.Key)
	}, func(err error) {
		defer a.touch(a.t.lastfm)
		if err != nil {
			log.Printf("last.fm: saving the session: %v", err)
			s.connectErr = "Meiro could not keep the Last.fm session safely, so it did not connect."
			return
		}
		connectedAnotherAccount := a.settings.LastFMUser != session.Name
		if connectedAnotherAccount {
			s.outbox.Clear()
		}
		s.session, s.reconnect, s.connectErr = session.Key, false, ""
		a.settings.LastFMUser, a.settings.LastFMPaused = session.Name, false
		a.saveSettings()
		a.say("Connected to Last.fm as " + session.Name)
		a.followCurrent()
		a.flushScrobbles()
	})
}

func (a *app) cancelLastFMConnect() {
	a.scrobble.connect.stop()
	a.scrobble.connectErr = ""
	a.touch(a.t.lastfm)
}

func (a *app) disconnectLastFM() {
	s := &a.scrobble
	s.connect.stop()
	s.load.stop()
	s.flush.stop()
	s.session, s.reconnect, s.connectErr = "", false, ""
	a.settings.LastFMUser, a.settings.LastFMPaused = "", false
	if !a.scrobbling() {
		s.listen = nil
	}
	s.outbox.Clear()
	a.saveSettings()
	a.touch(a.t.lastfm)
	store := s.store
	spawn(a, func() error {
		if store.Path == "" {
			return nil
		}
		return store.Delete(context.Background())
	}, func(err error) {
		if err != nil {
			log.Printf("last.fm: removing the saved session: %v", err)
			a.say("Disconnected, but Meiro could not delete the saved Last.fm session")
		}
	})
}

func (a *app) setLastFMPaused(paused bool) {
	if a.settings.LastFMUser == "" || a.settings.LastFMPaused == paused {
		return
	}
	a.settings.LastFMPaused = paused
	if !a.scrobbling() {
		a.scrobble.listen = nil
	}
	a.saveSettings()
	if !paused {
		a.followCurrent()
		a.flushScrobbles()
	}
}
