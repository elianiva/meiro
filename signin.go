package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/cookies"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

type signInState struct {
	open         bool
	err          string
	attempt      uint64
	cookie       string
	sig          *ui.Signal[bool]
	cookieSig    *ui.Signal[string]
	importFailed string
	try          task
	inWindow     bool
	hostAccess   bool
	advanced     bool
	accounts     []youtube.AccountChannel
	imported     string
	source       string
}

func (s *signInState) reset() {
	s.open, s.err, s.attempt, s.cookie, s.importFailed, s.inWindow, s.hostAccess, s.advanced = false, "", 0, "", "", false, false, false
	s.accounts, s.imported, s.source = nil, "", ""
	if s.cookieSig != nil {
		s.cookieSig.Set("")
	}
}

// openSignal is the dialog's open signal, which syncSignInDialog keeps in
// step with open.
func (s *signInState) openSignal() *ui.Signal[bool] {
	if s.sig == nil {
		s.sig = ui.NewSignal(s.open)
	}
	return s.sig
}

// cookieSignal holds the pasted Cookie header the input edits; cookie
// follows it.
func (s *signInState) cookieSignal() *ui.Signal[string] {
	if s.cookieSig == nil {
		s.cookieSig = ui.NewSignal(s.cookie)
	}
	return s.cookieSig
}

func (a *app) openSignIn() {
	acc := &a.account
	if acc.signIn.open {
		return
	}
	if acc.creds.deletePending {
		a.say("Wait for sign-out to finish before signing in again.")
		return
	}
	acc.signIn.reset()
	acc.signIn.open, acc.signIn.attempt = true, acc.creds.attempt.Add(1)
}

func (a *app) syncSignInDialog() {
	s := &a.account.signIn
	s.openSignal().Set(s.open)
	if !s.open && (s.attempt != 0 || s.try.busy() || s.cookie != "") {
		a.dismissSignIn()
	}
}

func (a *app) dismissSignIn() {
	acc := &a.account
	attempt := acc.signIn.attempt
	acc.creds.attempt.Add(1)
	acc.signIn.try.stop()
	acc.signIn.reset()
	if attempt == 0 || acc.creds.store == nil {
		return
	}
	spawn(a, func() error { return acc.creds.deleteForDialog(attempt) }, func(err error) {
		if err != nil {
			a.say("The cancelled sign-in could not be removed from storage: " + err.Error())
		}
	})
}

func (a *app) submitSignIn() {
	s := &a.account.signIn
	if s.try.busy() {
		return
	}
	cookie := cookies.Header(s.cookie)
	if _, err := youtube.NewCookieAuth(cookie, youtube.CookieOptions{}); err != nil {
		s.err = "That is not the cookie of a signed-in session: it has no SAPISID. Copy the whole value of the Cookie header."
		a.touch(a.t.account)
		return
	}
	a.trySignIn(sessionSource{channel: a.settings.Channel}, signInTimeout, func(context.Context) (string, error) { return cookie, nil })
}

func (a *app) windowSignIn() {
	s := &a.account.signIn
	if s.try.busy() {
		return
	}
	s.inWindow = true
	a.touch(a.t.account)
	a.trySignIn(sessionSource{channel: a.settings.Channel}, cookies.SignInTimeout+signInTimeout, a.account.window)
}

