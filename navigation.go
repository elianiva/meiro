package main

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/localplaylist"
	"github.com/elianiva/meiro/youtube"
)

const (
	pageCacheLimit = 12
	// pageCacheSongs is how many songs and cards the cached pages hold in all,
	// at about 1 KB each. A few playlists of thousands would otherwise hold
	// more memory than the rest of the app.
	pageCacheSongs = 10_000
	pageCacheTTL   = 5 * time.Minute
)

type detail struct {
	title       string
	subtitle    string
	art         string
	description string
}

type pageState struct {
	loading      bool
	err          string
	offline      bool
	sections     []youtube.MusicSection
	items        []youtube.MusicItem
	more         string
	moreErr      string
	partial      bool
	similar      []youtube.MusicItem
	similarShown int
	similarMore  string
	shape        uint64
	shaped       bool
}

// pageData is what one visited page keeps while the page cache holds it:
// the feed, the rows built from it and where it was scrolled. The scroll
// state outlives the page's elements: bound to the next elements of the
// page, it scrolls them to where the last ones were.
type pageData struct {
	feed         pageState
	detail       detail
	library      youtube.LibraryState
	subscription youtube.Subscription
	loadedAt     time.Time
	rows         []row
	playable     []youtube.MusicItem
	built        int // counts the times the rows were made
	rowsDirty    bool
	// playlistMore is the token of the songs that come after the feed's, and
	// suggestMore that of the suggestions, which come after every song.
	playlistMore string
	suggestMore  string
	landed       landedSongs
	// rev changes when the feed or the rows do; page regions follow it.
	rev        *ui.Signal[uint64]
	rowsKey    rowsKey
	downloads  int
	historyRev int
	historyDay int
	scroll     *ui.ScrollState
	// refresh loads the page again behind what it shows. It is set from the
	// visit that found the page too old until a load of it answers.
	refresh func()
	// given is how many items of each shelf the feed got while it loads in
	// parts.
	given []int
	// land puts the new page a refresh brought in place of what p shows, while
	// that waits. Whatever makes the refresh start over or end drops it.
	land func()
	// saved says that the page still shows the Home of the last run.
	saved bool
}

// landedSongs are the songs read after the feed's that it does not have yet.
type landedSongs struct {
	items []youtube.MusicItem
	more  string // the token of the songs after them
	read  map[string]bool
	// moved says that a song was taken out since more was read. YouTube counts
	// the later songs from the first, so reading on from more would miss one.
	moved bool
}

func newPageData() *pageData {
	return &pageData{rowsDirty: true, rev: ui.NewSignal(uint64(0)), scroll: ui.NewScrollState()}
}

// touch wakes what shows the page: its feed, loading state or error changed.
func (p *pageData) touch() { p.rev.Set(p.rev.Peek() + 1) }

// changed is touch for a change that also needs the rows built again.
func (p *pageData) changed() {
	p.rowsDirty = true
	p.touch()
}

// size is how many songs and cards the page's feed has.
func (p *pageData) size() int {
	return len(p.feed.similar) + countItems(p.feed.sections, p.feed.items)
}

func countItems(sections []youtube.MusicSection, items []youtube.MusicItem) int {
	n := len(items)
	for i := range sections {
		n += len(sections[i].Items)
	}
	return n
}

// each calls fn with every song and card of the feed.
func (s *pageState) each(fn func(*youtube.MusicItem)) {
	each := func(items []youtube.MusicItem) {
		for i := range items {
			fn(&items[i])
		}
	}
	each(s.items)
	each(s.similar)
	for i := range s.sections {
		each(s.sections[i].Items)
	}
}

// drop takes the songs and cards that are gone out of the feed, and says
// whether there were any. The rows shown and the queue may share the old
// slices, so it leaves those alone.
func (s *pageState) drop(gone func(youtube.MusicItem) bool) bool {
	dropped := false
	drop := func(items *[]youtube.MusicItem) {
		if slices.ContainsFunc(*items, gone) {
			*items, dropped = slices.DeleteFunc(slices.Clone(*items), gone), true
		}
	}
	drop(&s.items)
	drop(&s.similar)
	for i := range s.sections {
		drop(&s.sections[i].Items)
	}
	return dropped
}

