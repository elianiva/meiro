package main

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

const rowActionGap float32 = 9

const rowEdgeGap float32 = 4

const queueList = "queue"

type songOptions struct {
	number      int
	list        string
	position    int
	track       int
	inset       bool
	directQueue bool
	source      string
	compact     bool
	calls       rowCalls
	callsSet    bool
	rowKey      string
	row         int
	// live gives the track and queue of a page's row as they are when it is
	// used, for a row a sort moves without making it anew.
	live func() (int, []youtube.MusicItem)
	// place gives the place of a queue row in the queue and the list as it is
	// when used, for a row that stays as others come and go around it.
	place func() (position, row int)
}

type rowCalls struct {
	key        string
	menu       string
	menuLabel  string
	queue      string
	queueLabel string
}

func newRowCalls(item youtube.MusicItem, key, list string) rowCalls {
	calls := rowCalls{
		key:       key,
		menu:      key + "-menu",
		menuLabel: "More options for " + item.Title,
	}
	if list == queueList {
		calls.queue = key + "-remove"
		calls.queueLabel = "Remove " + item.Title + " from queue"
	}
	return calls
}

type queueCallKey struct {
	videoID, title string
	position       int
	row            int
}

type queueRowView struct {
	calls  rowCalls
	rowKey string
}

const queueViewsKept = 64

func (a *app) queueRowCalls(item youtube.MusicItem, o songOptions, row int) (rowCalls, string) {
	key := queueCallKey{item.VideoID, item.Title, o.position, row}
	if view, ok := a.nowPlaying.queueViews[key]; ok {
		return view.calls, view.rowKey
	}
	if len(a.nowPlaying.queueViews) >= queueViewsKept {
		clear(a.nowPlaying.queueViews)
	}
	if a.nowPlaying.queueViews == nil {
		a.nowPlaying.queueViews = make(map[queueCallKey]queueRowView, 32)
	}
	view := queueRowView{calls: newRowCalls(item, songKey(item, o), o.list), rowKey: queueRowKey(&a.queue, row)}
	a.nowPlaying.queueViews[key] = view
	return view.calls, view.rowKey
}

func songKey(item youtube.MusicItem, o songOptions) string {
	return itemKey("song", item) + "\x00" + strconv.Itoa(o.number) + "\x00" + o.list + "#" + strconv.Itoa(o.position)
}

func (a *app) playingRow(item youtube.MusicItem, o songOptions) bool {
	if !item.IsTrack() {
		return false
	}
	if o.list == queueList {
		return o.position == a.queue.playing.Get()
	}
	return item.VideoID == a.current.Get().VideoID
}

