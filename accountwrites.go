package main

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

func (a *app) writeBehind(key string, write func(ctx context.Context, client *youtube.Client) error, done func(err error)) {
	a.writing[key] = true
	a.refreshPage()
	client := a.client()
	spawnTimeout(a, writeTimeout, func(ctx context.Context) error {
		return write(ctx, client)
	}, func(err error) {
		if a.client() != client {
			return
		}
		delete(a.writing, key)
		done(err)
		a.refreshPage()
	})
}

func likeLabel(item youtube.MusicItem) (label string, icon *ui.SVG) {
	if item.Like == youtube.Liked {
		return "Unlike", m3.IconFavorite
	}
	return "Like", m3.IconFavoriteBorder
}

func (a *app) canLike(item youtube.MusicItem) bool {
	return a.signedIn() && item.VideoID != ""
}

func (a *app) toggleLike(item youtube.MusicItem) {
	a.toggleRating(item, youtube.Liked)
}

func (a *app) toggleRating(item youtube.MusicItem, rating youtube.LikeStatus) {
	id := item.VideoID
	if !a.canLike(item) || a.writing["like:"+id] {
		return
	}
	before, after := item.Like, rating
	if before == rating {
		after = youtube.Indifferent
	}
	a.rateTrack(item, after, func(err error) {
		if err == nil {
			return
		}
		var verb string
		switch [2]youtube.LikeStatus{rating, after} {
		case [2]youtube.LikeStatus{youtube.Liked, youtube.Indifferent}:
			verb = "unlike"
		case [2]youtube.LikeStatus{youtube.Disliked, youtube.Indifferent}:
			verb = "remove dislike from"
		case [2]youtube.LikeStatus{youtube.Liked, youtube.Liked}:
			verb = "like"
		case [2]youtube.LikeStatus{youtube.Disliked, youtube.Disliked}:
			verb = "dislike"
		}
		a.say("Could not " + verb + " “" + item.Title + "”: " + firstLine(err.Error()))
	})
	if after == youtube.Disliked && id == a.current.Peek().VideoID && a.player.Active() {
		a.advance()
	}
}

func (a *app) rateTrack(item youtube.MusicItem, rating youtube.LikeStatus, done func(error)) {
	id := item.VideoID
	a.setLike(id, rating)
	a.writeBehind("like:"+id, func(ctx context.Context, client *youtube.Client) error {
		return client.RateTrack(ctx, id, rating)
	}, func(err error) {
		if err != nil {
			a.setLike(id, item.Like)
		}
		done(err)
	})
}

func (a *app) eachItem(fn func(*youtube.MusicItem)) {
	a.editCurrent(fn)
	a.queue.each(fn)
	a.page.Peek().feed.each(fn)
	a.search.each(fn)
	a.home.each(fn)
	for i := range a.nowPlaying.related.items {
		fn(&a.nowPlaying.related.items[i])
	}
	a.page.Peek().changed()
	a.touch(a.t.library)
}

// setLike gives every copy of a song the rating, those on the pages kept for
// going back included. Liked Music and the library are dropped instead, or load
// again on the next visit if one shows: what they list depends on the ratings.
func (a *app) setLike(videoID string, status youtube.LikeStatus) {
	rate := func(item *youtube.MusicItem) {
		if item.VideoID == videoID {
			item.Like = status
		}
	}
	a.eachItem(rate)
	if a.rated == nil {
		a.rated = make(map[string]youtube.LikeStatus)
	}
	a.rated[videoID] = status
	listsRatings := func(r *route, id string) bool {
		return r.id == routeLibrary || r.id == routePlaylist && strings.TrimPrefix(id, "VL") == likedMusicID
	}
	if p := a.page.Peek(); p.loaded() && listsRatings(a.route()) {
		p.loadedAt = p.loadedAt.Add(-pageCacheTTL)
	}
	for location, page := range a.pages.All() {
		if listsRatings(a.routeAt(location)) {
			a.pages.Delete(location)
			continue
		}
		page.feed.each(rate)
		page.rowsDirty = true
	}
}

