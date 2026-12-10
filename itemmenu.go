package main

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

type itemMenu struct {
	open      *ui.Signal[bool]
	key       *ui.Signal[string]
	atPointer *ui.Signal[bool]
	x, y      *ui.Signal[float32]
	copying   *ui.Signal[bool]
	// entered is whether the pointer has gone onto an entry of the menu since
	// it opened: the row it opened from stops holding its hover then.
	entered *ui.Signal[bool]
}

func newItemMenu() itemMenu {
	return itemMenu{
		open: ui.NewSignal(false), key: ui.NewSignal(""), atPointer: ui.NewSignal(false),
		x: ui.NewSignal(float32(0)), y: ui.NewSignal(float32(0)), copying: ui.NewSignal(false), entered: ui.NewSignal(false),
	}
}

// opened follows whether the menu of key is open.
func (m *itemMenu) opened(key string) bool { return m.open.Get() && m.key.Get() == key }

func (m *itemMenu) show(key string, atPointer bool, x, y float32) {
	m.key.Set(key)
	m.atPointer.Set(atPointer)
	m.copying.Set(false)
	m.entered.Set(false)
	if atPointer {
		m.x.Set(x)
		m.y.Set(y)
	}
	m.open.Set(true)
}

func (m *itemMenu) close() { m.open.Set(false) }

// menuOpen follows whether the menu of key is open. Show the menu in a
// ui.Show on it, made where the element that anchors it is:
//
//	ui.Show(a.menuOpen(key), func() {
//		pointer, has := a.menu.pointerAnchor(key)
//		a.cardMenu(a.menu.anchor(button, pointer, has), key, item, queue)
//	})
//
// The menu is made anew each time it opens, so what its entries say is
// what is true then.
func (a *app) menuOpen(key string) *ui.Memo[bool] {
	return ui.NewMemo(func() bool { return a.menu.opened(key) })
}

// menuPointer opens the menu of key at the pointer when the secondary button
// goes down on an element; rel is the element the anchor is placed in.
func (a *app) menuPointer(rel ui.Element, key string) func(ev ui.PointerEvent) {
	return func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 1 {
			b := rel.Bounds()
			a.menu.show(key, true, ev.Window.X-b.X, ev.Window.Y-b.Y)
			a.sync()
		}
	}
}

// menuShortcut opens the menu of key from the keyboard, Shift+F10, while the
// focus is in el.
func (a *app) menuShortcut(el ui.Element, key string) {
	el.OnShortcut(ui.Shift, ui.KeyF10, a.on(func() { a.menu.show(key, false, 0, 0) }))
}

// menuSignal is the open signal of a menu being made: true from the start,
// and a.menu closes when the popover sets it to false (Escape, a press
// outside).
func (a *app) menuSignal() *ui.Signal[bool] {
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(v, _ bool) {
		if !v {
			a.menu.close()
			a.sync()
		}
	})
	return open
}

// menuEntry is a menu item that runs fn, then the menu closes.
func (a *app) menuEntry(item ui.Element, fn func()) {
	item.OnHover(func(in bool) {
		if in {
			a.menu.entered.Set(true)
		}
	})
	item.OnClick(a.on(func() {
		fn()
		a.menu.close()
	}))
}

// copying follows whether the menu shows its copy page.
func (a *app) menuCopying() *ui.Memo[bool] {
	return ui.NewMemo(a.menu.copying.Get)
}

func (m *itemMenu) pointerAnchor(key string) (ui.Element, bool) {
	if !m.atPointer.Peek() || m.key.Peek() != key {
		return ui.Element{}, false
	}
	return ui.Box().Style(s.Width(0), s.Height(0), s.Attach(s.AnchorTopLeft, s.AnchorTopLeft), s.Left(m.x.Peek()), s.Top(m.y.Peek())), true
}

func (m *itemMenu) anchor(button, pointer ui.Element, hasPointer bool) ui.Element {
	if m.atPointer.Peek() && hasPointer {
		return pointer
	}
	return button
}

