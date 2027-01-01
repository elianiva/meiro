package main

import (
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/credits"
	"github.com/elianiva/meiro/internal/lastfm"
	"github.com/elianiva/meiro/internal/listenbrainz"
	"github.com/elianiva/meiro/internal/secretfile"
	"github.com/elianiva/meiro/youtube"
)

var lastFMAPIKey, lastFMSecret string

func lastFMClient() *lastfm.Client {
	key, secret := lastFMAPIKey, lastFMSecret
	if key == "" {
		key = os.Getenv("MEIRO_LASTFM_API_KEY")
	}
	if secret == "" {
		secret = os.Getenv("MEIRO_LASTFM_SECRET")
	}
	return &lastfm.Client{Key: key, Secret: secret}
}

const (
	connectTimeout      = 10 * time.Minute
	approvalPoll        = 3 * time.Second
	scrobbleCallTimeout = 30 * time.Second
	flushAttempts       = 4
	flushBackoff        = 15 * time.Second
	flushInterval       = 5 * time.Minute
)

type scrobbler struct {
	client  *lastfm.Client
	store   secretfile.File
	outbox  *lastfm.Outbox
	credits *credits.Cache
	now     func() time.Time

	session    string
	reconnect  bool
	connect    task
	connectErr string
	load       task
	flush      task
	lookup     task

	listen *lastfm.Listen
	queued map[string]struct{}

	lb listenBrainz
}

// listenBrainz is the ListenBrainz side of the scrobbler: the server is
// a.settings.ListenBrainzURL and the user's token is in store.
type listenBrainz struct {
	store     secretfile.File
	outbox    *lastfm.Outbox
	version   string
	token     string
	reconnect bool
	connect   task
	load      task
	flush     task
	// serverErr and tokenErr say what is wrong with the form's fields.
	serverErr, tokenErr string

	// urlText and tokenText are the settings form's fields.
	urlText, tokenText *ui.Signal[string]
}

func newScrobbler() scrobbler {
	return scrobbler{client: lastFMClient(), outbox: &lastfm.Outbox{}, credits: &credits.Cache{}, now: time.Now, queued: map[string]struct{}{}, lb: listenBrainz{outbox: &lastfm.Outbox{}, urlText: ui.NewSignal(listenbrainz.DefaultRoot), tokenText: ui.NewSignal("")}}
}

func (a *app) lastFMOn() bool { return a.settings.LastFMUser != "" && !a.settings.LastFMPaused }

func (a *app) listenBrainzOn() bool {
	return a.settings.ListenBrainzUser != "" && !a.settings.ListenBrainzPaused
}

// scrobbling reports whether any service takes plays now.
func (a *app) scrobbling() bool { return a.lastFMOn() || a.listenBrainzOn() }

func (a *app) listenBrainzClient() *listenbrainz.Client {
	return &listenbrainz.Client{Root: a.settings.ListenBrainzURL, Version: a.scrobble.lb.version}
}

func scrobbleTrack(item youtube.MusicItem) lastfm.Track {
	return lastfm.Track{
		Artist: strings.TrimSpace(item.Artist),
		Title:  strings.TrimSpace(item.Title),
		Album:  strings.TrimSpace(item.Album),
	}
}

func (a *app) beginListen(item youtube.MusicItem, automatic bool) {
	s := &a.scrobble
	_, queued := s.queued[item.VideoID]
	delete(s.queued, item.VideoID)
	if !a.scrobbling() {
		s.listen = nil
		return
	}
	s.lookup.stop()
	if item.Artist == "" {
		item = a.withKnownCredits(item)
	}
	track := scrobbleTrack(item)
	chosenByUser := !automatic || queued
	s.listen = lastfm.NewListen(track, chosenByUser)
	if !track.Valid() {
		a.lookupCredits(item)
	}
}

func (a *app) withKnownCredits(item youtube.MusicItem) youtube.MusicItem {
	if known, ok := a.scrobble.credits.Get(item.VideoID); ok {
		item.Artist, item.Album = known.Artist, known.Album
	}
	return item
}

func (a *app) learnCredits(items ...youtube.MusicItem) {
	if a.settings.LastFMUser == "" && a.settings.ListenBrainzUser == "" {
		return
	}
	for _, item := range items {
		if item.Artist != "" {
			a.scrobble.credits.Put(item.VideoID, credits.Credits{Artist: item.Artist, Album: item.Album})
		}
	}
	if l := a.scrobble.listen; l != nil && !l.Track.Valid() {
		if item := a.withKnownCredits(a.current.Peek()); item.Artist != "" {
			l.Track = scrobbleTrack(item)
			a.editCurrent(func(c *youtube.MusicItem) { c.Artist, c.Album = item.Artist, item.Album })
		}
	}
}

