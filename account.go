package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/cookies"
	"github.com/elianiva/meiro/internal/secretfile"
	"github.com/elianiva/meiro/youtube"
)

type session struct {
	client       *youtube.Client
	details      youtube.AccountDetails
	channel      string
	accountIndex int
	channels     []youtube.AccountChannel
}

func (s *session) cookieAuth() *youtube.CookieAuth {
	if s.client != nil {
		return s.client.CookieAuth()
	}
	return nil
}

func (s *session) currentCookie() string {
	return s.cookieAuth().Cookie()
}

func (s *session) mergeCookies(header string) {
	if auth := s.cookieAuth(); auth != nil {
		auth.MergeHeader(header)
	}
}

func (s *session) name() string {
	if s.details.Name != "" {
		return s.details.Name
	}
	return "Signed in"
}

type accountState struct {
	public    *youtube.Client
	newClient func(*youtube.CookieAuth) *youtube.Client
	sources   func() []cookies.Source
	window    func(ctx context.Context) (string, error)

	session *ui.Signal[*session]
	expired *ui.Signal[string]
	creds   credentials
	signIn  signInState

	restore         task
	check           task
	switching       task
	cookieSave      task
	cookieSaveDirty bool
	savedCookie     string
	sessionMisses   int
}

func newAccountState(newClient func(*youtube.CookieAuth) *youtube.Client, sources func() []cookies.Source) accountState {
	return accountState{
		session: ui.NewSignal[*session](nil), expired: ui.NewSignal(""), signIn: newSignInState(),
		public: youtube.NewClient(youtube.Options{}), newClient: newClient, sources: sources,
		window: func(ctx context.Context) (string, error) {
			return cookies.SignInWindow(ctx, cookies.WindowOptions{})
		},
	}
}

type credentials struct {
	store         cookies.Store
	mu            sync.Mutex
	attempt       atomic.Uint64
	owner         uint64
	deletePending bool
}

const credentialTimeout = 30 * time.Second

func (c *credentials) load(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.store.Load(ctx)
}

func (c *credentials) saveForDialog(ctx context.Context, cookie string, attempt uint64) error {
	if c.store == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil || c.attempt.Load() != attempt {
		return context.Canceled
	}
	if err := c.store.Save(ctx, cookie); err != nil {
		return err
	}
	c.owner = attempt
	if ctx.Err() == nil && c.attempt.Load() == attempt {
		return nil
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), credentialTimeout)
	defer cancel()
	if err := c.store.Delete(cleanup); err != nil {
		return errors.Join(context.Canceled, err)
	}
	c.owner = 0
	return context.Canceled
}

func (c *credentials) deleteForDialog(attempt uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.owner != attempt {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), credentialTimeout)
	defer cancel()
	if err := c.store.Delete(ctx); err != nil {
		return err
	}
	c.owner = 0
	return nil
}

func (c *credentials) saveRestored(ctx context.Context, cookie string, attempt uint64) error {
	if c.store == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.attempt.Load() != attempt {
		return nil
	}
	if err := c.store.Save(ctx, cookie); err != nil {
		return err
	}
	c.owner = 0
	return nil
}

func (c *credentials) delete(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.store.Delete(ctx); err != nil {
		return err
	}
	c.owner = 0
	return nil
}

var errSessionGone = errors.New("YouTube did not recognise the cookie as a signed-in session; it may have expired")

// The session works, but not for the account that was chosen.
var (
	errAccountUnnamed = errors.New("YouTube returned no email address for the selected Google account; Meiro could not verify your selection")
	errOtherAccount   = errors.New("YouTube returned a different Google account than the one you selected; Meiro did not save the session")
)

func verifyAccountDetails(ctx context.Context, client *youtube.Client, from sessionSource) (*youtube.AccountDetails, error) {
	details, err := client.GetAccountDetails(ctx)
	if errors.Is(err, youtube.ErrUnauthorized) {
		return nil, fmt.Errorf("YouTube rejected the session for Google account %d: %w", from.accountIndex, errSessionGone)
	}
	if err != nil {
		return nil, err
	}
	if details == nil || details.Name == "" && details.ChannelID == "" {
		return nil, fmt.Errorf("YouTube returned no account name or channel for Google account %d: %w", from.accountIndex, errSessionGone)
	}
	if from.email != "" {
		if details.Email == "" {
			return nil, errAccountUnnamed
		}
		if !strings.EqualFold(details.Email, from.email) {
			return nil, errOtherAccount
		}
	}
	return details, nil
}