// pageRev follows the page shown and its revision, for a binding or a
// region's key.
func (a *app) pageRev() uint64 { return a.page.Get().rev.Get() }

// loaded says the page has what a visit shows, however old.
func (p *pageData) loaded() bool {
	return !p.loadedAt.IsZero() && !p.feed.loading && !p.feed.partial && p.feed.err == ""
}

// outdate makes the next visit load the page again behind what it shows.
func (p *pageData) outdate() {
	if p.loaded() {
		p.loadedAt = p.loadedAt.Add(-pageCacheTTL)
	}
}

func (p *pageData) fresh(now time.Time) bool {
	return p.loaded() && now.Sub(p.loadedAt) < pageCacheTTL
}

type routed struct {
	location string
	path     string
	route    *route
	id       string
}

// route is the route of the page the router shows. It reads the router
// untracked, so it is safe in a view's body and in a handler: a region that
// follows the page keys on a.loc.
func (a *app) route() (*route, string) {
	if location := ui.Untrack(a.router.Location); a.routed.route == nil || a.routed.location != location {
		path := ui.Untrack(a.router.Path)
		r, id := matchRoute(path)
		a.routed = routed{location: location, path: path, route: r, id: id}
	}
	return a.routed.route, a.routed.id
}

func (a *app) path() string {
	a.route()
	return a.routed.path
}

// syncLocation runs a.onNavigate for the location the router is at, and
// then tells the page region (a.loc). It is the apply of a Watch of the
// router's location, so a.router.Push from anywhere ends up here.
func (a *app) syncLocation(location string) {
	if location != a.location {
		a.onNavigate()
		a.location = location
	}
	a.touch(a.t.search)
	a.loc.Set(location)
}

// keepPage caches the page left at location, and drops the pages left longest
// ago while there are more songs than pageCacheSongs. The page just left stays
// whatever its size, so going back to it is instant.
func (a *app) keepPage(location string, page *pageData) {
	a.pages.Put(location, page)
	songs := 0
	for at, kept := range a.pages.All() {
		if songs += kept.size(); songs > pageCacheSongs && at != location {
			a.pages.Delete(at)
		}
	}
}

func (a *app) onNavigate() {
	location := ui.Untrack(a.router.Location)
	// Looked up first: keeping the page left can drop the one returned to.
	page, cached := a.pages.Get(location)
	if a.location != "" {
		a.keepPage(a.location, a.page.Peek())
		left, id := a.routeAt(a.location)
		if left.target == a.cover.kind && id == a.cover.id && a.page.Peek().scroll.Y() > heroTop {
			a.cover = cardCover{} // under the top bar, it does not fly back
		}
	}
	a.detailFilter, a.detailSearchOpen, a.detailSearchHadFocus, a.detailSort, a.detailSortOpen = "", false, false, playlistSort{}, false
	a.detailCompact.Set(false)
	a.closeSettingsSearch()
	a.pageLoad.stop()
	a.pageMore.stop()
	a.nowPlaying.open.Set(false)
	a.nowPlaying.closing.Set(false)
	a.nowPlaying.navigateToSet = false
	a.pull = pullState{}
	r, id := a.route()
	if r.open != nil {
		r.open(a)
	}
	a.cancelSuggestions()
	if r.id == routeSearch {
		if a.search.submitted == "" {
			a.searchField.Focus()
		}
	}
	if cached && (r.id == routeSearch || r.load == nil || page.loaded() || page.feed.partial) {
		page.refresh = nil
		if r.load != nil && !page.fresh(time.Now()) && !a.loadingRest(page) {
			path := a.path()
			page.refresh = func() { a.loadBehind(page, r, id, path) }
		}
		if page.playlistMore != "" {
			page.feed.moreErr = "" // what is missing is asked for again
		}
		a.page.Set(page)
		a.refreshPage()
		if page.refresh == nil {
			a.loadPlaylistRest(page, r, id, a.client())
		}
		return
	}
	a.page.Set(newPageData())
	a.pages.Delete(location)
	if r.isDetail() {
		a.page.Peek().detail, _ = a.details.Get(a.path())
	}
	if r.load != nil && (r.needsAccount == nil || a.signedIn()) {
		a.loadPage(r, id)
	}
}

