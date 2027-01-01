package main

import (
	"cmp"
	"context"
	"log"
	"math"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/keymap"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

const playerArt = 160

type panelTab uint8

const (
	tabQueue panelTab = iota
	tabLyrics
	tabRelated
)

var panelTabs = [...]struct {
	tab   panelTab
	label string
}{{tabQueue, "Up next"}, {tabLyrics, "Lyrics"}, {tabRelated, "Related"}}

type nowPlayingState struct {
	// open, closing, queueOnly, tab and miniOpen are the panel's state:
	// signals that the main thread writes, which what shows the panel
	// follows.
	open          *ui.Signal[bool]
	closing       *ui.Signal[bool]
	navigateTo    youtube.BylinePart
	navigateToSet bool
	tab           *ui.Signal[panelTab]
	playerShown   bool
	queueOnly     *ui.Signal[bool]
	// queueList is the queue's list while it shows, nil otherwise.
	queueList            *ui.ListElement[queueRef, string]
	queueSelection       *ui.Set[string]
	queueSelectionAnchor int
	queueSelectionCursor int
	// queueCursorRev counts the moves of queueSelectionCursor, for a row to
	// follow it.
	queueCursorRev *ui.Signal[int]
	// queueFollow counts the edits of the queue, after which each queue list
	// scrolls to the song playing again.
	queueFollow *ui.Signal[int]
	// queueDrops counts the drops of dragged rows, which make the rows anew.
	queueDrops       *ui.Signal[int]
	cover            coverState
	lyrics           lyricsState
	lyricsFollow     lyricFollow
	miniLyricsFollow lyricFollow
	details          detailsState
	related          relatedState
	// lift is how far the panel is below its place: it rises as it opens
	// and sinks as it closes.
	lift     *ui.Animated
	miniOpen *ui.Signal[bool]
}

type relatedState struct {
	load    task
	videoID string
	items   []youtube.MusicItem
	tracks  []youtube.MusicItem
	err     string
}

type detailsState struct {
	load    task
	videoID string
	details *youtube.EpisodeDetails
	err     string
}

func (a *app) openPlayer(tab panelTab, queueOnly bool) {
	a.nowPlaying.navigateToSet = false
	a.nowPlaying.open.Set(true)
	a.nowPlaying.closing.Set(false)
	a.nowPlaying.tab.Set(tab)
	a.nowPlaying.queueOnly.Set(queueOnly)
	a.loadPanel()
}

func (a *app) setMiniShown(open bool) {
	a.nowPlaying.miniOpen.Set(open)
	a.loadPanel()
}

func (a *app) loadPanel() {
	if a.notch.expanded.Peek() {
		a.loadLyrics()
	}
	if !a.nowPlaying.open.Peek() && !a.nowPlaying.miniOpen.Peek() {
		return
	}
	switch a.nowPlaying.tab.Peek() {
	case tabLyrics:
		if a.current.Peek().IsEpisode() {
			a.loadDetails()
		} else {
			a.loadLyrics()
		}
	case tabRelated:
		a.loadRelated()
	case tabQueue:
		a.upNext.hold.until = time.Time{}
	}
}

const panelTimeout = time.Minute

func (a *app) loadRelated() {
	r := &a.nowPlaying.related
	id := a.current.Peek().VideoID
	if id == "" || r.videoID == id {
		return
	}
	r.videoID, r.items, r.tracks, r.err = id, nil, nil, ""
	client := a.client()
	unavailable, none := "Related songs aren't available.", "No related songs for this track."
	if a.current.Peek().IsEpisode() {
		unavailable, none = "Related episodes aren't available.", "Nothing related to this episode."
	}
	startTask(a, &r.load, panelTimeout, func(ctx context.Context) (*youtube.BrowseResult, error) {
		return client.GetRelated(ctx, id)
	}, func(result *youtube.BrowseResult, err error) {
		defer a.touch(a.t.lyrics)
		switch {
		case err != nil:
			r.err = unavailable
		case len(result.Items) == 0:
			r.err = none
		default:
			r.items = result.Items
			for _, item := range r.items {
				if item.IsTrack() {
					r.tracks = append(r.tracks, item)
				}
			}
		}
	})
	a.touch(a.t.lyrics)
}

func (a *app) loadDetails() {
	d := &a.nowPlaying.details
	id := a.current.Peek().VideoID
	if id == "" || d.videoID == id {
		return
	}
	d.videoID, d.details, d.err = id, nil, ""
	client := a.client()
	startTask(a, &d.load, panelTimeout, func(ctx context.Context) (*youtube.EpisodeDetails, error) {
		return client.GetEpisodeDetails(ctx, id)
	}, func(details *youtube.EpisodeDetails, err error) {
		defer a.touch(a.t.lyrics)
		if err != nil {
			log.Printf("details: video_id=%s: %v", id, err)
			d.err, d.videoID = "Couldn't load the details. Try again in a moment.", ""
			return
		}
		d.details = details
	})
	a.touch(a.t.lyrics)
}

const riseDistance = 80

// panelLayout is how the now playing panel lays itself out, in the steps
// that remake it.
type panelLayout struct {
	wide, short bool
	portrait    bool
	queueOnly   bool
}

func (a *app) nowPlayingView() {
	c := ui.Current()
	sc := m3.Live()
	np := &a.nowPlaying
	size := c.Size()
	target := float32(0)
	if np.closing.Peek() {
		target = riseDistance
	}
	// The animated value belongs to the region that made it, so each run
	// makes its own, from where the last one was.
	// It rises only when the player was not shown yet.
	from := float32(riseDistance)
	switch {
	case np.playerShown && np.lift != nil:
		from = np.lift.Peek()
	case np.playerShown:
		from = target
	}
	np.lift = m3.Rise(from, target, m3.SpatialDefault)
	np.playerShown = true
	lift := np.lift
	if np.closing.Peek() {
		ui.Watch(func() bool { return lift.Get() >= riseDistance-0.5 }, func(done, _ bool) {
			if !done || !np.closing.Peek() {
				return
			}
			np.open.Set(false)
			np.closing.Set(false)
			if np.navigateToSet {
				part := np.navigateTo
				np.navigateToSet = false
				a.openTarget(part.Target(), detail{title: part.Text})
			}
			a.sync()
		})
	}
	panel := ui.Column().Key("now-playing").Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.Background(sc.Surface), s.Radius(m3.ExtraLarge), s.Overflow(s.Clip),
		ui.LivePose(ui.AnimatedPose{Y: lift}),
		ui.LiveOpacity(func() float32 { return 1 - min(max(lift.Get()/riseDistance, 0), 1) }))
	// The panel is narrower than the window by the navigation rail.
	panelSize := panel.Size()
	panel.Children(func() {
		layout := func() panelLayout {
			sz := size.Get()
			portrait := sz.Height > sz.Width*1.2 && sz.Height >= 900
			wide := !portrait && sz.Width > 1040 && (sz.Height >= 700 || sz.Width > 1320)
			return panelLayout{wide: wide, short: sz.Height < 700, portrait: portrait, queueOnly: np.queueOnly.Get()}
		}
		region(a, "the player header", func() panelLayout {
			l := layout()
			return panelLayout{wide: l.wide, portrait: l.portrait, queueOnly: l.queueOnly}
		}, func(l panelLayout) {
			ui.Row().Style(s.Height(76), s.Padding(0, pageGutter-8, 0, pageGutter-8), s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				a.hinted(func() {
					m3.IconButton(m3.IconButtonSpec{Icon: m3.IconExpandMore, Label: "Close the player", Key: "np-close", OnClick: a.on(func() { np.closing.Set(true) })})
				}, keymap.ClosePlayer)
				m3.EmphasizedText(m3.TitleMedium, "Now playing").Style(s.TextColor(sc.OnSurfaceVariant), s.Grow(1))
				if !l.wide && !l.portrait {
					m3.IconButton(m3.IconButtonSpec{
						Icon: m3.IconQueue, Label: "Up next", Toggle: true, Selected: l.queueOnly, Kind: m3.TonalIcon, Key: "np-queue",
						OnClick: a.on(func() { np.queueOnly.Set(!np.queueOnly.Peek()) }),
					})
				}
			})
		})
		region(a, "the player body", func() bool { return layout().portrait }, func(portrait bool) {
			if portrait {
				a.nowPlayingPortrait()
				return
			}
			ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Gap(nowPlayingGap), s.Align(s.Stretch), s.Padding(0, pageGutter, pageGutter)).Children(func() {
				type mainKey struct {
					show, short bool
					art         float32
				}
				region(a, "the player main", func() mainKey {
					l := layout()
					if !l.wide && l.queueOnly {
						return mainKey{}
					}
					w, h := size.Get().Width, size.Get().Height
					room := panelSize.Get().Width
					if room <= 0 {
						room = w
					}
					room -= 2 * pageGutter
					if l.wide {
						room -= sidePanelWidth(w) + nowPlayingGap
					}
					art := min(max(h-420, 300), 640, max(room-40, 300))
					if l.short {
						art = min(max(h-200, 160), 320)
					}
					return mainKey{true, l.short, art}
				}, func(k mainKey) {
					if k.show {
						a.nowPlayingMain(k.short, k.art)
					}
				})
				type sideKey struct{ show, wide bool }
				region(a, "the player side", func() sideKey {
					l := layout()
					return sideKey{l.wide || l.queueOnly, l.wide}
				}, func(k sideKey) {
					if k.show {
						a.sidePanel(k.wide, false, &a.nowPlaying.lyricsFollow)
					}
				})
			})
		})
	})
}