func (a *app) learnLikes(items []youtube.MusicItem) {
	told := make(map[string]youtube.LikeStatus, len(items))
	for _, item := range items {
		if _, known := told[item.VideoID]; !known && item.Like != youtube.LikeUnknown && !a.writing["like:"+item.VideoID] {
			told[item.VideoID] = item.Like
		}
	}
	if len(told) == 0 {
		return
	}
	a.eachItem(func(item *youtube.MusicItem) {
		if status, ok := told[item.VideoID]; ok && item.Like == youtube.LikeUnknown {
			item.Like = status
		}
	})
}

func (a *app) forgetAccountState() {
	clear(a.writing)
	clear(a.rated)
	a.page.Peek().library, a.page.Peek().subscription = youtube.LibraryState{}, youtube.Subscription{}
	a.eachItem(func(item *youtube.MusicItem) { item.Like, item.Library = youtube.LikeUnknown, nil })
}

type likeButtonKey struct {
	item youtube.MusicItem
	can  bool
}

// likeKey is what decides how the like buttons of the playing song look.
func (a *app) likeKey() likeButtonKey {
	a.pageRev()
	a.t.library.Get()
	a.account.session.Get()
	item := a.current.Get()
	return likeButtonKey{youtube.MusicItem{VideoID: item.VideoID, Title: item.Title, Like: item.Like}, a.canLike(item)}
}

func (a *app) likeButton() {
	region(a, "the like button", a.likeKey, func(k likeButtonKey) {
		if !k.can {
			return
		}
		liked := k.item.Like == youtube.Liked
		label, icon := "Like "+k.item.Title, m3.IconFavoriteBorder
		if liked {
			label, icon = "Unlike "+k.item.Title, m3.IconFavorite
		}
		m3.IconButton(m3.IconButtonSpec{
			Icon: icon, Label: label, Key: "like", Kind: m3.TonalIcon, Toggle: true, Selected: liked,
			OnClick: a.on(func() { a.toggleLike(a.current.Peek()) }),
		})
	})
}

func (a *app) dislikeButton() {
	region(a, "the dislike button", a.likeKey, func(k likeButtonKey) {
		if !k.can {
			return
		}
		disliked := k.item.Like == youtube.Disliked
		label, icon := "Dislike "+k.item.Title, m3.IconThumbDownOutline
		if disliked {
			label, icon = "Remove dislike from "+k.item.Title, m3.IconThumbDown
		}
		m3.IconButton(m3.IconButtonSpec{
			Icon: icon, Label: label, Key: "dislike", Toggle: true, Selected: disliked,
			OnClick: a.on(func() { a.toggleRating(a.current.Peek(), youtube.Disliked) }),
		})
	})
}

func (a *app) canSave(library youtube.LibraryState) bool {
	return a.signedIn() && library.ID != ""
}

func libraryLabel(library youtube.LibraryState) (label string, icon *ui.SVG) {
	if library.Saved {
		return "Remove from library", m3.IconCheck
	}
	return "Save to library", m3.IconAdd
}

func named(title string) string {
	if title == "" {
		return "this album or playlist"
	}
	return "“" + title + "”"
}

func (a *app) toggleLibrary(library youtube.LibraryState, title string) {
	id := library.ID
	key := "library:" + id
	if !a.canSave(library) || a.writing[key] || a.mcpLibraryWriting(key) {
		return
	}
	save := !library.Saved
	a.setSaved(id, save)
	a.writeBehind(key, func(ctx context.Context, client *youtube.Client) error {
		if save {
			return client.AddToLibrary(ctx, id)
		}
		return client.RemoveFromLibrary(ctx, id)
	}, func(err error) {
		switch {
		case err != nil && save:
			a.setSaved(id, false)
			a.say("Could not save " + named(title) + ": " + firstLine(err.Error()))
		case err != nil:
			a.setSaved(id, true)
			a.say("Could not remove " + named(title) + ": " + firstLine(err.Error()))
		case save:
			a.say("Saved " + named(title) + " to your library")
		default:
			a.say("Removed " + named(title) + " from your library")
			a.dropFromLibraryPage(id)
		}
	})
}