func (a *app) openTarget(target youtube.Target, heading detail) {
	path, ok := targetPath(target)
	if !ok {
		return
	}
	a.details.Put(path, heading)
	a.router.Push(path)
	if a.nowPlaying.miniOpen.Peek() {
		a.setMiniShown(false)
		a.desktop.closeMini()
		a.desktop.bringToFront()
	}
}

func (a *app) loadPage(r *route, id string) {
	client := a.client()
	path := a.path()
	p := a.page.Peek()
	if localplaylist.IsID(id) {
		a.showLocalPlaylist(p, r, id, path)
		return
	}
	p.refresh = nil
	p.feed.loading, p.feed.err, p.feed.offline = true, "", false
	if r.id == routePlaylist {
		if a.restOf == p {
			a.pageSimilar.stop()
		}
		p.feed.similar, p.feed.similarMore, p.feed.moreErr = nil, "", ""
		p.playlistMore, p.suggestMore, p.landed = "", "", landedSongs{}
	}
	p.changed()
	a.pageMore.stop()
	startTask(a, &a.pageLoad, noTimeout, func(ctx context.Context) (*youtube.BrowseResult, error) {
		return a.readPage(ctx, r, client, id, func(part *youtube.BrowseResult) {
			a.update(func() {
				if ctx.Err() == nil {
					p.showPart(part)
				}
			})
		})
	}, func(result *youtube.BrowseResult, err error) {
		defer p.touch()
		feed := &p.feed
		if err != nil && result != nil && !errors.Is(err, youtube.ErrUnauthorized) {
			log.Printf("loading the rest of %s: %v", path, err)
			known := a.knownPlaylists
			a.applyPage(p, r, path, client, result)
			// The page is short: load it again on the next visit, and do not
			// take its playlists for all of them.
			a.knownPlaylists, p.loadedAt, feed.more = known, time.Time{}, ""
			a.say(shortLibraryNotice)
			return
		}
		if downloaded, ok := a.offlinePage(id); ok && r.isDetail() && errors.Is(err, youtube.ErrUnreachable) {
			a.applyPage(p, r, path, client, downloaded)
			return
		}
		if err != nil {
			p.rowsDirty = true
			feed.loading, feed.partial = false, false
			feed.err, feed.offline = failure(err)
			a.checkRefused(err, client)
			return
		}
		a.applyPage(p, r, path, client, result)
		if r.id == routeHome {
			a.saveHome(client, result)
		}
		a.syncCollectionDownload(p, r, id)
		if r.id == routePlaylist {
			p.playlistMore, p.suggestMore = playlistContinuations(feed.sections, feed.more)
			p.landed = landedSongs{more: p.playlistMore, read: make(map[string]bool)}
			feed.more = ""
			a.loadPlaylistRest(p, r, id, client)
		}
	})
}

// readPage reads the page of r. The library reads all its pages, and hands part,
// unless that is nil, what has loaded so far.
func (a *app) readPage(ctx context.Context, r *route, client *youtube.Client, id string, part func(*youtube.BrowseResult)) (*youtube.BrowseResult, error) {
	if r.id == routeLibrary {
		return client.StreamLibrary(ctx, a.patient(client.ContinueBrowse), part)
	}
	return r.load(ctx, client, id)
}

const shortLibraryNotice = "Could not load your whole library"

// partShare is how small a share of the shown part a new one may add: a smaller
// one waits for the next, as each has all the rows made again.
const partShare = 8

