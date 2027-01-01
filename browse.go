package main

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

const (
	cardWidth     = 160
	cardArt       = cardWidth
	cardGap       = 4
	shelfGap      = 8
	columnWidth   = 392
	minTopColumn  = 340
	speedDialTile = 160
	speedDialRows = 2
	speedDialGap  = 12
	rowHeight     = 64
)

// searchPrefetchRows is how many rows before the last start loading the next
// page of search results.
const searchPrefetchRows = 6

// rowGlide is how rows move to their places when others around them come, go
// or change order, as when a song leaves the queue or a playlist is sorted.
var rowGlide = ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut}

// pageRow is a row of the page list with what the list needs to know about
// its neighbours: the key it is told apart by, and whether a heading is
// followed by a shelf, or is the first row.
type pageRow struct {
	row
	k     string
	paged bool
	first bool
	// number is the number a track row shows. What of a track row changes as a
	// sort or an edit moves it (its place, its place in the queue, the queue)
	// is not in the item, else the list would make the row anew rather than
	// glide it; the row reads it from the page's current rows when it needs it.
	number int
	// song is the track the row shows, so that a change of it (a like) makes
	// the row anew. It points into the tracks made with the rows, which
	// nothing writes to.
	song *youtube.MusicItem
}

// gridCard is a card of a line of the grid. The empty array of funcs, which ==
// cannot compare, has ui.For compare what the item points to rather than the
// pointers, so a card read again and found the same stays as it is.
type gridCard struct {
	item youtube.MusicItem
	view cardView
	_    [0]func()
}

// pageList is the page of a route without a view of its own: the rows of
// the feed in one virtual list. It is made once per visit of the page; the
// rows are kept in a signal that the topics of what they show wake.
func (a *app) pageList() {
	p := a.page.Peek()
	r, _ := a.route()
	cols := ui.NewMemo(func() int { return a.gridColumnsAt(r, a.listWidth.Get()) })
	// shown and playable are the page's as of the last build, and live is the
	// place in shown of each track row.
	var shown []row
	var playable []youtube.MusicItem
	var live map[string]int
	built := 0
	build := func() []pageRow {
		rows := p.rows
		shown, playable, built = rows, p.playable, p.built
		live = make(map[string]int, len(rows))
		out := make([]pageRow, len(rows))
		// A song keeps its key as a sort or an edit moves it, so the list can
		// glide its row; the same song twice is told apart by which time it
		// comes.
		seen := make(map[string]int, len(rows))
		for i := range rows {
			row := &rows[i]
			pr := pageRow{row: *row, first: i == 0}
			if row.glide == "" {
				pr.k = row.key()
			} else {
				pr.k = row.glide + "#" + strconv.Itoa(seen[row.glide])
				seen[row.glide]++
			}
			pr.paged = i+1 < len(rows) && (rows[i+1].kind == rowCards || rows[i+1].kind == rowColumns || rows[i+1].kind == rowSpeedDial)
			if row.kind == rowSpeedDial {
				// Rebuild the shelf when a refresh changes how many tiles it holds.
				pr.k += ":" + strconv.Itoa(len(row.items))
			}
			if row.kind == rowTrack {
				live[pr.k] = i
				pr.number = row.number()
				queue := row.queue
				if queue == nil {
					queue = playable
				}
				pr.song = row.trackItem(queue)
				pr.position, pr.track, pr.queue = 0, noTrack, nil
				pr.numbered = false
			}
			if row.kind == rowGrid {
				// The line follows its cards itself, so that one more on it
				// leaves the others as they are.
				live[pr.k] = i
				pr.items, pr.cards, pr.queue, pr.paged = nil, nil, nil, false
			}
			out[i] = pr
		}
		return out
	}
	rows := ui.NewSignalFunc(ui.Untrack(func() []pageRow { a.syncRows(); return build() }), nil)
	ui.Watch(func() uint64 {
		return a.pageRev() + a.t.library.Get() + a.blockedVersion.Get() + a.historyStamp() + a.t.downloads.Get() + a.t.search.Get() +
			a.t.settings.Get() + uint64(cols.Get())
	}, func(_, _ uint64) {
		// Most of what wakes this leaves the rows as they are.
		if a.syncRows(); p.built != built {
			rows.Set(build())
		}
	})

	// The pull is on a box around the list: a List that has an OnScroll of
	// its own does not scroll when the handler leaves the scroll.
	var list *ui.ListElement[pageRow, string]
	ui.Column().Style(s.Grow(1), s.MinHeight(0)).OnScroll(a.pullScroll).Children(func() {
		list = ui.List(rows, func(r pageRow) string { return r.k }, func(r pageRow, _ ui.ListRow) {
			a.rowView(r, func() []youtube.MusicItem { return playable }, func(k string) row {
				if i, ok := live[k]; ok {
					return shown[i]
				}
				return row{track: noTrack}
			}, func() { rows.Get() })
		}).MoveAnimation(rowGlide).
			Header(func(r pageRow) bool { return r.shelf == "playlist-sort-header" }).
			RowLabel(func(r pageRow) string { return r.title }).
			Style(s.Grow(1), s.PaddingBottom(a.clearanceFor()))
		list.TrackScroll(p.scroll)
		if r.id == routeHome {
			list.IgnoreInput(a.homeSettling.Get)
		}
	})

	if r.id == routeHome {
		a.watchHome(p)
	}
	size := list.Size()
	ui.Watch(func() float32 { return size.Get().Width }, func(w, _ float32) { a.listWidth.Set(w) })
	if r.isDetail() {
		// The top bar shows the compact header once the first row, the hero,
		// has scrolled out of view. The scroll's place is written as the list
		// lays out, which is also when the rows in view change.
		ui.Watch(func() bool {
			p.scroll.Y()
			p.scroll.MaxY()
			first, _ := list.Visible()
			return first > 0
		}, func(on, _ bool) { a.detailCompact.Set(on) })
	}
	if r.id == routeSearch {
		// Search loads its next page when the results come within a few rows
		// of the end, or all fit in view, so the list is rarely seen stopping.
		more := func() {
			if ps := a.pageState(); ps.more != "" && ps.moreErr == "" {
				a.on(a.loadMore)()
			}
		}
		list.NearEnd(searchPrefetchRows).EndReached(func(int) { more() })
		// Rows landing over the loading row still fit, so "fits" alone does not
		// change and would never ask for the next page. The rows and the token
		// for the next page start a check instead. It waits a turn of the
		// window, so it reads the layout of the rows that landed: until then
		// the list has not been laid out with them and still says that they fit.
		// The check runs on the frame clock, two frames on: a frame loop runs
		// before its frame lays out, so the second one reads the layout of a
		// frame that had the rows. A goroutine's answer could come before it.
		settled := ui.NewSignal(0)
		waited := 0
		settle := ui.OnFrame(func(ui.Frame) bool {
			if waited++; waited < 2 {
				return true
			}
			waited = 0
			settled.Set(settled.Peek() + 1)
			return false
		})
		type landing struct {
			rows int
			more string
		}
		ui.Watch(func() landing { return landing{len(rows.Get()), a.search.more} }, func(_, _ landing) {
			waited = 0
			settle.Start()
		})
		type fit struct {
			fits    bool
			settled int
		}
		ui.Watch(func() fit {
			n := len(rows.Get())
			_, last := list.Visible()
			return fit{p.scroll.MaxY() <= 0 && n > 0 && last >= n-1, settled.Get()}
		}, func(f, _ fit) {
			if f.fits && !p.feed.loading {
				more()
			}
		})
	}
}

