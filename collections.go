package main

import (
	"cmp"
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/elianiva/meiro/internal/localplaylist"
	"github.com/elianiva/meiro/youtube"
)

func (a *app) artistSongs() (youtube.MusicItem, bool) {
	if r, _ := a.route(); r.target != youtube.TargetArtist {
		return youtube.MusicItem{}, false
	}
	for _, section := range a.page.Peek().feed.sections {
		if section.MoreID != "" {
			return youtube.MusicItem{PlaylistID: section.MoreID, Title: a.page.Peek().detail.title}, true
		}
	}
	return youtube.MusicItem{}, false
}

func (a *app) playShelf(r row) { a.playFirst(r.queue, r.title) }

// playFirst plays tracks from the first song that may open playback. The
// source shown is title, or the page's when there is none.
func (a *app) playFirst(tracks []youtube.MusicItem, title string) {
	if len(tracks) == 0 {
		return
	}
	start := a.firstStartable(tracks)
	if start < 0 {
		a.noStartable()
		return
	}
	options, source := a.queueContext(start)
	a.playFrom(tracks[start], tracks, start, options, cmp.Or(title, source))
}

// startable reports whether a song may open playback on its own. With
// Auto-skip disliked on, a song known to be disliked never does, just as it is
// never chosen as the next song.
func (a *app) startable(item youtube.MusicItem) bool {
	return !a.settings.AutoSkipDisliked || item.Like != youtube.Disliked
}

// firstStartable is the index of the first song that may open playback, or -1.
func (a *app) firstStartable(tracks []youtube.MusicItem) int {
	return slices.IndexFunc(tracks, a.startable)
}

func (a *app) noStartable() {
	a.say("Nothing was played because every song here is disliked")
}

func (a *app) playAll() {
	if list, ok := a.artistSongs(); ok {
		a.playCollection(list, "hero-play", false)
		return
	}
	a.playFirst(a.page.Peek().playable, "")
}

func (a *app) shufflePage() {
	if list, ok := a.artistSongs(); ok {
		a.playCollection(list, "hero-shuffle", true)
		return
	}
	if len(a.page.Peek().playable) == 0 {
		return
	}
	start, tracks := drawFirst(a.page.Peek().playable, a.startable)
	if start < 0 {
		a.noStartable()
		return
	}
	a.shuffle.Set(true)
	options, source := a.queueContext(start)
	a.playFrom(tracks[0], tracks, 0, options, source)
}

func (a *app) startRadioPage() {
	if len(a.page.Peek().playable) == 0 {
		return
	}
	seed, ok := a.pickSeed(a.page.Peek().playable)
	if !ok {
		a.noStartable()
		return
	}
	_, source := a.queueContext(0)
	a.playFrom(seed, nil, 0, youtube.UpNextOptions{}, source)
}

// pickSeed draws a random song that may open playback.
func (a *app) pickSeed(tracks []youtube.MusicItem) (youtube.MusicItem, bool) {
	start, _ := drawFirst(tracks, a.startable)
	if start < 0 {
		return youtube.MusicItem{}, false
	}
	return tracks[start], true
}

// drawFirst moves a random song accepted by ok to the front and shuffles the
// rest. It returns the song's index in tracks, or -1 when none is accepted.
func drawFirst(tracks []youtube.MusicItem, ok func(youtube.MusicItem) bool) (int, []youtube.MusicItem) {
	var candidates []int
	for i, track := range tracks {
		if ok(track) {
			candidates = append(candidates, i)
		}
	}
	if len(candidates) == 0 {
		return -1, nil
	}
	start := candidates[rand.IntN(len(candidates))]
	out := make([]youtube.MusicItem, 0, len(tracks))
	out = append(out, tracks[start])
	out = append(out, tracks[:start]...)
	out = append(out, tracks[start+1:]...)
	rest := out[1:]
	rand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	return start, out
}

func (a *app) queueContext(index int) (youtube.UpNextOptions, string) {
	options := youtube.UpNextOptions{}
	r, id := a.route()
	if r.target == youtube.TargetPlaylist && !localplaylist.IsID(id) {
		playlistIndex := index
		options.PlaylistID, options.PlaylistIndex = id, &playlistIndex
	}
	source := a.page.Peek().detail.title
	if source == "" {
		source = r.source
	}
	return options, source
}

const openTimeout = time.Minute

func (a *app) playCollection(item youtube.MusicItem, key string, shuffle bool) {
	a.playCollectionResult(nil, item, key, shuffle, nil)
}

func (a *app) playCollectionResult(active func() bool, item youtube.MusicItem, key string, shuffle bool, done func(error)) {
	target := item.Target()
	if target.Kind == youtube.TargetTrack {
		a.play(item, []youtube.MusicItem{item})
		return
	}
	a.withCollectionTracksResult(item, key, false, func(songs []youtube.MusicItem, token string, err error) {
		if done != nil {
			if !active() {
				return
			}
			done(err)
		}
		if err != nil {
			return
		}

		start, first := a.firstStartable(songs), 0
		if shuffle && len(songs) > 1 {
			start, songs = drawFirst(songs, a.startable)
		} else {
			first = start
		}
		if start < 0 {
			a.noStartable()
			return
		}
		if shuffle || done != nil { // an MCP client says what shuffle is to be
			a.shuffle.Set(shuffle)
		}
		options := youtube.UpNextOptions{}
		if target.Kind == youtube.TargetPlaylist && !localplaylist.IsID(target.ID) {
			playlistIndex := start
			options.PlaylistID, options.PlaylistIndex = target.ID, &playlistIndex
		}
		a.playFromWithContinuation(songs[first], songs, first, options, item.Title, token)
	})
}