func (s *accountState) openSession(ctx context.Context, cookie string, from sessionSource) (*session, error) {
	open := func(channel string) (*session, error) {
		auth, err := youtube.NewCookieAuth(cookie, youtube.CookieOptions{AccountIndex: from.accountIndex, OnBehalfOfUser: channel})
		if err != nil {
			return nil, err
		}
		client := s.newClient(auth)
		details, err := verifyAccountDetails(ctx, client, from)
		if err != nil {
			return nil, err
		}
		return &session{client: client, details: *details, channel: channel, accountIndex: from.accountIndex}, nil
	}
	opened, err := open(from.channel)
	if err != nil && from.channel != "" && !errors.Is(err, errSessionGone) {
		return open("")
	}
	return opened, err
}

type sessionSource struct {
	channel      string
	browser      string
	accountIndex int
	email        string
}

type renewedSession struct {
	session *session
	details youtube.AccountDetails
	renewed bool
}

const signInTimeout = 90 * time.Second

func (s *accountState) renewFromBrowser(ctx context.Context, err error, from sessionSource, attempt uint64) (renewedSession, error) {
	browser, ok := cookies.Find(s.sources(), from.browser)
	if !ok {
		return renewedSession{}, err
	}
	readCtx, cancel := context.WithTimeout(ctx, signInTimeout)
	defer cancel()
	fresh, readErr := browser.Read(readCtx)
	var opened *session
	if readErr == nil {
		opened, readErr = s.openSession(readCtx, fresh, from)
	}
	if readErr != nil {
		if errors.Is(readErr, errSessionGone) {
			return renewedSession{}, err
		}
		return renewedSession{}, errors.Join(err, readErr)
	}
	_ = s.creds.saveRestored(readCtx, opened.currentCookie(), attempt)
	return renewedSession{session: opened, details: opened.details, renewed: true}, nil
}

func (s *accountState) renewSession(ctx context.Context, cookie string, from sessionSource, attempt uint64) (renewedSession, error) {
	opened, err := s.openSession(ctx, cookie, from)
	if err == nil {
		if updated := opened.currentCookie(); updated != cookie {
			_ = s.creds.saveRestored(ctx, updated, attempt)
		}
		return renewedSession{session: opened, details: opened.details}, nil
	}
	if !errors.Is(err, errSessionGone) {
		return renewedSession{}, err
	}
	return s.renewFromBrowser(ctx, err, from, attempt)
}

func (s *accountState) checkCurrentSession(ctx context.Context, current *session, from sessionSource, attempt uint64) (renewedSession, error) {
	auth := current.cookieAuth()
	if auth == nil || current.channel != from.channel || current.accountIndex != from.accountIndex {
		return s.renewSession(ctx, current.currentCookie(), from, attempt)
	}
	client := s.newClient(auth)
	details, err := verifyAccountDetails(ctx, client, from)
	if err != nil && from.channel != "" && !errors.Is(err, errSessionGone) {
		fallback := from
		fallback.channel = ""
		opened, fallbackErr := s.openSession(ctx, current.currentCookie(), fallback)
		if fallbackErr == nil {
			return renewedSession{session: opened, details: opened.details}, nil
		}
		err = fallbackErr
	}
	if err == nil {
		return renewedSession{session: current, details: *details}, nil
	}
	if !errors.Is(err, errSessionGone) {
		return renewedSession{}, err
	}
	return s.renewFromBrowser(ctx, err, from, attempt)
}

func (a *app) useSession(s *session, from sessionSource) {
	prev := a.account.session.Peek()
	if prev != nil && prev != s {
		if auth := prev.cookieAuth(); auth != nil {
			auth.SetOnCookies(nil)
		}
	}
	a.stopAccountWork()
	first := prev == nil
	if prev != s {
		a.cancelMCPLibrary()
		a.finishEpisodeProgress(false)
	}
	a.account.savedCookie = s.currentCookie()
	if auth := s.cookieAuth(); auth != nil {
		auth.SetOnCookies(func(string) {
			a.update(func() { a.saveSessionCookies(s) })
		})
	}
	a.account.session.Set(s)
	a.syncAudioAuth()
	a.account.expired.Set("")
	a.account.signIn.err.Set("")
	if a.settings.Channel != s.channel || a.settings.SignInSource != from.browser ||
		a.settings.AccountIndex != s.accountIndex || a.settings.AccountEmail != s.details.Email {
		a.settings.Channel, a.settings.SignInSource = s.channel, from.browser
		a.settings.AccountIndex, a.settings.AccountEmail = s.accountIndex, s.details.Email
		a.saveSettings()
	}
	if a.home.account != a.homeAccountOf(s) {
		a.home.forget()
	}
	a.accountChanged(!first)
	a.offerPremium()
	spawnTimeout(a, credentialTimeout, func(ctx context.Context) []youtube.AccountChannel {
		list, err := s.client.GetSignInAccounts(ctx)
		if err != nil || list == nil {
			return nil
		}
		return list.Items
	}, func(channels []youtube.AccountChannel) { s.channels = channels })
}

