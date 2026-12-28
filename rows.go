package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/elianiva/meiro/internal/localplaylist"
	"github.com/elianiva/meiro/youtube"
)

const (
	noTrack            = -1
	minSongsForColumns = 3
)

// localShelf marks the empty row of a playlist on this device.
const localShelf = "local"

type rowKind uint8

const (
	rowHero rowKind = iota
	rowTopResult
	rowHeading
	rowCards
	rowColumns
	rowSpeedDial
	rowGrid
	rowTrack
	rowMore
	rowSimilar
	rowLoading
	rowError
	rowEmpty
	rowStreaming
	rowSignIn
)

type row struct {
	title    string
	body     string
	shelf    string
	items    []youtube.MusicItem
	queue    []youtube.MusicItem
	cards    []cardView
	track    int
	position int
	kind     rowKind
	numbered bool
	offline  bool
	playAll  bool
	// glide names the song for the list, so its row keeps its identity when a
	// sort or an edit changes its place.
	glide string
}

func (r *row) key() string {
	switch r.kind {
	case rowTopResult:
		if len(r.items) > 0 {
			return itemKey("top", r.items[0])
		}
	case rowGrid:
		return strconv.Itoa(int(r.kind)) + ":" + r.shelf + "#" + strconv.Itoa(r.position)
	case rowCards, rowColumns, rowSpeedDial, rowHeading:
		return strconv.Itoa(int(r.kind)) + ":" + r.shelf
	case rowTrack, rowHero, rowMore, rowLoading, rowError, rowEmpty, rowStreaming, rowSimilar, rowSignIn:
	}
	return strconv.Itoa(int(r.kind)) + ":" + r.title
}

func prepareTrackRow(r *row, item youtube.MusicItem) {
	r.numbered = r.track != noTrack && item.Thumbnail == ""
	// With its place in the playlist: a song that comes twice stays itself when
	// the other goes.
	r.glide = itemKey("track", item) + "\x00" + item.PlaylistSetID + "\x00" + r.shelf
}

// trackItem is the track the row shows, nil if it has none.
func (r *row) trackItem(queue []youtube.MusicItem) *youtube.MusicItem {
	if r.track != noTrack && r.track < len(queue) {
		return &queue[r.track]
	}
	if len(r.items) > 0 {
		return &r.items[0]
	}
	return nil
}

func (r *row) number() int {
	if !r.numbered {
		return 0
	}
	return r.track + 1
}

type rowsKey struct {
	path         string
	detail       detail
	loading      bool
	err          string
	offline      bool
	more         string
	moreErr      string
	moreBusy     bool
	restBusy     bool
	similar      int
	similarShown int
	shelves      uint64
	loose        int
	partial      bool
	columns      int
	submitted    string
	top          youtube.MusicItem
	aiVersion    uint64
	excludeAI    bool
	blocked      uint64
	filter       string
	sort         playlistSort
	local        int
	signIn       bool
}

