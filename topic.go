package main

import (
	"runtime/debug"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
)

// A topic is a counter standing for a group of plain fields of the app (the
// settings, the account...). MyGo 1.0 views run once and follow signals,
// but some of the app's state is still plain fields that many files mutate. A
// topic is how a mutation wakes what shows the field: the code that changes
// the fields calls a.touch(topic) afterwards, and whatever read the topic
// (a derive, a region's key, a binding) runs again.
//
// Touch on the main thread only: inside a.update, an event handler or a
// Watch's apply. A write wakes the reading windows' regions at once, or as
// the handler returns.
type topic struct{ rev *ui.Signal[uint64] }

func newTopic() *topic { return &topic{rev: ui.NewSignal(uint64(0))} }

// Get reads the topic and follows it. Call it in a binding, a memo, a
// region's key or a Watch's compute, never in a view's body.
func (t *topic) Get() uint64 { return t.rev.Get() }

func (t *topic) bump() { t.rev.Set(t.rev.Peek() + 1) }

// topics are the topics of the app, field by field. A topic wakes only the
// regions and bindings that read it, so touch the narrowest one that
// covers what changed. Add one here when a new part of the state needs it.
type topics struct {
	// theme changes when the m3 theme does. Colours follow it in place
	// (m3.Live, s.Palette), so it remakes no region.
	theme *topic
	// settings: a.settings (saveSettings touches it) and a.colors.
	settings *topic
	// lyrics: a.nowPlaying.lyrics, details and related.
	lyrics *topic
	// library: likes, subscriptions, the AI filter,
	// a.writing: what makes a row or a button look saved or busy.
	library *topic
	// downloads: a.downloads.
	downloads *topic
	// search: a.search except the query, which is a signal of its own.
	search *topic
	// keyboard: a.keyboard (the key map, recording).
	keyboard *topic
	// tools: a.tools, a.toolsLoaded and the report state.
	tools *topic
	// mcp: the MCP server state.
	mcp *topic
	// art: some thumbnail finished loading. Read it in a memo that picks
	// a bitmap (a.bitmap), never in a region.
	art *topic
	// stats: a.stats and a.statsRangeDays.
	stats *topic
	// notice: a.say.
	notice *topic
	// cache: the cache settings page's fields (cacheSongsText...).
	cache *topic
	// lastfm: the Last.fm scrobbler state.
	lastfm *topic
	// listenbrainz: the ListenBrainz scrobbler state and form.
	listenbrainz *topic
	// pull: a.pull, the pull to refresh.
	pull *topic

	all []*topic
}

func newTopics() topics {
	var t topics
	for _, p := range []**topic{
		&t.theme, &t.settings, &t.lyrics, &t.library,
		&t.downloads, &t.search, &t.keyboard, &t.tools, &t.mcp,
		&t.art, &t.stats, &t.notice, &t.cache, &t.lastfm, &t.listenbrainz, &t.pull,
	} {
		*p = newTopic()
		t.all = append(t.all, *p)
	}
	return t
}

// touch wakes whatever reads the topics. Call it after changing the plain
// fields a topic stands for, on the main thread (a.update, handlers).
func (a *app) touch(ts ...*topic) {
	for _, t := range ts {
		t.bump()
	}
}

// touchAll wakes every topic but the theme and the art: a coarse touch for
// code that cannot tell what it changed. It remakes most regions, so use a
// narrower touch where you can.
func (a *app) touchAll() {
	for _, t := range a.t.all {
		if t != a.t.theme && t != a.t.art {
			t.bump()
		}
	}
}

// derive is a memo of plain fields: fn reads them, the topics say when to
// read again, and what follows the memo runs only when its value changes.
// It is how a binding shows a plain field:
//
//	dynamic := derive(func() bool { return a.settings.Dynamic }, a.t.settings)
//	ui.Show(dynamic, ...)
//
// Make it in a view or a region (it lasts as long as that does), or once
// on the app.
func derive[T comparable](fn func() T, ts ...*topic) *ui.Memo[T] {
	return ui.NewMemo(func() T {
		for _, t := range ts {
			t.Get()
		}
		return fn()
	})
}

// deriveFunc is derive for values == cannot compare (slices, structs
// holding them): equal says whether two values are the same.
func deriveFunc[T any](fn func() T, equal func(a, b T) bool, ts ...*topic) *ui.Memo[T] {
	return ui.NewMemoFunc(func() T {
		for _, t := range ts {
			t.Get()
		}
		return fn()
	}, equal)
}

// region makes build's elements, and makes them anew only when key changes
// (key is tracked, build is not: it runs as a view's body does, so read
// signals in it with Peek or bind them). Each area of the window is a region
// reading only what decides its structure; what changes inside it is bound.
// build runs with the m3 theme of the window given. A panic while building
// shows the crash dialog.
//
// The m3 elements and the bound colours (m3.Live, s.Palette) follow the
// theme in place, glide included, so a theme change remakes nothing: the
// focus, scroll and animations of a region stay.
func region[K comparable](a *app, where string, key func() K, build func(K)) {
	regionWith(a, where, a.shownTheme(ui.Current()), false, key, build)
}

// regionTheme is region for a window that has a theme of its own (the
// notch's), a memo's Get.
func regionTheme[K comparable](a *app, where string, theme func() *m3.Theme, key func() K, build func(K)) {
	regionWith(a, where, theme, true, key, build)
}

