package main

import (
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/keymap"
	"github.com/elianiva/meiro/m3"
)

const (
	playerHeight      = 88
	playerGutter      = 16
	sheetInset        = 8
	pageGutter        = 24
	detailCompactSlot = 300
	plainHeadingInset = 8
	topbarBackButton  = 40
	topbarLeftBlock   = topbarBackButton + 16 + detailCompactSlot
)

// view is the window's content, made once. It makes the app's windows' areas
// as regions that follow only what decides their structure (see region in
// topic.go); everything that changes inside them is bound to signals.
//
//	window
//	├─ rail            region: signed in, key hints
//	├─ sheet           bindings: tint, title bar, now playing covering
//	│  ├─ mode region  region: panel closed / open / closing
//	│  │  ├─ top bar   persistent row; left region by page; right region by theme
//	│  │  ├─ page      region: location, sign-in gate
//	│  │  ├─ pull      region: a pull is on
//	│  │  └─ player bar region: something is loaded
//	│  └─ now playing  in the mode region
//	├─ dialogs         one region each
//	├─ snackbars, shortcuts
func (a *app) view() {
	c := ui.Current()
	a.ctx = c
	a.crashShown = false
	a.openTheme(c, true)
	a.seen = a.watch()
	a.watchWindow(c)
	a.watchHints()

	bar := c.TitleBar()
	shell := ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch))
	shell.Children(func() {
		a.rail(bar)
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			a.sheet(bar)
		})
	})
	a.reserveSpaceForPlayback(shell)
	a.dialogs()
	m3.Snackbars(0)
	a.shortcutsRegion()
	a.historyKeys()
}

// watchWindow follows what the window's own settings depend on: the zoom,
// the native window buttons, the router's location, the sign-in dialog
// and the toasts. Each is a Watch: its apply writes signals as a handler
// does.
func (a *app) watchWindow(c *ui.Context) {
	ui.Watch(a.router.Location, func(location, _ string) { a.syncLocation(location) })
	ui.Watch(func() int { a.t.settings.Get(); return a.settings.Zoom }, func(_, _ int) { c.SetZoom(a.zoom()) })
	ui.Watch(a.th.Get, func(th, _ *m3.Theme) { a.syncWindowButtons(th.Dark) })
	ui.Watch(a.t.account.Get, func(_, _ uint64) { a.syncSignInDialog() })
	ui.Watch(a.t.notice.Get, func(_, _ uint64) {
		if a.notice == "" || a.noticeSeq == a.noticeShown {
			return
		}
		a.noticeShown = a.noticeSeq
		switch {
		case a.noticePremium:
			c.AddToast(ui.Toast{Title: a.notice, Action: "Turn on", OnAction: func() {
				a.settings.AccountAudio = true
				a.syncAudioAuth()
				a.saveSettings()
			}})
		case a.noticeHelp:
			c.AddToast(ui.Toast{Title: a.notice, Action: "Learn more", OnAction: a.on(a.openToolHelp)})
		default:
			c.Toast(a.notice)
		}
		a.noticeHelp, a.noticePremium = false, false
	})
}

// watchHints sets a.hints while Ctrl or Cmd has been held for the hint
// delay: the shortcut badges show then.
func (a *app) watchHints() {
	c := ui.Current()
	var cancel func()
	ui.Watch(func() bool {
		held := c.Modifiers()&(ui.Ctrl|ui.Super) != 0
		a.t.keyboard.Get()
		return held && a.keyboard.recording == ""
	}, func(held, _ bool) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		if !held {
			a.hints.Set(false)
			return
		}
		cancel = c.After(a.keyboard.hintDelay, func() {
			cancel = nil
			a.hints.Set(true)
		})
	})
}

// historyKeys goes back and forward in the router with the keys browsers
// use.
func (a *app) historyKeys() {
	mods, back, forward := ui.Alt, ui.KeyLeft, ui.KeyRight
	if runtime.GOOS == "darwin" {
		mods, back, forward = ui.Super, ui.KeyBracketLeft, ui.KeyBracketRight
	}
	ui.Shortcut(mods, back, a.router.Back)
	ui.Shortcut(mods, forward, a.router.Forward)
	ui.Shortcut(0, ui.KeyBack, a.router.Back)
	ui.Shortcut(0, ui.KeyForward, a.router.Forward)
}

type shortcutsKey struct {
	rev    uint64
	player bool
}

