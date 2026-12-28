package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/offline"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

const downloadTimeout = 30 * time.Minute

type downloads struct {
	dir     string
	lib     offline.Library
	writer  offline.Writer
	queue   []*pendingSong
	active  *pendingSong
	pending map[string]*pendingSong // queue and active, by video ID
	job     task
	release func()
	version int
}

type pendingSong struct {
	item   youtube.MusicItem
	single bool
}

func (a *app) openDownloads(dir string) {
	a.downloads.dir = dir
	a.downloads.lib = offline.Read(dir)
	if a.downloads.pending == nil {
		a.downloads.pending = map[string]*pendingSong{}
	}
	a.downloads.version++
	a.touch(a.t.downloads)
}

func (a *app) downloaded(videoID string) string {
	d := &a.downloads
	song, ok := d.lib.Song(videoID)
	if !ok || d.dir == "" {
		return ""
	}
	return filepath.Join(d.dir, song.File)
}

func (a *app) isDownloaded(videoID string) bool {
	_, ok := a.downloads.lib.Song(videoID)
	return ok
}

func (a *app) downloading(videoID string) bool {
	return a.downloads.pending[videoID] != nil
}

func (a *app) canDownload(item youtube.MusicItem) bool {
	return a.downloads.dir != "" && item.VideoID != "" && item.IsTrack()
}

func (a *app) downloadSong(item youtube.MusicItem) {
	a.queueDownloads([]youtube.MusicItem{item}, true)
}

func (a *app) downloadCollection(item youtube.MusicItem, tracks []youtube.MusicItem) {
	d := &a.downloads
	if d.dir == "" || len(tracks) == 0 {
		return
	}
	songs := make([]youtube.MusicItem, 0, len(tracks))
	ids := make([]string, 0, len(tracks))
	seen := make(map[string]bool, len(tracks))
	for _, track := range tracks {
		if track.VideoID == "" || seen[track.VideoID] {
			continue
		}
		seen[track.VideoID] = true
		if track.Thumbnail == "" {
			track.Thumbnail = item.Thumbnail
		}
		songs = append(songs, track)
		ids = append(ids, track.VideoID)
	}
	d.lib.AddCollection(offline.Collection{Item: item, Tracks: ids})
	a.saveDownloads()
	a.queueDownloads(songs, false)
}

func (a *app) syncCollectionDownload(p *pageData, r *route, id string) {
	d := &a.downloads
	if d.dir == "" || (r.id != routeAlbum && r.id != routePlaylist) || p.feed.loading || p.feed.err != "" {
		return
	}
	collection, ok := d.lib.Collection(id)
	if !ok {
		return
	}
	tracks := tracksOf(&youtube.BrowseResult{Sections: p.feed.sections, Items: p.feed.items}, "")
	ids := make([]string, 0, len(tracks)+len(collection.Tracks))
	had := make(map[string]bool, len(collection.Tracks))
	for _, videoID := range collection.Tracks {
		had[videoID] = true
	}
	seen := make(map[string]bool, len(tracks))
	var added []youtube.MusicItem
	for _, track := range tracks {
		if track.VideoID == "" || seen[track.VideoID] {
			continue
		}
		seen[track.VideoID] = true
		ids = append(ids, track.VideoID)
		if had[track.VideoID] {
			continue
		}
		if track.Thumbnail == "" {
			track.Thumbnail = collection.Item.Thumbnail
		}
		added = append(added, track)
	}
	if len(added) == 0 {
		return
	}
	for _, videoID := range collection.Tracks {
		if !seen[videoID] {
			seen[videoID] = true
			ids = append(ids, videoID)
		}
	}
	d.lib.SetCollectionTracks(id, ids)
	a.saveDownloads()
	a.queueDownloads(added, false)
}