// regionWith is region with the theme the elements follow (shown), and
// whether the region gives the window its colors (the windows of the app do
// in openTheme).
func regionWith[K comparable](a *app, where string, shown func() *m3.Theme, own bool, key func() K, build func(K)) {
	ui.DynamicOn(key, func(k K) {
		c := ui.Current()
		m3.ProvideLive(shown)
		if own {
			ui.Watch(shown, func(th, _ *m3.Theme) { c.SetTheme(th.UI(c.Theme())) })
		}
		a.built("drawing "+where, func() { build(k) })
	})
}

// built runs build, and turns a panic in it into the crash dialog.
func (a *app) built(where string, build func()) {
	defer func() {
		if v := recover(); v != nil {
			a.crashed(where, v, debug.Stack(), true)
		}
	}()
	build()
}

// scheme is the colors of the theme now, for a binding: it follows the
// theme, and its glide, of the window the binding runs in.
func (a *app) scheme() m3.Scheme { return a.shownTheme(currentWindow())().Scheme }

// currentWindow is the window whose view, handler or binding runs, nil where
// none does (a test's goroutine setting a signal).
func currentWindow() (c *ui.Context) {
	defer func() { _ = recover() }()
	return ui.Current()
}

// shownTheme is the theme the window c shows: the target, glided to.
func (a *app) shownTheme(c *ui.Context) func() *m3.Theme {
	if g := a.theme.glides[c]; g != nil {
		return g
	}
	if g := a.theme.glides[a.ctx]; g != nil {
		return g
	}
	return a.th.Get
}

// systemDark reports whether the system shows dark apps in the window c, and
// follows it. The window's theme is the app's own (openTheme), so its Dark
// is the app's, not the system's: the pair of themes the window follows the
// appearance with says which the system picked.
func (a *app) systemDark(c *ui.Context) bool {
	cur := c.Theme()
	if pair := a.theme.windows[c]; pair != nil {
		return cur == pair[1]
	}
	return cur.Dark
}

// openTheme makes the theme memo of the app, if the view has none, and
// gives it, with its glide, to the window. Every window's view starts with it.
func (a *app) openTheme(c *ui.Context, fresh bool) {
	if a.th == nil || fresh {
		a.th = ui.NewMemo(func() *m3.Theme {
			a.t.settings.Get()
			a.t.theme.Get()
			return a.buildTheme(a.systemDark(c))
		})
	}
	shown := a.glide()
	if a.theme.glides == nil {
		a.theme.glides = map[*ui.Context]func() *m3.Theme{}
	}
	a.theme.glides[c] = shown
	if a.theme.windows == nil {
		a.theme.windows = map[*ui.Context]*[2]*ui.Theme{}
	}
	ui.OnCleanup(func() { delete(a.theme.glides, c); delete(a.theme.windows, c) })
	m3.ProvideLive(shown)
	// The window follows the system's light or dark appearance (SetThemes,
	// not SetTheme, which would pin it) with the shown theme as both of the
	// pair. The two are separate copies so systemDark can tell which one the
	// system picked.
	ui.Watch(shown, func(th, _ *m3.Theme) {
		u := th.UI(c.Theme())
		light, dark := *u, *u
		if th.Mode == m3.System {
			// What a Tester picks by (a window asks the system), and
			// the same as the theme's own Dark.
			light.Dark, dark.Dark = false, true
		}
		pair := &[2]*ui.Theme{&light, &dark}
		a.theme.windows[c] = pair
		c.SetThemes(pair[0], pair[1])
	})
	// The dynamic colour follows the artwork of what plays.
	ui.Watch(func() uint64 { a.current.Get(); return a.t.art.Get() + a.t.settings.Get() }, func(_, _ uint64) {
		if a.followArtwork() {
			a.touch(a.t.theme)
		}
	})
}

// artLoaded is the thumbnail cache's callback, which runs on its workers:
// it wakes the art topic once per burst, on the main thread.
func (a *app) artLoaded() {
	if a.artPending.CompareAndSwap(false, true) {
		a.update(func() {
			a.artPending.Store(false)
			a.touch(a.t.art)
		})
	}
}

// bitmap is the thumbnail at url, nil until it has loaded: a memo that
// wakes only what shows that one picture, so bind it, don't read it in a
// region. url "" is a nil bitmap.
func (a *app) bitmap(url string, size int) *ui.Memo[*ui.Bitmap] {
	return ui.NewMemo(func() *ui.Bitmap {
		a.t.art.Get()
		if url == "" {
			return nil
		}
		return a.thumbs.Bitmap(url, size)
	})
}

// say shows msg as a toast (the old a.notice = msg). Set a.noticeHelp or
// a.noticePremium before it for the toasts with an action. a.notice keeps
// the last message.
func (a *app) say(msg string) {
	a.notice = msg
	a.noticeSeq++
	a.touch(a.t.notice)
}

// engineState is what the audio engine and the tasks of playback say, which
// no signal holds: a.sync reads it after every update and handler. The state of playback
// itself (a.current, a.total, a.shuffle, a.repeat, a.playErr, a.muted,
// a.loudnessOK) lives in signals that its writers set.
type engineState struct {
	playing, loading bool
	id               string // a.playing.videoID: the track the engine has
}

// sync keeps the signals of what no field of the app writes in step: the
// engine state, and the position and volume with a.scrub and a.volume. It
// runs after every a.update and every handler wrapped in a.on.
func (a *app) sync() {
	a.engine.Set(engineState{playing: a.player.Playing(), loading: a.loading(), id: a.playing.videoID})
	if !a.scrubbing {
		a.pos.Set(a.scrub)
	}
	a.vol.Set(a.volume)
}