// showPart shows the part of the page that has loaded. A shelf with a timed song
// waits for the whole page with all that follows it: more items can turn it from
// cards into columns of songs (buildRows).
func (p *pageData) showPart(part *youtube.BrowseResult) {
	timed := func(item youtube.MusicItem) bool { return item.Duration != "" }
	if i := slices.IndexFunc(part.Sections, func(s youtube.MusicSection) bool { return slices.ContainsFunc(s.Items, timed) }); i >= 0 {
		part.Sections = part.Sections[:i]
	}
	shown := 0
	for _, n := range p.given {
		shown += n
	}
	if added := countItems(part.Sections, nil) - shown; added <= 0 || added*partShare < shown {
		return
	}
	p.addPart(part)
	p.feed.loading, p.feed.partial = false, true
	p.changed()
}

// addPart appends what part has beyond the parts before it. What the feed has
// stays, with what the listener did to it since.
func (p *pageData) addPart(part *youtube.BrowseResult) {
	for i, section := range part.Sections {
		items := section.Items
		if i == len(p.given) {
			section.Items, section.ContinuationToken = nil, ""
			p.feed.sections, p.given = append(p.feed.sections, section), append(p.given, 0)
		}
		p.feed.sections[i].Items = append(p.feed.sections[i].Items, items[p.given[i]:]...)
		p.given[i] = len(items)
	}
}

// checkRefused checks the session if err says that YouTube refused it.
func (a *app) checkRefused(err error, client *youtube.Client) {
	if cur := a.account.session.Peek(); errors.Is(err, youtube.ErrUnauthorized) && cur != nil && cur.client == client {
		a.checkSession()
	}
}

// refreshPage starts the refresh the page shown waits for, if any, over again.
// It waits while a change to the account is being written: an answer from
// before the change would undo it on the page. Call it as a write starts and
// as it ends. The saved Home of an account also waits for the session.
func (a *app) refreshPage() {
	p := a.page.Peek()
	if p.refresh == nil {
		return
	}
	a.pageLoad.stop()
	p.land = nil
	if a.awaitsSession(p) {
		return
	}
	if len(a.writing) == 0 && len(a.playlistWriting) == 0 {
		p.refresh()
	}
}

// loadBehind loads a page again while it shows what an old visit loaded. It
// replaces that once all of the new page is there, and only then: a page that
// lost its later songs or shelves would lose its place too. If any of it fails
// the old page stays, and the next visit tries again.
func (a *app) loadBehind(p *pageData, r *route, id, path string) {
	if localplaylist.IsID(id) {
		a.showLocalPlaylist(p, r, id, path)
		return
	}
	client := a.client()
	shown, similar := countItems(p.feed.sections, p.feed.items), len(p.feed.similar) > 0
	type answer struct {
		page *youtube.BrowseResult
		rest moreItems
	}
	startTask(a, &a.pageLoad, noTimeout, func(ctx context.Context) (answer, error) {
		page, err := a.readPage(ctx, r, client, id, nil)
		if err != nil {
			return answer{}, err
		}
		if r.id != routePlaylist {
			return answer{page: page}, loadAsFar(ctx, client, r, page, shown)
		}
		token, suggestions := playlistContinuations(page.Sections, page.ContinuationToken)
		if similar {
			suggestions = ""
		}
		rest, err := readWholePlaylist(ctx, client, token, suggestions)
		return answer{page, rest}, err
	}, func(got answer, err error) {
		if err != nil {
			p.refresh = nil
			log.Printf("refreshing %s: %v", path, err)
			a.checkRefused(err, client)
			if p.feed.partial {
				p.feed.partial = false
				p.changed()
				a.say(shortLibraryNotice)
			}
			if p.playlistMore != "" {
				p.feed.moreErr = err.Error()
				p.changed()
			}
			a.homeRefreshFailed(p)
			return
		}
		if r.id == routeHome {
			a.saveHome(client, got.page)
			a.replaceHome(p, got.page, func() {
				p.refresh, p.land, p.saved = nil, nil, false
				a.applyPage(p, r, path, client, got.page)
			})
			return
		}
		p.refresh = nil
		defer p.changed()
		p.feed.partial = false // all of it is here, so it replaces the parts
		a.applyPage(p, r, path, client, got.page)
		if r.id == routePlaylist {
			p.feed.more = ""
			if similar {
				got.rest.sections = nil
			}
			p.addPlaylistRest(got.rest)
		}
		a.syncCollectionDownload(p, r, id)
	})
}

