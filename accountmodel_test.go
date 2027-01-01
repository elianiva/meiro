package main

import (
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/internal/tear"
	"github.com/elianiva/meiro/youtube"
)

// heldAccount signs in an app whose background work waits for the model.
func heldAccount(t *tear.T) *heldApp {
	h := newHeldApp(t)
	t.Cleanup(func() { h.jobs = nil; h.player.Stop() })
	h.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
		return youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTrips(func(r *http.Request) (*http.Response, error) {
			reply := `{}`
			if strings.HasSuffix(r.URL.Path, "/account/account_menu") {
				reply = `{"activeAccountHeaderRenderer":{"accountName":{"simpleText":"Me"},"email":{"simpleText":"me@example.test"}}}`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
		})}})
	}
	signIn(t, h.app)
	return h
}

// However slow the replies are, Meiro ends on the channel picked last.
func TestChannelModelEndsOnTheLastPick(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		h := heldAccount(t)
		names := []string{"", "UC-brand", "UC-studio"}
		picked, back := "", false
		t.Model(8, func() []tear.Action {
			var out []tear.Action
			for i, id := range names {
				out = append(out, tear.Action{Name: "pick " + strconv.Itoa(i), Do: func() {
					back = h.account.switching.busy() && id == h.account.session.Peek().channel
					picked = id
					h.on(func() { h.switchChannel(youtube.AccountChannel{Name: "Channel", ChannelID: id}, true) })()
				}})
			}
			for i := range h.jobs {
				out = append(out, tear.Action{Name: "reply " + strconv.Itoa(i), Weight: 2, Do: func() { h.finish(i) }})
			}
			return append(out, tear.Action{Name: "every reply", Weight: 2, Do: func() { h.finishAll(t) }})
		}, func() {
			if now := h.account.session.Peek().channel; len(h.jobs) == 0 && now != picked {
				t.KnownBug(back, "channel-switch-ignores-going-back", "picked %q last, and Meiro uses %q", picked, now)
				t.Fatalf("picked %q last, and Meiro uses %q", picked, now)
			}
		})
	})
}

// A change to the settings file does what the switch in Settings does.
func TestSettingsFileSwitchesAccountAudio(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		h := heldAccount(t)
		h.saver.Path = filepath.Join(t.TempDir(), "settings.json")
		h.settings = settings.Defaults()
		h.settings.AccountAudio = tear.Bool().Draw(t, "before")
		h.syncAudioAuth()
		next := h.settings
		next.AccountAudio = tear.Bool().Draw(t, "after")
		watchedSettings(t, h.saver.Path, next)
		h.checkSettings()
		h.finishAll(t)
		must(t, h.settings.AccountAudio == next.AccountAudio, "the file did not apply")
		cookie, _ := h.audioAuth.get()
		on := cookie != ""
		t.KnownBug(on != next.AccountAudio, "settings-file-leaves-account-audio", "AccountAudio is %v, and Meiro has it %v", next.AccountAudio, on)
		must(t, on == next.AccountAudio, "AccountAudio is %v, and Meiro has it %v", next.AccountAudio, on)
	})
}