// rowView shows a row of the page. current is the row of a key as the page has
// it now; a binding calls follow to run again as the rows change.
func (a *app) rowView(r pageRow, playable func() []youtube.MusicItem, current func(k string) row, follow func()) {
	switch r.kind {
	case rowHero:
		a.hero()
	case rowTopResult:
		if len(r.items) > 0 {
			a.topResult(r.items[0])
		}
	case rowHeading:
		if r.shelf == "playlist-sort-header" {
			sc := m3.Live()
			ui.Row().Style(s.Padding(8, pageGutter-8, 8, pageGutter), s.Gap(12), s.Align(s.Center), s.Background(sc.Surface)).Children(func() {
				m3.EmphasizedText(m3.TitleLarge, r.title).Style(s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.TextColor(sc.OnSurface))
				a.playlistSearch()
				a.playlistSort()
			})
		} else {
			a.sectionHeading(r.row, r.paged, r.first)
		}
	case rowCards:
		a.cardShelf(r.row)
	case rowColumns:
		a.columnShelf(r.row)
	case rowSpeedDial:
		a.speedDialShelf(r.row)
	case rowGrid:
		a.cardGrid(func() row { return current(r.k) }, follow)
	case rowTrack:
		// The row as the page has it now: a sort moves a song's row without
		// making it anew.
		now := func() (row, []youtube.MusicItem) {
			cur := current(r.k)
			if cur.queue != nil {
				return cur, cur.queue
			}
			return cur, playable()
		}
		cur, queue := now()
		if item := cur.trackItem(queue); item != nil {
			a.songRow(*item, queue, songOptions{
				number: r.number, list: r.shelf, position: cur.position, track: cur.track, inset: true,
				live: func() (int, []youtube.MusicItem) {
					cur, queue := now()
					return cur.track, queue
				},
			})
		}
	case rowSimilar:
		sc := m3.Live()
		ui.Column().Style(s.Padding(24, pageGutter, 4, pageGutter)).Children(func() {
			ui.Box().Style(s.Height(1), s.Background(sc.OutlineVariant))
		})
		a.sectionHeading(r.row, false, false)
	case rowMore:
		ui.Row().Style(s.Justify(s.Center), s.Padding(16)).Children(func() {
			m3.Button(m3.ButtonSpec{Label: r.title, Kind: m3.Tonal, Size: m3.Medium56, Key: "more", OnClick: a.on(func() {
				if r.shelf == "similar" {
					a.moreSimilar()
					return
				}
				a.loadMore()
			})})
		})
	case rowLoading:
		ui.Row().Style(s.Height(360), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			m3.LoadingIndicator(72, true)
		})
	case rowStreaming:
		ui.Row().Style(s.Height(96), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			m3.LoadingIndicator(40, true)
		})
	case rowError:
		if r.offline {
			a.message(m3.IconError, "You are offline", "Check your connection, then retry.", "Retry", a.on(a.retry))
		} else {
			a.message(m3.IconError, "Could not load this page", firstLine(r.title), "Retry", a.on(a.retry))
		}
	case rowSignIn:
		a.signInMessage()
	case rowEmpty:
		if r.shelf == localShelf {
			a.message(m3.IconMusicNote, r.title, r.body, "Search", a.on(func() { a.navigate(routeSearch) }))
			return
		}
		a.message(m3.IconMusicNote, r.title, r.body, "Retry", a.on(a.retry))
	}
}

