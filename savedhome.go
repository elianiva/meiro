package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/fsutil"
	"github.com/elianiva/meiro/internal/secretfile"
	"github.com/elianiva/meiro/youtube"
)

const (
	savedHomeVersion = 1
	// savedHomeShelves keeps the file small when "Show more" made Home long.
	// A first load has about five shelves, and three fit in the window.
	savedHomeShelves = 10
	// savedHomeBytes is more than ten shelves take, about 90 KB. A file beyond
	// it is damaged.
	savedHomeBytes = 1 << 20
	// homeSettle is how long Home takes no clicks after other cards came under
	// the pointer: a click so soon was meant for what was there before.
	homeSettle = 300 * time.Millisecond
)

// savedHome is Home as the file keeps it.
type savedHome struct {
	Version int `json:"version"`
	// Account is homeAccount of the account and channel the page came from,
	// empty for nobody signed in.
	Account string       `json:"account"`
	Shelves []savedShelf `json:"shelves"`
}

type savedShelf struct {
	Title string      `json:"title"`
	Kind  string      `json:"kind"`
	Items []savedItem `json:"items"`
}

// savedItem adds what the JSON of an item leaves out and Home uses: ratings,
// for the menus and for skipping disliked songs, what the library has, and
// how far an episode played.
type savedItem struct {
	youtube.MusicItem
	Like     youtube.LikeStatus    `json:"like,omitempty"`
	Library  *youtube.LibraryState `json:"library,omitempty"`
	Progress int                   `json:"progress,omitempty"`
}

// homeStore keeps the last Home in a file, to show it at the next start.
type homeStore struct {
	path   string
	writer fsutil.Writer
	// written is what the file has. Only the writer uses it once Home shows.
	written []byte
	// account and sections are what the file has or is about to have. No
	// sections means no file.
	account  string
	sections []youtube.MusicSection
	// public is set once it is known that no account's session is about to be
	// restored. Until then a Home loaded without one must not replace the
	// account's.
	public bool
	told   bool // said that the saved Home could not be refreshed
}

// homeAccount names an account and channel in the file. The session is part
// of it, so a Home saved under one sign-in does not show under another even
// if the settings and the cookie on disk disagree.
func homeAccount(auth *youtube.CookieAuth, from sessionSource) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\n%d\n%s\n%s", auth.SessionSecret(), from.accountIndex, from.channel, strings.ToLower(from.email)))
	return hex.EncodeToString(sum[:])
}

func (a *app) homeAccountOf(s *session) string {
	return homeAccount(s.cookieAuth(), sessionSource{channel: s.channel, accountIndex: s.accountIndex, email: a.settings.AccountEmail})
}

func copySections(sections []youtube.MusicSection) []youtube.MusicSection {
	out := slices.Clone(sections)
	for i := range out {
		out[i].Items = slices.Clone(out[i].Items)
	}
	return out
}

// readSavedHome reads the file, without a Home if there is none it can use.
func readSavedHome(path string) (data []byte, account string, sections []youtube.MusicSection) {
	info, err := os.Stat(path)
	if err == nil && (!info.Mode().IsRegular() || info.Size() > savedHomeBytes) {
		err = fmt.Errorf("%s is no saved Home: %v, %d bytes", path, info.Mode(), info.Size())
	}
	if err == nil {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("reading the saved Home: %v", err)
		}
		return nil, "", nil
	}
	var home savedHome
	if err := json.Unmarshal(data, &home); err != nil || home.Version != savedHomeVersion {
		log.Printf("the saved Home in %s is not readable (version %d): %v", path, home.Version, err)
		return data, "", nil
	}
	for _, shelf := range home.Shelves {
		if len(shelf.Items) == 0 {
			continue
		}
		section := youtube.MusicSection{Title: shelf.Title, Kind: shelf.Kind, Items: make([]youtube.MusicItem, len(shelf.Items))}
		for i, item := range shelf.Items {
			section.Items[i] = item.MusicItem
			section.Items[i].Like, section.Items[i].Library, section.Items[i].ProgressPercent = item.Like, item.Library, item.Progress
		}
		sections = append(sections, section)
	}
	return data, home.Account, sections
}

