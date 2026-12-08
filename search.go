package main

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

const (
	suggestDelay      = 180 * time.Millisecond
	suggestTimeout    = 5 * time.Second
	searchTimeout     = time.Minute
	suggestQueries    = 6
	suggestItems      = 5
	searchPlaceholder = "Search songs, albums, artists, podcasts"

	highlightTypedText = 0
)

type searchState struct {
	pageState
	// query is the search field's text. It lives on the app, so the text
	// survives the top bar being made again.
	query     *ui.Signal[string]
	submitted string
	params    string
	filters   []youtube.SearchFilter
	top       youtube.MusicItem
	// ask is the search being run: the query and options, and a count so
	// that running the same search again fetches again. An empty query
	// asks for nothing.
	ask *ui.Signal[searchAsk]
	// suggestions are what the field's popup shows; suggestOpen is the
	// popup's open signal, and highlight the row the arrow keys are on
	// (highlightTypedText is none). Touch a.t.search as the suggestions
	// change.
	suggestions youtube.SearchSuggestions
	// suggestAsk is what the suggestions are fetched for: the query typed,
	// and a count so that asking again for the same text fetches again.
	// An empty query asks for nothing.
	suggestAsk *ui.Signal[suggestAsk]
	// suggestAnswered is the ask the suggestions shown answer.
	suggestAnswered suggestAsk
	suggestOpen     *ui.Signal[bool]
	highlight       *ui.Signal[int]
}

func newSearchState() searchState {
	return searchState{query: ui.NewSignal(""), ask: ui.NewSignal(searchAsk{}), suggestAsk: ui.NewSignal(suggestAsk{}), suggestOpen: ui.NewSignal(false), highlight: ui.NewSignal(highlightTypedText)}
}

func (a *app) runSearch(query, params string) {
	query = strings.TrimSpace(query)
	a.cancelSuggestions()
	a.pageMore.stop()
	st := &a.search
	if query == "" {
		st.cancelSearch()
		st.query.Set("")
		st.submitted, st.params, st.pageState = "", "", pageState{}
		st.filters, st.top = nil, youtube.MusicItem{}
		a.page.Peek().changed()
		return
	}
	st.query.Set(query)
	st.submitted, st.params = query, params
	a.settings.Remember(query)
	a.saveSettings()
	st.pageState = pageState{loading: true}
	a.page.Peek().changed()
	a.page.Peek().scroll.ScrollTo(0, 0)
	st.ask.Set(searchAsk{query: query, params: params, seq: st.ask.Peek().seq + 1, client: a.client()})
}

func (st *searchState) cancelSearch() {
	if ask := st.ask.Peek(); ask.query != "" {
		st.ask.Set(searchAsk{seq: ask.seq + 1})
	}
}

type searchAsk struct {
	query, params string
	seq           int
	client        *youtube.Client
}

type searched struct {
	ask    searchAsk
	result *youtube.SearchResult
	err    error
}

// watchSearch runs the search asked for and shows what it found. A new ask
// cancels the search in flight. The error is part of the answer, for the
// page to show with its retry.
func (a *app) watchSearch() {
	st := &a.search
	asked := ui.NewAsync(st.ask.Get, func(ctx context.Context, ask searchAsk) (searched, error) {
		if ask.query == "" {
			return searched{ask: ask}, nil
		}
		ctx, cancel := context.WithTimeout(ctx, searchTimeout)
		defer cancel()
		result, err := ask.client.Search(ctx, ask.query, youtube.SearchOptions{Params: ask.params})
		return searched{ask: ask, result: result, err: err}, nil
	})
	ui.WatchFunc(asked.Get, func(v, _ searched) {
		if v.ask.query == "" || v.ask != st.ask.Peek() {
			return
		}
		defer a.page.Peek().changed()
		st.loading = false
		if v.err != nil {
			st.err, st.offline = failure(v.err)
		} else {
			st.items, st.more = v.result.Items, v.result.ContinuationToken
			st.filters, st.top = v.result.Filters, v.result.TopResult
		}
		a.sync()
	}, nil)
}