func (a *app) startRadio(item youtube.MusicItem, key string) {
	if target := item.Target(); target.Kind == youtube.TargetTrack {
		a.playFrom(item, nil, 0, youtube.UpNextOptions{}, item.Title)
		return
	}
	a.withCollectionTracks(item, key, false, func(songs []youtube.MusicItem, _ string) {
		seed, ok := a.pickSeed(songs)
		if !ok {
			a.noStartable()
			return
		}
		a.playFrom(seed, nil, 0, youtube.UpNextOptions{}, item.Title)
	})
}

func (a *app) withCollectionTracks(item youtube.MusicItem, key string, all bool, then func([]youtube.MusicItem, string)) {
	a.withCollectionTracksResult(item, key, all, func(songs []youtube.MusicItem, token string, err error) {
		if err == nil {
			then(songs, token)
		}
	})
}

func (a *app) withCollectionTracksResult(item youtube.MusicItem, key string, all bool, then func([]youtube.MusicItem, string, error)) {
	target := item.Target()
	if target.Kind != youtube.TargetAlbum && target.Kind != youtube.TargetPlaylist && target.Kind != youtube.TargetArtist {
		return
	}
	if localplaylist.IsID(target.ID) {
		list, _ := a.local.lib.Playlist(target.ID)
		songs := tracksOf(&youtube.BrowseResult{Items: list.Songs}, "")
		if len(songs) == 0 {
			a.say("“" + item.Title + "” has no songs yet")
			then(nil, "", errors.New("the collection has no playable tracks"))
			return
		}
		then(songs, "", nil)
		return
	}
	if a.isOpening(key) {
		then(nil, "", errors.New("wait for Meiro to finish opening this collection"))
		return
	}
	a.openingKey = key
	client := a.client()
	artistList := ""
	startTask(a, &a.opening, openTimeout, func(ctx context.Context) (*youtube.BrowseResult, error) {
		switch target.Kind {
		case youtube.TargetAlbum:
			return client.GetAlbum(ctx, target.ID)
		case youtube.TargetArtist:
			page, err := client.GetArtist(ctx, target.ID)
			if err != nil {
				return page, err
			}
			for _, section := range page.Sections {
				if section.MoreID == "" {
					continue
				}
				if songs, err := client.GetPlaylist(ctx, section.MoreID); err == nil && len(tracksOf(songs, "")) > 0 {
					artistList = section.MoreID
					return songs, nil
				}
				break
			}
			return page, nil
		case youtube.TargetPlaylist, youtube.TargetTrack, youtube.TargetPodcast, youtube.TargetNone:
		}
		result, err := client.GetPlaylist(ctx, target.ID)
		if err != nil || !all {
			return result, err
		}
		token, _ := playlistContinuations(result.Sections, result.ContinuationToken)
		more, err := readPlaylistRest(ctx, token, client.ContinueBrowse)
		if err != nil {
			return nil, err
		}
		if len(result.Sections) > 0 {
			result.Sections = append(result.Sections, youtube.MusicSection{Items: more.items})
		} else {
			result.Items = append(result.Items, more.items...)
		}
		return result, nil
	}, func(result *youtube.BrowseResult, err error) {
		a.openingKey = ""
		if downloaded, ok := a.offlinePage(target.ID); ok && errors.Is(err, youtube.ErrUnreachable) {
			result, err = downloaded, nil
		}
		if err != nil {
			a.say("Could not open “" + item.Title + "”: " + firstLine(err.Error()))
			then(nil, "", errors.New("could not open the collection; check that it opens in Meiro"))
			return
		}
		songs := tracksOf(result, item.Thumbnail)
		if len(songs) == 0 {
			then(nil, "", errors.New("the collection has no playable tracks"))
			return
		}
		token := ""
		if (target.Kind == youtube.TargetPlaylist || artistList != "") && !all {
			token, _ = playlistContinuations(result.Sections, result.ContinuationToken)
		}
		then(songs, token, nil)
	})
}

func (a *app) isOpening(key string) bool { return a.opening.busy() && a.openingKey == key }

func tracksOf(result *youtube.BrowseResult, art string) []youtube.MusicItem {
	all := result.Items
	if len(result.Sections) > 0 {
		all = nil
		for _, section := range result.Sections {
			all = append(all, section.Items...)
		}
	}
	var songs []youtube.MusicItem
	for _, song := range all {
		if !song.IsTrack() {
			continue
		}
		if song.Thumbnail == "" {
			song.Thumbnail = art
		}
		songs = append(songs, song)
	}
	return songs
}

func (a *app) loadPlayingPlaylistRest() {
	token := a.queue.playlistMore()
	if token == "" || a.queueRest.busy() {
		return
	}
	client := a.client()
	startTask(a, &a.queueRest, openTimeout, func(ctx context.Context) (moreItems, error) {
		return readPlaylistRest(ctx, token, client.ContinueBrowse)
	}, func(more moreItems, err error) {
		a.queue.setPlaylistMore("")
		if err != nil {
			a.say("Could not load the rest of the playlist: " + firstLine(err.Error()))
			a.ensureUpNext()
			return
		}
		a.queue.appendPlaylist(a.visibleItems(more.items), a.shuffle.Peek())
		a.clearQueueSelection()
		a.warmNext()
		a.ensureUpNext()
	})
}