func (a *app) songRow(item youtube.MusicItem, queue []youtube.MusicItem, o songOptions) {
	c := ui.Current()
	sc := m3.Live()
	isSong := item.IsTrack()
	rowKey := o.rowKey
	if o.list == queueList && rowKey == "" {
		rowKey = queueRowKey(&a.queue, o.row)
	}
	calls := o.calls
	if !o.callsSet {
		calls = newRowCalls(item, songKey(item, o), o.list)
	}
	key := calls.key
	// What changes while the row stays: it is bound, not remade.
	now := func() songOptions {
		cur := o
		if o.place != nil {
			cur.position, cur.row = o.place()
		}
		return cur
	}
	playing := ui.NewMemo(func() bool { return a.playingRow(item, now()) })
	loading := derive(func() bool { return a.engine.Get().loading })
	blocked := ui.NewMemo(func() bool { a.blockedVersion.Get(); return o.list != queueList && a.artistBlocks(item) })
	downloaded := derive(func() bool { return isSong && o.list != queueList && a.isDownloaded(item.VideoID) }, a.t.downloads)
	playingQueueRow := ui.NewMemo(func() bool { return o.list == queueList && now().position == a.queue.playing.Get() })
	selected := func() bool {
		sel := a.nowPlaying.queueSelection
		return o.list == queueList && sel != nil && sel.Has(rowKey)
	}
	queueCursor := func() bool {
		if o.list != queueList {
			return false
		}
		a.nowPlaying.cursorMoved().Get()
		list := a.nowPlaying.queueList
		return list != nil && list.Focused() && a.nowPlaying.queueSelectionCursor == now().row
	}
	pointerIn := ui.NewSignal(false)
	pressed := ui.NewSignal(false)
	menuOpened := a.menuOpen(key)
	// The row stays as hovered as it was while its menu is open, as the
	// pointer leaves for the menu.
	heldHover := ui.NewSignal(false)
	buttonIn := ui.NewSignal(false)
	heldButton := ui.NewSignal(false)
	ui.Watch(menuOpened.Get, func(open, _ bool) {
		heldHover.Set(open && pointerIn.Peek())
		heldButton.Set(open && buttonIn.Peek())
	})
	// The pointer going onto the menu ends the hold: the row is hovered no more.
	ui.Watch(a.menu.entered.Get, func(in, _ bool) {
		if in && menuOpened.Peek() {
			heldHover.Set(false)
			heldButton.Set(false)
		}
	})
	hov := func() bool { return pointerIn.Get() || heldHover.Get() && menuOpened.Get() }

	radius := ui.Untrack(func() float32 { return c.Theme().Radius })
	height, artSize, padding, gap, iconSize := float32(rowHeight), float32(48), float32(8), float32(12), float32(24)
	titleRole, subtitleRole := m3.BodyLarge, m3.BodyMedium
	artPixels := 128
	described := o.inset && item.Description != ""
	switch {
	case o.compact:
		height, artSize, padding, gap, iconSize, artPixels = 44, 32, 4, 8, 20, 96
		titleRole, subtitleRole = m3.TitleSmall, m3.BodySmall
	case described:
		height, artSize, gap, artPixels = 120, 96, 16, 256
	}
	titleColour := func() s.Color {
		switch {
		case playing.Get():
			return sc.OnSecondaryContainer()
		case selected():
			return sc.OnPrimary()
		case blocked.Get():
			return sc.OnSurface().Alpha(0.38)
		}
		return sc.OnSurface()
	}
	subColour := func() s.Color {
		switch {
		case playing.Get():
			return sc.OnSecondaryContainer().Alpha(0.8)
		case selected():
			return sc.OnPrimary().Alpha(0.8)
		case blocked.Get():
			return sc.OnSurfaceVariant().Alpha(0.38)
		}
		return sc.OnSurfaceVariant()
	}
	// slot is what the number or the artwork shows: the loading ring, the
	// equalizer, the play glyph on hover, or nothing special.
	const (
		slotPlain = iota
		slotLoading
		slotPlaying
		slotPlay
	)
	slot := func() int {
		switch {
		case playing.Get() && loading.Get():
			return slotLoading
		case playing.Get():
			return slotPlaying
		case hov() && isSong:
			return slotPlay
		}
		return slotPlain
	}

	row := ui.Row().Key(key)
	row.Style(s.Height(height), s.Shrink(0), s.Padding(padding, 8), s.Gap(rowEdgeGap), s.Align(s.Center), s.Radius(radius), s.Overflow(s.Clip),
		s.Background(func() s.Color {
			container := s.Transparent
			switch {
			case playing.Get():
				container = sc.SecondaryContainer()
			case o.list == queueList && hov() && !selected():
				// The list of the queue gave a hovered row its own hover fill
				// under this layer.
				container = m3.Layer(sc.SurfaceContainerHigh(), sc.OnSurface(), m3.StateHover)
			}
			return m3.StateFill(container, sc.OnSurface(), hov() && !playing.Get(), pressed.Get(), false)
		}))
	if o.inset {
		row.Style(s.Margin(0, pageGutter-8))
	}
	row.OnHover(func(in bool) { pointerIn.Set(in) })

	buttons := isSong && !o.compact
	var sw *swiper
	if buttons {
		sw = newSwiper()
	}
	var main, menuButton ui.Element
	var menuContainer struct{ on bool }
	var actions ui.Element
	menuShown := func() bool {
		focused := main.FocusVisible() || menuButton != (ui.Element{}) && menuButton.FocusVisible()
		return hov() || focused || menuOpened.Get()
	}
	rightAlignedLength := item.Duration != ""
	var swipePointer func(ui.PointerEvent)
	var click func()
	row.Children(func() {
		main = ui.ButtonBase().Key(key).FocusRing(false)
		main.Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(height-2*padding), s.Gap(gap), s.Align(s.Center),
			s.Radius(radius), s.Cursor(s.CursorPointer), s.Background(s.Transparent)).Label(item.Title)
		main.OnPress(func(down bool) { pressed.Set(down) })

		// The focus ring: drawn over the row while the keyboard focus is on the
		// song, or the queue's cursor is on a selected row.
		ring := struct {
			on    bool
			color s.Color
		}{}
		ui.Effect(func() {
			ring.on = main.FocusVisible() || queueCursor() && selected()
			ring.color = sc.Primary()
			if selected() && !playing.Get() {
				ring.color = sc.OnPrimary()
			}
			row.Repaint()
		})
		// The more-options button's container: a selected row's.
		ui.Effect(func() {
			isPlaying := playing.Get()
			menuContainer.on = selected() && !isPlaying
			if menuButton != (ui.Element{}) {
				menuButton.Repaint()
			}
		})
		row.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if ring.on {
				p.Border(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, ring.color, 2, radius)
			}
		})

		main.Children(func() {
			if o.number > 0 {
				ui.Row().Style(s.Width(artSize), s.Height(artSize), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.DynamicOn(slot, func(k int) {
						switch k {
						case slotLoading:
							m3.LoadingIndicatorLive(iconSize, sc.Primary)
						case slotPlaying:
							a.equalizer(sc.Primary)
						case slotPlay:
							ui.Icon(m3.IconPlay).Style(s.FontSize(iconSize), s.TextColor(sc.OnSurface))
						default:
							m3.Text(m3.BodyLarge, strconv.Itoa(o.number)).Style(s.TextColor(sc.OnSurfaceVariant))
						}
					})
				})
			} else {
				a.art(item.Thumbnail, artPixels, artSize, artRadius(item, m3.Medium), func() {
					if isSong {
						ui.Show(func() bool { return playing.Get() || hov() }, func() {
							ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Attach(s.AnchorTopLeft, s.AnchorTopLeft), s.Radius(artRadius(item, m3.Medium)), s.Align(s.Center), s.Justify(s.Center), s.Background(m3.Alpha(sc.Scrim, 0.45))).Children(func() {
								ui.DynamicOn(slot, func(k int) {
									switch k {
									case slotLoading:
										m3.LoadingIndicatorIn(iconSize, s.RGB(255, 255, 255))
									case slotPlaying:
										a.equalizer(m3.Const(s.RGB(255, 255, 255)))
									default:
										ui.Icon(m3.IconPlay).Style(s.FontSize(iconSize), s.TextColor(s.RGB(255, 255, 255)))
									}
								})
							})
						})
					}
					if item.IsVideo() {
						m3.VideoBadge(artSize)
					}
				})
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
				m3.Text(titleRole, item.Title).Style(s.SingleLine(true), s.TextColor(titleColour), s.Dynamic(func() s.Attr {
					if playing.Get() {
						return s.FontWeight(600)
					}
					return s.Attr{}
				}))
				if described {
					m3.Text(m3.BodyMedium, item.Description).Style(s.MaxLines(2), s.TextColor(subColour), s.Padding(2, 0))
				}
				if item.Subtitle != "" {
					m3.Text(subtitleRole, item.Subtitle).Style(s.SingleLine(true), s.TextColor(subColour))
				}
			})
			ui.Show(downloaded, func() {
				ui.Icon(m3.IconDownloadDone).Style(s.FontSize(18), s.TextColor(subColour)).Label("Downloaded")
			})
			duration := func() {
				m3.Text(m3.BodyMedium, item.Duration).Style(s.SingleLine(true), s.TextColor(subColour), s.Shrink(0), s.FontFeatures("tnum"),
					s.Opacity(func() float32 {
						if rightAlignedLength && menuShown() {
							return 0
						}
						return 1
					}))
			}
			rowActions := func() {
				if !buttons {
					return
				}
				actions = ui.Row().Style(s.NoShrink(true), s.Gap(-5), s.Opacity(func() float32 {
					if sw.shifted() {
						return 0
					}
					return 1
				})).PassThrough(sw.shifted).Hidden(playingQueueRow).Children(func() {
					if o.list != queueList {
						ui.Row().Style(s.Width(40), s.NoShrink(true)).Children(func() {
							ui.Show(hov, func() {
								a.playNextRowButton(calls, item).OnClick(a.on(func() { a.enqueue(item, true) }))
							})
						})
					}
					ui.Row().Style(s.Width(40), s.NoShrink(true)).Children(func() {
						ui.Show(hov, func() {
							a.queueRowButton(calls, o.list == queueList, item).OnClick(a.on(func() { a.queueRowAction(item, now()) }))
						})
					})
				})
			}
			switch {
			case rightAlignedLength:
				ui.Row().Style(s.NoShrink(true), s.Gap(rowActionGap), s.Align(s.Center)).Children(func() {
					rowActions()
					ui.Row().Style(s.NoShrink(true), s.MinWidth(40), s.Justify(s.End), s.Align(s.Center)).Children(duration)
				})
			case item.Duration != "" || buttons:
				ui.Row().Style(s.NoShrink(true), s.Gap(rowActionGap), s.Align(s.Center)).Children(func() {
					rowActions()
					if item.Duration != "" {
						duration()
					}
				})
			case !isSong:
				ui.Icon(m3.IconChevronRight).Style(s.FontSize(24), s.TextColor(sc.OnSurfaceVariant))
			}
			if o.list == queueList && buttons {
				// The swipe's overlay takes a press only while a swipe is
				// allowed (Shift), and not over the row's buttons, which take
				// their own.
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Attach(s.AnchorTopLeft, s.AnchorTopLeft)).
					HitTest(func(x, y float32, _ ui.Rect) bool {
						if a.swipeMods != 0 && c.Modifiers()&a.swipeMods == 0 || playingQueueRow.Peek() {
							return false
						}
						b := actions.Bounds()
						return !(x >= b.X && x < b.X+b.W && y >= b.Y && y < b.Y+b.H)
					}).
					OnPress(func(down bool) { pressed.Set(down) }).
					OnPointer(func(ev ui.PointerEvent) { swipePointer(ev) }).
					OnClick(func() { click() })
			}
		})

		menuButton = m3.IconButton(m3.IconButtonSpec{
			Icon: m3.IconMore, Label: calls.menuLabel, Key: calls.menu,
			Size:    m3.Small40,
			OnClick: a.on(func() { a.menu.show(key, false, 0, 0) }),
		})
		// Under the button's own look, so it follows the selection.
		menuButton.OnHover(func(in bool) { buttonIn.Set(in) })
		ui.Effect(func() {
			heldButton.Get()
			menuOpened.Get()
			sc.Surface() // the theme
			menuButton.Repaint()
		})
		menuButton.Draw(func(p *ui.Painter, r ui.Rect) {
			const side = 40
			shape := ui.Rect{X: r.X + (r.W-side)/2, Y: r.Y + (r.H-side)/2, W: side, H: side}
			container := s.Transparent
			if menuContainer.on {
				container = ui.Untrack(sc.SurfaceContainerHighest)
				p.Fill(shape, container, side/2)
			}
			// The button stays hovered while its menu is open.
			if heldButton.Peek() && menuOpened.Peek() && !buttonIn.Peek() {
				p.Fill(shape, m3.StateFill(container, ui.Untrack(sc.OnSurfaceVariant), true, false, false), side/2)
			}
		})
		if rightAlignedLength {
			menuButton.Style(s.Attach(s.AnchorRight, s.AnchorRight), s.Right(4))
		}
		menuButton.Style(s.Opacity(func() float32 {
			if menuShown() && !sw.shifted() {
				return 1
			}
			return 0
		})).PassThrough(func() bool { return !menuShown() || sw.shifted() })

		menuPointer := a.menuPointer(row, key)
		menuButton.OnPointer(menuPointer)
		a.menuShortcut(main, key)
		if buttons {
			swipePointer = a.swipeRow(row, main, sw, swipeRowOptions{key: key, remove: o.list == queueList, padding: 8, radius: radius}, func() { a.queueRowAction(item, now()) })
		}
		// A list that reorders its rows starts a drag only from a press that no
		// OnPointer on the way takes, so a queue row keeps its pointer handlers
		// off main: the menu opens as a right click is released, and the swipe lives on an
		// overlay that takes a press only while a swipe is allowed (Shift).
		swipeOverlay := o.list == queueList && swipePointer != nil
		if swipeOverlay {
			row.ObserveInput(func(ev ui.InputEvent) {
				if ev.Kind == ui.InputPointerUp && ev.Button == 1 && !ev.Canceled {
					a.menu.show(key, true, ev.X, ev.Y)
					a.sync()
				}
			})
		} else {
			main.OnPointer(func(ev ui.PointerEvent) {
				menuPointer(ev)
				if swipePointer != nil && !playingQueueRow.Peek() {
					swipePointer(ev)
				}
			})
		}
		click = a.on(func() {
			if sw != nil && sw.dragged {
				return
			}
			if o.list == queueList {
				mods := c.Modifiers()
				if mods&(ui.Cmd|ui.Shift) != 0 {
					a.selectQueueRow(now().position, mods)
					return
				}
				a.clearQueueSelection()
				if playing.Peek() {
					a.togglePlay()
					return
				}
				a.start(a.queue.moveTo(now().position))
				return
			}
			track, queue := o.track, queue
			if o.live != nil {
				track, queue = o.live()
			}
			switch {
			case o.directQueue && item.IsTrack():
				index := track
				if index < 0 {
					index = indexOf(queue, item.VideoID)
				}
				a.playFrom(item, queue, max(index, 0), youtube.UpNextOptions{}, o.source)
			case track >= 0:
				a.activateAt(item, queue, track)
			default:
				a.activate(item, queue)
			}
		})
		main.OnClick(click)
		ui.Show(menuOpened, func() {
			pointer, has := a.menu.pointerAnchor(key)
			anchor := a.menu.anchor(menuButton, pointer, has)
			if isSong {
				a.songMenu(anchor, key, item, now())
			} else {
				a.cardMenu(anchor, key, item, queue)
			}
		})
	})
}