func (a *app) runSearchFrom(query string) {
	if strings.TrimSpace(query) == "" {
		return
	}
	if r, _ := a.route(); r.id != routeSearch {
		a.navigate(routeSearch)
	}
	a.runSearch(query, "")
}

func (a *app) suggestSearches(query string) {
	query = strings.TrimSpace(query)
	a.cancelSuggestions()
	if query == "" {
		return
	}
	a.search.suggestOpen.Set(true)
	a.search.suggestAsk.Set(suggestAsk{query: query, seq: a.search.suggestAsk.Peek().seq + 1, client: a.client()})
}

type suggestAsk struct {
	query  string
	seq    int
	client *youtube.Client
}

type suggested struct {
	ask   suggestAsk
	found youtube.SearchSuggestions
}

// watchSuggestions fetches the suggestions of the query asked for, after the
// typing pause, and hands them to the popup. A new ask cancels the fetch in
// flight, so only the last text typed is answered. A failed fetch leaves the
// popup empty.
func (a *app) watchSuggestions() {
	st := &a.search
	asked := ui.NewAsync(st.suggestAsk.Get, func(ctx context.Context, ask suggestAsk) (suggested, error) {
		if ask.query == "" {
			return suggested{ask: ask}, nil
		}
		ctx, cancel := context.WithTimeout(ctx, suggestDelay+suggestTimeout)
		defer cancel()
		if err := a.sleep(ctx, suggestDelay); err != nil {
			return suggested{ask: ask}, nil
		}
		found, err := ask.client.GetSearchSuggestions(ctx, ask.query)
		if err != nil || found == nil {
			found = &youtube.SearchSuggestions{}
		}
		return suggested{ask: ask, found: *found}, nil
	})
	ui.WatchFunc(asked.Get, func(v, _ suggested) {
		if v.ask.query == "" || v.ask != st.suggestAsk.Peek() {
			return
		}
		st.suggestions, st.suggestAnswered = v.found, v.ask
		st.highlight.Set(highlightTypedText)
		a.touch(a.t.search)
		a.sync()
	}, nil)
}

func (a *app) cancelSuggestions() {
	if ask := a.search.suggestAsk.Peek(); ask.query != "" {
		a.search.suggestAsk.Set(suggestAsk{seq: ask.seq + 1})
	}
	a.search.suggestions = youtube.SearchSuggestions{}
	a.search.suggestOpen.Set(false)
	a.search.highlight.Set(highlightTypedText)
	a.touch(a.t.search)
}

// shownSuggestions are the rows the popup shows now. Read it in a handler or
// a region's build, not in a binding.
func (a *app) shownSuggestions() (queries []string, items []youtube.MusicItem) {
	st := &a.search
	if !st.suggestOpen.Peek() || strings.TrimSpace(st.query.Peek()) == "" {
		return nil, nil
	}
	queries = st.suggestions.Queries
	if len(queries) > suggestQueries {
		queries = queries[:suggestQueries]
	}
	items = a.visibleItems(st.suggestions.Items)
	if len(items) > suggestItems {
		items = items[:suggestItems]
	}
	return queries, items
}

func (a *app) highlightSuggestion(step, n int) {
	h := a.search.highlight.Peek()
	if h < 0 || h > n {
		h = 0
	}
	a.search.highlight.Set((h + step + n + 1) % (n + 1))
}

func (a *app) chooseSuggestion(index int, queries []string, items []youtube.MusicItem) {
	if index < 0 || index >= len(queries)+len(items) {
		return
	}
	if index < len(queries) {
		a.runSearchFrom(queries[index])
		return
	}
	position := index - len(queries)
	a.openSuggestion(items[position], suggestionKey(position))
}

func suggestionKey(position int) string {
	return "suggestion-item-" + strconv.Itoa(position)
}

func searchTint() m3.Source {
	sc := m3.Live()
	return m3.Mix(sc.PrimaryContainer, sc.Surface, 0.72)
}