func (a *app) carousel(key string) *m3.CarouselState {
	return a.carousels.GetOrPut(key, func() *m3.CarouselState { return &m3.CarouselState{} })
}

func (a *app) sectionHeading(r row, paged, first bool) {
	sc := m3.Live()
	top := float32(28)
	if first {
		top = 4
	}
	ui.Row().Style(s.Padding(top, pageGutter-8, 8, pageGutter), s.Gap(8), s.Align(s.Center)).Children(func() {
		m3.EmphasizedText(m3.TitleLarge, r.title).Style(s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.TextColor(sc.OnSurface))
		if !paged {
			return
		}
		if r.playAll && len(r.queue) > 0 {
			m3.Button(m3.ButtonSpec{Label: "Play all", Kind: m3.Outlined, Size: m3.Small40, Key: r.shelf + "-play-all", OnClick: a.on(func() { a.playShelf(r) })})
		}
		st := a.carousel(r.shelf)
		for _, step := range []struct {
			dir   int
			icon  *ui.SVG
			label string
		}{{-1, m3.IconChevronLeft, "Earlier"}, {1, m3.IconChevronRight, "Later"}} {
			// The button looks disabled while the shelf cannot page that way.
			region(a, "a shelf's page button", func() bool {
				return st.CanPage(step.dir)
			}, func(can bool) {
				m3.IconButton(m3.IconButtonSpec{
					Icon: step.icon, Label: step.label, Kind: m3.TonalIcon,
					Disabled: !can, Key: r.shelf + step.label,
					OnClick: func() { st.Page(step.dir) },
				})
			})
		}
	})
}

// shelfItems makes the items of a carousel that are in view, and a spacer for
// those out of it on each side, as the shelf scrolls. width is how wide an
// item is, item builds item i.
func (a *app) shelfItems(st *m3.CarouselState, count int, width func() float32, item func(i int)) {
	const gap = shelfGap
	rng := ui.NewMemo(func() [2]int {
		first, last := st.VisibleRange(count, width(), gap, pageGutter-8)
		return [2]int{first, last}
	})
	indexes := ui.NewMemoFunc(func() []int {
		r := rng.Get()
		out := make([]int, 0, r[1]-r[0])
		for i := r[0]; i < r[1]; i++ {
			out = append(out, i)
		}
		return out
	}, slices.Equal[[]int])
	lead := func() float32 { return float32(rng.Get()[0])*(width()+gap) - gap }
	trail := func() float32 { return float32(count-rng.Get()[1])*(width()+gap) - gap }
	ui.Show(func() bool { return lead() > 0 }, func() {
		ui.Box().Style(s.Width(lead), s.NoShrink(true))
	})
	ui.For(indexes, func(i int) int { return i }, item)
	ui.Show(func() bool { return trail() > 0 }, func() {
		ui.Box().Style(s.Width(trail), s.NoShrink(true))
	})
}

func (a *app) cardShelf(r row) {
	st := a.carousel(r.shelf)
	ui.Column().Children(func() {
		m3.Carousel(st, r.shelf, shelfGap, pageGutter-8, func() {
			a.shelfItems(st, len(r.items), func() float32 { return cardWidth }, func(i int) {
				a.card(r.items[i], r.cards[i], func() []youtube.MusicItem { return r.queue })
			})
		})
	})
}

