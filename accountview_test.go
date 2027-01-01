package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	_ "unsafe"

	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/cookies"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

// The m3 package keeps a theme and a spring per ui.Context forever. A ui.Tester
// window is never closed, so a property that builds an app per check would keep
// every one of them alive. Clear those maps after each check.
//
//go:linkname testM3Active github.com/elianiva/meiro/m3.active
var testM3Active map[*ui.Context]func() *m3.Theme

//go:linkname testM3Springs github.com/elianiva/meiro/m3.springs
var testM3Springs struct {
	sync.Mutex
	m map[any]any
}

// rootUITrialTB is a trial that builds windows.
type rootUITrialTB struct{ *tear.T }

func clearM3() {
	clear(testM3Active)
	testM3Springs.m = nil
}

func (r *rootUITrialTB) must(ok bool, format string, args ...any) {
	r.Helper()
	must(r, ok, format, args...)
}

func rootUICheck(tb *testing.T, prop func(*tear.T, *rootUITrialTB)) {
	tear.Check(tb, func(t *tear.T) {
		t.Cleanup(clearM3) // last, after the windows close
		prop(t, &rootUITrialTB{t})
	})
}

func TestAccountChannelSelection(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		ch := youtube.AccountChannel{Name: "Channel", ChannelID: tear.SampledFrom([]string{"", "UC-a", "UC-b"}).Draw(t, "id"), Selected: tear.Bool().Draw(t, "selected")}
		has, current := tear.Bool().Draw(t, "hasSelected"), tear.SampledFrom([]string{"", "UC-a", "UC-b", "UC-other"}).Draw(t, "current")
		want := has && ch.Selected || !has && current != "" && ch.ChannelID == current
		r.must(accountChannelSelected(ch, has, current) == want, "%+v has=%v current=%q: selected=%v, want %v", ch, has, current, !want, want)
	})
}

func TestSelectingAChannelSwitchesToIt(tb *testing.T) {
	names := []string{"Main channel", "Brand channel", "Music channel", "Studio channel"}
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		fakePageID.Store("")
		n := tear.IntRange(2, len(names)).Draw(t, "channels")
		channels := make([]youtube.AccountChannel, n)
		for i := range channels {
			channels[i] = youtube.AccountChannel{Name: names[i], ChannelID: fmt.Sprintf("UC-brand-%d-%d", i, tear.IntRange(1, 99).Draw(t, "brand")), Selected: i == 0, AccountIndex: tear.IntRange(0, 1).Draw(t, "index")}
		}
		target := channels[tear.IntRange(1, n-1).Draw(t, "target")]
		a := signedInApp(r)
		a.account.session.Peek().channels = channels
		tt := newTester(r, a.view, 1000, 700)
		r.must(tt.Click("Account") == nil, "no Account button: %q", tt.Texts())
		for _, ch := range channels {
			r.must(tt.HasText(ch.Name), "account menu omitted %q: %q", ch.Name, tt.Texts())
		}
		r.must(tt.Click(target.Name) == nil, "could not select %q: %q", target.Name, tt.Texts())
		pageID, _ := fakePageID.Load().(string)
		session := a.account.session.Peek()
		r.must(session.channel == target.ChannelID && session.accountIndex == target.AccountIndex && pageID == target.ChannelID, "selected %q: channel=%q index=%d pageID=%q, want %q %d", target.Name, session.channel, session.accountIndex, pageID, target.ChannelID, target.AccountIndex)
	})
}

// Clicking the channel in use, which has the check mark, cancels a switch.
func TestTheAccountMenuGoesBackToTheChannelInUse(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		a := signedInApp(r)
		a.account.session.Peek().channels = []youtube.AccountChannel{{Name: "Main channel", Selected: true}, {Name: "Brand channel", ChannelID: "UC-brand"}}
		var jobs []func()
		a.run = func(work func()) { jobs = append(jobs, work) }
		tt := newTester(r, a.view, 1000, 700)
		pick := func(name string) {
			r.must(tt.Click("Account") == nil && tt.Click(name) == nil, "no Account or %q: %q", name, tt.Texts())
		}
		back := tear.Bool().Draw(t, "back")
		want := "UC-brand"
		pick("Brand channel")
		if back {
			pick("Main channel")
			want = ""
		}
		for len(jobs) > 0 {
			job := jobs[0]
			jobs = jobs[1:]
			job()
		}
		tt.Frame()
		r.must(a.account.session.Peek().channel == want && !tt.HasText("Could not switch"), "back=%v: channel %q, want %q: %q", back, a.account.session.Peek().channel, want, tt.Texts())
	})
}