// searchBar makes the field of the top bar. Its text is a.search.query, so
// it survives the bar being made again.
func (a *app) searchBar() (bar, field ui.Element) {
	st := &a.search
	bar, field = m3.SearchBar(m3.SearchSpec{
		Value:        st.query,
		Placeholder:  searchPlaceholder,
		Key:          "search",
		Focus:        &a.searchField,
		Height:       48,
		MaxWidth:     520,
		Container:    searchTint(),
		AutoComplete: ui.AutoCompleteList,
		OnSubmit: a.on(func() {
			queries, items := a.shownSuggestions()
			if h := st.highlight.Peek(); h > highlightTypedText && h <= len(queries)+len(items) {
				a.chooseSuggestion(h-1, queries, items)
				return
			}
			a.runSearchFrom(st.query.Peek())
		}),
		OnChange: a.on(func() { a.suggestSearches(st.query.Peek()) }),
		OnClear:  a.on(a.cancelSuggestions),
	})
	field.Style(s.PaddingRight(func() float64 {
		if a.hints.Get() {
			return 40
		}
		return 0
	}))
	field.OnKey(func(ev ui.KeyEvent) bool {
		if ev.Mods != 0 || (ev.Key != ui.KeyDown && ev.Key != ui.KeyUp) {
			return false
		}
		queries, items := a.shownSuggestions()
		n := len(queries) + len(items)
		if n == 0 {
			return false
		}
		step := 1
		if ev.Key == ui.KeyUp {
			step = -1
		}
		a.highlightSuggestion(step, n)
		return true
	})
	return bar, field
}

type suggestKey struct {
	rev  uint64
	open bool
}

// searchSuggestions is the popup under the field: a region made anew as the
// suggestions arrive, and as the popup closes.
func (a *app) searchSuggestions(bar, field ui.Element) {
	st := &a.search
	region(a, "the search suggestions", func() suggestKey {
		return suggestKey{a.t.search.Get(), st.suggestOpen.Get()}
	}, func(suggestKey) {
		queries, items := a.shownSuggestions()
		n := len(queries) + len(items)
		if n == 0 {
			ui.Watch(st.highlight.Get, func(h, _ int) {
				if h != highlightTypedText {
					st.highlight.Set(highlightTypedText)
				}
			})
			return
		}
		width := max(bar.Bounds().W, 320)
		var rows []ui.Element
		ui.PopoverBase(bar, st.suggestOpen, func(panel ui.Element) {
			sc := m3.Live()
			panel.Key("search-suggestions").Style(s.Width(width), s.Padding(8), s.Gap(2), s.Radius(m3.Large),
				s.Background(sc.SurfaceContainerHigh), s.TextColor(sc.OnSurface)).Role(ui.RoleListBox).Label("Search suggestions")
			m3.Elevation(panel, 3)
			panel.Children(func() {
				for i, query := range queries {
					rows = append(rows, a.suggestionRow(query, i+1, n, a.on(func() { a.chooseSuggestion(i, queries, items) })))
				}
				if len(queries) > 0 && len(items) > 0 {
					ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Margin(8, 8), s.Background(sc.OutlineVariant)).AccessHidden(true)
				}
				for i, item := range items {
					slot := len(queries) + i + 1
					rows = append(rows, a.suggestionItem(item, i, slot, n, a.on(func() { a.chooseSuggestion(slot-1, queries, items) })))
				}
			})
		}, ui.Placement{Offset: 8})
		ui.Watch(st.highlight.Get, func(h, _ int) {
			if h > highlightTypedText && h <= len(rows) {
				field.ActiveDescendant(rows[h-1])
			}
		})
	})
}