func (a *app) setSaved(id string, saved bool) {
	a.eachItem(func(item *youtube.MusicItem) {
		if item.Library != nil && item.Library.ID == id {
			item.Library = &youtube.LibraryState{ID: id, Saved: saved}
		}
	})
	if a.page.Peek().library.ID == id {
		a.page.Peek().library.Saved = saved
	}
	a.pages.Clear()
	a.knownPlaylists = knownPlaylists{}
	a.touch(a.t.library)
}

func (a *app) dropFromLibraryPage(id string) {
	if r, _ := a.route(); r.id != routeLibrary {
		return
	}
	gone := func(item youtube.MusicItem) bool { return item.InLibrary().ID == id }
	feed := &a.page.Peek().feed
	feed.items = slices.DeleteFunc(feed.items, gone)
	for i := range feed.sections {
		feed.sections[i].Items = slices.DeleteFunc(feed.sections[i].Items, gone)
	}
	a.page.Peek().changed()
}

type libraryButtonKey struct {
	library youtube.LibraryState
	can     bool
	size    m3.ButtonSize
}

func (a *app) libraryButton() {
	region(a, "the library button", func() libraryButtonKey {
		a.pageRev()
		a.t.library.Get()
		a.account.session.Get()
		return libraryButtonKey{a.page.Peek().library, a.canSave(a.page.Peek().library), a.heroButtonSize()}
	}, func(k libraryButtonKey) {
		if !k.can {
			return
		}
		label, icon := libraryLabel(k.library)
		kind := m3.Tonal
		if k.library.Saved {
			kind = m3.Outlined
		}
		m3.Button(m3.ButtonSpec{Label: label, Icon: icon, Kind: kind, Size: k.size, Key: "hero-library", OnClick: a.on(func() { a.toggleLibrary(k.library, a.page.Peek().detail.title) })})
	})
}

func (a *app) canSubscribe(s youtube.Subscription) bool {
	return a.signedIn() && s.ChannelID != ""
}

func (a *app) toggleSubscription() {
	s, name := a.page.Peek().subscription, a.page.Peek().detail.title
	if name == "" {
		name = "this artist"
	}
	key := "subscribe:" + s.ChannelID
	if !a.canSubscribe(s) || a.writing[key] {
		return
	}
	follow := !s.Subscribed
	a.setSubscribed(s.ChannelID, follow)
	a.writeBehind(key, func(ctx context.Context, client *youtube.Client) error {
		if follow {
			return client.Subscribe(ctx, s.ChannelID)
		}
		return client.Unsubscribe(ctx, s.ChannelID)
	}, func(err error) {
		switch {
		case err != nil && follow:
			a.setSubscribed(s.ChannelID, false)
			a.say("Could not subscribe to " + name + ": " + firstLine(err.Error()))
		case err != nil:
			a.setSubscribed(s.ChannelID, true)
			a.say("Could not unsubscribe from " + name + ": " + firstLine(err.Error()))
		case follow:
			a.say("Subscribed to " + name)
		default:
			a.say("Unsubscribed from " + name)
		}
	})
}

func (a *app) setSubscribed(channelID string, subscribed bool) {
	if a.page.Peek().subscription.ChannelID == channelID {
		a.page.Peek().subscription.Subscribed = subscribed
	}
	a.pages.Clear()
	a.touch(a.t.library)
}

type subscribeButtonKey struct {
	subscription youtube.Subscription
	can          bool
	size         m3.ButtonSize
}

func (a *app) subscribeButton() {
	region(a, "the subscribe button", func() subscribeButtonKey {
		a.pageRev()
		a.t.library.Get()
		a.account.session.Get()
		return subscribeButtonKey{a.page.Peek().subscription, a.canSubscribe(a.page.Peek().subscription), a.heroButtonSize()}
	}, func(k subscribeButtonKey) {
		if !k.can {
			return
		}
		label, icon, kind := "Subscribe", m3.IconNotifications, m3.Tonal
		if k.subscription.Subscribed {
			label, icon, kind = "Subscribed", m3.IconCheck, m3.Outlined
		}
		m3.Button(m3.ButtonSpec{Label: label, Icon: icon, Kind: kind, Size: k.size, Key: "hero-subscribe", OnClick: a.on(a.toggleSubscription)})
	})
}
