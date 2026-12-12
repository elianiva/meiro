package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

const newPlaylistID = "new-playlist"

var newPlaylistItem = youtube.MusicItem{ID: newPlaylistID, Title: "New playlist"}

func isNewPlaylist(item youtube.MusicItem) bool { return item.ID == newPlaylistID }

type newPlaylistState struct {
	open *ui.Signal[bool]
	name *ui.Signal[string]
	song youtube.MusicItem
	busy *ui.Signal[bool]
	err  *ui.Signal[string]
}

const writeTimeout = time.Minute

func (a *app) openNewPlaylist(song youtube.MusicItem) {
	a.newPlaylist.Set(&newPlaylistState{open: ui.NewSignal(true), name: ui.NewSignal(""), song: song, busy: ui.NewSignal(false), err: ui.NewSignal("")})
}

func (a *app) createNewPlaylist() {
	d := a.newPlaylist.Peek()
	if d == nil {
		return
	}
	name := strings.TrimSpace(d.name.Peek())
	if d.busy.Peek() || name == "" {
		return
	}
	client, song := a.client(), d.song
	d.busy.Set(true)
	d.err.Set("")
	type created struct {
		id  string
		err error
	}
	spawn(a, func() created {
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		id, err := client.CreatePlaylist(ctx, name, song.VideoID)
		return created{id, err}
	}, func(r created) {
		d.busy.Set(false)
		open := a.newPlaylist.Peek() == d
		switch {
		case r.err != nil && open:
			d.err.Set(r.err.Error())
		case r.err != nil:
			a.say("Could not create “" + name + "”: " + firstLine(r.err.Error()))
		default:
			a.showPlaylist(r.id, name)
			if open {
				a.newPlaylist.Set(nil)
			}
			msg := "Created “" + name + "”"
			if song.VideoID != "" {
				msg = "Added “" + song.Title + "” to “" + name + "”"
			}
			a.say(msg)
		}
	})
}

func (a *app) newPlaylistDialog() {
	d := a.newPlaylist.Peek()
	if d == nil {
		return
	}
	ui.Watch(d.open.Get, func(v, _ bool) {
		if !v && a.newPlaylist.Peek() == d {
			a.newPlaylist.Set(nil)
		}
	})
	sc := m3.Live()
	m3.Dialog(d.open, 480, func() {
		m3.EmphasizedText(m3.HeadlineSmall, "New playlist")
		if song := d.song; song.VideoID != "" {
			m3.Text(m3.BodyMedium, "It will hold “"+song.Title+"”.").Style(s.TextColor(sc.OnSurfaceVariant), s.SingleLine(true))
		}
		m3.Text(m3.BodyMedium, "Meiro makes it private to your account.").Style(s.TextColor(sc.OnSurfaceVariant))
		m3.TextField(m3.TextFieldSpec{
			Value: d.name, Label: "Name", Key: "playlist-name", AutoFocus: true,
			Container: sc.SurfaceContainerHigh, OnSubmit: a.on(a.createNewPlaylist),
		})
		region(a, "the new playlist dialog's state", func() dialogKey {
			return dialogKey{busy: d.busy.Get(), err: d.err.Get(), disabled: strings.TrimSpace(d.name.Get()) == ""}
		}, func(k dialogKey) {
			if k.err != "" {
				m3.Text(m3.BodyMedium, k.err).Style(s.TextColor(sc.Error), s.MaxLines(4))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
				if k.busy {
					m3.LoadingIndicator(40, false)
				}
				m3.Button(m3.ButtonSpec{Label: "Cancel", Kind: m3.TextOnly, Key: "cancel-new-playlist", OnClick: func() { a.newPlaylist.Set(nil) }})
				m3.Button(m3.ButtonSpec{Label: "Create", Disabled: k.busy || k.disabled, Key: "create-playlist", OnClick: a.on(a.createNewPlaylist)})
			})
		})
	})
}