// loadAsFar loads the pages after the first until page has as many songs and
// cards as were shown, which "Show more" may have added to.
func loadAsFar(ctx context.Context, client *youtube.Client, r *route, page *youtube.BrowseResult, shown int) error {
	continueBrowse := client.ContinueBrowse
	if r.id == routePodcast {
		continueBrowse = client.ContinuePodcast
	}
	size := func() int {
		if len(page.Sections) == 0 {
			return len(page.Items)
		}
		return countItems(page.Sections, nil)
	}
	for page.ContinuationToken != "" && size() < shown {
		before := size()
		more, err := continueBrowse(ctx, page.ContinuationToken)
		if err != nil {
			return err
		}
		switch {
		case r.id == routeHome && len(more.Sections) > 0:
			page.Sections = append(page.Sections, more.Sections...)
		case len(page.Sections) > 0:
			last := &page.Sections[len(page.Sections)-1]
			last.Items = append(last.Items, more.Items...)
		default:
			page.Items = append(page.Items, more.Items...)
		}
		page.ContinuationToken = more.ContinuationToken
		if size() == before {
			return nil
		}
	}
	return nil
}

// loadingRest says that the later songs or the suggestions of p's playlist are
// on their way.
func (a *app) loadingRest(p *pageData) bool { return a.restOf == p && a.pageSimilar.busy() }

// restMissing says that p may not have every song of its playlist.
func (a *app) restMissing(p *pageData) bool { return p.playlistMore != "" || a.loadingRest(p) }

// loadPlaylistRest reads the songs and suggestions that p, a playlist, lacks,
// from where an earlier read of them stopped. One playlist reads at a time:
// another that still did stops here, and goes on when it shows again.
func (a *app) loadPlaylistRest(p *pageData, r *route, id string, client *youtube.Client) {
	if p.playlistMore == "" && p.suggestMore == "" || a.loadingRest(p) {
		return
	}
	if a.pageSimilar.busy() {
		a.showLanded(a.restOf)
	}
	maps.DeleteFunc(a.rated, func(videoID string, _ youtube.LikeStatus) bool { return !a.writing["like:"+videoID] })
	a.restOf, p.feed.moreErr = p, ""
	a.readRestPage(p, r, id, client)
	p.touch()
}

const (
	restTries   = 3
	restBackoff = time.Second
)

// patient is read with a time limit a try, and more tries for a later page that
// fails, unless YouTube refused the session.
func (a *app) patient(read youtube.PageReader) youtube.PageReader {
	return func(ctx context.Context, token string) (*youtube.BrowseResult, error) {
		for try := 1; ; try++ {
			attempt, cancel := context.WithTimeout(ctx, moreTimeout)
			page, err := read(attempt, token)
			cancel()
			if err == nil || try == restTries || errors.Is(err, youtube.ErrUnauthorized) || a.sleep(ctx, time.Duration(try)*restBackoff) != nil {
				return page, err
			}
		}
	}
}