func (a *app) syncRows() {
	r, _ := a.route()
	if a.location == a.router.Location() {
		if r.id == routeDownloads {
			a.syncDownloadsPage()
		}
		if r.id == routeHistory {
			a.syncHistoryPage()
		}
	}
	s := a.pageState()
	if a.page.Peek().rowsDirty {
		s.shaped = false
	}
	key := rowsKey{
		path: a.path(), detail: a.page.Peek().detail,
		loading: s.loading, partial: s.partial, err: s.err, offline: s.offline, more: s.more, moreErr: s.moreErr,
		moreBusy: a.pageMore.busy(), similar: len(s.similar), similarShown: s.similarShown,
		shelves: s.shelfShape(), loose: len(s.items),
		columns: a.gridColumns(r), aiVersion: a.aiFilter.generation(), excludeAI: a.settings.ExcludeAIGenerated, blocked: a.blockedVersion.Peek(),
	}
	if r.id == routeSearch {
		key.submitted, key.top = a.search.submitted, a.search.top
	}
	var local []youtube.MusicItem
	if r.id == routeLibrary {
		key.local, key.signIn = a.local.version, !a.signedIn()
		local = a.localPlaylistItems()
	}
	if r.id == routePlaylist {
		key.filter, key.sort = a.detailFilter, a.detailSort
		if _, id := a.route(); localplaylist.IsID(id) {
			key.local = a.local.version
		}
		p := a.page.Peek()
		key.restBusy = a.loadingRest(p) || p.playlistMore != "" && p.refresh != nil
	}
	if a.page.Peek().rows == nil || a.page.Peek().rowsDirty || key != a.page.Peek().rowsKey {
		a.page.Peek().rowsKey, a.page.Peek().rowsDirty = key, false
		exclude := a.excludesItem
		switch {
		case r.keepsBlockedSongs():
			exclude = a.aiExcludes
		case r.id == routeHistory:
			// History is the record of what played, not a recommendation.
			exclude = nil
		}
		// The page list holds on to the rows and the tracks it was given, so
		// they are made anew, not written over.
		p := a.page.Peek()
		p.rows, p.playable = buildRows(make([]row, 0, len(p.rows)), make([]youtube.MusicItem, 0, len(p.playable)), r, s, p.detail, key, exclude, local)
		p.built++
	}
}

func (s *pageState) shelfShape() uint64 {
	if !s.shaped {
		s.shape, s.shaped = shelfShape(s.sections), true
	}
	return s.shape
}

func shelfShape(sections []youtube.MusicSection) uint64 {
	shape := uint64(14695981039346656037)
	for _, section := range sections {
		for _, r := range section.Title {
			shape = (shape ^ uint64(r)) * 1099511628211
		}
		for _, r := range section.Kind {
			shape = (shape ^ uint64(r)) * 1099511628211
		}
		shape = (shape ^ uint64(len(section.Items))) * 1099511628211
		shape = (shape ^ '|') * 1099511628211
	}
	return shape
}