// shortcutsRegion makes the window's shortcuts anew when the key map
// changes (touch a.t.keyboard) or the player opens or closes.
func (a *app) shortcutsRegion() {
	region(a, "the shortcuts", func() shortcutsKey {
		rev := a.t.keyboard.Get()
		a.t.panel.Get()
		return shortcutsKey{rev, a.nowPlaying.open}
	}, func(shortcutsKey) { a.shortcuts() })
}

// dialogs makes the dialogs, one region each. A dialog whose state is a
// pointer that the app replaces for each opening is made anew for the
// pointer; the others are made once and show with ui.Show on their own
// signal.
func (a *app) dialogs() {
	region(a, "the sign in dialog", func() struct{} { return struct{}{} }, func(struct{}) { a.signInDialog() })
	region(a, "the new playlist dialog", func() *newPlaylistState { a.t.dialogs.Get(); return a.newPlaylist }, func(*newPlaylistState) { a.newPlaylistDialog() })
	region(a, "the delete playlist dialog", func() *deletePlaylistState { a.t.dialogs.Get(); return a.deletePlaylist }, func(*deletePlaylistState) { a.deletePlaylistDialog() })
	region(a, "the add to playlist dialog", func() *addToPlaylistState { a.t.dialogs.Get(); return a.addToPlaylist }, func(*addToPlaylistState) { a.addToPlaylistDialog() })
	region(a, "the tool help dialog", func() *toolHelpState { a.t.dialogs.Get(); return a.toolHelp }, func(*toolHelpState) { a.toolHelpDialog() })
	region(a, "the nerd info dialog", func() struct{} { return struct{}{} }, func(struct{}) { a.nerdDialog() })
	region(a, "the privacy dialog", func() struct{} { return struct{}{} }, func(struct{}) { a.privacyDialog() })
	a.crashShown = true
	a.crashRegion()
	a.commandPalette()
}

func (a *app) syncWindowButtons(dark bool) {
	if a.desktop == nil || a.desktop.win == nil || a.theme.buttonsSet && a.theme.buttonsDark == dark {
		return
	}
	src := mygo.ThemeLight
	if dark {
		src = mygo.ThemeDark
	}
	a.desktop.win.SetWindowButtonsTheme(src)
	a.theme.buttonsSet, a.theme.buttonsDark = true, dark
}

func (a *app) navigate(id routeID) { a.router.Push(routeByID(id).path("")) }

func navID(id routeID) string { return routeByID(id).path("") }

// routeAt is the route of a location (a path and a query).
func (a *app) routeAt(location string) (*route, string) {
	path, _, _ := strings.Cut(location, "?")
	return matchRoute(path)
}

type railKey struct{ signedIn, hints bool }

func (a *app) rail(bar ui.Reader[ui.TitleBar]) {
	selected := ui.NewMemo(func() string {
		r, _ := a.routeAt(a.loc.Get())
		if r.nav == routeNotFound {
			return ""
		}
		return navID(r.nav)
	})
	expanded := derive(func() bool { return a.settings.RailExpanded }, a.t.settings)
	region(a, "the rail", func() railKey {
		a.t.account.Get()
		return railKey{a.signedIn(), a.hints.Get()}
	}, func(k railKey) {
		var items, footer []m3.NavItem
		for i := range routes {
			r := &routes[i]
			if r.rail == nil || r.rail.withAccount && !k.signedIn {
				continue
			}
			item := m3.NavItem{ID: navID(r.id), Label: r.rail.label, Icon: r.rail.icon, Selected: r.rail.filled}
			if r.rail.action != "" && k.hints {
				item.Hint = a.hintParts(r.rail.action)
			}
			if r.rail.footer {
				footer = append(footer, item)
			} else {
				items = append(items, item)
			}
		}
		topInset := float32(0)
		if b := bar.Peek(); b.Left > 0 {
			topInset = b.Height
		}
		m3.Rail(m3.RailSpec{
			Items:    items,
			Footer:   footer,
			Selected: selected,
			Expanded: expanded,
			TopInset: topInset,
			OnToggle: func() {
				a.settings.RailExpanded = !a.settings.RailExpanded
				a.saveSettings()
			},
			OnSelect: func(id string) {
				switch {
				case id != selected.Peek():
					a.router.Push(id)
				case a.nowPlaying.open && !a.nowPlaying.closing:
					a.nowPlaying.closing = true
					a.sync()
				}
			},
		})
	})
}

const sheetCorner = sheetInset + m3.ExtraLarge*continuousCornerReach

// panelMode is how the sheet shows the page and the now playing panel.
type panelMode uint8

const (
	pageOnly panelMode = iota
	panelOnly
	panelClosing // the page below the panel while it goes
)

