package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

type heroKey struct {
	d      detail
	r      *route
	id     string
	none   bool
	narrow bool
}

// hero is the head of an album, playlist or artist page. What it shows
// follows the page's detail, so it is a region of that.
func (a *app) hero() {
	region(a, "the hero", func() heroKey {
		a.pageRev()
		r, id := a.route()
		return heroKey{a.page.Peek().detail, r, id, len(a.page.Peek().playable) == 0, a.narrowHero()}
	}, a.heroBody)
}

func (a *app) heroBody(k heroKey) {
	sc := m3.Live()
	d, r, id, none := k.d, k.r, k.id, k.none
	artRadius := m3.ExtraLargeInc
	if r.target == youtube.TargetArtist {
		artRadius = m3.Full
	}
	wash := m3.Mix(sc.PrimaryContainer, sc.Surface, 0.45)
	artSize, gap, titleRole := float32(220), float32(28), m3.DisplaySmall
	if k.narrow {
		artSize, gap, titleRole = 150, 20, m3.HeadlineMedium
	}
	buttons := m3.Medium56
	if k.narrow {
		buttons = m3.Small40
	}
	showMenu := func() { a.menu.show("hero", false, 0, 0) }
	ui.Row().Style(s.Padding(8, pageGutter, 28), s.Gap(gap), s.Align(s.End), s.Dynamic(func() s.Attr { return ui.GradientFill(ui.LinearGradient{From: wash(), To: sc.Surface(), Angle: 180}) })).Children(func() {
		art := a.art(d.art, 448, artSize, artRadius, func() {
			catcher := ui.ButtonBase().Key("hero-art").Style(s.Width(artSize), s.Height(artSize), s.Attach(s.AnchorTopLeft, s.AnchorTopLeft), s.Radius(artRadius), s.Background(s.Transparent)).Label("More options for " + d.title)
			catcher.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress && ev.Button == 1 {
					a.menu.show("hero", true, ev.X, ev.Y)
					a.sync()
				}
			})
			catcher.OnClick(a.on(showMenu))
			catcher.OnShortcut(ui.Shift, ui.KeyF10, a.on(showMenu))
			ui.Show(a.menuOpen("hero"), func() {
				pointer, has := a.menu.pointerAnchor("hero")
				a.heroMenu(a.menu.anchor(catcher, pointer, has))
			})
		})
		if a.cover.match.card != "" && a.cover.kind == r.target && a.cover.id == id {
			art.Style(m3.SpatialDefault.Shared(a.cover.match))
		}
		m3.Elevation(art, 2)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
			if label := heroLabel(r.target); label != "" {
				m3.EmphasizedText(m3.LabelLarge, strings.ToUpper(label)).Style(s.LetterSpacing(1.2), s.TextColor(sc.Primary))
			}
			m3.EmphasizedText(titleRole, d.title).Style(s.MaxLines(2), s.TextColor(sc.OnSurface))
			if d.subtitle != "" {
				m3.Text(m3.BodyLarge, d.subtitle).Style(s.MaxLines(2), s.TextColor(sc.OnSurfaceVariant))
			}
			if d.description != "" {
				m3.Text(m3.BodyMedium, d.description).Style(s.MaxLines(3), s.MaxWidth(720), s.TextColor(sc.OnSurfaceVariant))
			}
			ui.Box().Style(s.Height(10))
			ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
				m3.Button(m3.ButtonSpec{Label: "Play", Icon: m3.IconPlay, Size: buttons, Disabled: none, Key: "hero-play", OnClick: a.on(a.playAll)})
				if r.target != youtube.TargetPodcast {
					m3.Button(m3.ButtonSpec{Label: "Shuffle", Icon: m3.IconShuffle, Kind: m3.Tonal, Size: buttons, Disabled: none, Key: "hero-shuffle", OnClick: a.on(a.shufflePage)})
				}
				a.libraryButton()
				a.downloadButton()
				a.subscribeButton()
				a.blockArtistButton(r, id)
			})
		})
	})
}

func (a *app) narrowHero() bool {
	w := a.listWidth.Get()
	return w > 0 && w < 720
}

func (a *app) heroButtonSize() m3.ButtonSize {
	if a.narrowHero() {
		return m3.Small40
	}
	return m3.Medium56
}

type compactKey struct {
	d        detail
	target   youtube.TargetKind
	none     bool
	download pageDownloadState
	dlID     string
	hasDl    bool
}