func (a *app) readRestPage(p *pageData, r *route, id string, client *youtube.Client) {
	token, songs := p.landed.more, true
	if token == "" {
		token, songs = p.suggestMore, false
	}
	startTask(a, &a.pageSimilar, noTimeout, func(ctx context.Context) (moreItems, error) {
		return readPlaylistPage(ctx, token, a.patient(client.ContinueBrowse))
	}, func(page moreItems, err error) {
		if !a.keepsPage(p) {
			return
		}
		if err != nil {
			log.Printf("loading the rest of a playlist: %v", err)
			if p.landed.more != "" {
				p.feed.moreErr = err.Error()
				if a.page.Peek() == p {
					a.say("Could not load the rest of this playlist")
				}
			}
			a.showLanded(p)
			return
		}
		p.landed.read[token] = true
		p.landed.items = append(p.landed.items, page.items...)
		next := page.next
		if p.landed.read[next] || len(page.sections) > 0 {
			next = ""
		}
		if songs {
			p.landed.more = next
		} else {
			p.suggestMore = next
		}
		if len(page.sections) > 0 || p.landed.read[p.suggestMore] {
			p.suggestMore = ""
		}
		if p.landed.more == "" || a.worthShowing(p) {
			a.showLanded(p)
		}
		if len(page.sections) > 0 {
			p.addSuggestions(page)
			p.changed()
		}
		if songs && p.landed.more == "" {
			a.syncCollectionDownload(p, r, id)
		}
		if p.landed.more != "" || p.suggestMore != "" {
			a.readRestPage(p, r, id, client)
		} else {
			p.touch() // the loading row goes
		}
	})
}

// keepsPage says that p shows or can show again.
func (a *app) keepsPage(p *pageData) bool {
	if a.page.Peek() == p {
		return true
	}
	for _, kept := range a.pages.All() {
		if kept == p {
			return true
		}
	}
	return false
}

// worthShowing says that the songs that landed are enough to have the rows made
// again (partShare). A sorted playlist waits for its last song instead: each
// part would move the songs that show.
func (a *app) worthShowing(p *pageData) bool {
	if a.page.Peek() != p {
		return true
	}
	return !a.detailSort.ordered() && len(p.landed.items)*partShare >= countItems(p.feed.sections, p.feed.items)
}

// showLanded adds the songs that landed to the feed, with the ratings given
// since they were asked for.
func (a *app) showLanded(p *pageData) {
	for i := range p.landed.items {
		item := &p.landed.items[i]
		if rating := a.rated[item.VideoID]; rating != youtube.LikeUnknown {
			item.Like = rating
		}
	}
	p.addSongs(p.landed.items)
	p.playlistMore, p.landed.items = p.landed.more, nil
	p.changed()
}

// readWholePlaylist reads what comes after the first page of a playlist: its
// other songs, then the suggestions.
func readWholePlaylist(ctx context.Context, client *youtube.Client, token, suggestions string) (moreItems, error) {
	more, err := readPlaylistRest(ctx, token, client.ContinueBrowse)
	if err != nil || len(more.sections) > 0 || suggestions == "" || suggestions == token {
		return more, err
	}
	rest, err := readPlaylistRest(ctx, suggestions, client.ContinueBrowse)
	more.items = append(more.items, rest.items...)
	more.sections, more.next = rest.sections, rest.next
	return more, err
}

// addPlaylistRest adds everything that comes after the first page.
func (p *pageData) addPlaylistRest(more moreItems) {
	p.playlistMore, p.suggestMore, p.landed, p.feed.moreErr = "", "", landedSongs{}, ""
	p.addSongs(more.items)
	if len(more.sections) > 0 {
		p.addSuggestions(more)
	}
}

func (p *pageData) addSongs(items []youtube.MusicItem) {
	feed := &p.feed
	if len(feed.sections) > 0 {
		last := &feed.sections[len(feed.sections)-1]
		last.Items = append(last.Items, items...)
		return
	}
	feed.items = append(feed.items, items...)
}

func (p *pageData) addSuggestions(more moreItems) {
	feed := &p.feed
	feed.similar = nil
	for _, section := range more.sections {
		feed.similar = append(feed.similar, section.Items...)
	}
	feed.similarMore = more.next
	feed.similarShown = min(suggestionsShown, len(feed.similar))
}

func playlistContinuations(sections []youtube.MusicSection, pageToken string) (songs, suggestions string) {
	for _, section := range sections {
		if (section.Kind == "musicPlaylistShelfRenderer" || section.Kind == "playlistVideoListRenderer") && section.ContinuationToken != "" {
			return section.ContinuationToken, pageToken
		}
	}
	return pageToken, ""
}