func (a *app) sheet(bar ui.Reader[ui.TitleBar]) {
	tint := func() s.Color { return a.scheme().SurfaceContainerLow }
	top := func() float32 {
		if b := bar.Get(); b.Right > 0 {
			return max(sheetInset, b.Height)
		}
		return sheetInset
	}
	ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(top), s.Background(tint)).DragWindow()
	ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Width(sheetInset), s.Background(tint))
	ui.Box().Style(s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.Height(sheetInset), s.Background(tint))
	for _, at := range []s.Attr{s.Of(s.Top(0), s.Left(0)), s.Of(s.Top(0), s.Right(0)), s.Of(s.Bottom(0), s.Left(0)), s.Of(s.Bottom(0), s.Right(0))} {
		ui.Box().Style(s.Position(s.Absolute), at, s.Width(sheetCorner), s.Height(sheetCorner), s.Background(tint))
	}
	covering := derive(func() bool { return a.nowPlaying.open && !a.nowPlaying.closing }, a.t.panel)
	ui.Column().Key("sheet").Style(s.Position(s.Absolute), s.Top(top), s.Left(0), s.Right(sheetInset), s.Bottom(sheetInset), s.Radius(m3.ExtraLarge),
		s.Background(func() s.Color {
			if covering.Get() {
				return s.Transparent
			}
			return a.scheme().Surface
		})).Children(func() {
		region(a, "the sheet", func() panelMode {
			a.t.panel.Get()
			switch {
			case !a.nowPlaying.open:
				return pageOnly
			case a.nowPlaying.closing:
				return panelClosing
			}
			return panelOnly
		}, func(mode panelMode) {
			switch mode {
			case panelOnly:
				a.nowPlayingView()
			case panelClosing:
				a.sheetContents()
				a.nowPlayingView()
			case pageOnly:
				a.nowPlaying.playerShown = false
				a.sheetContents()
			default:
				a.nowPlaying.playerShown = false
				a.sheetContents()
			}
		})
		sheetCorners(tint)
	})
}

func (a *app) sheetContents() {
	a.topBar()
	ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		a.pageRegion()
		a.pullIndicator()
	})
	region(a, "the player bar", func() bool { a.t.playback.Get(); return a.current.VideoID != "" }, func(loaded bool) {
		if loaded {
			a.playerBar()
		}
	})
}

type pageKey struct {
	loc     string
	gated   bool
	expired string
	// page is the data the page shows: a retry or a refresh of the same
	// location makes a new one.
	page *pageData
}

// slideTime and fadeTime are how long pages take to slide over each other and
// to fade in, as the router's pages did.
const (
	slideTime = 250 * time.Millisecond
	fadeTime  = 150 * time.Millisecond
)

// pageSlide is how the page at to replaces the one at from: 1 sliding in
// from the right going deeper (/artist to /artist/x), -1 sliding out to the
// right going back, 0 fading in across. Less motion fades.
func pageSlide(from, to string, reduce bool) int {
	if reduce {
		return 0
	}
	seg := func(loc string) []string {
		path, _, _ := strings.Cut(loc, "?")
		return strings.FieldsFunc(path, func(r rune) bool { return r == '/' })
	}
	a, b := seg(from), seg(to)
	switch {
	case len(b) > len(a) && slices.Equal(b[:len(a)], a):
		return 1
	case len(a) > len(b) && slices.Equal(a[:len(b)], b):
		return -1
	}
	return 0
}

// pageFrame is the style of the column a page is made in. The page coming
// goes in as Enter says; the page going leaves as its stage says (see
// pageStage), so each is moved as the direction of the change asks:
// deeper, it slides over the page below, which moves a little; back, it
// slides away off the one below; across, the page coming fades in.
func pageFrame(dir int, enters bool) s.Attr {
	anim := ui.Animation{Duration: fadeTime, Ease: ui.EaseOut}
	if dir != 0 {
		anim.Duration = slideTime
	}
	frame := s.Of(s.Grow(1), s.AlignSelf(s.Stretch), s.MinWidth(0), s.MinHeight(0), s.Background(s.Palette.Background),
		ui.Animate(&ui.Transition{
			Animation: anim, Opacity: true, Pose: true, Shadow: true,
			ExitDuration: slideTime, ExitEase: ui.EaseOut,
		}),
		s.Exit(s.Opacity(1)))
	if !enters {
		return frame
	}
	switch {
	case dir > 0:
		return s.Of(frame, s.Enter(s.TranslatePercent(100, 0), pageShadow))
	case dir < 0:
		return s.Of(frame, s.Enter(s.TranslatePercent(-30, 0)))
	}
	return s.Of(frame, s.Enter(s.Opacity(0)))
}