const nowPlayingGap = 32

func sidePanelWidth(windowWidth float32) float32 {
	return min(max(windowWidth*0.34, 480), 680)
}

// nowPlayingControls are the title, seek bar, transport and volume. scale
// grows the buttons beside play and the volume slider with the artwork.
func (a *app) nowPlayingControls(scale float32) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		a.trackLine(m3.HeadlineSmall, m3.TitleMedium, true).Style(s.Grow(1))
		a.likeButton()
		a.dislikeButton()
	})
	a.scrubber()
	ui.Row().Style(s.Justify(s.Center)).Children(func() {
		a.transport(72, min(40*scale, 56), 10*scale)
	})
	ui.Row().Style(s.Justify(s.Center), s.Align(s.Center), s.Gap(8)).Children(func() {
		a.volumeControl(200 * scale)
		a.speedButton("np-speed")
	})
}

// nowPlayingPortrait is the player of a tall window: the artwork and its
// controls on top, the side panel across the width below.
func (a *app) nowPlayingPortrait() {
	size := ui.Current().Size()
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Padding(0, pageGutter, pageGutter), s.Gap(24)).Children(func() {
		region(a, "the portrait player main", func() float32 {
			sz := size.Get()
			half := (sz.Height - 76 - pageGutter) / 2
			return min(max(half-280, 200), sz.Width-2*pageGutter, 640)
		}, func(art float32) {
			ui.Column().Style(s.Shrink(0), s.Align(s.Center), s.Gap(20)).Children(func() {
				a.nowPlayingArtwork(640, art, m3.ExtraLargeInc+8)
				ui.Column().Style(s.Width(max(art, 320)), s.Gap(14)).Children(func() { a.nowPlayingControls(1) })
			})
		})
		a.sidePanel(false, false, &a.nowPlaying.lyricsFollow)
	})
}

