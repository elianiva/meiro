package main

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/lastfm"
	"github.com/elianiva/meiro/internal/listenbrainz"
	"github.com/elianiva/meiro/internal/secretfile"
	"github.com/elianiva/meiro/m3"
)

type listenBrainzKey struct {
	connecting, reconnect bool
	user, server          string
	queued                int
}

func (a *app) listenBrainzCard() {
	lb := &a.scrobble.lb
	a.settingsCard("ListenBrainz", m3.IconMusicNote, func() {
		region(a, "the ListenBrainz settings", func() listenBrainzKey {
			a.t.listenbrainz.Get()
			a.t.settings.Get()
			return listenBrainzKey{lb.connect.busy(), lb.reconnect, a.settings.ListenBrainzUser, a.listenBrainzServer(), lb.outbox.Len()}
		}, func(k listenBrainzKey) {
			ui.Column().Style(style.Gap(22)).Children(func() {
				if k.user != "" {
					a.listenBrainzConnected(k)
					return
				}
				settingLabel("Scrobbling", "Send your plays to ListenBrainz, or to a server that speaks its API.")
				ui.Column().Style(style.Gap(16)).Children(func() {
					m3.TextField(m3.TextFieldSpec{
						Value: lb.urlText, Label: "Server", Key: "listenbrainz-server",
						Error:    func() string { a.t.listenbrainz.Get(); return lb.serverErr },
						OnChange: a.on(func() { a.clearListenBrainzError(&lb.serverErr) }),
						OnSubmit: a.on(a.connectListenBrainz),
					})
					a.listenBrainzTokenField()
				})
				a.listenBrainzConnectButton(k, "Connect ListenBrainz")
			})
		})
	})
}

// listenBrainzTokenField is the token field. Once connected, the server
// field is gone, so the token field also says what went wrong with it.
func (a *app) listenBrainzTokenField() {
	lb := &a.scrobble.lb
	m3.TextField(m3.TextFieldSpec{
		Value: lb.tokenText, Label: "User token", Supporting: "Find it in your ListenBrainz settings.", Secret: true, Key: "listenbrainz-token",
		Error: func() string {
			a.t.listenbrainz.Get()
			if lb.tokenErr == "" && a.settings.ListenBrainzUser != "" {
				return lb.serverErr
			}
			return lb.tokenErr
		},
		OnChange: a.on(func() {
			if a.settings.ListenBrainzUser != "" {
				a.clearListenBrainzError(&lb.serverErr)
			}
			a.clearListenBrainzError(&lb.tokenErr)
		}),
		OnSubmit: a.on(a.connectListenBrainz),
	})
}

// clearListenBrainzError drops a field's error once the user edits it.
func (a *app) clearListenBrainzError(err *string) {
	if *err != "" {
		*err = ""
		a.touch(a.t.listenbrainz)
	}
}

func (a *app) listenBrainzConnectButton(k listenBrainzKey, label string) {
	ui.Row().Style(style.Gap(16), style.Align(style.Center), style.Justify(style.End)).Children(func() {
		if k.connecting {
			m3.LoadingIndicator(40, false)
			m3.Button(m3.ButtonSpec{Label: "Cancel", Kind: m3.Outlined, Size: m3.Medium56, Key: "listenbrainz-cancel", OnClick: a.on(a.cancelListenBrainzConnect)})
			return
		}
		m3.Button(m3.ButtonSpec{Label: label, Kind: m3.Filled, Size: m3.Medium56, Key: "listenbrainz-connect", OnClick: a.on(a.connectListenBrainz)})
	})
}