var pageShadow = s.Shadow(s.BoxShadow{Blur: 16, Color: s.RGBA(0, 0, 0, 0.15)})

// pageStage is the column holding the page: it clips the pages sliding, and
// sends the page leaving the way the change goes.
func (a *app) pageStage() ui.Element {
	c := ui.Current()
	return ui.Column().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Overflow(s.Clip)).
		ChildExit(s.Dynamic(func() s.Attr {
			switch pageSlide(a.pageShown, a.loc.Get(), c.Preferences().ReduceMotion) {
			case 1:
				return s.Of(s.TranslatePercent(-30, 0))
			case -1:
				return s.Of(s.TranslatePercent(100, 0), pageShadow)
			}
			return s.Of(s.Opacity(1))
		}))
}

// pageRegion makes the page of the router's location anew when the location
// changes, or when signing in or out lifts or sets the gate. The scroll
// positions and the rows live in the cached pageData, so a page comes back
// where it was.
func (a *app) pageRegion() {
	a.pageStage().Children(a.pageContents)
}

func (a *app) pageContents() {
	region(a, "the page", func() pageKey {
		loc := a.loc.Get()
		a.t.account.Get()
		a.t.page.Get()
		r, _ := a.routeAt(loc)
		if r.needsAccount != nil && !a.signedIn() {
			return pageKey{loc, true, a.account.expired, nil}
		}
		return pageKey{loc: loc, page: a.page}
	}, func(k pageKey) {
		r, _ := a.route()
		from := a.pageShown
		a.pageShown = k.loc
		dir := pageSlide(from, k.loc, ui.Current().Preferences().ReduceMotion)
		ui.Column().Style(pageFrame(dir, from != "" && from != k.loc)).Children(func() { a.pageBody(k, r) })
	})
}

func (a *app) pageBody(k pageKey, r *route) {
	switch {
	case k.gated:
		prompt := *r.needsAccount
		if k.expired != "" {
			prompt = signInPrompt{m3.IconLogin, "Your session expired", "Sign in again to see " + prompt.what + ".", prompt.what}
		}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			a.message(prompt.icon, prompt.title, prompt.body, "Sign in", a.on(a.openSignIn))
		})
	case r.view != nil:
		r.view(a)
	default:
		a.pageList()
	}
}

func (a *app) clearance() float32 {
	if a.current.VideoID == "" {
		return 24
	}
	return playerHeight + playerGutter*2
}

// clearanceFor is the bottom padding of a page, bound: it follows whether
// something plays.
func (a *app) clearanceFor() *ui.Memo[float32] {
	return derive(a.clearance, a.t.playback)
}

func (a *app) topBar() {
	back := ui.NewMemo(func() bool { r, _ := a.routeAt(a.loc.Get()); return r.isDetail() })
	appOwned := ui.NewMemo(func() bool { r, _ := a.routeAt(a.loc.Get()); return r.appOwned })
	settingsPage := ui.NewMemo(func() bool { r, _ := a.routeAt(a.loc.Get()); return r.id == routeSettings })
	padding := float32(pageGutter - plainHeadingInset)
	topbar := ui.Row().Style(s.Height(76), s.Padding(0, padding, 0, padding), s.Gap(16), s.Align(s.Center), s.NoShrink(true),
		s.Background(func() s.Color {
			if back.Get() {
				sc := a.scheme()
				return sc.PrimaryContainer.Mix(sc.Surface, 0.45)
			}
			return s.Transparent
		})).DragWindow()
	compact := m3.Animate(func() float32 {
		if a.detailCompact.Get() {
			return 1
		}
		return 0
	}, m3.EffectsSlow)
	topbar.Children(func() {
		region(a, "the top bar title", func() string { return a.loc.Get() }, func(loc string) {
			c := ui.Current()
			sc := m3.Of().Scheme
			r, _ := a.routeAt(loc)
			ui.Row().Style(s.Width(topbarLeftBlock), s.NoShrink(true), s.Gap(16), s.Align(s.Center)).Children(func() {
				if r.isDetail() {
					m3.IconButton(m3.IconButtonSpec{Icon: m3.IconArrowBack, Label: "Back", Key: "back", OnClick: a.router.Back})
					ui.Row().Style(s.Width(detailCompactSlot), s.NoShrink(true)).Children(func() {
						ui.Show(func() bool { return compact.Get() > 0.01 }, func() { a.compactHeader(compact) })
					})
					return
				}
				title := ""
				if r.heading != nil {
					title = r.heading(c.Now())
				}
				if title != "" {
					m3.EmphasizedText(m3.HeadlineMedium, title).Style(s.SingleLine(true), s.Margin(0, 0, 0, 8), s.MaxWidth(topbarLeftBlock-8), s.Shrink(1), s.MinWidth(0), s.TextColor(sc.OnSurface))
				}
			})
		})
		ui.Spacer()
		region(a, "the top bar tools", func() struct{} { return struct{}{} }, func(struct{}) {
			a.keepFocusThroughTheme()
			ui.Show(settingsPage, a.settingsSearchBar)
			var bar, field ui.Element
			a.hinted(func() { bar, field = a.searchBar() }, keymap.Search).Style(s.Width(520), s.NoShrink(false), s.Shrink(1), s.MinWidth(0)).Hidden(appOwned)
			a.searchSuggestions(bar, field)
			ui.Row().Style(s.NoShrink(true)).Hidden(appOwned).Children(a.accountButton)
			a.restoreFocus()
		})
	})
}