func (a *app) nowPlayingMain(short bool, art float32) {
	scale := float32(1)
	if !short {
		scale = max(art/440, 1)
	}
	controls := func() { a.nowPlayingControls(scale) }
	if short {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(28)).Children(func() {
			a.nowPlayingArtwork(512, art, m3.ExtraLarge)
			ui.Column().Style(s.Grow(1), s.MinWidth(260), s.MaxWidth(420), s.Gap(10)).Children(controls)
		})
		return
	}
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(20)).Children(func() {
		a.nowPlayingArtwork(640, art, m3.ExtraLargeInc+8)
		ui.Column().Style(s.Width(art), s.Gap(14)).Children(controls)
	})
}

// artworkKey is what decides the artwork of the player and its menu.
type artworkKey struct {
	key, thumb string
	video      bool
}

func (a *app) nowPlayingArtwork(imageSize int, artSize, radius float32) {
	region(a, "the player artwork", func() artworkKey {
		return artworkKey{itemKey("now-playing-menu", a.current.Get()), a.current.Get().Thumbnail, a.current.Get().IsVideo()}
	}, func(k artworkKey) {
		var menuButton ui.Element
		artwork := a.playerArtwork(&a.nowPlaying.cover, k.thumb, imageSize, artSize, radius, func() {
			if k.video {
				m3.VideoBadge(artSize)
			}
			menuButton = m3.IconButton(m3.IconButtonSpec{
				Icon: m3.IconMore, Label: "More options for " + a.current.Peek().Title, Key: k.key + "-button",
				Container: m3.Alpha(m3.Live().SurfaceContainerHighest, 0.85),
				OnClick:   a.on(func() { a.menu.show(k.key, false, 0, 0) }),
			}).Style(s.Attach(s.AnchorTopRight, s.AnchorTopRight), s.Top(8), s.Right(8))
		})
		m3.Elevation(artwork, 3)
		ui.Show(a.menuOpen(k.key), func() {
			a.songMenu(menuButton, k.key, a.current.Peek(), songOptions{})
		})
	})
}