func (a *app) lookupCredits(item youtube.MusicItem) {
	id := item.VideoID
	if id == "" || strings.TrimSpace(item.Title) == "" {
		log.Printf("last.fm: not following video_id=%s: it has no title or no video", id)
		return
	}
	client := a.client()
	startTask(a, &a.scrobble.lookup, scrobbleCallTimeout, func(ctx context.Context) (youtube.MusicItem, error) {
		result, err := client.GetUpNext(ctx, youtube.UpNextOptions{VideoID: id})
		if err != nil {
			return youtube.MusicItem{}, err
		}
		for _, found := range result.Items {
			if found.VideoID == id {
				return found, nil
			}
		}
		return youtube.MusicItem{}, errors.New("the track is not in its own queue")
	}, func(found youtube.MusicItem, err error) {
		if err != nil || strings.TrimSpace(found.Artist) == "" {
			log.Printf("last.fm: not following video_id=%s: no artist is named for it (%v)", id, err)
			return
		}
		a.scrobble.credits.Put(id, credits.Credits{Artist: found.Artist, Album: found.Album})
		l := a.scrobble.listen
		if l == nil || a.current.Peek().VideoID != id {
			return
		}
		a.editCurrent(func(c *youtube.MusicItem) { c.Artist, c.Album = found.Artist, found.Album })
		l.Track = scrobbleTrack(youtube.MusicItem{Title: item.Title, Artist: found.Artist, Album: found.Album})
	})
}

// followCurrent starts following the current track for a service that has
// just turned on. A listen another service follows already goes on.
func (a *app) followCurrent() {
	if a.scrobble.listen == nil && a.current.Peek().VideoID != "" && a.player.Active() {
		a.beginListen(a.current.Peek(), false)
	}
}

func (a *app) rememberQueued(id string) { a.scrobble.queued[id] = struct{}{} }

func (a *app) observeListen() {
	s := &a.scrobble
	l := s.listen
	if l == nil {
		return
	}
	if a.stream.busy() || a.seeking.busy() || a.scrubbing || a.player.Buffering() {
		l.Break()
		return
	}
	a.observe(s.now(), a.player.Position(), a.total.Peek())
}

func (a *app) observe(at time.Time, position, total time.Duration) {
	s := &a.scrobble
	l := s.listen
	switch l.Observe(at, position, total) {
	case lastfm.Started:
		a.sendNowPlaying(l.Track)
	case lastfm.Qualified:
		play := l.Scrobble(total)
		if a.lastFMOn() {
			s.outbox.Add(play)
			a.touch(a.t.lastfm)
		}
		if a.listenBrainzOn() {
			s.lb.outbox.Add(play)
			a.touch(a.t.listenbrainz)
		}
		a.flushScrobbles()
	case lastfm.Nothing:
	}
}

func (a *app) sendNowPlaying(track lastfm.Track) {
	a.sendListenBrainzNowPlaying(track)
	s := &a.scrobble
	if !a.lastFMOn() || s.session == "" || s.reconnect || !s.client.Configured() {
		return
	}
	client, key := s.client, s.session
	spawnTimeout(a, scrobbleCallTimeout, func(ctx context.Context) error {
		return client.UpdateNowPlaying(ctx, key, track)
	}, func(err error) {
		if err != nil {
			log.Printf("last.fm: now playing: %v", err)
			a.scrobbleFailed(err)
			return
		}
		log.Printf("last.fm: now playing sent: %q by %q", track.Title, track.Artist)
	})
}

func (a *app) scrobbleFailed(err error) {
	if lastfm.InvalidSession(err) && !a.scrobble.reconnect && a.settings.LastFMUser != "" {
		a.scrobble.reconnect = true
		a.touch(a.t.lastfm)
		a.say("Last.fm needs you to connect again")
	}
}

func (a *app) scrobblingPaused(paused bool) {
	if !a.scrobbling() {
		a.scrobble.listen = nil
	}
	a.saveSettings()
	if !paused {
		a.followCurrent()
		a.flushScrobbles()
	}
}

// flushScrobbles sends the plays waiting for each service.
func (a *app) flushScrobbles() {
	a.flushLastFM()
	a.flushListenBrainz()
}