func readPlaylistRest(ctx context.Context, token string, continueBrowse func(context.Context, string) (*youtube.BrowseResult, error)) (moreItems, error) {
	var tracks []youtube.MusicItem
	seen := make(map[string]struct{})
	for token != "" {
		if _, tokenRepeated := seen[token]; tokenRepeated {
			break
		}
		seen[token] = struct{}{}
		page, err := readPlaylistPage(ctx, token, continueBrowse)
		tracks = append(tracks, page.items...)
		if err != nil || len(page.sections) > 0 {
			page.items = tracks
			return page, err
		}
		token = page.next
	}
	return moreItems{items: tracks}, nil
}

// readPlaylistPage reads one page of what comes after the first page of a
// playlist: songs, with the token of the next ones, or past the songs the
// suggestions, in sections, with the token of more suggestions.
func readPlaylistPage(ctx context.Context, token string, continueBrowse youtube.PageReader) (moreItems, error) {
	result, err := continueBrowse(ctx, token)
	if err != nil {
		return moreItems{}, err
	}
	var page moreItems
	playlistPage := false
	for _, section := range result.Sections {
		if !isPlaylistContinuation(section.Kind) {
			page.sections = append(page.sections, section)
			continue
		}
		playlistPage = true
		page.items = append(page.items, section.Items...)
		if section.ContinuationToken != "" {
			page.next = section.ContinuationToken
		}
	}
	if len(page.sections) > 0 {
		page.next = result.ContinuationToken
		for _, section := range page.sections {
			if section.ContinuationToken != "" {
				page.next = section.ContinuationToken
				break
			}
		}
		return page, nil
	}
	if !playlistPage {
		page.items = result.Items
	}
	if page.next == "" {
		page.next = result.ContinuationToken
	}
	return page, nil
}

func isPlaylistContinuation(kind string) bool {
	switch kind {
	case "playlistVideoListContinuation", "musicPlaylistShelfContinuation":
		return true
	default:
		return false
	}
}

func (a *app) applyPage(p *pageData, r *route, path string, client *youtube.Client, result *youtube.BrowseResult) {
	defer p.changed()
	p.feed.loading = false
	if r.isDetail() {
		if result.Title != "" {
			p.detail.title = result.Title
		}
		if result.Thumbnail != "" {
			p.detail.art = result.Thumbnail
		}
		if result.Description != "" {
			p.detail.description = result.Description
		}
		a.details.Put(path, p.detail)
		if result.Library.ID != "" {
			p.library = result.Library
		}
		if result.Subscription.ChannelID != "" {
			p.subscription = result.Subscription
		}
	}
	if p.feed.partial {
		p.addPart(result)
	} else {
		p.feed.sections, p.feed.items = result.Sections, nil
		if len(result.Sections) == 0 {
			p.feed.items = result.Items
		}
	}
	p.feed.partial, p.given = false, nil
	p.feed.more = result.ContinuationToken
	p.loadedAt = time.Now()
	if r.id == routeLibrary {
		a.knownPlaylists = knownPlaylists{client: client, items: libraryPlaylists(&youtube.BrowseResult{Sections: p.feed.sections, Items: p.feed.items})}
	}
}

func (a *app) pageState() *pageState {
	if r, _ := a.route(); r.id == routeSearch {
		return &a.search.pageState
	}
	return &a.page.Peek().feed
}

const moreTimeout = time.Minute

type moreItems struct {
	items    []youtube.MusicItem
	sections []youtube.MusicSection
	next     string
}