func (a *app) listenBrainzConnected(k listenBrainzKey) {
	sc := m3.Live()
	scrobbling := settingSignal(a, func() bool { return !a.settings.ListenBrainzPaused }, func(on bool) { a.setListenBrainzPaused(!on) })
	ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
		body := "Plays go to " + k.server + " after you have listened to them for long enough."
		if k.queued > 0 {
			body += fmt.Sprintf(" %d waiting to be sent.", k.queued)
		}
		settingLabel("Connected as "+k.user, body).Style(style.Grow(1))
		m3.Button(m3.ButtonSpec{Label: "Disconnect", Kind: m3.Tonal, Size: m3.Medium56, Key: "listenbrainz-disconnect", OnClick: a.on(a.disconnectListenBrainz)})
	})
	if k.reconnect {
		ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
			ui.Icon(m3.IconError).Style(style.FontSize(24), style.TextColor(sc.Error))
			settingLabel("Enter a new token", k.server+" no longer accepts your token. Plays wait on this device until you enter a new one.").Style(style.Grow(1))
		})
		a.listenBrainzTokenField()
		a.listenBrainzConnectButton(k, "Reconnect")
	}
	ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
		settingLabel("Scrobble plays", "Turn off to pause scrobbling without disconnecting.").Style(style.Grow(1))
		m3.Switch(scrobbling, "Scrobble to ListenBrainz")
	})
}

// listenBrainzServer names the server plays go to.
func (a *app) listenBrainzServer() string { return listenbrainz.ServerName(a.settings.ListenBrainzURL) }

func (a *app) connectListenBrainz() {
	lb := &a.scrobble.lb
	if lb.connect.busy() {
		return
	}
	defer a.touch(a.t.listenbrainz)
	raw := lb.urlText.Peek()
	if a.settings.ListenBrainzUser != "" {
		raw = a.settings.ListenBrainzURL
	}
	root, err := listenbrainz.Root(raw)
	if err != nil {
		lb.serverErr = "Enter a web address, such as " + listenbrainz.DefaultRoot
		return
	}
	token := strings.TrimSpace(lb.tokenText.Peek())
	if token == "" {
		lb.tokenErr = "Enter your user token"
		return
	}
	lb.serverErr, lb.tokenErr = "", ""
	client := &listenbrainz.Client{Root: root, Version: lb.version}
	server := listenbrainz.ServerName(root)
	startTask(a, &lb.connect, scrobbleCallTimeout, func(ctx context.Context) (string, error) {
		return client.ValidateToken(ctx, token)
	}, func(user string, err error) {
		defer a.touch(a.t.listenbrainz)
		switch {
		case listenbrainz.InvalidToken(err):
			lb.tokenErr = server + " does not accept this token"
		case err != nil:
			lb.serverErr = "Could not reach " + server + ": " + firstLine(err.Error())
		default:
			if user == "" {
				user = server
			}
			a.finishListenBrainzConnect(root, token, user)
		}
	})
}

func (a *app) finishListenBrainzConnect(root, token, user string) {
	lb := &a.scrobble.lb
	store := lb.store
	spawn(a, func() error {
		if store.Path == "" {
			return os.ErrNotExist
		}
		return store.Save(context.Background(), token)
	}, func(err error) {
		defer a.touch(a.t.listenbrainz)
		if err != nil {
			log.Printf("listenbrainz: saving the token: %v", err)
			lb.tokenErr = "Meiro could not keep the token safely, so it did not connect"
			return
		}
		lb.urlText.Set(root)
		if root == listenbrainz.DefaultRoot {
			root = ""
		}
		if a.settings.ListenBrainzUser != user || a.settings.ListenBrainzURL != root {
			lb.outbox.Clear()
		}
		lb.token, lb.reconnect, lb.serverErr, lb.tokenErr = token, false, "", ""
		lb.tokenText.Set("")
		a.settings.ListenBrainzUser, a.settings.ListenBrainzURL, a.settings.ListenBrainzPaused = user, root, false
		a.saveSettings()
		a.say("Connected to " + listenbrainz.ServerName(root) + " as " + user)
		a.followCurrent()
		a.flushScrobbles()
	})
}

func (a *app) cancelListenBrainzConnect() {
	a.scrobble.lb.connect.stop()
	a.scrobble.lb.serverErr, a.scrobble.lb.tokenErr = "", ""
	a.touch(a.t.listenbrainz)
}