func encodeHome(account string, sections []youtube.MusicSection) ([]byte, error) {
	home := savedHome{Version: savedHomeVersion, Account: account}
	for _, section := range sections {
		shelf := savedShelf{Title: section.Title, Kind: section.Kind, Items: make([]savedItem, len(section.Items))}
		for i, item := range section.Items {
			shelf.Items[i] = savedItem{MusicItem: item, Like: item.Like, Library: item.Library, Progress: item.ProgressPercent}
		}
		home.Shelves = append(home.Shelves, shelf)
	}
	return json.Marshal(home)
}

// write brings the file in step with h, if it is not.
func (h *homeStore) write() {
	path, account, sections := h.path, h.account, copySections(h.sections)
	h.writer.Save(0, "saving Home", func() error {
		removeCutWrites(path)
		data, err := encodeHome(account, sections)
		if err != nil || bytes.Equal(data, h.written) {
			return err
		}
		if err := fsutil.WriteFileAtomic(path, data, 0o600); err != nil {
			// This may stand in for a removal: leave no other account's Home.
			h.written = nil
			_ = os.Remove(path)
			return err
		}
		h.written = data
		return nil
	})
}

// removeCutWrites removes what a crash during a write left beside the file.
// The writer calls it before each write too, which can take the place of a
// removal.
func removeCutWrites(path string) {
	cut, _ := filepath.Glob(path + ".*.tmp")
	for _, file := range cut {
		if err := os.Remove(file); err != nil {
			log.Printf("removing %s: %v", file, err)
		}
	}
}

// forget removes the file.
func (h *homeStore) forget() {
	h.account, h.sections = "", nil
	if h.path == "" {
		return
	}
	path := h.path
	h.writer.Save(0, "removing the saved Home", func() error {
		h.written = nil
		removeCutWrites(path)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	})
}

// each calls fn with every item of the saved Home, and saves it again if fn
// changed what a rating or the library says of one.
func (h *homeStore) each(fn func(*youtube.MusicItem)) {
	changed := false
	for i := range h.sections {
		items := h.sections[i].Items
		for j := range items {
			like, library := items[j].Like, items[j].Library
			fn(&items[j])
			changed = changed || items[j].Like != like || items[j].Library != library
		}
	}
	if changed {
		h.write()
	}
}

// saveHome keeps a Home that client loaded for the next start.
func (a *app) saveHome(client *youtube.Client, page *youtube.BrowseResult) {
	s, h := a.account.session.Peek(), &a.home
	if h.path == "" || client != a.client() || len(page.Sections) == 0 || s == nil && !h.public {
		return
	}
	h.account = ""
	if s != nil {
		h.account = a.homeAccountOf(s)
	}
	h.sections = copySections(page.Sections[:min(len(page.Sections), savedHomeShelves)])
	h.write()
}

// offerSavedHome shows the Home of the last run if it belongs to the session
// being restored, or if there is none (err is ErrNotSaved) and it came from
// nobody's. It runs off the main thread, as part of the restore ctx is of.
func (a *app) offerSavedHome(ctx context.Context, cookie string, err error, from sessionSource) {
	path, account := a.home.path, ""
	if path == "" || err != nil && !errors.Is(err, secretfile.ErrNotSaved) {
		return
	}
	if err == nil {
		auth, err := youtube.NewCookieAuth(cookie, youtube.CookieOptions{})
		if err != nil {
			return
		}
		account = homeAccount(auth, from)
	}
	data, owner, sections := readSavedHome(path)
	a.update(func() {
		if ctx.Err() != nil {
			return
		}
		h := &a.home
		h.public = account == ""
		h.written = data
		switch {
		case data == nil:
		case sections == nil || owner != account:
			h.forget()
		default:
			h.account, h.sections = owner, sections
			a.showSavedHome() //nolint:contextcheck // Its refresh outlives the restore.
		}
	})
}