func (a *app) queueDownloads(items []youtube.MusicItem, single bool) {
	d := &a.downloads
	if d.dir == "" {
		return
	}
	for _, item := range items {
		if !a.canDownload(item) {
			continue
		}
		if song, ok := d.lib.Song(item.VideoID); ok {
			if single && !song.Single {
				song.Single = true
				d.lib.Add(song)
				a.saveDownloads()
			}
			continue
		}
		if p := d.pending[item.VideoID]; p != nil {
			p.single = p.single || single
			continue
		}
		p := &pendingSong{item: item, single: single}
		d.pending[item.VideoID] = p
		d.queue = append(d.queue, p)
	}
	a.nextDownload()
}

func (a *app) holdDownloadPower() {
	d := &a.downloads
	running := len(d.pending) > 0
	switch {
	case running && d.release == nil:
		d.release = a.keepRunning("Downloading songs")
	case !running && d.release != nil:
		d.release()
		d.release = nil
	}
}

func (a *app) nextDownload() {
	d := &a.downloads
	defer a.touch(a.t.downloads)
	if d.job.busy() || len(d.queue) == 0 {
		a.holdDownloadPower()
		return
	}
	d.active = d.queue[0]
	d.queue = slices.Delete(d.queue, 0, 1)
	a.holdDownloadPower()
	item, dir, streams := d.active.item, d.dir, a.streams
	startTask(a, &d.job, downloadTimeout, func(ctx context.Context) (string, error) {
		url, _, err := streams.Get(ctx, item.VideoID)
		if err != nil {
			return "", err
		}
		file, err := offline.Download(ctx, dir, item.VideoID, url)
		if err != nil {
			streams.Forget(item.VideoID)
			a.doubtPlayer(item.VideoID)
		}
		return file, err
	}, func(file string, err error) {
		single := d.active.single
		d.active = nil
		delete(d.pending, item.VideoID)
		if err != nil {
			log.Printf("downloads: could not download video_id=%s: %v", item.VideoID, err)
			a.say("Could not download “" + item.Title + "”")
		} else {
			d.lib.Add(offline.Song{Item: item, File: file, Single: single})
			a.saveDownloads()
		}
		a.nextDownload()
	})
}

// dropUnlisted takes the songs that left pending out of the queue, and stops
// the active one if it left too.
func (d *downloads) dropUnlisted() {
	left := func(p *pendingSong) bool { return d.pending[p.item.VideoID] == nil }
	d.queue = slices.DeleteFunc(d.queue, left)
	if d.active != nil && left(d.active) {
		d.job.stop()
		d.active = nil
	}
}

func (a *app) removeDownload(videoID string) {
	d := &a.downloads
	delete(d.pending, videoID)
	d.dropUnlisted()
	if file, ok := d.lib.Remove(videoID); ok {
		a.deleteDownloadFiles([]string{file})
		a.saveDownloads()
	}
	a.nextDownload()
}

func (a *app) removeCollectionDownload(id string) {
	d := &a.downloads
	collection, ok := d.lib.Collection(id)
	if !ok {
		return
	}
	files := d.lib.RemoveCollection(id)
	wanted := d.lib.CollectionTracks()
	for _, videoID := range collection.Tracks {
		if p := d.pending[videoID]; p != nil && !p.single && !wanted[videoID] {
			delete(d.pending, videoID)
		}
	}
	d.dropUnlisted()
	a.deleteDownloadFiles(files)
	a.saveDownloads()
	a.nextDownload()
}

func (a *app) collectionDownload(id string) (done, total int, saved, busy bool) {
	d := &a.downloads
	collection, ok := d.lib.Collection(id)
	if !ok {
		return 0, 0, false, false
	}
	for _, videoID := range collection.Tracks {
		if _, ok := d.lib.Song(videoID); ok {
			done++
		} else {
			busy = busy || a.downloading(videoID)
		}
	}
	return done, len(collection.Tracks), true, busy
}

func (a *app) deleteDownloadFiles(files []string) {
	dir := a.downloads.dir
	if len(files) == 0 || dir == "" {
		return
	}
	a.run(func() {
		for _, file := range files {
			if err := os.Remove(filepath.Join(dir, file)); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("downloads: removing %s: %v", file, err)
			}
		}
	})
}