func (a *app) showPlaylist(id, name string) {
	if r, _ := a.route(); id == "" || r.id != routeLibrary || name == "" {
		return
	}
	item := youtube.MusicItem{ID: "VL" + id, BrowseID: "VL" + id, Title: name, Subtitle: "Playlist"}
	feed := &a.page.Peek().feed
	if len(feed.sections) == 0 {
		feed.items = append([]youtube.MusicItem{item}, feed.items...)
	} else {
		feed.sections[0].Items = append([]youtube.MusicItem{item}, feed.sections[0].Items...)
	}
	a.page.Peek().changed()
}

type deletePlaylistState struct {
	open  *ui.Signal[bool]
	id    string
	title string
	busy  *ui.Signal[bool]
	err   *ui.Signal[string]
}

func (a *app) askDeletePlaylist(id, title string) {
	if id == "" {
		return
	}
	a.deletePlaylist.Set(&deletePlaylistState{open: ui.NewSignal(true), id: id, title: title, busy: ui.NewSignal(false), err: ui.NewSignal("")})
}

func (a *app) deletePlaylistDialog() {
	d := a.deletePlaylist.Peek()
	if d == nil {
		return
	}
	ui.Watch(d.open.Get, func(v, _ bool) {
		if !v && a.deletePlaylist.Peek() == d {
			a.deletePlaylist.Set(nil)
		}
	})
	sc := m3.Live()
	m3.Dialog(d.open, 480, func() {
		m3.EmphasizedText(m3.HeadlineSmall, "Delete playlist")
		m3.Text(m3.BodyMedium, playlistName(d.title)+" is deleted from your account, and this cannot be undone.").Style(s.TextColor(sc.OnSurfaceVariant))
		region(a, "the delete playlist dialog's state", func() dialogKey {
			return dialogKey{busy: d.busy.Get(), err: d.err.Get()}
		}, func(k dialogKey) {
			if k.err != "" {
				m3.Text(m3.BodyMedium, k.err).Style(s.TextColor(sc.Error), s.MaxLines(4))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
				if k.busy {
					m3.LoadingIndicator(40, false)
				}
				m3.Button(m3.ButtonSpec{Label: "Cancel", Kind: m3.TextOnly, Key: "cancel-delete-playlist", OnClick: func() { a.deletePlaylist.Set(nil) }})
				m3.Button(m3.ButtonSpec{Label: "Delete", Kind: m3.Filled, Disabled: k.busy, Key: "confirm-delete-playlist", OnClick: a.on(a.confirmDeletePlaylist)})
			})
		})
	})
}

func (a *app) confirmDeletePlaylist() {
	d := a.deletePlaylist.Peek()
	if d == nil || d.busy.Peek() {
		return
	}
	client, id, title := a.client(), d.id, d.title
	finish := a.startDesktopPlaylistWrite(id)
	if finish == nil {
		d.err.Set(errMCPLibraryBusy.Error())
		return
	}
	d.busy.Set(true)
	d.err.Set("")
	spawn(a, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		return client.DeletePlaylist(ctx, id)
	}, func(err error) {
		finish()
		open := a.deletePlaylist.Peek() == d
		d.busy.Set(false)
		switch {
		case err != nil && open:
			d.err.Set(writeFailure(err))
		case err != nil:
			a.say("Could not delete " + playlistName(title) + ": " + writeFailure(err))
		default:
			if open {
				a.deletePlaylist.Set(nil)
			}
			a.forgetPlaylist(id)
			switch strings.TrimSpace(title) {
			case "":
				a.say("Playlist deleted")
			default:
				a.say("Deleted “" + title + "”")
			}
		}
	})
}

func playlistName(title string) string {
	if title = strings.TrimSpace(title); title == "" {
		return "This playlist"
	}
	return "“" + title + "”"
}

func writeFailure(err error) string {
	line := firstLine(err.Error())
	line, _, _ = strings.Cut(line, ": {")
	return line
}