func TestImportedAccountChoiceSurvivesRestartAndRefresh(tb *testing.T) {
	choices := []struct{ name, channel, email string }{{"Music account", "", "music@example.test"}, {"Music brand", "UC-music-brand", "music@example.test"}}
	dir, seq := tb.TempDir(), 0
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		seq++
		resetFakes()
		ch := tear.SampledFrom(choices).Draw(t, "choice")
		transport, store := &multiAccountMusic{fresh: "SAPISID=imported"}, &memoryStore{}
		path := filepath.Join(dir, fmt.Sprintf("account-%d.json", seq))
		makeApp := func() *app {
			a := newTestApp(r)
			r.Cleanup(a.saver.Wait)
			a.saver.Path, a.account.creds.store = path, store
			a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
				return youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: transport}})
			}
			a.account.sources = func() []cookies.Source {
				return []cookies.Source{{Label: "Helium", Read: func(context.Context) (string, error) { return transport.fresh, nil }}}
			}
			return a
		}
		a := makeApp()
		tt := newTester(r, a.view, 1000, 900)
		click := func(label string) { r.must(tt.Click(label) == nil, "no %q button: %q", label, tt.Texts()) }
		r.must(tt.Click("Account") == nil && tt.Click("Sign in") == nil && tt.Click("Advanced") == nil && tt.Click("Import from a browser") == nil && tt.Click("Helium") == nil, "import steps failed: %q", tt.Texts())
		r.must(tt.HasText("Choose your YouTube account") && tt.HasText("Music account") && tt.HasText("Personal account") && store.cookie == "" && !a.signedIn(), "import did not ask first: %q", tt.Texts())
		transport.omitEmail, transport.omitSwitcherEmail = true, true
		click(ch.name)
		r.must(tt.HasText("YouTube returned no email address for the selected Google account") && !strings.Contains(a.account.signIn.err.Peek(), "expired") && !a.signedIn() && store.cookie == "", "missing identity was accepted: %q", a.account.signIn.err.Peek())
		transport.omitSwitcherEmail, transport.swapped = false, true
		click(ch.name)
		r.must(tt.HasText("YouTube returned a different Google account") && !strings.Contains(a.account.signIn.err.Peek(), "expired") && !a.signedIn() && store.cookie == "", "wrong identity was accepted: %q", a.account.signIn.err.Peek())
		transport.swapped = false
		click(ch.name)
		r.must(a.signedIn() && a.account.session.Peek().details.Email == ch.email && store.cookie == transport.fresh && transport.index == "1" && transport.pageID == ch.channel, "session signed=%v cookie=%q index=%q page=%q, want %q/%q", a.signedIn(), store.cookie, transport.index, transport.pageID, ch.channel, ch.email)
		a.saver.Wait()
		saved := settings.Load(path)
		r.must(saved.AccountIndex == 1 && saved.Channel == ch.channel && saved.SignInSource == "Helium" && saved.AccountEmail == ch.email, "saved %+v", saved)
		restored := makeApp()
		restored.settings = saved
		restored.restoreAccount()
		r.must(restored.signedIn() && restored.account.session.Peek().details.Email == ch.email && store.cookie == transport.fresh && transport.index == "1" && transport.pageID == ch.channel, "restart lost account: %+v", restored.account.session.Peek())
		transport.fresh = "SAPISID=refreshed"
		restored.checkSession()
		r.must(restored.signedIn() && restored.account.session.Peek().details.Email == ch.email && store.cookie == transport.fresh && transport.index == "1" && transport.pageID == ch.channel, "refresh lost account: %+v", restored.account.session.Peek())
	})
}