func panelSurface(sc m3.Roles) m3.Source { return m3.Alpha(sc.SurfaceContainerLow, 0.9) }

func (a *app) sidePanel(wide, compactQueue bool, follow *lyricFollow) {
	sc := m3.Live()
	card := ui.Column().Key("np-side").Style(s.Radius(m3.ExtraLarge), s.Background(panelSurface(sc)), s.Overflow(s.Clip), s.Gap(4))
	if compactQueue {
		card.Style(s.Padding(4, 0, 0))
	} else {
		card.Style(s.Padding(8, 0, 0))
	}
	if wide {
		window := ui.Current().Size()
		card.Style(s.Shrink(0), s.Dynamic(func() s.Attr { return s.Width(sidePanelWidth(window.Get().Width)) }))
	} else {
		card.Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
	}
	type contentKey struct {
		tab     panelTab
		episode bool
	}
	card.Children(func() {
		a.nowPlayingTabs(compactQueue)
		shown := a.nowPlaying.tab.Peek()
		// The region makes the content coming before the one it replaces
		// leaves, so it also says where that one goes.
		var leave s.Attr
		stage := ui.Column().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Overflow(s.Clip)).
			ChildExit(s.Dynamic(func() s.Attr { return leave }))
		stage.Children(func() {
			region(a, "the player tab", func() contentKey {
				return contentKey{a.nowPlaying.tab.Get(), a.current.Get().IsEpisode()}
			}, func(k contentKey) {
				enter := tabAside(shown, k.tab)
				leave, shown = tabAside(k.tab, shown), k.tab
				ui.Column().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0), s.Gap(4),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: slideTime, Ease: ui.EaseOut}, Opacity: true, Pose: true}),
					s.Enter(enter), s.Exit(s.Opacity(0))).Children(func() {
					switch k.tab {
					case tabLyrics:
						if k.episode {
							a.detailsView()
						} else {
							a.lyricsView(follow)
						}
					case tabRelated:
						a.relatedView()
					case tabQueue:
						a.queueView(compactQueue)
					}
				})
			})
		})
	})
	a.lyricsSourceDialog()
}

// tabAside is where the content of tab is while the content of other shows:
// faded out, on the side that tab has in the row of tabs. With less motion it
// only fades.
func tabAside(other, tab panelTab) s.Attr {
	return s.Of(s.TranslatePercent(100*float32(cmp.Compare(tab, other)), 0), s.Opacity(0))
}