func (a *app) forgetPlaylist(id string) {
	gone := strings.TrimPrefix(id, "VL")
	same := func(item youtube.MusicItem) bool {
		return strings.TrimPrefix(item.Target().ID, "VL") == gone
	}
	if r, current := a.route(); r.id == routePlaylist && strings.TrimPrefix(current, "VL") == gone {
		a.navigate(routeLibrary)
		return
	}
	feed := &a.page.Peek().feed
	feed.items = slices.DeleteFunc(feed.items, same)
	for i := range feed.sections {
		feed.sections[i].Items = slices.DeleteFunc(feed.sections[i].Items, same)
	}
	a.knownPlaylists.items = slices.DeleteFunc(a.knownPlaylists.items, same)
	a.page.Peek().changed()
}

type addToPlaylistState struct {
	open      *ui.Signal[bool]
	item      youtube.MusicItem
	playlists *ui.Signal[[]youtube.MusicItem]
	rev       *ui.Signal[int]
	load      task
	// loading says the library is being fetched.
	loading *ui.Signal[bool]
	busy    *ui.Signal[bool]
	err     *ui.Signal[string]
}

const likedMusicID = "LM"

func (a *app) openAddToPlaylist(item youtube.MusicItem) {
	d := &addToPlaylistState{
		open: ui.NewSignal(true), item: item, playlists: ui.NewSignalFunc[[]youtube.MusicItem](nil, nil), rev: ui.NewSignal(0),
		loading: ui.NewSignal(true), busy: ui.NewSignal(false), err: ui.NewSignal(""),
	}
	client := a.client()
	if known := a.knownPlaylists; known.client == client {
		d.playlists.Set(known.items)
	}
	a.addToPlaylist.Set(d)
	startTask(a, &d.load, writeTimeout, func(ctx context.Context) (*youtube.BrowseResult, error) {
		return client.StreamLibrary(ctx, nil)
	}, func(library *youtube.BrowseResult, err error) {
		d.loading.Set(false)
		if err != nil {
			if len(d.playlists.Peek()) == 0 {
				d.err.Set(err.Error())
			}
			return
		}
		playlists := libraryPlaylists(library)
		d.playlists.Set(playlists)
		d.rev.Set(d.rev.Peek() + 1)
		a.knownPlaylists = knownPlaylists{client: client, items: playlists}
	})
}

type knownPlaylists struct {
	client *youtube.Client
	items  []youtube.MusicItem
}

func (a *app) dismissAddToPlaylist() {
	if d := a.addToPlaylist.Peek(); d != nil {
		d.load.stop()
		a.addToPlaylist.Set(nil)
	}
}

func libraryPlaylists(library *youtube.BrowseResult) []youtube.MusicItem {
	if library == nil {
		return nil
	}
	groups := make([][]youtube.MusicItem, 0, len(library.Sections)+1)
	for _, section := range library.Sections {
		groups = append(groups, section.Items)
	}
	if len(groups) == 0 && len(library.Items) > 0 {
		groups = append(groups, library.Items)
	}
	var playlists []youtube.MusicItem
	seen := make(map[string]bool)
	for _, items := range groups {
		for _, item := range items {
			target := item.Target()
			if target.Kind != youtube.TargetPlaylist || strings.TrimPrefix(target.ID, "VL") == likedMusicID || seen[target.ID] {
				continue
			}
			seen[target.ID] = true
			playlists = append(playlists, item)
		}
	}
	return playlists
}

func (a *app) removeFromPlaylist(playlistID string, item youtube.MusicItem) {
	finish := a.startDesktopPlaylistWrite(playlistID)
	if finish == nil {
		a.say(errMCPLibraryBusy.Error())
		return
	}
	client := a.client()
	spawn(a, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		return client.RemoveFromPlaylist(ctx, playlistID, item.PlaylistSetID)
	}, func(err error) {
		finish()
		if err != nil {
			a.say("Could not remove “" + item.Title + "” from playlist: " + firstLine(err.Error()))
			return
		}
		a.say("Removed “" + item.Title + "” from playlist")
		if route, currentID := a.route(); route.id == routePlaylist && currentID == playlistID {
			a.loadPage(route, playlistID)
		}
	})
}