// equalizer is the bars of a playing row: still while paused, moving while
// playing, made again as that changes.
func (a *app) equalizer(color m3.Source) {
	ui.DynamicOn(func() bool { return a.engine.Get().playing }, func(playing bool) {
		m3.Equalizer(18, playing, color)
	})
}

func (a *app) queueRowAction(item youtube.MusicItem, o songOptions) {
	if o.list == queueList {
		a.removeFromQueue(o.position)
		return
	}
	a.enqueue(item, false)
}

func (a *app) playNextRowButton(calls rowCalls, item youtube.MusicItem) ui.Element {
	return m3.IconButton(m3.IconButtonSpec{
		Icon: m3.IconNext, Label: "Play " + item.Title + " next", Key: calls.key + "-play-next",
		Size: m3.Small40,
	})
}

func (a *app) queueRowButton(calls rowCalls, remove bool, item youtube.MusicItem) ui.Element {
	if remove {
		return m3.IconButton(m3.IconButtonSpec{
			Icon: m3.IconClose, Label: calls.queueLabel, Key: calls.queue, Size: m3.Small40,
		})
	}
	label, queueKey := calls.queueLabel, calls.queue
	if queueKey == "" {
		label, queueKey = "Add "+item.Title+" to queue", calls.key+"-queue"
	}
	return m3.IconButton(m3.IconButtonSpec{
		Icon: m3.IconQueue, Label: label, Key: queueKey, Size: m3.Small40,
	})
}