func (a *app) message(icon *ui.SVG, title, body, action string, run func()) {
	sc := m3.Of().Scheme
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(12), s.Padding(56, 32)).Children(func() {
		ui.Box().Style(s.Width(96), s.Height(96), s.Radius(m3.ExtraLarge), s.Background(sc.SecondaryContainer), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(icon).Style(s.FontSize(40), s.TextColor(sc.OnSecondaryContainer))
		})
		ui.Box().Style(s.Height(4))
		m3.EmphasizedText(m3.TitleLarge, title).Style(s.TextAlign(s.Center))
		if body != "" {
			m3.Text(m3.BodyLarge, body).Style(s.TextColor(sc.OnSurfaceVariant), s.MaxLines(4), s.MaxWidth(460), s.TextAlign(s.Center))
		}
		if action != "" && run != nil {
			ui.Box().Style(s.Height(4))
			m3.Button(m3.ButtonSpec{Label: action, Kind: m3.Tonal, Size: m3.Medium56, Key: "message-action", OnClick: run})
		}
	})
}

func sheetCorners(tint func() s.Color) {
	n := float32(m3.ExtraLarge) * sheetReach
	for i, corner := range sheetCornerShapes {
		var at s.Attr
		switch i {
		case 0:
			at = s.Of(s.Top(0), s.Left(0))
		case 1:
			at = s.Of(s.Top(0), s.Right(0))
		case 2:
			at = s.Of(s.Bottom(0), s.Left(0))
		default:
			at = s.Of(s.Bottom(0), s.Right(0))
		}
		ui.Icon(corner).Style(s.FontSize(n), s.TextColor(tint), s.Position(s.Absolute), at).PassThrough(true)
	}
}

const continuousCornerReach = 1.528665

var sheetReach = map[bool]float32{false: 1, true: continuousCornerReach}[runtime.GOOS == "darwin"]

var sheetCornerShapes = [4]*ui.SVG{
	cornerShape(false, false), cornerShape(true, false), cornerShape(false, true), cornerShape(true, true),
}

func cornerShape(right, bottom bool) *ui.SVG {
	reach := 100 * float64(sheetReach)
	point := func(x, y float64) string {
		if right {
			x = reach - x
		}
		if bottom {
			y = reach - y
		}
		return strconv.FormatFloat(x, 'f', 3, 64) + " " + strconv.FormatFloat(y, 'f', 3, 64)
	}
	path := "M" + point(0, 0)
	if runtime.GOOS == "darwin" {
		path += "L" + point(reach, 0) +
			"C" + point(108.849323, 0) + " " + point(86.840694, 0) + " " + point(63.149399, 7.491139) +
			"C" + point(37.282383, 16.905956) + " " + point(16.905956, 37.282383) + " " + point(7.491139, 63.149399) +
			"C" + point(0, 86.840694) + " " + point(0, 108.849323) + " " + point(0, reach)
	} else {
		const quarterCircleBezier = 0.5522847498
		path += "L" + point(100, 0) + "C" + point(100*(1-quarterCircleBezier), 0) + " " + point(0, 100*(1-quarterCircleBezier)) + " " + point(0, 100)
	}
	path += "Z"
	size := strconv.FormatFloat(reach, 'f', 3, 64)
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ` + size + ` ` + size + `" fill="currentColor"><path d="` + path + `"/></svg>`))
}