func (a *app) choosePlaylist(playlist youtube.MusicItem) {
	d := a.addToPlaylist.Peek()
	target := playlist.Target()
	if d == nil || d.busy.Peek() || d.item.VideoID == "" || target.ID == "" {
		return
	}
	finish := a.startDesktopPlaylistWrite(target.ID)
	if finish == nil {
		d.err.Set(errMCPLibraryBusy.Error())
		return
	}
	client, item := a.client(), d.item
	d.busy.Set(true)
	d.err.Set("")
	spawn(a, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		return client.AddToPlaylist(ctx, target.ID, item.VideoID)
	}, func(err error) {
		finish()
		d.busy.Set(false)
		if a.client() != client {
			return
		}
		open := a.addToPlaylist.Peek() == d
		switch {
		case errors.Is(err, youtube.ErrAlreadyInPlaylist):
			if open {
				a.dismissAddToPlaylist()
			}
			a.say("“" + item.Title + "” is already in “" + playlist.Title + "”")
		case err != nil && open:
			d.err.Set(err.Error())
		case err != nil:
			a.say("Could not add “" + item.Title + "” to “" + playlist.Title + "”: " + firstLine(err.Error()))
		default:
			if open {
				a.dismissAddToPlaylist()
			}
			a.pages.Clear()
			if r, id := a.route(); r.id == routePlaylist && strings.TrimPrefix(id, "VL") == strings.TrimPrefix(target.ID, "VL") {
				a.loadPage(r, id)
			}
			a.say("Added “" + item.Title + "” to “" + playlist.Title + "”")
		}
	})
}

func (a *app) mcpLibraryWriting(key string) bool {
	op := a.mcpLibrary.write
	return op != nil && op.session == a.account.session.Peek() && op.writeKey == key
}

func (a *app) startDesktopPlaylistWrite(id string) func() {
	key := "playlist:" + strings.TrimPrefix(id, "VL")
	if a.mcpLibraryWriting(key) {
		return nil
	}
	if a.playlistWriting == nil {
		a.playlistWriting = make(map[string]int)
	}
	a.playlistWriting[key]++
	return func() {
		a.playlistWriting[key]--
		if a.playlistWriting[key] == 0 {
			delete(a.playlistWriting, key)
		}
	}
}

func (a *app) addToPlaylistDialog() {
	d := a.addToPlaylist.Peek()
	if d == nil {
		return
	}
	ui.Watch(d.open.Get, func(v, _ bool) {
		if !v && a.addToPlaylist.Peek() == d {
			a.dismissAddToPlaylist()
		}
	})
	sc := m3.Live()
	m3.Dialog(d.open, 480, func() {
		m3.EmphasizedText(m3.HeadlineSmall, "Add to playlist")
		if title := d.item.Title; title != "" {
			m3.Text(m3.BodyMedium, title).Style(s.TextColor(sc.OnSurfaceVariant), s.SingleLine(true))
		}
		region(a, "the add to playlist dialog's state", func() dialogKey {
			return dialogKey{busy: d.busy.Get(), err: d.err.Get(), playlists: len(d.playlists.Get()), rev: d.rev.Get(), loading: d.loading.Get()}
		}, func(k dialogKey) {
			switch {
			case k.playlists == 0 && k.loading:
				ui.Row().Style(s.Height(72), s.Align(s.Center), s.Justify(s.Center)).Children(func() { m3.LoadingIndicator(40, true) })
			case k.err != "":
				m3.Text(m3.BodyMedium, k.err).Style(s.TextColor(sc.Error), s.MaxLines(4))
			case k.playlists == 0:
				m3.Text(m3.BodyMedium, "You have no playlists yet.").Style(s.TextColor(sc.OnSurfaceVariant))
			default:
				playlists := d.playlists.Peek()
				ui.List(playlists, func(p youtube.MusicItem) string { return itemKey("add-to", p) }, func(p youtube.MusicItem, _ ui.ListRow) {
					a.playlistChoice(p)
				}).Style(s.Height(min(float32(len(playlists))*playlistChoiceHeight, 280)))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
				if k.busy {
					m3.LoadingIndicator(40, false)
				}
				m3.Button(m3.ButtonSpec{Label: "New playlist", Kind: m3.TextOnly, Key: "new-playlist-from-picker", OnClick: a.on(func() {
					song := d.item
					a.dismissAddToPlaylist()
					a.openNewPlaylist(song)
				})})
				m3.Button(m3.ButtonSpec{Label: "Cancel", Kind: m3.TextOnly, Key: "cancel-add-to-playlist", OnClick: a.on(a.dismissAddToPlaylist)})
			})
		})
	})
}