func (a *app) nowPlayingTabs(compact bool) {
	sc := m3.Live()
	np := &a.nowPlaying
	selected := ui.NewSignal(int(np.tab.Peek()))
	ui.Watch(np.tab.Get, func(tab, _ panelTab) { selected.Set(int(tab)) })
	ui.Watch(selected.Get, func(v, _ int) {
		if tab := panelTabs[v].tab; tab != np.tab.Peek() {
			np.tab.Set(tab)
			a.loadPanel()
			a.sync()
		}
	})
	episode := derive(func() bool { return a.current.Get().IsEpisode() })
	group := ui.TabsBase(selected)
	tabs := group.List.Key("np-tabs")
	if compact {
		tabs.Style(s.Margin(4, 8, 0))
	} else {
		tabs.Style(s.Margin(4, 12, 8))
	}
	// The pill of the tab selected glides under the labels, so the tabs paint
	// only their hover, press and focus over it.
	pill := m3.Animate(func() float32 { return float32(selected.Get()) }, m3.SpatialDefault)
	pillColor := ui.NewMemo(sc.SecondaryContainer)
	tabs.Draw(func(p *ui.Painter, r ui.Rect) {
		r.W /= float32(len(panelTabs))
		r.X += r.W * pill.Peek()
		if compact {
			r.Y, r.H = r.Y+4, r.H-8
		}
		p.Fill(r, pillColor.Peek(), r.H/2)
	})
	ui.Effect(func() {
		pill.Get()
		pillColor.Get()
		tabs.Repaint()
	})
	tabs.Style(s.Radius(m3.Full), s.Background(sc.SurfaceContainer), s.Overflow(s.Clip)).Children(func() {
		for i, t := range panelTabs {
			isLyrics := t.tab == tabLyrics
			label := derive(func() string {
				if isLyrics && episode.Get() {
					return "Details"
				}
				return t.label
			})
			color := func() s.Color {
				if selected.Get() == i {
					return sc.OnSecondaryContainer()
				}
				return sc.OnSurfaceVariant()
			}
			button := group.Tab()
			button.Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(m3.MinTarget), s.Align(s.Center), s.Justify(s.Center), s.Radius(m3.Full),
				s.Cursor(s.CursorPointer)).Label(label).Tooltip(label)
			role := m3.LabelMedium
			if compact {
				role = m3.LabelSmall
			}
			text := func() {
				role.Style(ui.Text(label), false).Style(s.SingleLine(true), s.TextAlign(s.Center), m3.Fade(m3.EffectsDefault), s.Dynamic(func() s.Attr {
					if selected.Get() == i {
						return s.Of(s.TextColor(color()), s.FontWeight(s.Semibold))
					}
					return s.TextColor(color())
				}))
			}
			if !compact {
				button.Style(s.Background(s.Transparent), s.Dynamic(func() s.Attr {
					return stateFills(button, s.Transparent, color())
				}))
				button.Children(text)
				continue
			}
			hovered, pressed := ui.NewSignal(false), ui.NewSignal(false)
			button.OnHover(func(in bool) { hovered.Set(in) }).OnPress(func(down bool) { pressed.Set(down) })
			button.Style(s.Margin(-4, 0), s.Background(s.Transparent)).Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(40), s.Radius(20), s.Align(s.Center), s.Justify(s.Center), s.Background(func() s.Color {
					return m3.StateFill(s.Transparent, color(), hovered.Get(), pressed.Get(), button.FocusVisible())
				})).Children(text)
			})
		}
	})
}

func (a *app) queueSourceLine(compact bool) {
	sc := m3.Live()
	role := m3.LabelLarge
	if compact {
		role = m3.LabelMedium
	}
	source := a.queue.st.Select(func(d *queueData) string { return d.source })
	ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
		m3.Text(role, "Playing from").Style(s.Shrink(0), s.TextColor(sc.OnSurfaceVariant))
		role.Style(ui.Text(source), true).Style(s.TextColor(sc.OnSurface), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
	})
}

// queueGlide is a quick glide that is most of the way in its first frames:
// a row is dragged to its place in the queue as the others settle, and the
// list works out where a drag drops from the rows' places, not from where
// they show, so a row should not show far from its place for long.
var queueGlide = ui.Animation{Duration: 120 * time.Millisecond, Ease: func(t float32) float32 {
	if t >= 1 {
		return 1
	}
	return 1 - float32(math.Pow(2, float64(-10*t)))
}}

// queueRef is what the queue list holds of a row: its key.
type queueRef struct {
	key string
	// drops counts the drops of dragged rows, which make the rows anew.
	drops int
}

// queueCountKey tells two entries of a song queued twice apart.
type queueCountKey struct{ videoID, id string }

// queueRows are the keys of the queue's rows in order, and the row of each.
type queueRows struct {
	keys []string
	row  map[string]int
}

// rowKeys are the rows of the queue as it stands. A song queued twice is told
// apart by which time it comes, not by its place, so a row keeps its key as
// others around it move.
func (q *queue) rowKeys() *queueRows {
	if q.listed != nil {
		return q.listed
	}
	n := q.rows()
	rows := &queueRows{keys: make([]string, n), row: make(map[string]int, n)}
	seen := make(map[queueCountKey]int, n)
	for row := range n {
		key := "queue-recommendations"
		if index, ok := q.trackAt(row); ok {
			item := &q.items()[index]
			count := queueCountKey{item.VideoID, item.ID}
			key = itemKey("queue", *item) + "#" + strconv.Itoa(seen[count])
			seen[count]++
		}
		rows.keys[row], rows.row[key] = key, row
	}
	q.listed = rows
	return rows
}

func queueRowKey(q *queue, row int) string {
	if keys := q.rowKeys().keys; row >= 0 && row < len(keys) {
		return keys[row]
	}
	return ""
}