func TestUnnamedChannelSaysWhyItCannotSwitch(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		resetFakes()
		name := tear.SampledFrom([]string{"Brand channel", "Music channel", "Studio channel"}).Draw(t, "name")
		a := signedInApp(r)
		a.account.session.Peek().channels = []youtube.AccountChannel{{Name: "Main channel", Selected: true}, {Name: name}}
		tt := newTester(r, a.view, 1000, 700)
		r.must(tt.Click("Account") == nil && tt.Click(name) == nil, "no Account or %q: %q", name, tt.Texts())
		r.must(tt.HasText("Could not switch to “"+name+"”: YouTube did not name that channel.") && a.account.session.Peek().channel == "" && a.account.session.Peek().accountIndex == 0, "%s: %q", name, tt.Texts())
	})
}

func TestRotatedCookiesPersistAndPeriodicCheckConfirmsExpiry(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		rotated := "rot-" + tear.StringMatching(`[a-z0-9]{4,10}`).Draw(t, "rotated")
		switcherStatus := tear.SampledFrom([]int{http.StatusUnauthorized, http.StatusForbidden}).Draw(t, "switcherStatus")
		store := &memoryStore{cookie: "SAPISID=initial; SIDCC=old"}
		menuStatus := http.StatusOK
		menuBody := `{"activeAccountHeaderRenderer":{"accountName":{"simpleText":"Me"},"email":{"simpleText":"me@example.test"}}}`
		sendRotation := true
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			h := make(http.Header)
			switch {
			case strings.HasSuffix(req.URL.Path, "/account/account_menu"):
				if sendRotation {
					sendRotation = false
					h.Add("Set-Cookie", (&http.Cookie{Name: "SIDCC", Value: rotated, Domain: ".youtube.com", Path: "/"}).String())
				}
				return &http.Response{StatusCode: menuStatus, Header: h, Body: io.NopCloser(strings.NewReader(menuBody)), Request: req}, nil
			case strings.HasSuffix(req.URL.Path, "/getAccountSwitcherEndpoint"):
				return &http.Response{StatusCode: switcherStatus, Header: h, Body: io.NopCloser(strings.NewReader("denied")), Request: req}, nil
			default:
				return fakeMusic{}.RoundTrip(req)
			}
		})
		a := newTestApp(r)
		a.account.creds.store = store
		a.account.sources = func() []cookies.Source { return nil }
		a.account.newClient = func(auth *youtube.CookieAuth) *youtube.Client {
			return youtube.NewClient(youtube.Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: transport}})
		}
		a.restoreAccount()
		r.must(a.signedIn(), "restoreAccount failed")
		before := a.account.session.Peek()
		r.must(strings.Contains(store.cookie, "SIDCC="+rotated), "store did not persist rotated cookie during restore: %q", store.cookie)

		// Next periodic check rotates again via live CookieAuth without replacing the session.
		rotated2 := "rot2-" + tear.StringMatching(`[a-z0-9]{4,10}`).Draw(t, "rotated2")
		rotated = rotated2
		sendRotation = true
		a.checkSessionPeriodic()
		r.must(a.signedIn() && a.account.session.Peek() == before, "periodic check replaced the session")
		r.must(strings.Contains(store.cookie, "SIDCC="+rotated2) && strings.Contains(before.currentCookie(), "SIDCC="+rotated2), "store=%q session=%q missing %q", store.cookie, before.currentCookie(), rotated2)

		// A single transient rejection must not expire the session.
		menuStatus = http.StatusUnauthorized
		a.checkSessionPeriodic()
		r.must(a.signedIn(), "single transient periodic rejection signed the user out")

		// A healthy check resets the miss counter.
		menuStatus = http.StatusOK
		a.checkSessionPeriodic()
		r.must(a.signedIn() && a.account.sessionMisses == 0, "healthy check did not reset sessionMisses: %d", a.account.sessionMisses)

		// A 401/403 from getAccountSwitcherEndpoint after a valid account_menu must never expire.
		menuBody = `{"activeAccountHeaderRenderer":{"accountName":{"simpleText":"Me"}}}`
		a.checkSessionPeriodic()
		r.must(a.signedIn() && a.account.sessionMisses == 0, "switcher rejection signed out or counted as miss: signedIn=%t misses=%d", a.signedIn(), a.account.sessionMisses)

		// Two consecutive rejections expire the session.
		menuStatus = http.StatusUnauthorized
		a.checkSessionPeriodic()
		r.must(a.signedIn(), "first consecutive rejection signed the user out")
		a.checkSessionPeriodic()
		r.must(!a.signedIn() && a.account.expired.Peek() != "", "second consecutive rejection did not expire the session")
	})
}