func (a *app) saveDownloads() {
	d := &a.downloads
	d.version++
	d.writer.Save(d.dir, d.lib)
	a.touch(a.t.downloads)
}

func (a *app) offlinePage(id string) (*youtube.BrowseResult, bool) {
	d := &a.downloads
	collection, ok := d.lib.Collection(id)
	if !ok {
		return nil, false
	}
	return &youtube.BrowseResult{
		Title:     collection.Item.Title,
		Thumbnail: collection.Item.Thumbnail,
		Items:     d.lib.Tracks(collection),
	}, true
}

func (a *app) syncDownloadsPage() {
	d := &a.downloads
	p := a.page.Peek()
	if p.downloads == d.version && !p.loadedAt.IsZero() {
		return
	}
	p.downloads, p.loadedAt, p.rowsDirty = d.version, time.Now(), true
	var sections []youtube.MusicSection
	if len(d.lib.Collections) > 0 {
		items := make([]youtube.MusicItem, len(d.lib.Collections))
		for i, collection := range d.lib.Collections {
			items[i] = collection.Item
		}
		sections = append(sections, youtube.MusicSection{Title: "Albums and playlists", Items: items})
	}
	if len(d.lib.Songs) > 0 {
		items := make([]youtube.MusicItem, len(d.lib.Songs))
		for i, song := range d.lib.Songs {
			items[i] = song.Item
		}
		sections = append(sections, youtube.MusicSection{Title: "Songs", Items: items})
	}
	p.feed = pageState{sections: sections}
}

type pageDownloadState struct {
	label          string
	icon           *ui.SVG
	kind           m3.ButtonKind
	disabled       bool
	busy, complete bool
}

func (a *app) pageDownload() (pageDownloadState, string, bool) {
	r, id := a.route()
	if a.downloads.dir == "" || r.id != routeAlbum && r.id != routePlaylist {
		return pageDownloadState{}, "", false
	}
	done, total, saved, busy := a.collectionDownload(id)
	complete := saved && done == total
	state := pageDownloadState{label: "Download", icon: m3.IconDownload, kind: m3.Tonal, busy: busy, complete: complete}
	switch {
	case busy:
		state.label = "Downloading " + strconv.Itoa(done) + "/" + strconv.Itoa(total)
		state.kind = m3.Outlined
	case complete:
		state.label, state.icon, state.kind = "Downloaded", m3.IconDownloadDone, m3.Outlined
	}
	state.disabled = !busy && !complete && (len(a.page.Peek().playable) == 0 || a.restMissing(a.page.Peek()) || a.page.Peek().feed.loading)
	return state, id, true
}

func (a *app) togglePageDownload(id string, state pageDownloadState) {
	if state.busy || state.complete {
		a.removeCollectionDownload(id)
		return
	}
	r, _ := a.route()
	kindOf := youtube.KindPlaylist
	if r.id == routeAlbum {
		kindOf = youtube.KindAlbum
	}
	d := a.page.Peek().detail
	a.downloadCollection(youtube.MusicItem{BrowseID: id, Title: d.title, Subtitle: d.subtitle, Thumbnail: d.art, Kind: kindOf}, a.page.Peek().playable)
}

// downloadButtonKey is what decides how the page's download button looks.
type downloadButtonKey struct {
	state pageDownloadState
	id    string
	ok    bool
	size  m3.ButtonSize
}

// downloadButton is the download button of a collection's page. It is a
// region: it is made anew as the progress, the page or the folder change.
func (a *app) downloadButton() {
	region(a, "the download button", func() downloadButtonKey {
		a.t.downloads.Get()
		a.pageRev()
		state, id, ok := a.pageDownload()
		return downloadButtonKey{state, id, ok, a.heroButtonSize()}
	}, func(k downloadButtonKey) {
		if !k.ok {
			return
		}
		m3.Button(m3.ButtonSpec{
			Label: k.state.label, Icon: k.state.icon, Kind: k.state.kind, Size: k.size, Disabled: k.state.disabled, Key: "hero-download",
			OnClick: a.on(func() { a.togglePageDownload(k.id, k.state) }),
		})
	})
}