func (a *app) cardMenu(anchor ui.Element, key string, item youtube.MusicItem, queue []youtube.MusicItem) {
	c := ui.Current()
	a.rememberCover(strings.TrimSuffix(key, "-menu"), item)
	target := item.Target()
	if target.Kind == youtube.TargetTrack {
		a.songMenu(anchor, key, item, songOptions{})
		return
	}
	m3.Menu(anchor, a.menuSignal(), 232, func() {
		label := ""
		icon := m3.IconChevronRight
		switch target.Kind {
		case youtube.TargetAlbum:
			label, icon = "Open album", m3.IconAlbum
		case youtube.TargetPlaylist:
			label, icon = "Open playlist", m3.IconQueue
		case youtube.TargetArtist:
			label, icon = "Go to artist", m3.IconPerson
		case youtube.TargetPodcast:
			label = "Open podcast"
		case youtube.TargetTrack, youtube.TargetNone:
		}
		if label != "" {
			a.menuEntry(m3.MenuItem(label, icon), func() { a.activate(item, queue) })
		}
		if target.Kind == youtube.TargetPlaylist {
			a.menuEntry(m3.MenuItem("Shuffle play", m3.IconShuffle), func() { a.playCollection(item, key, true) })
		}
		if library := item.InLibrary(); a.canSave(library) {
			label, icon := libraryLabel(library)
			a.menuEntry(m3.MenuItem(label, icon), func() { a.toggleLibrary(library, item.Title) })
		}
		if target.Kind == youtube.TargetAlbum || target.Kind == youtube.TargetPlaylist {
			a.menuEntry(m3.MenuItem("Start radio", m3.IconShuffle), func() { a.startRadio(item, key) })
		}
		if (target.Kind == youtube.TargetAlbum || target.Kind == youtube.TargetPlaylist) && a.downloads.dir != "" {
			if _, _, saved, _ := a.collectionDownload(target.ID); saved {
				a.menuEntry(m3.MenuItem("Remove download", m3.IconDelete), func() { a.removeCollectionDownload(target.ID) })
			} else {
				a.menuEntry(m3.MenuItem("Download", m3.IconDownload), func() {
					a.withCollectionTracks(item, key, true, func(songs []youtube.MusicItem, _ string) { a.downloadCollection(item, songs) })
				})
			}
		}
		if target.ID != "" {
			a.menuEntry(m3.MenuItem("Copy link", m3.IconCopy), func() {
				c.Clipboard().SetText(youtube.BrowseURL(target.ID))
				c.Toast("Link copied")
			})
		}
		if target.Kind == youtube.TargetPlaylist {
			a.menuEntry(m3.MenuItem("Delete playlist", m3.IconDelete), func() { a.askDeletePlaylist(target.ID, item.Title) })
		}
	})
}

func (a *app) songMenu(anchor ui.Element, key string, item youtube.MusicItem, o songOptions) {
	m3.Menu(anchor, a.menuSignal(), 232, func() {
		entry := func(label string, icon *ui.SVG) ui.Element {
			return m3.MenuItem(label, icon).Style(s.Height(40))
		}
		// run is an entry that does fn and closes the menu.
		run := func(label string, icon *ui.SVG, fn func()) { a.menuEntry(entry(label, icon), fn) }
		ui.Show(a.menuCopying(), func() {
			a.copyMenuPage(entry, item)
		}, func() {
			if artistID := item.ArtistID(); artistID != "" {
				run("Go to artist", m3.IconPerson, func() {
					a.openTarget(youtube.Target{Kind: youtube.TargetArtist, ID: artistID}, detail{})
				})
			}
			if artistID, name := item.PrimaryArtist(); artistID != "" {
				if a.artistIsBlocked(artistID) {
					run("Unblock artist", m3.IconBlock, func() { a.unblockArtist(artistID) })
				} else {
					run("Block artist", m3.IconBlock, func() { a.blockArtist(artistID, name) })
				}
			}
			if o.list == "queue" {
				a.queueMenuItems(o.position, entry)
			} else {
				run("Play next", m3.IconNext, func() { a.enqueue(item, true) })
				run("Add to queue", m3.IconQueue, func() { a.enqueue(item, false) })
			}
			if a.canLike(item) {
				label, icon := likeLabel(item)
				run(label, icon, func() { a.toggleLike(item) })
				label = "Dislike"
				if item.Like == youtube.Disliked {
					label = "Remove dislike"
				}
				run(label, m3.IconThumbDown, func() { a.toggleRating(item, youtube.Disliked) })
			}
			if library, ok := a.songLibrary(item); ok {
				label, icon := songLibraryLabel(library)
				run(label, icon, func() { a.toggleSongLibrary(item) })
			}
			run("Start radio", m3.IconShuffle, func() { a.startRadio(item, key) })
			if item.VideoID != "" {
				run("Add to playlist", m3.IconLibrary, func() { a.openAddToPlaylist(item) })
			}
			if a.canDownload(item) {
				if a.isDownloaded(item.VideoID) || a.downloading(item.VideoID) {
					run("Remove download", m3.IconDelete, func() { a.removeDownload(item.VideoID) })
				} else {
					run("Download", m3.IconDownload, func() { a.downloadSong(item) })
				}
			}
			if r, playlistID := a.route(); item.VideoID != "" && item.PlaylistSetID != "" && r.id == routePlaylist {
				run("Remove from playlist", m3.IconClose, func() { a.removeFromPlaylist(playlistID, item) })
			}
			entry("Copy", m3.IconCopy).OnClick(a.on(func() { a.menu.copying.Set(true) }))
			if item.VideoID != "" && item.VideoID == a.current.Peek().VideoID {
				run("Playback details", m3.IconSettings, func() { a.nerd.Set(true) })
			}
		})
	})
}