func (a *app) importSignIn(browser cookies.Source) {
	s := &a.account.signIn
	if s.try.busy() {
		return
	}
	s.err, s.importFailed, s.hostAccess = "", "", false
	a.touch(a.t.account)
	type importedAccounts struct {
		cookie   string
		accounts []youtube.AccountChannel
	}
	startTask(a, &s.try, signInTimeout, func(ctx context.Context) (importedAccounts, error) {
		cookie, err := browser.Read(ctx)
		if err != nil {
			return importedAccounts{}, err
		}
		auth, err := youtube.NewCookieAuth(cookie, youtube.CookieOptions{})
		if err != nil {
			return importedAccounts{}, err
		}
		list, err := a.account.newClient(auth).GetSignInAccounts(ctx)
		if err != nil {
			return importedAccounts{}, err
		}
		if list == nil || len(list.Items) == 0 {
			return importedAccounts{}, errors.New("YouTube did not return any accounts; sign in at music.youtube.com in that browser, then try again")
		}
		return importedAccounts{cookie: cookie, accounts: list.Items}, nil
	}, func(result importedAccounts, err error) {
		defer a.touch(a.t.account)
		if err != nil {
			s.err, s.importFailed = err.Error(), browser.Label
			return
		}
		s.accounts, s.imported, s.source = result.accounts, result.cookie, browser.Label
	})
}

func (a *app) trySignIn(from sessionSource, timeout time.Duration, read func(context.Context) (string, error)) {
	acc := &a.account
	s := &acc.signIn
	s.err, s.importFailed, s.hostAccess = "", "", false
	attempt := s.attempt
	a.touch(a.t.account)
	startTask(a, &s.try, timeout, func(ctx context.Context) (*session, error) {
		cookie, err := read(ctx)
		if err != nil {
			return nil, err
		}
		opened, err := acc.openSession(ctx, cookie, from)
		if err != nil {
			return nil, err
		}
		return opened, acc.creds.saveForDialog(ctx, cookie, attempt)
	}, func(opened *session, err error) {
		defer a.touch(a.t.account)
		s.inWindow = false
		if err != nil {
			s.err = err.Error()
			s.importFailed = from.browser
			s.hostAccess = errors.Is(err, cookies.ErrNeedsHostAccess)
			return
		}
		s.reset()
		a.useSession(opened, from)
	})
}

type signInKey struct {
	picker                   bool
	accounts                 int
	source                   string
	busy, inWindow, advanced bool
	hostAccess               bool
	importFailed, err        string
}

func (a *app) signInKey() signInKey {
	a.t.account.Get()
	s := &a.account.signIn
	return signInKey{
		picker: s.accounts != nil, accounts: len(s.accounts), source: s.source,
		busy: s.try.busy(), inWindow: s.inWindow, advanced: s.advanced,
		hostAccess: s.hostAccess, importFailed: s.importFailed, err: s.err,
	}
}

// signInDialog is made once per theme. Its open signal follows
// a.account.signIn.open (syncSignInDialog), and the signal's own changes (a
// dismissal by Escape or a press outside) close the plain field.
func (a *app) signInDialog() {
	s := &a.account.signIn
	open := s.openSignal()
	synced := false
	ui.Watch(open.Get, func(v, _ bool) {
		if !synced {
			// The signal may be older than s.open: bring it up to date.
			synced = true
			if v != s.open {
				open.Set(s.open)
			}
			return
		}
		if !v && s.open {
			s.open = false
			a.sync()
		}
	})
	m3.Dialog(open, 520, func() {
		region(a, "the sign in dialog's body", a.signInKey, func(k signInKey) {
			if k.picker {
				a.signInAccountPicker(k)
			} else {
				a.signInForm(k)
			}
		})
		region(a, "the sign in dialog's buttons", func() [4]bool {
			k := a.signInKey()
			return [4]bool{k.picker, k.busy, k.advanced, strings.TrimSpace(s.cookieSignal().Get()) == ""}
		}, func(k [4]bool) {
			picker, busy, advanced, empty := k[0], k[1], k[2], k[3]
			ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Align(style.Center)).Children(func() {
				if busy {
					m3.LoadingIndicator(40, false)
				}
				if picker {
					m3.Button(m3.ButtonSpec{Label: "Back", Kind: m3.TextOnly, Disabled: busy, Key: "back-sign-in", OnClick: a.on(func() {
						s.accounts, s.imported, s.source, s.err = nil, "", "", ""
						a.touch(a.t.account)
					})})
				}
				m3.Button(m3.ButtonSpec{Label: "Cancel", Kind: m3.TextOnly, Key: "cancel-sign-in", OnClick: a.on(a.dismissSignIn)})
				if advanced && !picker {
					m3.Button(m3.ButtonSpec{Label: "Sign in", Disabled: busy || empty, Key: "submit-sign-in", OnClick: a.on(a.submitSignIn)})
				}
			})
		})
	})
}