func (a *app) suggestionRow(query string, slot, total int, choose func()) ui.Element {
	sc := m3.Live()
	highlighted := func() bool { return a.search.highlight.Get() == slot }
	row := ui.ButtonBase().Key("suggestion-" + query)
	row.Style(s.Height(m3.MinTarget), s.PaddingX(12), s.Gap(12), s.Align(s.Center), s.Radius(m3.Medium), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			return m3.StateFill(s.Transparent, sc.OnSurface(), false, false, highlighted() || row.FocusVisible())
		}),
		s.Hover(s.Background(s.Palette.Text.Alpha(m3.StateHover))),
		s.FocusVisible(s.Background(s.Palette.Text.Alpha(m3.StateFocus))),
		s.Pressed(s.Background(s.Palette.Text.Alpha(m3.StatePress))),
		// The row the arrow keys are on keeps the focus layer under the pointer.
		s.Dynamic(func() s.Attr {
			if !highlighted() {
				return s.Attr{}
			}
			focus := s.Palette.Text.Alpha(m3.StateFocus)
			return s.Of(s.Hover(s.Background(focus)), s.Pressed(s.Background(s.Palette.Text.Alpha(m3.StatePress))))
		})).
		Label(query).Role(ui.RoleOption).AccessSelected(highlighted).PositionInSet(slot, total).OnClick(choose)
	row.Children(func() {
		ui.Icon(m3.IconSearch).Style(s.FontSize(20), s.TextColor(sc.OnSurfaceVariant))
		m3.Text(m3.BodyLarge, query).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextColor(sc.OnSurface))
	})
	return row
}

func (a *app) suggestionItem(item youtube.MusicItem, position, slot, total int, choose func()) ui.Element {
	sc := m3.Live()
	key := suggestionKey(position)
	highlighted := func() bool { return a.search.highlight.Get() == slot }
	row := ui.ButtonBase().Key(key)
	row.Style(s.Height(56), s.Padding(8, 8), s.Gap(12), s.Radius(m3.Medium), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			return m3.StateFill(s.Transparent, sc.OnSurface(), false, false, highlighted() || row.FocusVisible())
		}),
		s.Hover(s.Background(s.Palette.Text.Alpha(m3.StateHover))),
		s.FocusVisible(s.Background(s.Palette.Text.Alpha(m3.StateFocus))),
		s.Pressed(s.Background(s.Palette.Text.Alpha(m3.StatePress))),
		// The row the arrow keys are on keeps the focus layer under the pointer.
		s.Dynamic(func() s.Attr {
			if !highlighted() {
				return s.Attr{}
			}
			focus := s.Palette.Text.Alpha(m3.StateFocus)
			return s.Of(s.Hover(s.Background(focus)), s.Pressed(s.Background(s.Palette.Text.Alpha(m3.StatePress))))
		})).
		Label(item.Title).Role(ui.RoleOption).AccessSelected(highlighted).PositionInSet(slot, total).OnClick(choose)
	row.OnPointer(a.menuPointer(row, key))
	a.menuShortcut(row, key)
	row.Children(func() {
		a.art(item.Thumbnail, 128, 40, artRadius(item, m3.Small))
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			m3.Text(m3.BodyLarge, item.Title).Style(s.SingleLine(true), s.TextColor(sc.OnSurface))
			if item.Subtitle != "" {
				m3.Text(m3.BodySmall, item.Subtitle).Style(s.SingleLine(true), s.TextColor(sc.OnSurfaceVariant))
			}
		})
		ui.Show(a.menuOpen(key), func() {
			pointer, has := a.menu.pointerAnchor(key)
			a.cardMenu(a.menu.anchor(row, pointer, has), key, item, nil)
		})
	})
	return row
}

func (a *app) openSuggestion(item youtube.MusicItem, key string) {
	a.cancelSuggestions()
	if item.Target().Kind == youtube.TargetTrack {
		a.startRadio(item, key)
		return
	}
	a.activate(item, nil)
}

func (a *app) searchPage() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.searchFilters()
		region(a, "the search results", func() bool {
			a.pageRev()
			return a.search.submitted == ""
		}, func(landing bool) {
			if landing {
				a.searchLanding()
				return
			}
			a.pageList()
		})
	})
}