func buildRows(rows []row, playable []youtube.MusicItem, r *route, s *pageState, heading detail, key rowsKey, exclude func(youtube.MusicItem) bool, local []youtube.MusicItem) ([]row, []youtube.MusicItem) {
	if r.isDetail() {
		rows = append(rows, row{kind: rowHero, title: heading.title, track: noTrack})
	}
	// The library starts with the card that makes a playlist and with the
	// playlists on this device, which wait for no answer of YouTube.
	var lead []youtube.MusicItem
	leadShelf := key.path + "#new-playlist"
	if r.id == routeLibrary {
		lead = append([]youtube.MusicItem{newPlaylistItem}, local...)
	}
	if len(local) > 0 && (s.loading || s.err != "") {
		rows = append(rows, gridRows(leadShelf, lead, nil, key.columns)...)
	}
	switch {
	case s.loading:
		return append(rows, row{kind: rowLoading, track: noTrack}), playable
	case s.err != "":
		return append(rows, row{kind: rowError, title: s.err, offline: s.offline, track: noTrack}), playable
	}
	hiddenAI := false
	keep := func(item youtube.MusicItem) bool {
		if exclude != nil && exclude(item) {
			hiddenAI = true
			return false
		}
		return true
	}
	if top := key.top; top.Title != "" && keep(top) {
		rows = append(rows, row{kind: rowTopResult, items: []youtube.MusicItem{top}, track: noTrack})
	}

	collection := r.isDetail() && r.target != youtube.TargetArtist
	fallback := ""
	if collection {
		fallback = heading.art
	}
	sections := s.sections
	if len(sections) == 0 && len(s.items) > 0 {
		sections = []youtube.MusicSection{{Items: s.items}}
	}
	if exclude != nil {
		visible := make([]youtube.MusicSection, 0, len(sections))
		for _, section := range sections {
			items := make([]youtube.MusicItem, 0, len(section.Items))
			for _, item := range section.Items {
				if keep(item) {
					items = append(items, item)
				}
			}
			if len(items) > 0 {
				section.Items = items
				visible = append(visible, section)
			}
		}
		sections = visible
	}
	if r.id == routePlaylist && key.sort.ordered() {
		sections = sortPlaylistSections(sections, key.sort)
	}
	if r.id == routePlaylist {
		hasTracks := false
		for _, section := range sections {
			for _, item := range section.Items {
				hasTracks = hasTracks || item.IsTrack()
			}
		}
		if hasTracks {
			rows = append(rows, row{kind: rowHeading, title: "Songs", shelf: "playlist-sort-header", track: noTrack})
		}
	}
	vertical := collection || r.id == routeSearch || r.id == routeDownloads || r.id == routeHistory
	searching := r.id == routePlaylist && key.filter != ""
	needle := strings.ToLower(strings.TrimSpace(key.filter))
	placed := false
	firstRow := len(rows)
	firstShelf := true
	for index, section := range sections {
		if len(section.Items) == 0 {
			continue
		}
		topShelf := firstShelf
		shelf := shelfKey(key.path, index)
		shown := section.Items
		var places []int
		if searching {
			shown = make([]youtube.MusicItem, 0, len(section.Items))
			for _, item := range section.Items {
				if !item.IsTrack() {
					continue
				}
				if item.Thumbnail == "" {
					item.Thumbnail = fallback
				}
				if matchesSearch(item, needle) {
					shown = append(shown, item)
					places = append(places, len(playable))
				}
				playable = append(playable, item)
			}
			if len(shown) == 0 {
				continue
			}
		}
		speedDial := r.id == routeHome && section.Kind == youtube.SpeedDialKind
		if !speedDial {
			firstShelf = false
		}
		songs := 0
		for _, item := range shown {
			if item.IsTrack() {
				songs++
			}
		}
		mostlySongs := songs*10 >= len(shown)*6
		heading := -1
		if section.Title != "" {
			heading = len(rows)
			rows = append(rows, row{kind: rowHeading, title: section.Title, shelf: shelf, track: noTrack})
		}
		if vertical || (r.isDetail() && mostlySongs) {
			for position, item := range shown {
				rw := row{kind: rowTrack, shelf: shelf, title: item.Title, track: noTrack, position: position}
				if item.IsTrack() {
					if item.Thumbnail == "" {
						item.Thumbnail = fallback
					}
					if searching {
						rw.track = places[position]
					} else {
						rw.track = len(playable)
						playable = append(playable, item)
					}
				} else {
					rw.items = []youtube.MusicItem{item}
				}
				prepareTrackRow(&rw, item)
				rows = append(rows, rw)
			}
			continue
		}
		var tracks []youtube.MusicItem
		for _, item := range section.Items {
			if item.IsTrack() {
				tracks = append(tracks, item)
			}
		}
		kind := rowCards
		if speedDial {
			kind = rowSpeedDial
		} else {
			if mostlySongs && len(section.Items) >= minSongsForColumns && section.Items[0].Duration != "" {
				kind = rowColumns
			}
			if topShelf && r.id == routeHome && songs >= minSongsForColumns && songs == len(shown) {
				kind = rowColumns
			}
		}
		items := section.Items
		if r.grid && kind == rowCards {
			kind = rowGrid
		}
		if r.id == routeLibrary && !placed && (kind == rowGrid || kind == rowCards) {
			items = append(lead, items...)
			placed = true
		}
		if kind == rowGrid {
			rows = append(rows, gridRows(shelf, items, tracks, key.columns)...)
			continue
		}
		if heading >= 0 && topShelf && kind == rowColumns {
			rows[heading].playAll = true
			rows[heading].queue = tracks
		}
		var cards []cardView
		if kind == rowCards || kind == rowSpeedDial {
			cards = make([]cardView, len(items))
			for i := range items {
				cards[i] = newCardView(items[i], shelf, i)
			}
		}
		rows = append(rows, row{kind: kind, shelf: shelf, items: items, cards: cards, queue: tracks, track: noTrack})
	}
	if s.partial {
		rows = append(rows, row{kind: rowStreaming, track: noTrack})
	}
	similar := s.similar
	if exclude != nil {
		similar = make([]youtube.MusicItem, 0, len(s.similar))
		for _, item := range s.similar {
			if keep(item) {
				similar = append(similar, item)
			}
		}
	}
	if r.id == routePlaylist && len(similar) > 0 && key.filter == "" {
		rows = append(rows, row{kind: rowSimilar, title: "Similar songs", track: noTrack})
		for i, item := range similar[:min(s.similarShown, len(similar))] {
			rw := row{kind: rowTrack, title: item.Title, queue: similar, track: i}
			prepareTrackRow(&rw, item)
			rows = append(rows, rw)
		}
		if s.moreErr == "" && (s.similarShown < len(similar) || s.similarMore != "") {
			rows = append(rows, row{kind: rowMore, title: "Show more", shelf: "similar", track: noTrack})
		}
	}
	switch {
	case s.moreErr != "":
		rows = append(rows, row{kind: rowMore, title: "Could not load more. Try again", track: noTrack})
	case key.moreBusy || key.restBusy:
		rows = append(rows, row{kind: rowStreaming, title: "more", track: noTrack})
	case s.more != "" && r.id != routeSearch && r.id != routePlaylist:
		rows = append(rows, row{kind: rowMore, title: "Show more", track: noTrack})
	}
	if len(rows) == 0 || (len(rows) == 1 && rows[0].kind == rowHero) ||
		(searching && len(rows) == 2 && rows[0].kind == rowHero && rows[1].shelf == "playlist-sort-header") {
		rw := row{kind: rowEmpty, title: r.empty.title, body: r.empty.body, track: noTrack}
		switch {
		case hiddenAI:
			rw.title, rw.body = "No non-AI tracks found", "YouTube marked every song here as made with AI, or the page has nothing else to show."
		case r.id == routeSearch:
			rw.title, rw.body = "No results for “"+key.submitted+"”", "Check the spelling, or try a different search."
		case searching:
			rw.title, rw.body = "No songs match “"+key.filter+"”", ""
		case r.id == routePlaylist && key.local > 0:
			rw.body, rw.shelf = "", localShelf
		}
		if len(local) == 0 && !key.signIn {
			rows = append(rows, rw)
		}
	}
	if r.id == routeLibrary && !placed {
		rows = slices.Insert(rows, firstRow, gridRows(leadShelf, lead, nil, key.columns)...)
	}
	if key.signIn {
		rows = append(rows, row{kind: rowSignIn, track: noTrack})
	}
	return rows, playable
}

// gridRows are the lines of a shelf of cards that fill the width of the page.
func gridRows(shelf string, items, tracks []youtube.MusicItem, columns int) []row {
	var rows []row
	perLine := max(columns, 1)
	for start := 0; start < len(items); start += perLine {
		line := items[start:min(start+perLine, len(items))]
		cards := make([]cardView, len(line))
		for i := range line {
			cards[i] = newCardView(line[i], shelf, start+i)
		}
		rows = append(rows, row{kind: rowGrid, shelf: shelf, items: line, cards: cards, queue: tracks, track: noTrack, position: start})
	}
	return rows
}

// shelfKey names a shelf of the page at path, for its row and its carousel.
func shelfKey(path string, index int) string { return path + "#" + strconv.Itoa(index) }

func matchesSearch(item youtube.MusicItem, needle string) bool {
	if needle == "" {
		return true
	}
	return strings.Contains(strings.ToLower(item.Title), needle) ||
		strings.Contains(strings.ToLower(item.Subtitle), needle)
}