func (a *app) signInForm(k signInKey) {
	s := &a.account.signIn
	sc := m3.Of().Scheme
	busy := k.busy
	ui.Box().Style(style.Width(56), style.Height(56), style.Radius(m3.Large), style.Background(sc.PrimaryContainer), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Icon(m3.IconLogin).Style(style.FontSize(28), style.TextColor(sc.OnPrimaryContainer))
	})
	m3.EmphasizedText(m3.HeadlineSmall, "Sign in to YouTube Music")
	m3.Text(m3.BodyMedium, "Meiro opens a separate browser window where you sign in to your Google account. Meiro never sees your password. It keeps the session of that window, which gives it the same account access as a browser, and closes the window. Your own browser is not used.").Style(style.TextColor(sc.OnSurfaceVariant))
	m3.Button(m3.ButtonSpec{Label: "Sign in with a browser window", Icon: m3.IconLogin, Size: m3.Medium56, Disabled: busy, Key: "sign-in-window", OnClick: a.on(a.windowSignIn)})
	if k.inWindow {
		m3.Text(m3.BodyMedium, "Finish signing in in the window that opened. Meiro closes it for you.").Style(style.TextColor(sc.Primary))
	}
	m3.Button(m3.ButtonSpec{Label: "Advanced", Icon: advancedIcon(k.advanced), Kind: m3.TextOnly, Key: "sign-in-advanced", OnClick: a.on(func() {
		s.advanced = !s.advanced
		a.touch(a.t.account)
	})})
	if k.advanced {
		browsers := ui.NewSignal(false)
		m3.Text(m3.BodyMedium, "Or use a browser you are already signed in with. This copy can stop working when that browser renews its cookies. Sign in at "+musicURL+" there first, then pick it:").Style(style.TextColor(sc.OnSurfaceVariant))
		picker := m3.Button(m3.ButtonSpec{Label: "Import from a browser", Icon: m3.IconExpandMore, Kind: m3.Tonal, Size: m3.Medium56, Disabled: busy, Key: "import-from", OnClick: func() { browsers.Set(!browsers.Peek()) }})
		m3.Menu(picker, browsers, 240, func() {
			for _, source := range a.account.sources() {
				m3.MenuItem(source.Label, nil).OnClick(a.on(func() {
					browsers.Set(false)
					a.importSignIn(source)
				}))
			}
		})
		if k.importFailed != "" {
			m3.EmphasizedText(m3.TitleSmall, "Importing from "+k.importFailed+" did not work. Paste the Cookie header instead.").Style(style.TextColor(sc.Primary))
		}
		m3.Text(m3.BodyMedium, "To paste it: open music.youtube.com while signed in, open your browser's developer tools (F12) and go to the Network tab, reload, pick a request to music.youtube.com, and copy the value of its Cookie request header.").Style(style.TextColor(sc.OnSurfaceVariant))
		cookie := s.cookieSignal()
		ui.Watch(cookie.Get, func(v, _ string) { s.cookie = v })
		ui.Column().Key("cookie-box").Style(style.Padding(12, 16), style.Radius(m3.Large), style.Background(sc.SurfaceContainerHighest),
			style.FocusWithin(style.BorderWidth(2), style.BorderColor(sc.Primary))).Children(func() {
			ui.TextAreaBase(cookie).Placeholder("Paste the Cookie header").Key("cookie").Label("Cookie header").
				Style(style.Height(96), style.FontSize(14), style.TextColor(sc.OnSurface)).AutoFocus()
		})
	}
	m3.Text(m3.BodyMedium, "Meiro saves the session in a file in its data folder that only your user can read. Sign out to remove Meiro's saved copy.").Style(style.TextColor(sc.OnSurfaceVariant))
	if k.hostAccess {
		m3.Text(m3.BodyMedium, "To open your browser, Meiro needs permission to start programs outside its Flatpak sandbox. Run this command, then restart Meiro:").Style(style.TextColor(sc.Error))
		ui.Column().Style(style.Padding(12, 16), style.Radius(m3.Large), style.Background(sc.SurfaceContainerHighest)).Children(func() {
			m3.Text(m3.BodyMedium, cookies.HostAccessCommand).Style(style.TextColor(sc.OnSurface)).Selectable()
		})
		m3.Button(m3.ButtonSpec{Label: "Copy command", Icon: m3.IconCopy, Kind: m3.Tonal, Key: "copy-host-access", OnClick: func() {
			c := ui.Current()
			c.Clipboard().SetText(cookies.HostAccessCommand)
			c.Toast("Command copied")
		}})
	} else if k.err != "" {
		m3.Text(m3.BodyMedium, k.err).Style(style.TextColor(sc.Error), style.MaxLines(4))
	}
}