func (a *app) speedDialShelf(r row) {
	st := a.carousel(r.shelf)
	groups := (len(r.items) + speedDialRows - 1) / speedDialRows
	ui.Column().Children(func() {
		m3.Carousel(st, r.shelf, speedDialGap, pageGutter-8, func() {
			a.shelfItems(st, groups, func() float32 { return speedDialTile }, func(g int) {
				start := g * speedDialRows
				end := min(start+speedDialRows, len(r.items))
				ui.Column().Key(start).Style(s.Width(speedDialTile), s.Gap(speedDialGap), s.NoShrink(true)).Children(func() {
					for i := start; i < end; i++ {
						a.speedDialCard(r.items[i], r.cards[i], r.queue)
					}
				})
			})
		})
	})
}

func (a *app) gridColumns(r *route) int { return a.gridColumnsAt(r, a.listWidth.Peek()) }

func (a *app) gridColumnsAt(r *route, width float32) int {
	if !r.grid {
		return 0
	}
	return gridColumnCount(width)
}

func gridColumnCount(width float32) int {
	if width <= 0 {
		width = 1000
	}
	return max(1, int((gridInner(width)+cardGap)/(cardWidth+cardGap)))
}

func gridInner(width float32) float32 {
	return width - 2*(pageGutter-8)
}

func gridGap(width float32, columns int) float32 {
	if columns < 2 {
		return cardGap
	}
	return max(cardGap, (gridInner(width)-float32(columns)*cardWidth)/float32(columns-1))
}

func (a *app) cardGrid(line func() row, follow func()) {
	gap := func() float32 {
		width := a.listWidth.Get()
		if width <= 0 {
			width = 1000
		}
		return gridGap(width, gridColumnCount(width))
	}
	ui.Row().Style(s.Gap(gap), s.Align(s.Start), s.Padding(0, pageGutter-8, cardGap)).Children(func() {
		ui.For(func() []gridCard {
			follow()
			r := line()
			cards := make([]gridCard, len(r.items))
			for i, item := range r.items {
				cards[i] = gridCard{item: item, view: r.cards[i]}
			}
			return cards
		}, func(c gridCard) string { return c.view.key }, func(c gridCard) {
			a.card(c.item, c.view, func() []youtube.MusicItem { return line().queue })
		})
	})
}

func (a *app) columnShelf(r row) {
	st := a.carousel(r.shelf)
	width := func() float32 { return a.columnShelfWidth(r) }
	groups := (len(r.items) + 3) / 4
	ui.Column().Children(func() {
		m3.Carousel(st, r.shelf, shelfGap, pageGutter-8, func() {
			a.shelfItems(st, groups, width, func(g int) {
				start := g * 4
				group := r.items[start:min(start+4, len(r.items))]
				ui.Column().Key(start).Style(s.Width(width), s.NoShrink(true)).Children(func() {
					for i, item := range group {
						a.songRow(item, r.queue, songOptions{list: r.shelf, position: start + i})
					}
				})
			})
		})
	})
}

func (a *app) columnShelfWidth(r row) float32 {
	width := a.listWidth.Get()
	if !r.playAll || width <= 0 {
		return columnWidth
	}
	inner := width - 2*(pageGutter-8)
	if inner < 3*minTopColumn+2*shelfGap {
		return columnWidth
	}
	return min(columnWidth, (inner-2*shelfGap)/3)
}

func itemKey(prefix string, item youtube.MusicItem) string {
	target := item.Target()
	id := target.ID
	for _, other := range []string{item.ID, item.BrowseID, item.PlaylistID} {
		if id == "" {
			id = other
		}
	}
	if id == "" {
		id = string(item.Kind) + "\x00" + item.Thumbnail + "\x00" + item.Duration
	}
	return prefix + ":" + strconv.Itoa(int(target.Kind)) + string(item.Kind) + "\x00" + id
}

func cardKey(item youtube.MusicItem, list string, position int) string {
	return itemKey("card", item) + "\x00" + list + "#" + strconv.Itoa(position)
}

type cardView struct {
	key       string
	shelf     string
	menu      string
	menuLabel string
	playLabel string
	kind      youtube.TargetKind
}

func newCardView(item youtube.MusicItem, list string, position int) cardView {
	key := cardKey(item, list, position)
	label := "Play " + item.Title
	target := item.Target()
	if target.Kind == youtube.TargetArtist {
		label = "Shuffle play " + item.Title
	}
	return cardView{
		key:       key,
		shelf:     list,
		menu:      key + "-menu",
		menuLabel: "More options for " + item.Title,
		playLabel: label,
		kind:      target.Kind,
	}
}

// coverMatch pairs the cover of a card with the hero of the page it opens.
// made tells apart the covers made for the same card, so that a page made anew
// does not fly each of its covers onto itself.
type coverMatch struct {
	card string
	made int
}