func (a *app) saveSessionCookies(s *session) {
	acc := &a.account
	if acc.session.Peek() != s || acc.creds.store == nil {
		return
	}
	cookie := s.currentCookie()
	if cookie == "" || acc.savedCookie == cookie {
		return
	}
	if acc.cookieSave.busy() {
		acc.cookieSaveDirty = true
		return
	}
	acc.cookieSaveDirty = false
	attempt := acc.creds.attempt.Load()
	startTask(a, &acc.cookieSave, credentialTimeout, func(ctx context.Context) (string, error) {
		return cookie, acc.creds.saveRestored(ctx, cookie, attempt)
	}, func(saved string, err error) {
		if err != nil {
			log.Printf("account: could not save refreshed cookies: %v", err)
			return
		}
		acc.savedCookie = saved
		if acc.cookieSaveDirty {
			a.saveSessionCookies(s)
		}
	})
}

// endSession signs out, and deletes the saved Home with the session.
func (a *app) endSession(reason string) {
	a.dropSession(reason)
	a.forgetSavedHome()
}

// dropSession signs out until the next start, which tries the session again:
// its saved Home stays.
func (a *app) dropSession(reason string) {
	prev := a.account.session.Peek()
	if prev != nil {
		if auth := prev.cookieAuth(); auth != nil {
			auth.SetOnCookies(nil)
		}
	}
	a.stopAccountWork()
	a.account.savedCookie = ""
	a.cancelMCPLibrary()
	had := prev != nil
	a.finishEpisodeProgress(false)
	a.account.session.Set(nil)
	a.syncAudioAuth()
	a.account.expired.Set("")
	a.account.signIn.err.Set(reason)
	if reason != "" {
		a.say(reason)
	}
	if had {
		a.accountChanged(true)
	}
}

const sessionExpiredNotice = "Your session expired. Sign in again."

func (a *app) expireSession() {
	a.endSession(sessionExpiredNotice)
	a.account.expired.Set(sessionExpiredNotice)
}

func (a *app) stopAccountWork() {
	a.account.restore.stop()
	a.account.check.stop()
	a.account.switching.stop()
	a.account.cookieSave.stop()
	a.account.cookieSaveDirty = false
	a.account.sessionMisses = 0
}

// accountChanged resets what the app learned from the previous account. The
// first session after a start keeps the ratings restored with the queue, since
// signing in again is not a change of account. If it restored the session that
// the saved Home on show belongs to, that stays while it loads again.
func (a *app) accountChanged(forgetRatings bool) {
	a.cancelSuggestions()
	home := a.savedHomePage()
	if forgetRatings || a.home.sections == nil {
		home = nil
	}
	a.pages.Clear()
	if home != nil {
		a.pages.Put(navID(routeHome), home)
	}
	a.historyRemote.reset()
	a.bumpHistory()
	if forgetRatings {
		a.forgetAccountState()
	}
	switch r, _ := a.route(); {
	case home != nil && home == a.page.Peek() && home.refresh != nil:
		a.refreshPage()
	case r.load != nil:
		a.reloadPage()
	case r.id == routeHistory:
		a.loadRemoteHistory()
	}
}

const accountTimeout = time.Minute

func (a *app) restoreAccount() {
	acc := &a.account
	if acc.creds.store == nil {
		return
	}
	from := sessionSource{channel: a.settings.Channel, browser: a.settings.SignInSource, accountIndex: a.settings.AccountIndex, email: a.settings.AccountEmail}
	attempt := acc.creds.attempt.Load()
	startTask(a, &acc.restore, accountTimeout+signInTimeout, func(ctx context.Context) (renewedSession, error) {
		cookie, err := acc.creds.load(ctx)
		a.offerSavedHome(ctx, cookie, err, from)
		if err != nil {
			return renewedSession{}, err
		}
		return acc.renewSession(ctx, cookie, from, attempt)
	}, func(res renewedSession, err error) {
		switch {
		case errors.Is(err, secretfile.ErrNotSaved):
		case errors.Is(err, errSessionGone):
			log.Printf("account: could not restore session: %v", err)
			a.expireSession()
		case err != nil:
			log.Printf("account: could not restore session: %v", err)
			reason := "Could not restore your YouTube Music session: " + err.Error()
			if errors.Is(err, errAccountUnnamed) || errors.Is(err, errOtherAccount) {
				a.endSession(reason)
				return
			}
			a.dropSession(reason)
			if a.page.Peek().saved {
				a.refreshPage() // It waited for the session.
			}
		default:
			a.useSession(res.session, from)
		}
	})
}