func (a *app) signInAccountPicker(k signInKey) {
	s := &a.account.signIn
	busy := k.busy
	sc := m3.Of().Scheme
	m3.EmphasizedText(m3.HeadlineSmall, "Choose your YouTube account")
	m3.Text(m3.BodyMedium, "Choose the account or channel to use from "+s.source+". Meiro remembers your choice.").Style(style.TextColor(sc.OnSurfaceVariant))
	for i, account := range s.accounts {
		row := ui.ButtonBase().Key("sign-in-account-" + strconv.Itoa(i))
		row.Style(style.Height(72), style.PaddingX(16), style.Gap(12), style.Align(style.Center), style.Radius(m3.Medium), style.Cursor(style.CursorPointer),
			style.Background(func() style.Color {
				return m3.StateFill(sc.SurfaceContainerHigh, sc.OnSurface, false, false, row.FocusVisible())
			}),
			style.Hover(style.Background(m3.StateFill(sc.SurfaceContainerHigh, sc.OnSurface, true, false, false))),
			style.Pressed(style.Background(m3.StateFill(sc.SurfaceContainerHigh, sc.OnSurface, false, true, false)))).
			Label(account.Name).Disabled(busy || account.Disabled)
		row.Children(func() {
			a.avatar(account.Name, account.Thumbnail, 96, 40)
			ui.Column().Style(style.Grow(1), style.Gap(4)).Children(func() {
				m3.Text(m3.TitleMedium, account.Name).Style(style.SingleLine(true))
				switch {
				case account.Email != "":
					m3.Text(m3.BodySmall, account.Email).Style(style.SingleLine(true), style.TextColor(sc.OnSurfaceVariant))
				case account.Handle != "":
					m3.Text(m3.BodySmall, account.Handle).Style(style.SingleLine(true), style.TextColor(sc.OnSurfaceVariant))
				case account.Byline != "":
					m3.Text(m3.BodySmall, account.Byline).Style(style.SingleLine(true), style.TextColor(sc.OnSurfaceVariant))
				}
			})
		})
		row.OnClick(a.on(func() {
			cookie := s.imported
			a.trySignIn(sessionSource{channel: account.ChannelID, accountIndex: account.AccountIndex, browser: s.source, email: account.Email},
				signInTimeout, func(context.Context) (string, error) { return cookie, nil })
		}))
	}
	if k.err != "" {
		m3.Text(m3.BodyMedium, k.err).Style(style.TextColor(sc.Error), style.MaxLines(4))
	}
}

const musicURL = "https://music.youtube.com"