func (a *app) flushLastFM() {
	s := &a.scrobble
	if s.session == "" || s.reconnect || !s.client.Configured() || s.flush.busy() || s.outbox.Len() == 0 {
		return
	}
	client, key, outbox, now, sleep := s.client, s.session, s.outbox, s.now, a.sleep
	startTask(a, &s.flush, noTimeout, func(ctx context.Context) (struct{}, error) {
		send := func(ctx context.Context, batch []lastfm.Scrobble) error { return client.Scrobble(ctx, key, batch) }
		return struct{}{}, deliver(ctx, send, lastfm.InvalidSession, lastfm.Transient, outbox, now, sleep)
	}, func(_ struct{}, failure error) {
		a.touch(a.t.lastfm)
		if failure != nil {
			log.Printf("last.fm: scrobbling: %v", failure)
			a.scrobbleFailed(failure)
			return
		}
		a.flushLastFM()
	})
}

// maxRejected is how many plays in a row a service may reject before deliver
// takes the service, and not the plays, to be at fault.
const maxRejected = 10

// deliver sends the outbox's plays in batches with send. A refused account
// stops it, a transient failure is retried with backoff, and a batch rejected
// otherwise is retried one play at a time. A rejected play is dropped only
// once the service takes a later one: a service that rejects everything says
// nothing about the plays, so they all wait for the next delivery.
func deliver(ctx context.Context, send func(context.Context, []lastfm.Scrobble) error, refused, transient func(error) bool, outbox *lastfm.Outbox, now func() time.Time, sleep func(context.Context, time.Duration) error) error {
	limit, failures := lastfm.MaxBatch, 0
	var rejected int // plays at the front of the outbox that were rejected
	var rejection error
	for {
		waiting, gone := outbox.Batch(now())
		rejected = max(rejected-gone, 0)
		if rejected > 0 && rejected >= min(len(waiting), maxRejected) {
			return rejection
		}
		if len(waiting) == 0 {
			return nil
		}
		batch := waiting[rejected:]
		batch = batch[:min(len(batch), limit)]
		callCtx, cancel := context.WithTimeout(ctx, scrobbleCallTimeout)
		err := send(callCtx, batch)
		cancel()
		switch {
		case err == nil:
			for _, play := range waiting[:rejected] {
				log.Printf("scrobble: dropping %q by %q: %v", play.Title, play.Artist, rejection)
			}
			outbox.Done(rejected + len(batch))
			limit, failures, rejected = lastfm.MaxBatch, 0, 0
		case ctx.Err() != nil:
			return ctx.Err()
		case refused(err):
			return err
		case transient(err):
			failures++
			if failures >= flushAttempts {
				return err
			}
			if sleep(ctx, flushBackoff<<(failures-1)) != nil {
				return ctx.Err()
			}
		case len(batch) > 1:
			limit = 1
		default:
			rejected++
			rejection = err
		}
	}
}

func (a *app) openScrobbler(session secretfile.File, outboxPath string) {
	s := &a.scrobble
	s.store = session
	s.outbox = lastfm.OpenOutbox(outboxPath)
	a.touch(a.t.lastfm)
}

func (a *app) openCredits(path string) { a.scrobble.credits = credits.Open(path) }

func (a *app) loadScrobbleSession() {
	a.loadListenBrainzToken()
	s := &a.scrobble
	if a.settings.LastFMUser == "" || s.session != "" || s.load.busy() || s.store.Path == "" {
		return
	}
	a.loadSecret(&s.load, s.store, &s.reconnect, a.t.lastfm, "last.fm: reading the saved session", func(key string) {
		s.session = key
		a.flushScrobbles()
	})
}

// deleteSecret deletes the saved secret of a disconnected scrobble service.
func (a *app) deleteSecret(store secretfile.File, secret string) {
	spawn(a, func() error {
		if store.Path == "" {
			return nil
		}
		return store.Delete(context.Background())
	}, func(err error) {
		if err != nil {
			log.Printf("scrobble: deleting the saved %s: %v", secret, err)
			a.say("Disconnected, but Meiro could not delete the saved " + secret)
		}
	})
}

func (a *app) loadSecret(t *task, store secretfile.File, reconnect *bool, state *topic, what string, use func(string)) {
	startTask(a, t, noTimeout, store.Load, func(secret string, err error) {
		if err != nil {
			log.Printf("%s: %v", what, err)
			*reconnect = true
			a.touch(state)
			return
		}
		use(secret)
	})
}