const (
	sessionCheckEvery = 5 * time.Minute
	sessionMissLimit  = 2
)

func (a *app) watchSession() {
	a.every(sessionCheckEvery, func() { a.update(a.checkSessionPeriodic) })
}

func (a *app) checkSession() {
	a.verifySession(false)
}

func (a *app) checkSessionPeriodic() {
	a.verifySession(true)
}

func (a *app) verifySession(periodic bool) {
	acc := &a.account
	current := acc.session.Peek()
	if current == nil || acc.check.busy() {
		return
	}
	from := sessionSource{channel: a.settings.Channel, browser: a.settings.SignInSource, accountIndex: a.settings.AccountIndex, email: a.settings.AccountEmail}
	attempt := acc.creds.attempt.Load()
	startTask(a, &acc.check, accountTimeout+signInTimeout, func(ctx context.Context) (renewedSession, error) {
		return acc.checkCurrentSession(ctx, current, from, attempt)
	}, func(res renewedSession, err error) {
		switch {
		case err == nil && !res.renewed && res.session.channel == current.channel && res.session.accountIndex == current.accountIndex &&
			res.details.ChannelID == current.details.ChannelID && strings.EqualFold(res.details.Email, current.details.Email):
			acc.sessionMisses = 0
			current.details = res.details
			if res.session != current {
				current.mergeCookies(res.session.currentCookie())
			}
		case err == nil:
			acc.sessionMisses = 0
			a.useSession(res.session, from)
		case errors.Is(err, errSessionGone):
			if periodic {
				acc.sessionMisses++
				if acc.sessionMisses < sessionMissLimit {
					log.Printf("account: session check rejected (%d/%d): %v", acc.sessionMisses, sessionMissLimit, err)
					return
				}
			}
			log.Printf("account: session expired: %v", err)
			a.expireSession()
		default:
			log.Printf("account: session check failed: %v", err)
		}
	})
}

func (a *app) switchChannel(channel youtube.AccountChannel, marked bool) {
	current := a.account.session.Peek()
	if current == nil {
		return
	}
	if channel.ChannelID == current.channel && channel.AccountIndex == current.accountIndex {
		a.account.switching.stop()
		if marked {
			a.say("Could not switch to “" + channelName(channel) + "”: YouTube did not name that channel.")
		}
		return
	}
	a.cancelMCPLibrary()
	beforeCookie := current.currentCookie()
	attempt := a.account.creds.attempt.Load()
	from := sessionSource{channel: channel.ChannelID, browser: a.settings.SignInSource, accountIndex: channel.AccountIndex}
	startTask(a, &a.account.switching, accountTimeout, func(ctx context.Context) (*session, error) {
		auth, err := youtube.NewCookieAuth(beforeCookie, youtube.CookieOptions{AccountIndex: channel.AccountIndex, OnBehalfOfUser: channel.ChannelID})
		if err != nil {
			return nil, err
		}
		client := a.account.newClient(auth)
		details, err := client.GetAccountDetails(ctx)
		if err == nil && (details == nil || details.Name == "" && details.ChannelID == "") {
			err = errSessionGone
		}
		if err != nil {
			return nil, err
		}
		if updated := auth.Cookie(); updated != beforeCookie {
			_ = a.account.creds.saveRestored(ctx, updated, attempt)
		}
		return &session{client: client, details: *details, channel: channel.ChannelID, accountIndex: channel.AccountIndex}, nil
	}, func(s *session, err error) {
		if err != nil {
			a.say("Could not switch channel: " + err.Error())
			return
		}
		a.useSession(s, from)
	})
}

func (a *app) signOut() {
	acc := &a.account
	acc.creds.attempt.Add(1)
	acc.signIn.try.stop()
	acc.signIn.reset()
	a.endSession("")
	if acc.creds.store == nil {
		return
	}
	acc.creds.deletePending = true
	spawnTimeout(a, credentialTimeout, func(ctx context.Context) error {
		return acc.creds.delete(ctx)
	}, func(err error) {
		acc.creds.deletePending = false
		if err != nil {
			a.say("Signed out, but the saved session could not be removed: " + err.Error())
		}
	})
}