// compactHeader is the detail page's title, small, in the top bar: it fades
// in as the page scrolls the hero away. shown goes from 0 to 1.
func (a *app) compactHeader(shown *ui.Animated) {
	region(a, "the compact header", func() compactKey {
		a.pageRev()
		a.t.downloads.Get()
		r, _ := a.route()
		k := compactKey{d: a.page.Peek().detail, target: r.target, none: len(a.page.Peek().playable) == 0}
		k.download, k.dlID, k.hasDl = a.pageDownload()
		return k
	}, func(k compactKey) {
		d := k.d
		if d.title == "" {
			return
		}
		sc := m3.Live()
		playLabel, shuffleLabel := "Play", "Shuffle"
		if k.target == youtube.TargetPlaylist {
			playLabel, shuffleLabel = "Play playlist", "Shuffle playlist"
		}
		part := func(from float32) func() float32 {
			return func() float32 { return min(max((shown.Get()-from)/0.35, 0), 1) }
		}
		artIn, titleIn, actionsIn := part(0), part(0.12), part(0.3)
		rise := func(in func() float32) func() float32 { return func() float32 { return (1 - in()) * 6 } }
		ui.Row().Style(s.Gap(10), s.Align(s.Center), s.Shrink(1), s.MinWidth(0)).Children(func() {
			if d.art != "" {
				a.art(d.art, 96, 34, m3.Small).Style(s.Opacity(artIn), s.Y(rise(artIn)))
			}
			m3.EmphasizedText(m3.TitleMedium, d.title).Style(s.SingleLine(true), s.MaxWidth(140), s.Shrink(1), s.MinWidth(0), s.TextColor(sc.OnSurface),
				s.Opacity(titleIn), s.Y(rise(titleIn)))
			ui.Row().Style(s.Gap(2), s.NoShrink(true), s.Opacity(actionsIn), s.Y(rise(actionsIn))).Children(func() {
				m3.IconButton(m3.IconButtonSpec{Icon: m3.IconPlay, Label: playLabel, Kind: m3.FilledIcon, Size: m3.ExtraSmall32, Disabled: k.none, Key: "compact-play", OnClick: a.on(a.playAll)})
				if k.target != youtube.TargetPodcast {
					m3.IconButton(m3.IconButtonSpec{Icon: m3.IconShuffle, Label: shuffleLabel, Kind: m3.StandardIcon, Size: m3.ExtraSmall32, Disabled: k.none, Key: "compact-shuffle", OnClick: a.on(a.shufflePage)})
				}
				if k.hasDl {
					state := k.download
					m3.IconButton(m3.IconButtonSpec{Icon: state.icon, Label: state.label, Kind: m3.StandardIcon, Size: m3.ExtraSmall32, Disabled: state.disabled, Key: "compact-download", OnClick: a.on(func() { a.togglePageDownload(k.dlID, state) })})
				}
			})
		})
	})
}

func (a *app) playlistSort() {
	region(a, "the playlist sort", func() playlistSort { a.pageRev(); return a.detailSort }, func(sorted playlistSort) {
		ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
			a.playlistSortField()
			label, icon := "Sort descending", m3.IconArrowUp
			if sorted.desc {
				label, icon = "Sort ascending", m3.IconArrowDown
			}
			m3.IconButton(m3.IconButtonSpec{Icon: icon, Label: label, Kind: m3.StandardIcon, Size: m3.Small40, Key: "playlist-sort-direction", OnClick: a.on(func() {
				a.detailSort.flip()
				a.page.Peek().touch()
			})})
		})
	})
}

func (a *app) playlistSortField() {
	open := ui.NewSignal(a.detailSortOpen)
	ui.Watch(open.Get, func(v, _ bool) { a.detailSortOpen = v })
	region(a, "the playlist sort field", func() playlistSort { a.pageRev(); return a.detailSort }, func(sorted playlistSort) {
		anchor := m3.Button(m3.ButtonSpec{
			Label: "Sort: " + sorted.label(), Icon: m3.IconExpandMore, IconTurn: func() float32 {
				if open.Get() {
					return 180
				}
				return 0
			}, Kind: m3.TextOnly, Size: m3.Medium56, Padding: 8, Key: "playlist-sort",
			OnClick: func() { open.Set(!open.Peek()) },
		})
		m3.Menu(anchor, open, 220, func() {
			for _, field := range []playlistSortField{playlistSortOriginal, playlistSortTitle, playlistSortArtist, playlistSortDuration} {
				m3.MenuItem(playlistSort{field: field}.label(), nil).OnClick(a.on(func() {
					a.detailSort.choose(field)
					open.Set(false)
					a.detailSortOpen = false // the field is made anew as the sort changes
					a.page.Peek().touch()
				}))
			}
		})
	})
}

func heroLabel(kind youtube.TargetKind) string {
	switch kind {
	case youtube.TargetAlbum:
		return "Album"
	case youtube.TargetPlaylist:
		return "Playlist"
	case youtube.TargetArtist:
		return "Artist"
	case youtube.TargetPodcast:
		return "Podcast"
	case youtube.TargetTrack, youtube.TargetNone:
	}
	return ""
}