func (a *app) searchFilters() {
	region(a, "the search filters", func() uint64 { return a.pageRev() + a.t.search.Get() }, func(uint64) {
		st := &a.search
		if len(st.filters) == 0 {
			return
		}
		ui.Row().Style(s.Gap(8), s.Wrap(true), s.NoShrink(true), s.Padding(4, pageGutter, 12)).Children(func() {
			for _, filter := range st.filters {
				key := "filter-" + filter.Label + filter.Params
				if filter.Params == "" {
					if st.params == "" {
						continue
					}
					m3.IconChip(m3.IconClose, "Clear filters", key).OnClick(a.on(func() { a.runSearch(st.submitted, "") }))
					continue
				}
				selected := filter.Params == st.params
				m3.Chip(filter.Label, selected, key).OnClick(a.on(func() {
					if !selected {
						a.runSearch(st.submitted, filter.Params)
					}
				}))
			}
		})
	})
}

// searchLanding is what the search page shows before anything is searched:
// the recent searches, or an invitation.
func (a *app) searchLanding() {
	region(a, "the recent searches", func() string {
		a.t.settings.Get()
		return strings.Join(a.settings.Recent, "\x00")
	}, func(string) {
		sc := m3.Live()
		if len(a.settings.Recent) == 0 {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				a.message(m3.IconSearch, "Find your next favourite",
					"Search for songs, albums, artists and playlists, then press Enter.", "", nil)
			})
			return
		}
		ui.ScrollView().Style(s.Grow(1), s.PaddingTop(8), s.PaddingBottom(a.clearanceFor())).Children(func() {
			m3.EmphasizedText(m3.TitleMedium, "Recent searches").Style(s.Padding(8, pageGutter, 8), s.TextColor(sc.OnSurfaceVariant))
			for _, query := range slices.Clone(a.settings.Recent) {
				removed := false
				row := ui.ButtonBase().Key("recent-" + query)
				row.Style(s.Height(56), s.Margin(0, pageGutter-8), s.Padding(0, 4, 0, 16), s.Gap(16), s.Align(s.Center), s.Radius(m3.Large), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.FocusVisible(s.Background(s.Palette.Text.Alpha(m3.StateFocus))),
					s.Hover(s.Background(s.Palette.Text.Alpha(m3.StateHover))),
					s.Pressed(s.Background(s.Palette.Text.Alpha(m3.StatePress)))).
					Label(query).OnClick(a.on(func() {
					if removed {
						removed = false
						return
					}
					a.runSearch(query, "")
				}))
				row.Children(func() {
					ui.Icon(m3.IconHistory).Style(s.FontSize(24), s.TextColor(sc.OnSurfaceVariant))
					m3.Text(m3.BodyLarge, query).Style(s.Grow(1), s.SingleLine(true), s.TextColor(sc.OnSurface))
					m3.IconButton(m3.IconButtonSpec{
						Icon: m3.IconClose, Label: "Remove " + query, Size: m3.ExtraSmall32, Key: "forget-" + query,
						OnClick: a.on(func() {
							removed = true
							a.settings.Forget(query)
							a.saveSettings()
						}),
					})
				})
			}
		})
	})
}