// showSavedHome puts the saved Home where Home still loads or failed to.
func (a *app) showSavedHome() {
	r, path := routeByID(routeHome), navID(routeHome)
	shown := a.location == path
	old, ok := a.pages.Peek(path)
	if shown {
		old, ok = a.page.Peek(), true
	}
	if ok && old.loaded() {
		return
	}
	p := newPageData()
	p.saved = true
	p.feed.sections = copySections(a.home.sections)
	p.loadedAt = time.Now().Add(-pageCacheTTL)
	if !shown {
		a.pages.Put(path, p)
		return
	}
	p.refresh = func() { a.loadBehind(p, r, "", path) }
	a.page.Set(p)
	a.refreshPage()
}

// savedHomePage is the page that still shows the saved Home, on screen or kept,
// nil if there is none.
func (a *app) savedHomePage() *pageData {
	if p := a.page.Peek(); p.saved {
		return p
	}
	if p, ok := a.pages.Peek(navID(routeHome)); ok && p.saved {
		return p
	}
	return nil
}

// forgetSavedHome deletes the saved Home and takes it off the screen.
func (a *app) forgetSavedHome() {
	saved := a.savedHomePage()
	a.home.forget()
	a.home.public = true
	switch {
	case saved == nil:
	case saved == a.page.Peek():
		a.reloadPage()
	default:
		a.pages.Delete(navID(routeHome))
	}
}

// awaitsSession says that p shows an account's saved Home whose session is
// still being restored: what loads without it is not that account's Home.
func (a *app) awaitsSession(p *pageData) bool {
	return p.saved && a.home.account != "" && a.account.restore.busy()
}

// homeRefreshFailed tells once that Home is the last run's. A page that went
// old in this run stays without a word, as its reader saw it load.
func (a *app) homeRefreshFailed(p *pageData) {
	if p.saved && !a.home.told {
		a.home.told = true
		a.say("Could not refresh Home. It shows what loaded last time.")
	}
}

// replaceHome has land put a new Home in p. While someone is further down
// the page, along a shelf or in a menu, it waits until they are back.
func (a *app) replaceHome(p *pageData, page *youtube.BrowseResult, land func()) {
	put := func() {
		// Without a window yet, there is nothing to click.
		if a.ctx != nil && !sameShelves(p.feed.sections, page.Sections) {
			a.homeSettling.Set(true)
			a.ctx.After(homeSettle, func() { a.homeSettling.Set(false) })
		}
		land()
	}
	if !ui.Untrack(func() bool { return a.homeInUse(p) }) {
		put()
		return
	}
	p.land = put
	if p.feed.more == "" {
		p.feed.more = page.ContinuationToken
		p.touch()
	}
}

// homeInUse follows whether p would lose the place someone has in it.
func (a *app) homeInUse(p *pageData) bool {
	if a.menu.open.Get() || p.scroll.Y() > 0 {
		return true
	}
	for i := range p.feed.sections {
		if a.carousel(shelfKey(navID(routeHome), i)).X() > 0 {
			return true
		}
	}
	return false
}

// watchHome lets a Home that waits land once nobody is in the old one.
func (a *app) watchHome(p *pageData) {
	ui.Watch(func() bool { a.pageRev(); return a.homeInUse(p) }, func(inUse, _ bool) {
		if !inUse && p.land != nil {
			p.land()
		}
	})
}

// sameShelves says that every card of b is where a has it.
func sameShelves(a, b []youtube.MusicSection) bool {
	return slices.EqualFunc(a, b, func(x, y youtube.MusicSection) bool {
		return x.Title == y.Title && slices.EqualFunc(x.Items, y.Items, func(i, j youtube.MusicItem) bool { return i.Target() == j.Target() })
	})
}