func (a *app) disconnectListenBrainz() {
	lb := &a.scrobble.lb
	lb.connect.stop()
	lb.load.stop()
	lb.flush.stop()
	lb.token, lb.reconnect, lb.serverErr, lb.tokenErr = "", false, "", ""
	a.settings.ListenBrainzUser, a.settings.ListenBrainzPaused = "", false
	if !a.scrobbling() {
		a.scrobble.listen = nil
	}
	lb.outbox.Clear()
	a.saveSettings()
	a.touch(a.t.listenbrainz)
	store := lb.store
	spawn(a, func() error {
		if store.Path == "" {
			return nil
		}
		return store.Delete(context.Background())
	}, func(err error) {
		if err != nil {
			log.Printf("listenbrainz: removing the saved token: %v", err)
			a.say("Disconnected, but Meiro could not delete the saved ListenBrainz token")
		}
	})
}

func (a *app) setListenBrainzPaused(paused bool) {
	if a.settings.ListenBrainzUser == "" || a.settings.ListenBrainzPaused == paused {
		return
	}
	a.settings.ListenBrainzPaused = paused
	if !a.scrobbling() {
		a.scrobble.listen = nil
	}
	a.saveSettings()
	if !paused {
		a.followCurrent()
		a.flushScrobbles()
	}
}

func (a *app) sendListenBrainzNowPlaying(track lastfm.Track) {
	lb := &a.scrobble.lb
	if !a.listenBrainzOn() || lb.token == "" || lb.reconnect {
		return
	}
	client, token := a.listenBrainzClient(), lb.token
	spawn(a, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), scrobbleCallTimeout)
		defer cancel()
		return client.PlayingNow(ctx, token, track)
	}, func(err error) {
		if err != nil {
			log.Printf("listenbrainz: playing now: %v", err)
			a.listenBrainzFailed(err)
		}
	})
}

func (a *app) listenBrainzFailed(err error) {
	lb := &a.scrobble.lb
	if listenbrainz.InvalidToken(err) && !lb.reconnect && a.settings.ListenBrainzUser != "" {
		lb.reconnect = true
		a.touch(a.t.listenbrainz)
		a.say(listenbrainz.ServerName(a.settings.ListenBrainzURL) + " needs a new token")
	}
}

func (a *app) flushListenBrainz() {
	lb := &a.scrobble.lb
	if lb.token == "" || lb.reconnect || lb.flush.busy() || lb.outbox.Len() == 0 {
		return
	}
	client, token, outbox, now, sleep := a.listenBrainzClient(), lb.token, lb.outbox, a.scrobble.now, a.sleep
	startTask(a, &lb.flush, noTimeout, func(ctx context.Context) (struct{}, error) {
		send := func(ctx context.Context, batch []lastfm.Scrobble) error { return client.Submit(ctx, token, batch) }
		return struct{}{}, deliver(ctx, send, listenbrainz.InvalidToken, listenbrainz.Transient, outbox, now, sleep)
	}, func(_ struct{}, failure error) {
		a.touch(a.t.listenbrainz)
		if failure != nil {
			log.Printf("listenbrainz: submitting listens: %v", failure)
			a.listenBrainzFailed(failure)
			return
		}
		a.flushListenBrainz()
	})
}

func (a *app) openListenBrainz(token secretfile.File, outboxPath, version string) {
	lb := &a.scrobble.lb
	lb.store, lb.version = token, version
	lb.outbox = lastfm.OpenOutbox(outboxPath)
	lb.urlText.Set(cmp.Or(a.settings.ListenBrainzURL, listenbrainz.DefaultRoot))
	a.touch(a.t.listenbrainz)
}

func (a *app) loadListenBrainzToken() {
	lb := &a.scrobble.lb
	if a.settings.ListenBrainzUser == "" || lb.token != "" || lb.load.busy() || lb.store.Path == "" {
		return
	}
	store := lb.store
	startTask(a, &lb.load, noTimeout, func(ctx context.Context) (string, error) {
		return store.Load(ctx)
	}, func(token string, err error) {
		if err != nil {
			log.Printf("listenbrainz: reading the saved token: %v", err)
			lb.reconnect = true
			a.touch(a.t.listenbrainz)
			return
		}
		lb.token = token
		a.flushListenBrainz()
	})
}