// cardCover is the cover that flies between its card and the page it opens.
// box is where the card shows it.
type cardCover struct {
	match coverMatch
	kind  youtube.TargetKind
	id    string
	box   ui.Rect
}

// coverOf is the match of the cover being made for card on shelf: the one that
// flew into the page opened, for it to fly back, or one of its own. MyGo starts
// a flight before it puts back how far the page and the shelf were scrolled, so
// a cover flies back only where neither is scrolled.
func (a *app) coverOf(card, shelf string) coverMatch {
	if a.cover.match.card == card && a.clearOfPlayer(a.cover.box) && ui.Untrack(func() bool {
		return a.page.Peek().scroll.Y() == 0 && a.carousel(shelf).X() == 0
	}) {
		return a.cover.match
	}
	a.coversMade++
	return coverMatch{card, a.coversMade}
}

// rememberCover has the cover art fly into the page that item opens. MyGo
// paints a flying element over the whole window, the bars included, so only a
// cover that shows whole, clear of them, flies.
func (a *app) rememberCover(match coverMatch, item youtube.MusicItem, art ui.Element) {
	target := item.Target()
	if !target.Opens() || target.ID == "" {
		return
	}
	a.cover = cardCover{}
	// A card of the grid can sit between pixels, so what shows is rounded.
	box, shown := art.Bounds(), art.Shown()
	if shown.W > box.W-1 && shown.H > box.H-1 && a.clearOfPlayer(box) {
		a.cover = cardCover{match: match, kind: target.Kind, id: target.ID, box: box}
	}
}

// clearOfPlayer reports whether box is above the player bar.
func (a *app) clearOfPlayer(box ui.Rect) bool {
	return box.Y+box.H <= a.ctx.Size().Peek().Height-sheetInset-ui.Untrack(a.clearance)
}

func hoverOpacity(hovered bool) float32 {
	if hovered {
		return m3.StateHover
	}
	return 0
}

func artRadius(item youtube.MusicItem, square float32) float32 {
	if item.Target().Kind == youtube.TargetArtist {
		return m3.Full
	}
	return square
}

// artSource is the bitmap of a thumbnail, for an image to follow.
func artSource(bmp *ui.Memo[*ui.Bitmap]) func() ui.ImageSource {
	return func() ui.ImageSource { return bmp.Get() }
}

// art is a cover: the placeholder until the picture has loaded, then the
// picture, with the overlays over it.
func (a *app) art(url string, pixels int, size, radius float32, overlays ...func()) ui.Element {
	sc := m3.Live()
	bmp := a.bitmap(url, a.artPixels(pixels, size))
	box := ui.Box().Style(s.Radius(radius), s.Background(sc.SurfaceContainerHighest), s.NoShrink(true))
	if size > 0 {
		box.Style(s.Width(size), s.Height(size))
	}
	box.Children(func() {
		a.artFace(bmp.Get, size, radius)
		for _, overlay := range overlays {
			overlay()
		}
	})
	return box
}

// rowArt is the cover of a row. An album's is a sleeve with its record
// sliding out, which tells it from the songs around it.
func (a *app) rowArt(item youtube.MusicItem, pixels int, size, radius float32, overlays ...func()) {
	cover := func() { a.art(item.Thumbnail, pixels, size, artRadius(item, radius), overlays...) }
	if item.Target().Kind != youtube.TargetAlbum {
		cover()
		return
	}
	sc := m3.Live()
	record := ui.NewMemo(sc.Primary)
	groove := ui.NewMemo(sc.OnPrimary)
	sleeve := ui.Row().Style(s.Width(size*4/3), s.Height(size), s.NoShrink(true)).Children(cover)
	sleeve.Draw(func(p *ui.Painter, r ui.Rect) {
		side := size * 0.88
		disc := ui.Rect{X: r.X + r.W - side, Y: r.Y + (r.H-side)/2, W: side, H: side}
		p.Fill(disc, record.Peek(), side/2)
		for _, inset := range []float32{size / 12, size / 6} {
			p.Border(ui.Rect{X: disc.X + inset, Y: disc.Y + inset, W: side - 2*inset, H: side - 2*inset}, groove.Peek().Alpha(0.4), 1, side/2-inset)
		}
	})
	ui.Effect(func() {
		record.Get()
		groove.Get()
		sleeve.Repaint()
	})
}

func (a *app) artFace(bmp func() *ui.Bitmap, size, radius float32) {
	sc := m3.Live()
	ui.Show(func() bool { return bmp() == nil }, func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(m3.IconMusicNote).Style(s.FontSize(max(size*0.4, 18)), s.TextColor(m3.Alpha(sc.OnSurfaceVariant, 0.6)))
		})
	}, func() {
		ui.Image(func() ui.ImageSource { return bmp() }).Fit(ui.Cover).Key("art").Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(radius)).ContentTransition(ui.ContentTransition{})
	})
}