func (a *app) selectQueueRow(index int, mods ui.Modifiers) {
	row := a.queue.rowOf(index)
	key := queueRowKey(&a.queue, row)
	sel := a.nowPlaying.queueSelection
	if mods&ui.Shift != 0 {
		anchor := a.nowPlaying.queueSelectionAnchor
		if anchor < 0 || anchor >= a.queue.len() {
			sel.Replace(key)
			a.nowPlaying.queueSelectionAnchor = index
		} else {
			keys := make([]string, 0, max(anchor, index)-min(anchor, index)+1)
			for i := min(anchor, index); i <= max(anchor, index); i++ {
				keys = append(keys, queueRowKey(&a.queue, a.queue.rowOf(i)))
			}
			sel.Replace(keys...)
		}
	} else {
		sel.Toggle(key)
		a.nowPlaying.queueSelectionAnchor = index
	}
	a.nowPlaying.setCursor(row)
}

func (a *app) queueView(compact bool) {
	sc := m3.Live()
	q := &a.queue
	gap, top, pull, pad := float32(20), float32(8), float32(8), float32(16)
	rowGap := float32(12)
	if compact {
		gap, top, pull, pad, rowGap = 8, 0, 8, 10, 8
	}
	ui.Column().Style(s.Padding(top, 16, 0), s.Gap(gap)).Children(func() {
		ui.Show(q.st.Select(func(d *queueData) bool { return d.source != "" }), func() { a.queueSourceLine(compact) })
		ui.Row().Style(s.Gap(rowGap), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				if compact {
					m3.EmphasizedText(m3.LabelMedium, "Auto-play")
				} else {
					m3.EmphasizedText(m3.TitleMedium, "Auto-play")
					m3.Text(m3.BodySmall, "Add similar music when this queue ends.").Style(s.TextColor(sc.OnSurfaceVariant), s.SingleLine(true))
				}
			})
			on := settingSignal(a, func() bool { return a.settings.AutoPlay }, a.setAutoPlay)
			switchControl := m3.Switch
			if compact {
				switchControl = m3.MiniSwitch
			}
			switchControl(on, "Toggle auto-play")
		})
		ui.Show(derive(func() bool { return a.upNext.err.Get() != "" }), func() {
			m3.Text(m3.BodySmall, "Recommendations aren't available right now.").Style(s.TextColor(sc.Error), s.Shrink(0))
		})
		ui.Row().Style(s.Margin(-pull, 0), s.Align(s.Center), s.Padding(0, 0, pad)).Children(func() {
			m3.BodySmall.Style(ui.Text(q.st.Select(func(d *queueData) string { return strconv.Itoa(d.remaining()) + " up next" })), false).
				Style(s.Grow(1), s.TextColor(sc.OnSurfaceVariant))
			clear := func() {
				region(a, "the clear queue button", q.st.Select(func(d *queueData) bool { return d.remaining() < 1 }).Get, func(none bool) {
					size := m3.ExtraSmall32
					if compact {
						size = m3.Compact32
					}
					m3.Button(m3.ButtonSpec{Label: "Clear queue", Kind: m3.TextOnly, Size: size, Disabled: none, Key: "queue-clear", OnClick: a.on(a.clearUpcoming)})
				})
			}
			if compact {
				ui.Row().Style(s.NoShrink(true), s.Margin(0, -16, 0, 0)).Children(clear)
				return
			}
			clear()
		})
	})
	region(a, "the queue list", q.st.Select(func(d *queueData) bool { return len(d.items) == 0 }).Get, func(empty bool) {
		if empty {
			a.message(m3.IconQueue, "The queue is empty", "", "", nil)
			return
		}
		a.queueList(compact)
	})
}

