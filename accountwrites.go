package main

import (
	"context"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

func (a *app) writeBehind(key string, write func(ctx context.Context, client *youtube.Client) error, done func(err error)) {
	a.writing[key] = true
	client := a.client()
	spawn(a, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		return write(ctx, client)
	}, func(err error) {
		if a.client() != client {
			return
		}
		delete(a.writing, key)
		done(err)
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
			if after == youtube.Liked {
				a.saveLikedSong(item)
			}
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
	a.setLike(id, rating, false)
	a.writeBehind("like:"+id, func(ctx context.Context, client *youtube.Client) error {
		return client.RateTrack(ctx, id, rating)
	}, func(err error) {
		if err != nil {
			a.setLike(id, item.Like, false)
		}
		done(err)
	})
}

func (a *app) eachItem(fn func(*youtube.MusicItem)) {
	a.editCurrent(fn)
	a.queue.each(fn)
	each := func(items []youtube.MusicItem) {
		for i := range items {
			fn(&items[i])
		}
	}
	for _, feed := range []*pageState{&a.page.Peek().feed, &a.search.pageState} {
		each(feed.items)
		for i := range feed.sections {
			each(feed.sections[i].Items)
		}
	}
	each(a.nowPlaying.related.items)
	a.page.Peek().changed()
	a.touch(a.t.library)
}

func (a *app) setLike(videoID string, status youtube.LikeStatus, unknownOnly bool) {
	a.eachItem(func(item *youtube.MusicItem) {
		if item.VideoID == videoID && (!unknownOnly || item.Like == youtube.LikeUnknown) {
			item.Like = status
		}
	})
	if !unknownOnly {
		a.pages.Clear()
	}
}

func (a *app) learnLikes(items []youtube.MusicItem) {
	for _, item := range items {
		if item.Like != youtube.LikeUnknown && !a.writing["like:"+item.VideoID] {
			a.setLike(item.VideoID, item.Like, true)
		}
	}
}

func (a *app) forgetAccountState() {
	clear(a.writing)
	a.page.Peek().library, a.page.Peek().subscription = youtube.LibraryState{}, youtube.Subscription{}
	a.eachItem(func(item *youtube.MusicItem) {
		item.Like, item.Library, item.SongLibrary = youtube.LikeUnknown, nil, nil
	})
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
	return likeButtonKey{a.current.Get(), a.canLike(a.current.Get())}
}

func (a *app) likeButton() {
	region(a, "the like button", func() likeButtonKey {
		k := a.likeKey()
		return likeButtonKey{youtube.MusicItem{VideoID: k.item.VideoID, Title: k.item.Title, Like: k.item.Like}, k.can}
	}, func(k likeButtonKey) {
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
	region(a, "the dislike button", func() likeButtonKey {
		k := a.likeKey()
		return likeButtonKey{youtube.MusicItem{VideoID: k.item.VideoID, Title: k.item.Title, Like: k.item.Like}, k.can}
	}, func(k likeButtonKey) {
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
	if !a.canSave(library) || a.writing[key] {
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

// songLibrary is what a song's menu offers for its place in the library, apart
// from its like, and false when it offers nothing: signed out, or a menu that
// had no such item.
func (a *app) songLibrary(item youtube.MusicItem) (youtube.SongLibrary, bool) {
	if item.SongLibrary == nil || !a.signedIn() || item.VideoID == "" {
		return youtube.SongLibrary{}, false
	}
	return *item.SongLibrary, true
}

// songLibraryLabel is what a song's menu offers for its place in the library.
func songLibraryLabel(library youtube.SongLibrary) (label string, icon *ui.SVG) {
	if library.Saved {
		return "Remove from library", m3.IconCheck
	}
	return "Add to library", m3.IconAdd
}

// toggleSongLibrary puts a song in the library, or takes it out, without
// touching its like. Like the other writes, the change shows at once, is
// written behind it, is taken back with a notice if YouTube refuses it, and a
// press while the song's last change is out is ignored.
func (a *app) toggleSongLibrary(item youtube.MusicItem) {
	library, ok := a.songLibrary(item)
	id := item.VideoID
	key := "songlibrary:" + id
	if !ok || a.writing[key] {
		return
	}
	save := !library.Saved
	token := library.Remove
	if save {
		token = library.Add
	}
	a.setSongSaved(id, library, save)
	a.writeBehind(key, func(ctx context.Context, client *youtube.Client) error {
		return client.SaveSongToLibrary(ctx, token)
	}, func(err error) {
		if err == nil {
			return
		}
		a.setSongSaved(id, library, !save)
		if save {
			a.say("Could not add “" + item.Title + "” to your library: " + firstLine(err.Error()))
		} else {
			a.say("Could not remove “" + item.Title + "” from your library: " + firstLine(err.Error()))
		}
	})
}

// saveLikedSong puts a song that has just been liked in the library too, if its
// menu offered that and it is not there yet. Taking the like back, or a
// dislike, leaves the library as it is.
func (a *app) saveLikedSong(item youtube.MusicItem) {
	a.eachItem(func(held *youtube.MusicItem) {
		if held.VideoID == item.VideoID && held.SongLibrary != nil {
			item.SongLibrary = held.SongLibrary
		}
	})
	if library, ok := a.songLibrary(item); ok && !library.Saved {
		a.toggleSongLibrary(item)
	}
}

// setSongSaved gives every copy of a song the app holds the state, keeping the
// tokens its menu gave. Kept pages are read again, so they say what YouTube
// says of the change.
func (a *app) setSongSaved(videoID string, library youtube.SongLibrary, saved bool) {
	library.Saved = saved
	a.eachItem(func(item *youtube.MusicItem) {
		if item.VideoID == videoID {
			state := library
			item.SongLibrary = &state
		}
	})
	a.pages.Clear()
}

// canSubscribe says whether an artist can be followed, or unfollowed, now: it
// needs an account, and a page that offered a button.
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