const coverGrace = 2 * time.Second

// coverState keeps the cover of what played while the next one loads, for
// a moment, so the artwork does not flash empty between tracks.
type coverState struct {
	art    *ui.Bitmap
	forURL string
	at     time.Time
	rev    *ui.Signal[int]
}

func (a *app) playerArtwork(st *coverState, url string, pixels int, size, radius float32, overlays ...func()) ui.Element {
	return a.playerArtworkFollowing(false, st, func() string { return url }, pixels, size, radius, overlays...)
}

// playerArtworkOf is playerArtwork for a cover that follows url, a function
// reading topics: the picture changes in the same element, so it fades
// into the next one rather than being made anew.
func (a *app) playerArtworkOf(st *coverState, url func() string, pixels int, size, radius float32, overlays ...func()) ui.Element {
	return a.playerArtworkFollowing(true, st, url, pixels, size, radius, overlays...)
}

// playerArtworkFollowing is playerArtworkOf where follows says that url reads
// signals; a url that does not is read once, as a Watch of it would never run
// again.
func (a *app) playerArtworkFollowing(follows bool, st *coverState, url func() string, pixels int, size, radius float32, overlays ...func()) ui.Element {
	sc := m3.Live()
	if st.rev == nil {
		st.rev = ui.NewSignal(0)
	}
	box := ui.Box().Style(s.Radius(radius), s.Background(sc.SurfaceContainerHighest), s.NoShrink(true))
	if size > 0 {
		box.Style(s.Width(size), s.Height(size))
	}
	px := a.artPixels(pixels, size)
	bmp := ui.NewMemo(func() *ui.Bitmap {
		a.t.art.Get()
		if u := url(); u != "" {
			return a.thumbs.Bitmap(u, px)
		}
		return nil
	})
	apply := func(u, _ string) {
		if u == "" {
			st.art, st.forURL = nil, ""
			if follows { // the cover is not read yet, otherwise
				st.rev.Set(st.rev.Peek() + 1)
			}
			return
		}
		if st.forURL == u {
			return
		}
		st.forURL, st.at = u, ui.Current().Now()
		if st.art != nil {
			ui.Current().After(coverGrace, func() {
				if st.forURL == u && bmp.Peek() == nil && st.art != nil {
					st.art = nil
					st.rev.Set(st.rev.Peek() + 1)
				}
			})
		}
	}
	if follows {
		ui.Watch(url, apply)
	} else {
		apply(url(), "")
	}
	current := func() *ui.Bitmap {
		st.rev.Get()
		if b := bmp.Get(); b != nil {
			st.art = b
		}
		return st.art
	}
	box.Children(func() {
		a.artFace(current, size, radius)
		for _, overlay := range overlays {
			overlay()
		}
	})
	return box
}

func (a *app) avatar(name, url string, pixels int, size float32) {
	sc := m3.Live()
	bmp := a.bitmap(url, a.artPixels(pixels, size))
	ui.Box().Style(s.Width(size), s.Height(size), s.Radius(m3.Full), s.Background(sc.PrimaryContainer), s.NoShrink(true)).Children(func() {
		ui.Show(func() bool { return bmp.Get() != nil }, func() {
			ui.Image(artSource(bmp)).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(m3.Full))
		}, func() {
			initial := "?"
			for _, r := range strings.TrimSpace(name) {
				initial = string(unicode.ToUpper(r))
				break
			}
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(initial).Style(s.FontSize(size*0.42), s.FontWeight(600), s.TextColor(sc.OnPrimaryContainer))
			})
		})
	})
}

var artSteps = [...]int{64, 96, 128, 192, 256, 320, 384, 448, 512, 640}

func (a *app) artPixels(pixels int, size float32) int {
	if a.displayScale == 0 {
		return pixels
	}
	need := int(math.Ceil(float64(size * a.displayScale * a.zoom())))
	for _, step := range artSteps {
		if step >= need {
			return min(step, pixels)
		}
	}
	return pixels
}