func (a *app) topResult(item youtube.MusicItem) {
	sc := m3.Live()
	target := item.Target()
	key := "top-result"
	menuKey := key + "-menu"
	hov := ui.NewSignal(false)
	opening := ui.NewMemo(func() bool { a.pageRev(); return a.isOpening(key) })
	card := ui.ButtonBase().Key(key)
	card.OnHover(func(in bool) { hov.Set(in) })
	card.Style(s.Padding(8), s.Margin(0, pageGutter-8), s.Gap(20), s.Radius(m3.ExtraLarge), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.FocusVisible(s.Background(s.Palette.Text.Alpha(m3.StateFocus))),
		s.Hover(s.Background(s.Palette.Text.Alpha(m3.StateHover))),
		s.Pressed(s.Background(s.Palette.Text.Alpha(m3.StatePress)))).
		Label(item.Title).OnClick(a.on(func() {
		a.rememberCover(key, item)
		a.activate(item, a.page.Peek().playable)
		a.page.Peek().touch()
	}))
	var menuButton ui.Element
	hasMenu := target.Kind != youtube.TargetNone
	menuOpened := a.menuOpen(menuKey)
	card.Children(func() {
		art := a.art(item.Thumbnail, 256, 132, artRadius(item, m3.LargeIncreased), func() {
			ui.Show(opening, func() {
				ui.Box().Style(s.Width(132), s.Height(132), s.Radius(artRadius(item, m3.LargeIncreased)), s.Attach(s.AnchorTopLeft, s.AnchorTopLeft), s.Align(s.Center), s.Justify(s.Center), s.Background(m3.Alpha(sc.Scrim, 0.45))).Children(func() {
					m3.LoadingIndicatorIn(28, s.RGB(255, 255, 255))
				})
			}, func() {
				if !hasMenu {
					return
				}
				shown := func() bool { return hov.Get() || card.FocusWithin() || menuOpened.Get() }
				menuButton = m3.IconButton(m3.IconButtonSpec{
					Icon: m3.IconMore, Label: "More options for " + item.Title, Key: menuKey,
					Container: m3.Alpha(sc.SurfaceContainerHighest, 0.85),
					OnClick:   a.on(func() { a.menu.show(menuKey, false, 0, 0) }),
				}).Style(s.Attach(s.AnchorTopRight, s.AnchorTopRight), s.Top(0), s.Right(0), s.Opacity(func() float32 {
					if shown() {
						return 1
					}
					return 0
				})).PassThrough(func() bool { return !shown() })
				menuButton.OnPointer(a.menuPointer(card, menuKey))
			})
		})
		if target.Opens() {
			art.Style(ui.Animate(&ui.Transition{Animation: ui.Snappy, Match: coverMatch{card: key}, Position: true, Size: true, Colors: true, Shadow: true}))
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
			m3.EmphasizedText(m3.HeadlineSmall, item.Title).Style(s.MaxLines(2), s.TextColor(sc.OnSurface))
			if item.Subtitle != "" {
				m3.Text(m3.BodyMedium, item.Subtitle).Style(s.SingleLine(true), s.TextColor(sc.OnSurfaceVariant))
			}
			switch target.Kind {
			case youtube.TargetTrack:
				ui.Row().Style(s.Padding(4, 0, 0)).Children(func() {
					m3.Button(m3.ButtonSpec{
						Label: "Play", Icon: m3.IconPlay, Size: m3.Small40, Key: key + "-play",
						OnClick: a.on(func() { a.playCollection(item, key, false) }),
					})
				})
			case youtube.TargetAlbum, youtube.TargetPlaylist, youtube.TargetArtist:
				ui.Row().Style(s.Gap(8), s.Padding(4, 0, 0)).Children(func() {
					m3.Button(m3.ButtonSpec{
						Label: "Play", Icon: m3.IconPlay, Size: m3.Small40, Key: key + "-play",
						OnClick: a.on(func() { a.playCollection(item, key, false) }),
					})
					m3.Button(m3.ButtonSpec{
						Label: "Shuffle", Icon: m3.IconShuffle, Kind: m3.Tonal, Size: m3.Small40, Key: key + "-shuffle",
						OnClick: a.on(func() { a.playCollection(item, key, true) }),
					})
				})
			case youtube.TargetPodcast, youtube.TargetNone:
			}
		})
		if hasMenu {
			ui.Show(menuOpened, func() {
				pointer, has := a.menu.pointerAnchor(menuKey)
				anchor := card
				if menuButton != (ui.Element{}) {
					anchor = menuButton
				}
				a.cardMenu(a.menu.anchor(anchor, pointer, has), menuKey, item, a.page.Peek().playable)
			})
		}
	})
	if hasMenu {
		card.OnPointer(a.menuPointer(card, menuKey))
		a.menuShortcut(card, menuKey)
	}
}