func (a *app) queueList(compact bool) {
	sc := m3.Live()
	q := &a.queue
	np := &a.nowPlaying
	// The list's items are the keys alone: a row whose item changes is made
	// anew, and a removal or a move changes the place of the rows below it,
	// which they follow as they glide, not by being made again.
	refs := ui.NewMemoFunc(func() []queueRef {
		q.st.Get()
		keys, drops := q.rowKeys().keys, np.queueDrops.Get()
		refs := make([]queueRef, len(keys))
		for i, key := range keys {
			refs[i] = queueRef{key, drops}
		}
		return refs
	}, func(x, y []queueRef) bool { return slices.Equal(x, y) })
	cursor := ui.NewSignal("")
	listBottomPadding := float32(16)
	if compact {
		listBottomPadding = 4
	}
	rowOf := func(key string) (int, bool) {
		// From the queue as it is: a memo may not have caught up with an edit
		// just made.
		row, ok := q.rowKeys().row[key]
		return row, ok
	}
	list := ui.List(refs, func(it queueRef) string { return it.key }, func(it queueRef, _ ui.ListRow) {
		row, _ := rowOf(it.key)
		index, ok := q.trackAt(row)
		if !ok {
			height := float32(40)
			topPadding := float32(8)
			if compact {
				height = 32
				topPadding = 4
			}
			ui.Column().Style(s.Height(height), s.Justify(s.Center), s.Background(m3.Mix(sc.SurfaceContainerLow, sc.Surface, 0.1)), s.Padding(topPadding, 8, 0)).Children(func() {
				m3.EmphasizedText(m3.TitleSmall, "Recommended").Style(s.TextColor(sc.OnSurfaceVariant), s.SingleLine(true))
			})
			return
		}
		o := songOptions{directQueue: true, source: q.source(), list: "queue", position: index, row: row, rowKey: it.key, compact: compact}
		o.place = func() (int, int) {
			row, _ := rowOf(it.key)
			index, _ := q.trackAt(row)
			return index, row
		}
		a.songRow(q.at(index), q.items(), o)
	}).Select(cursor).SelectMany(np.queueSelection).SelectionColor(s.Palette.Accent).MenuKeepsSelection().
		RowLabel(func(it queueRef) string {
			row, _ := rowOf(it.key)
			if q.isDivider(row) {
				return "Auto-play recommendations"
			}
			if index, ok := q.trackAt(row); ok {
				return q.at(index).Title
			}
			return ""
		}).
		Header(func(it queueRef) bool { row, _ := rowOf(it.key); return q.isDivider(row) }).
		Reorder(func(rows []int, to int) {
			if a.swipeAllowed() {
				return
			}
			// The rows dragged land where the line showed, and the rest show at
			// their places: the rows are made anew, which shows them there, rather
			// than glided.
			np.queueDrops.Set(np.queueDrops.Peek() + 1)
			a.moveQueue(rows, to)
			a.sync()
		}).
		MoveAnimation(queueGlide).
		Style(s.Grow(1), s.Padding(0, 8, listBottomPadding))
	list.FocusRing(false)
	np.queueList = list
	ui.OnCleanup(func() {
		if np.queueList == list {
			np.queueList = nil
		}
	})
	ui.Watch(cursor.Get, func(key, _ string) {
		if row, ok := rowOf(key); ok {
			np.setCursor(row)
		}
	})
	list.OnShortcut(0, ui.KeyEnter, a.on(func() {
		row, ok := rowOf(cursor.Peek())
		if !ok {
			return
		}
		if index, ok := q.trackAt(row); ok {
			a.clearQueueSelection()
			a.start(q.moveTo(index))
		}
	}))
	list.OnShortcut(ui.Shift, ui.KeyF10, a.on(func() {
		row, ok := rowOf(cursor.Peek())
		if !ok {
			return
		}
		if index, ok := q.trackAt(row); ok {
			a.menu.show(songKey(q.at(index), songOptions{list: "queue", position: index}), false, 0, 0)
		}
	}))
	// Each list scrolls on its own: the mini player and the main window each
	// have one.
	ui.Watch(func() followKey {
		return followKey{a.current.Get().VideoID, np.queueFollow.Get()}
	}, func(_, _ followKey) { list.ScrollTo(q.rowOf(q.index()), s.Start) })
}

// followKey is what makes a queue list scroll to the song playing: another
// song, or an edit of the queue.
type followKey struct {
	videoID  string
	followed int
}

// relatedKey decides what the related tab shows.
type relatedKey struct {
	state   int
	videoID string
	err     string
}