func (a *app) card(item youtube.MusicItem, view cardView, queue func() []youtube.MusicItem) {
	sc := m3.Live()
	kind := view.kind
	key := view.key
	card := ui.ButtonBase().Key(key)
	hov := ui.NewSignal(false)
	card.OnHover(func(in bool) { hov.Set(in) })
	opening := ui.NewMemo(func() bool { a.current.Get(); a.engine.Get(); a.pageRev(); return a.isOpening(key) })
	menuOpen := a.menuOpen(view.menu)
	shown := func() bool { return hov.Get() || card.FocusWithin() }
	hasMenu := kind != youtube.TargetNone
	card.Style(s.Direction(s.Vertical), s.Align(s.Start), s.Width(cardWidth), s.NoShrink(true), s.Padding(0, 0, 12, 0), s.Gap(10), s.Radius(m3.ExtraLarge), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			return m3.Layer(sc.Surface(), sc.OnSurface(), hoverOpacity(hov.Get() || card.FocusVisible()))
		})).Label(item.Title)
	var menuButton, art ui.Element
	cover := a.coverOf(key, view.shelf)
	card.OnClick(a.on(func() {
		if isNewPlaylist(item) {
			a.openNewPlaylist(youtube.MusicItem{})
			return
		}
		a.rememberCover(cover, item, art)
		a.activate(item, queue())
	}))
	if hasMenu {
		card.OnPointer(a.menuPointer(card, view.menu))
		a.menuShortcut(card, view.menu)
	}
	card.Children(func() {
		radius := artRadius(item, m3.ExtraLarge)
		art = a.art(item.Thumbnail, 256, cardArt, radius, func() {
			if isNewPlaylist(item) {
				ui.Box().Style(s.Width(cardArt), s.Height(cardArt), s.Radius(radius), s.Attach(s.AnchorTopLeft, s.AnchorTopLeft), s.Background(sc.SurfaceContainerHighest), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Icon(m3.IconAdd).Style(s.FontSize(max(cardArt*0.4, 18)), s.TextColor(sc.OnSurfaceVariant))
				})
				return
			}
			if item.IsVideo() {
				m3.VideoBadge(cardArt)
			}
			ui.Show(opening, func() {
				ui.Box().Style(s.Width(40), s.Height(40), s.Radius(m3.Full), s.Align(s.Center), s.Justify(s.Center), s.Background(sc.PrimaryContainer), s.Attach(
					s.AnchorBottomRight, s.AnchorBottomRight), s.Right(8), s.Bottom(8)).Children(func() {
					m3.LoadingIndicatorLive(28, sc.OnPrimaryContainer)
				})
			})
			if hasMenu {
				menuButton = m3.IconButton(m3.IconButtonSpec{
					Icon: m3.IconMore, Label: view.menuLabel, Key: view.menu,
					Container: m3.Alpha(sc.SurfaceContainerHighest, 0.85),
					OnClick:   a.on(func() { a.menu.show(view.menu, false, 0, 0) }),
				}).Style(s.Attach(s.AnchorTopRight, s.AnchorTopRight), s.Top(0), s.Right(0),
					s.Opacity(func() float32 {
						if shown() || menuOpen.Get() {
							return 1
						}
						return 0
					})).
					PassThrough(func() bool { return !shown() && !menuOpen.Get() }).Hidden(opening)
			}
			if kind == youtube.TargetTrack || kind == youtube.TargetAlbum || kind == youtube.TargetPlaylist || kind == youtube.TargetArtist {
				m3.FAB(m3.FABSpec{
					Icon: m3.IconPlay, Radius: 16, Key: "play",
					OnClick: a.on(func() { a.playCollection(item, key, kind == youtube.TargetArtist) }),
				}).
					Label(view.playLabel).
					Style(s.Attach(s.AnchorBottomRight, s.AnchorBottomRight), s.Right(12), s.Bottom(12),
						s.Opacity(func() float32 {
							if shown() {
								return 1
							}
							return 0
						})).
					PassThrough(func() bool { return !shown() }).Hidden(opening)
			}
		})
		if item.Target().Opens() {
			art.Style(ui.Animate(&ui.Transition{Animation: ui.Snappy, Match: cover, Position: true, Size: true, Colors: true, Shadow: true, Fly: true}))
		}
		ui.Column().Style(s.Width(cardWidth), s.NoShrink(true), s.Padding(0, 16, 0, 16), s.Gap(2)).Children(func() {
			m3.EmphasizedText(m3.TitleSmall, item.Title).Style(s.Width(cardWidth-32), s.SingleLine(true), s.TextColor(sc.OnSurface))
			if item.Subtitle != "" {
				m3.Text(m3.BodySmall, item.Subtitle).Style(s.Width(cardWidth-32), s.SingleLine(true), s.TextColor(sc.OnSurfaceVariant))
			}
		})
		if hasMenu {
			ui.Show(menuOpen, func() {
				a.rememberCover(cover, item, art)
				a.cardMenu(a.menu.anchor(view.menu, menuButton), view.menu, item, queue())
			})
		}
	})
}