const playlistChoiceHeight = 58

func (a *app) playlistChoice(playlist youtube.MusicItem) {
	sc := m3.Live()
	row := ui.ButtonBase().Key(itemKey("add-to", playlist))
	row.Style(s.Height(56), s.Margin(0, 0, 2), s.PaddingX(8), s.Gap(12), s.Align(s.Center), s.Radius(m3.Large), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.FocusVisible(s.Background(s.Palette.Text.Alpha(m3.StateFocus))),
		s.Hover(s.Background(s.Palette.Text.Alpha(m3.StateHover))),
		s.Pressed(s.Background(s.Palette.Text.Alpha(m3.StatePress)))).
		Label("Add to " + playlist.Title)
	row.Children(func() {
		a.art(playlist.Thumbnail, 96, 40, m3.Small)
		m3.Text(m3.BodyLarge, playlist.Title).Style(s.Grow(1), s.SingleLine(true), s.TextColor(sc.OnSurface))
	})
	row.OnClick(a.on(func() { a.choosePlaylist(playlist) }))
}

const detailSearchWidth = 520

const detailSearchButton = 40

func (a *app) playlistSearch() {
	open := ui.NewSignal(a.detailSearchOpen)
	filter := ui.NewSignal(a.detailFilter)
	ui.Watch(open.Get, func(v, _ bool) { a.detailSearchOpen = v })
	ui.Watch(filter.Get, func(v, _ string) {
		if a.detailFilter != v {
			a.detailFilter = v
			a.page.Peek().touch()
			a.sync()
		}
	})
	closeSearch := func() {
		a.detailSearchHadFocus = false
		open.Set(false)
		filter.Set("")
	}
	grown := m3.Animate(func() float32 {
		if open.Get() {
			return 1
		}
		return 0
	}, m3.SpatialFast)
	maxWidth := func() float32 {
		width := float32(detailSearchWidth)
		if w := a.listWidth.Get(); w > 0 {
			width = min(width, w-48)
		}
		return width
	}
	control := ui.Row().Key("playlist-search").Style(s.MinWidth(0), s.Grow(1), s.Shrink(1),
		s.MaxWidth(func() float32 {
			if !open.Get() && grown.Get() < 0.02 {
				return detailSearchButton
			}
			return detailSearchButton + (maxWidth()-detailSearchButton)*min(max(grown.Get(), 0), 1)
		}))
	control.Children(func() {
		ui.Show(func() bool { return open.Get() || grown.Get() >= 0.02 }, func() {
			// The bar is as wide as the room it grows into, which follows the
			// list's width in place.
			bar, _ := m3.SearchBar(m3.SearchSpec{
				Value:       filter,
				Placeholder: "Search in this playlist",
				Key:         "playlist-search-bar",
				Focus:       &a.detailSearchField,
				Dismiss:     true,
				Underline:   true,
				NoClear:     true,
				OnDismiss:   closeSearch,
				OnFocus: func(focused bool) {
					if a.detailSearchHadFocus && !focused && filter.Peek() == "" {
						closeSearch()
						return
					}
					a.detailSearchHadFocus = focused
				},
			})
			bar.Style(s.MaxWidth(maxWidth))
		}, func() {
			m3.IconButton(m3.IconButtonSpec{
				Icon: m3.IconSearch, Label: "Search in this playlist",
				Kind: m3.StandardIcon, Size: m3.Small40, Key: "playlist-search-open",
				OnClick: func() {
					a.detailSearchHadFocus = false
					open.Set(true)
					ui.Flush()
					a.detailSearchField.Focus()
				},
			})
		})
	})
}

type dialogKey struct {
	busy      bool
	err       string
	disabled  bool
	playlists int
	rev       int
	loading   bool
}
