package main

import (
	"slices"
	"strings"
	"time"

	"github.com/elianiva/meiro/internal/localplaylist"
	"github.com/elianiva/meiro/internal/offline"
	"github.com/elianiva/meiro/youtube"
)

// localPlaylists are the playlists on this device. They need no account, and
// no request to list or change them.
type localPlaylists struct {
	path    string
	lib     localplaylist.Library
	writer  localplaylist.Writer
	version int // changes with lib, for the rows of the library
}

func (a *app) openLocalPlaylists(path string) {
	a.local.path, a.local.lib = path, localplaylist.Read(path)
	a.local.version++
	a.touch(a.t.library)
}

func (a *app) saveLocalPlaylists() {
	a.local.version++
	a.local.writer.Save(a.local.path, a.local.lib)
	a.touch(a.t.library)
}

func (a *app) localPlaylistItems() []youtube.MusicItem {
	items := make([]youtube.MusicItem, len(a.local.lib.Playlists))
	for i, list := range a.local.lib.Playlists {
		items[i] = list.Item()
	}
	return items
}

// showLocalPlaylist puts a playlist on this device in p, its page.
func (a *app) showLocalPlaylist(p *pageData, r *route, id, path string) {
	p.refresh = nil
	list, ok := a.local.lib.Playlist(id)
	if !ok {
		p.feed, p.loadedAt = pageState{err: "This playlist is no longer on this device."}, time.Time{}
		p.changed()
		return
	}
	likes := make(map[string]youtube.LikeStatus)
	p.feed.each(func(song *youtube.MusicItem) { likes[song.VideoID] = song.Like })
	// The page rates its songs in place, and a save may be reading the list's.
	songs := slices.Clone(list.Songs)
	for i := range songs {
		songs[i].Like = likes[songs[i].VideoID]
	}
	item := list.Item()
	p.detail = detail{title: item.Title, subtitle: item.Subtitle, art: item.Thumbnail}
	p.feed.err = ""
	a.applyPage(p, r, path, a.client(), &youtube.BrowseResult{Items: songs})
	a.syncCollectionDownload(p, r, id)
}

// localPlaylistEdited saves a playlist that changed, and brings its pages in
// line, those kept for going back included.
func (a *app) localPlaylistEdited(id string) {
	a.saveLocalPlaylists()
	show := func(location string, p *pageData) {
		if r, at := a.routeAt(location); isPlaylistPage(r, at, id) {
			path, _, _ := strings.Cut(location, "?")
			a.showLocalPlaylist(p, r, at, path)
		}
	}
	shown := a.page.Peek()
	for location, p := range a.pages.All() {
		if p != shown {
			show(location, p)
		}
	}
	show(a.location, shown)
}

func (a *app) renameLocalPlaylist(id, title string) {
	a.local.lib.Rename(id, title)
	a.localPlaylistEdited(id)
	if c, ok := a.downloads.lib.Collection(id); ok {
		c.Item.Title = title
		a.downloads.lib.AddCollection(offline.Collection{Item: c.Item, Tracks: c.Tracks})
		a.saveDownloads()
	}
}

// deleteLocalPlaylist also removes the playlist's download: no page would show
// it any more.
func (a *app) deleteLocalPlaylist(id string) {
	a.local.lib.Delete(id)
	a.saveLocalPlaylists()
	a.removeCollectionDownload(id)
	a.forgetPlaylist(id)
}