func (a *app) loadMore() {
	s := a.pageState()
	r, id := a.route()
	if p := a.page.Peek(); r.id == routePlaylist && p.playlistMore != "" {
		if p.landed.moved {
			a.reloadBehind(p)
			return
		}
		a.loadPlaylistRest(p, r, id, a.client())
		return
	}
	suggestions := r.id == routePlaylist && len(s.similar) > 0
	continuation := &s.more
	if suggestions {
		continuation = &s.similarMore
	}
	token := *continuation
	if token == "" || a.pageMore.busy() {
		return
	}
	searching, home, podcast := r.id == routeSearch, r.id == routeHome, r.id == routePodcast
	*continuation, s.moreErr = "", ""
	p := a.page.Peek()
	if p.refresh != nil {
		// What comes next belongs after what is shown, not after a new page.
		p.refresh, p.land = nil, nil
		a.pageLoad.stop()
	}
	p.changed()
	client := a.client()
	startTask(a, &a.pageMore, moreTimeout, func(ctx context.Context) (moreItems, error) {
		if searching {
			result, err := client.ContinueSearch(ctx, token)
			if err != nil {
				return moreItems{}, err
			}
			return moreItems{items: result.Items, next: result.ContinuationToken}, nil
		}
		continueBrowse := client.ContinueBrowse
		if podcast {
			continueBrowse = client.ContinuePodcast
		}
		result, err := continueBrowse(ctx, token)
		if err != nil {
			return moreItems{}, err
		}
		return moreItems{items: result.Items, sections: result.Sections, next: result.ContinuationToken}, nil
	}, func(more moreItems, err error) {
		defer p.changed()
		if err != nil {
			*continuation, s.moreErr = token, err.Error()
			return
		}
		if len(more.items) == 0 && len(more.sections) == 0 {
			*continuation, s.moreErr = token, "The continuation returned no content."
			return
		}
		switch {
		case home && len(more.sections) > 0:
			s.sections = append(s.sections, more.sections...)
		case r.id == routePlaylist && len(more.sections) > 0:
			for _, section := range more.sections {
				s.similar = append(s.similar, section.Items...)
			}
			s.similarMore = more.next
			s.similarShown = max(s.similarShown, min(suggestionsShown, len(s.similar)))
		case len(s.sections) > 0:
			last := &s.sections[len(s.sections)-1]
			last.Items = append(last.Items, more.items...)
		default:
			s.items = append(s.items, more.items...)
		}
		if !suggestions {
			s.more = more.next
		}
	})
}

const suggestionsShown = 5

func (a *app) moreSimilar() {
	s := a.pageState()
	if s.similarShown < len(s.similar) {
		s.similarShown = min(s.similarShown+suggestionsShown, len(s.similar))
		a.page.Peek().changed()
		return
	}
	a.loadMore()
}

func failure(err error) (msg string, offline bool) {
	return firstLine(err.Error()), errors.Is(err, youtube.ErrUnreachable)
}

func (a *app) retry() {
	if r, _ := a.route(); r.id == routeSearch {
		a.runSearch(a.search.submitted, a.search.params)
		return
	}
	a.reloadPage()
}

func (a *app) reloadPage() {
	location := ui.Untrack(a.router.Location)
	a.pages.Delete(location)
	a.location = ""
	a.onNavigate()
	a.location = location
}

func (a *app) activate(item youtube.MusicItem, tracks []youtube.MusicItem) {
	a.activateAt(item, tracks, slices.IndexFunc(tracks, func(t youtube.MusicItem) bool { return t.VideoID == item.VideoID }))
}

func (a *app) activateAt(item youtube.MusicItem, tracks []youtube.MusicItem, index int) {
	target := item.Target()
	switch target.Kind {
	case youtube.TargetTrack:
		index = max(index, 0)
		options, source := a.queueContext(index)
		a.playFrom(item, tracks, index, options, source)
	case youtube.TargetAlbum, youtube.TargetPlaylist, youtube.TargetArtist, youtube.TargetPodcast:
		a.openTarget(target, detail{title: item.Title, subtitle: item.Subtitle, art: item.Thumbnail})
	case youtube.TargetNone:
	}
}

func firstLine(text string) string {
	text, _, _ = strings.Cut(text, "\n")
	return text
}