func (a *app) relatedView() {
	r := &a.nowPlaying.related
	region(a, "the related tab", func() relatedKey {
		a.t.lyrics.Get()
		switch {
		case r.load.busy():
			return relatedKey{}
		case r.err != "":
			return relatedKey{state: 1, err: r.err}
		}
		return relatedKey{state: 2, videoID: r.videoID}
	}, func(k relatedKey) {
		switch k.state {
		case 0:
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { m3.LoadingIndicator(56, true) })
		case 1:
			a.message(m3.IconExplore, k.err, "", "", nil)
		default:
			items, tracks := r.items, r.tracks
			rows := make([]int, len(items))
			for i := range rows {
				rows[i] = i
			}
			ui.List(rows, func(i int) string { return itemKey("related", items[i]) + "#" + strconv.Itoa(i) }, func(i int, _ ui.ListRow) {
				a.songRow(items[i], tracks, songOptions{directQueue: true, source: "Related", list: "related", position: i, track: -1})
			}).RowLabel(func(i int) string { return items[i].Title }).Style(s.Grow(1), s.Padding(0, 8, 16))
		}
	})
}

// detailsKey decides what the details tab shows.
type detailsKey struct {
	state   int
	videoID string
	err     string
}

func (a *app) detailsView() {
	sc := m3.Live()
	d := &a.nowPlaying.details
	region(a, "the details tab", func() detailsKey {
		a.t.lyrics.Get()
		switch {
		case d.load.busy():
			return detailsKey{}
		case d.err != "":
			return detailsKey{state: 1, err: d.err}
		case d.details != nil:
			return detailsKey{state: 2, videoID: d.videoID}
		}
		return detailsKey{state: 3}
	}, func(k detailsKey) {
		switch k.state {
		case 0:
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { m3.LoadingIndicator(56, true) })
		case 1:
			a.message(m3.IconLyrics, k.err, "", "", nil)
		case 2:
			details := d.details
			ui.ScrollView().Key("details-"+k.videoID).Style(s.Grow(1), s.Padding(8, 24, 24)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					if details.Strapline != "" {
						m3.Text(m3.BodyMedium, details.Strapline).Style(s.TextColor(sc.OnSurfaceVariant))
					}
					m3.EmphasizedText(m3.TitleLarge, details.Title).Style(s.TextColor(sc.OnSurface)).Selectable()
					if details.Show != "" {
						a.detailsShow(details)
					}
					m3.BodyMedium.Style(ui.RichText(func() {
						for i, run := range details.Description {
							part := ui.Text(run.Text).Key(i)
							switch {
							case run.Timestamp:
								part.Style(s.TextColor(sc.Primary), s.FontWeight(s.Semibold), s.Cursor(s.CursorPointer))
								part.OnClick(func() {
									a.seek(run.At)
								})
							case run.URL != "":
								part.Style(s.TextColor(sc.Primary), s.Cursor(s.CursorPointer)).Tooltip(run.URL)
								part.OnClick(func() {
									if err := a.openURL(run.URL); err != nil {
										log.Printf("details: could not open %s: %v", run.URL, err)
									}
								})
							}
						}
					}), false).Style(s.Margin(8, 0, 0), s.TextColor(sc.OnSurfaceVariant)).Selectable()
				})
			})
		}
	})
}

func (a *app) detailsShow(details *youtube.EpisodeDetails) {
	sc := m3.Live()
	show := ui.ButtonBase().Key("details-show")
	hov := ui.NewSignal(false)
	show.Style(s.Direction(s.Horizontal), s.AlignSelf(s.Start), s.Gap(8), s.Align(s.Center), s.Padding(4, 8, 4, 4), s.Margin(0, -4), s.Radius(m3.Full), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			return m3.Layer(sc.SurfaceContainerLow(), sc.OnSurface(), hoverOpacity(hov.Get() || show.FocusVisible()))
		})).Label(details.Show)
	show.OnHover(func(in bool) { hov.Set(in) })
	show.Children(func() {
		if details.ShowThumbnail != "" {
			a.art(details.ShowThumbnail, 48, 24, m3.Full)
		}
		m3.Text(m3.TitleSmall, details.Show).Style(s.TextColor(sc.OnSurface), s.SingleLine(true))
	})
	show.OnClick(a.on(func() {
		if details.ShowID != "" {
			a.openTarget(youtube.Target{Kind: youtube.TargetPodcast, ID: details.ShowID}, detail{title: details.Show, art: details.ShowThumbnail})
		}
	}))
}

// setCursor moves the queue's cursor to row, and tells the rows that show it.
func (np *nowPlayingState) setCursor(row int) {
	np.queueSelectionCursor = row
	np.queueCursorRev.Set(np.queueCursorRev.Peek() + 1)
}