func (a *app) copyMenuPage(entry func(string, *ui.SVG) ui.Element, item youtube.MusicItem) {
	c := ui.Current()
	sc := m3.Live()
	ui.Row().Style(s.Height(48), s.Gap(4), s.Align(s.Center)).Children(func() {
		m3.IconButton(m3.IconButtonSpec{
			Icon: m3.IconChevronLeft, Label: "Back to the song menu", Size: m3.Small40, Key: "copy-back",
			OnClick: a.on(func() { a.menu.copying.Set(false) }),
		})
		m3.EmphasizedText(m3.LabelLarge, "Copy").Style(s.TextColor(sc.OnSurface))
	})
	copier := func(label string, icon *ui.SVG, text, toast string) {
		a.menuEntry(entry(label, icon), func() {
			c.Clipboard().SetText(text)
			c.Toast(toast)
		})
	}
	if title := item.Title; title != "" {
		copier("Copy title", m3.IconMusicNote, title, "Title copied")
	}
	artist := item.Artists
	if artist == "" {
		artist = item.Artist
	}
	if artist != "" {
		copier("Copy artist", m3.IconPerson, artist, "Artist copied")
	}
	copier("Copy link", m3.IconCopy, youtube.WatchURL(item.VideoID), "Link copied")
}

func (a *app) queueMenuItems(index int, entry func(string, *ui.SVG) ui.Element) {
	q := &a.queue
	run := func(label string, icon *ui.SVG, fn func()) { a.menuEntry(entry(label, icon), fn) }
	if selected := a.selectedQueueIndices(); len(selected) > 1 {
		run("Remove "+strconv.Itoa(len(selected))+" tracks", m3.IconClose, a.removeSelectedFromQueue)
		return
	}
	if index == q.index() || index >= q.len() {
		return
	}
	run("Play next", m3.IconNext, func() { a.playNextInQueue(index) })
	if index > 0 {
		run("Move up", m3.IconExpandLess, func() { a.shiftInQueue(index, -1) })
	}
	if index < q.len()-1 {
		run("Move down", m3.IconExpandMore, func() { a.shiftInQueue(index, 1) })
	}
	run("Remove from queue", m3.IconClose, func() { a.removeFromQueue(index) })
}

func (a *app) heroMenu(anchor ui.Element) {
	c := ui.Current()
	r, id := a.route()
	m3.Menu(anchor, a.menuSignal(), 232, func() {
		if r.target != youtube.TargetPodcast {
			a.menuEntry(m3.MenuItem("Start radio", m3.IconShuffle), a.startRadioPage)
			a.menuEntry(m3.MenuItem("Shuffle play", m3.IconShuffle), a.shufflePage)
		}
		if id != "" {
			a.menuEntry(m3.MenuItem("Copy link", m3.IconCopy), func() {
				c.Clipboard().SetText(youtube.BrowseURL(id))
				c.Toast("Link copied")
			})
		}
		if r.id == routePlaylist {
			a.menuEntry(m3.MenuItem("Delete playlist", m3.IconDelete), func() { a.askDeletePlaylist(id, a.page.Peek().detail.title) })
		}
	})
}