func (a *app) speedDialCard(item youtube.MusicItem, view cardView, queue []youtube.MusicItem) {
	sc := m3.Live()
	kind := view.kind
	key := view.key
	// Every Speed dial tile is a square squircle with full-bleed artwork and
	// the title overlaid on top, matching Meiro's Expressive card language.
	radius := float32(m3.ExtraLarge)
	tile := ui.ButtonBase().Key(key)
	hov := ui.NewSignal(false)
	tile.OnHover(func(in bool) { hov.Set(in) })
	opening := ui.NewMemo(func() bool { a.current.Get(); a.engine.Get(); a.pageRev(); return a.isOpening(key) })
	menuOpen := a.menuOpen(view.menu)
	shown := func() bool { return hov.Get() || tile.FocusWithin() }
	hasMenu := kind != youtube.TargetNone
	tile.Style(s.Width(speedDialTile), s.Height(speedDialTile), s.NoShrink(true), s.Radius(radius), s.Overflow(s.Clip), s.Cursor(s.CursorPointer)).Label(item.Title)
	var menuButton, art ui.Element
	cover := a.coverOf(key, view.shelf)
	tile.OnClick(a.on(func() {
		a.rememberCover(cover, item, art)
		a.activate(item, queue)
	}))
	if hasMenu {
		tile.OnPointer(a.menuPointer(tile, view.menu))
		a.menuShortcut(tile, view.menu)
	}
	tile.Children(func() {
		art = a.art(item.Thumbnail, 320, speedDialTile, radius, func() {
			// Bottom scrim keeps the overlaid title readable over any artwork.
			ui.Box().Style(s.Width(speedDialTile), s.Height(speedDialTile), s.Radius(radius), s.Attach(s.AnchorTopLeft, s.AnchorTopLeft),
				s.Dynamic(func() s.Attr {
					return ui.GradientFill(ui.LinearGradient{From: s.Transparent, To: sc.Scrim().Alpha(0.82), Angle: 180, Start: 0.35, End: 1})
				}))
			ui.Box().Style(s.Width(speedDialTile), s.Height(speedDialTile), s.Radius(radius), s.Attach(s.AnchorTopLeft, s.AnchorTopLeft),
				s.Background(func() s.Color {
					if hov.Get() || tile.FocusVisible() {
						return sc.Scrim().Alpha(0.24)
					}
					return s.Transparent
				}))
			ui.Box().Style(s.Width(speedDialTile), s.Attach(s.AnchorBottomLeft, s.AnchorBottomLeft), s.Padding(0, 14, 14, 14)).Children(func() {
				m3.EmphasizedText(m3.TitleSmall, item.Title).Style(s.Width(speedDialTile-28), s.MaxLines(2), s.TextColor(s.RGB(255, 255, 255)))
			})
			if item.IsVideo() {
				ui.Show(func() bool { return !shown() }, func() {
					m3.VideoBadge(speedDialTile)
				})
			}
			ui.Show(opening, func() {
				ui.Box().Style(s.Width(40), s.Height(40), s.Radius(m3.Full), s.Align(s.Center), s.Justify(s.Center), s.Background(sc.PrimaryContainer), s.Attach(
					s.AnchorCenter, s.AnchorCenter)).Children(func() {
					m3.LoadingIndicatorLive(28, sc.OnPrimaryContainer)
				})
			})
			if hasMenu {
				menuButton = m3.IconButton(m3.IconButtonSpec{
					Icon: m3.IconMore, Label: view.menuLabel, Key: view.menu,
					Container: m3.Alpha(sc.SurfaceContainerHighest, 0.85),
					OnClick:   a.on(func() { a.menu.show(view.menu, false, 0, 0) }),
				}).Style(s.Attach(s.AnchorTopRight, s.AnchorTopRight), s.Top(2), s.Right(2),
					s.Opacity(func() float32 {
						if shown() || menuOpen.Get() {
							return 1
						}
						return 0
					})).
					PassThrough(func() bool { return !shown() && !menuOpen.Get() }).Hidden(opening)
			}
			if kind == youtube.TargetTrack || kind == youtube.TargetAlbum || kind == youtube.TargetPlaylist || kind == youtube.TargetArtist {
				m3.FAB(m3.FABSpec{
					Icon: m3.IconPlay, Radius: 16, Key: "play",
					OnClick: a.on(func() { a.playCollection(item, key, kind == youtube.TargetArtist) }),
				}).
					Label(view.playLabel).
					Style(s.Attach(s.AnchorTopLeft, s.AnchorTopLeft), s.Top(6), s.Left(6),
						s.Opacity(func() float32 {
							if shown() {
								return 1
							}
							return 0
						})).
					PassThrough(func() bool { return !shown() }).Hidden(opening)
			}
		})
		if item.Target().Opens() {
			art.Style(ui.Animate(&ui.Transition{Animation: ui.Snappy, Match: cover, Position: true, Size: true, Colors: true, Shadow: true, Fly: true}))
		}
		if hasMenu {
			ui.Show(menuOpen, func() {
				a.rememberCover(cover, item, art)
				a.cardMenu(a.menu.anchor(view.menu, menuButton), view.menu, item, queue)
			})
		}
	})
}
