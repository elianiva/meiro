package main

import (
	"context"
	"fmt"
	"log"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/lru"
	"github.com/elianiva/meiro/internal/playstate"
	"github.com/elianiva/meiro/player"
	"github.com/elianiva/meiro/youtube"
)

type playback struct {
	// current is what plays; total its length. The other fields of the state
	// of playback are signals too: bindings read the one they show.
	current       *ui.Signal[youtube.MusicItem]
	queue         queue
	total         *ui.Signal[time.Duration]
	scrub         float64
	scrubbing     bool
	seekTarget    time.Duration
	seekVersion   uint64
	volume        float64
	muted         *ui.Signal[float64]
	loudness      float64
	loudnessOK    *ui.Signal[bool]
	loudnessMap   *lru.Cache[string, youtube.Loudness]
	shuffle       *ui.Signal[bool]
	repeat        *ui.Signal[repeatMode]
	playErr       *ui.Signal[string]
	rawPlayErr    string
	skipped       int
	aiRefills     int
	recoveries    int
	recoveredFrom time.Duration

	stream              task
	aiCheck             task
	aiAhead             task
	aiAheadOf           *aiLookup // the last lookup of aiAhead
	notificationArtwork task
	notices             trackNotices
	loudnessLoad        task
	loudnessLookups     map[string]*loudnessLookup // requests that are out
	streams             *audio.URLs
	seeking             task
	speeding            task
	preload             task
	preloaded           preloadedAudio
	preloadFailed       string
	preloadFor          string
	upNext              upNextState
	queueRest           task
	opening             task
	openingKey          string

	suspendedWhilePlaying bool

	resumeID        string
	episodes        []playstate.Episode
	episodeProgress *episodeProgressSync
}

func (a *app) notificationArtworkNeeded() bool {
	return runtime.GOOS != "darwin" && a.notifications()
}

func newPlayback(streams *audio.URLs, volume float64) playback {
	return playback{
		current: ui.NewSignal(youtube.MusicItem{}), total: ui.NewSignal(time.Duration(0)), muted: ui.NewSignal(0.0), loudnessOK: ui.NewSignal(false),
		shuffle: ui.NewSignal(false), repeat: ui.NewSignal(repeatMode(0)), playErr: ui.NewSignal(""),
		queue: newQueue(), upNext: upNextState{err: ui.NewSignal("")}, streams: streams, volume: volume, loudnessMap: lru.New[string, youtube.Loudness](256), loudnessLookups: make(map[string]*loudnessLookup),
	}
}

func (a *app) play(item youtube.MusicItem, tracks []youtube.MusicItem) {
	a.playFrom(item, tracks, -1, youtube.UpNextOptions{}, "")
}

func (a *app) playFrom(item youtube.MusicItem, tracks []youtube.MusicItem, index int, options youtube.UpNextOptions, source string) {
	token := ""
	if r, id := a.route(); r.id == routePlaylist && id == options.PlaylistID && len(tracks) == len(a.page.Peek().playable) {
		token = a.page.Peek().playlistMore
	}
	a.playFromWithContinuation(item, tracks, index, options, source, token)
}

func (a *app) playFromWithContinuation(item youtube.MusicItem, tracks []youtube.MusicItem, index int, options youtube.UpNextOptions, source, token string) {
	if item.VideoID == "" {
		return
	}
	a.queueRest.stop()
	a.clearQueueSelection()
	a.queue.replace(item, tracks, index, source)
	if a.filtering() {
		a.queue.dropMarkedAI(a.excludesItem)
	}
	clear(a.scrobble.queued)
	a.learnCredits(tracks...)
	a.learnCredits(item)
	options.VideoID = item.VideoID
	a.resetUpNext(options)
	a.queue.setPlaylistMore(token)
	if a.shuffle.Peek() {
		a.queue.shuffleQueue()
	}
	if a.loading() && a.current.Peek().VideoID == item.VideoID {
		a.loadPlayingPlaylistRest()
		a.ensureUpNext()
		return
	}
	a.start(item)
}

const maxSkips = 3

func (a *app) start(item youtube.MusicItem) {
	a.skipped = 0
	a.aiRefills = 0
	a.startTrack(item, false)
}

func (a *app) startNext(item youtube.MusicItem) {
	a.skipped = 0
	a.startTrack(item, true)
}

func (a *app) skipUnplayable(item youtube.MusicItem) {
	if a.current.Peek().VideoID != item.VideoID || a.skipped >= maxSkips {
		return
	}
	next, ok := a.queue.nextEligible(a.settings.AutoPlay, a.repeat.Peek(), a.settings.AutoSkipDisliked)
	if !ok {
		return
	}
	a.skipped++
	a.noticeHelp = isFormatUnavailable(a.rawPlayErr)
	a.say("Skipped " + item.Title + ": " + strings.TrimSuffix(a.playErr.Peek(), "."))
	a.startTrack(a.queue.moveTo(next), true)
}

func (a *app) startTrack(item youtube.MusicItem, automatic bool) {
	a.aiCheck.stop()
	a.stream.stop()
	startAt, changed := a.enterTrack(item, automatic)
	if a.checkAIBeforePlay(item, startAt, changed) {
		return
	}
	a.startTrackNow(item, startAt, changed)
}

func (a *app) startTrackNow(item youtube.MusicItem, startAt time.Duration, changed bool) {
	a.streamAudio(item, startAt, changed)
	a.afterEnter(item, changed)
}

func (a *app) enterTrack(item youtube.MusicItem, automatic bool) (time.Duration, bool) {
	a.recoveries = 0
	a.upNext.hold, a.upNext.waiting = upNextHold{}, false
	changed := a.current.Peek().VideoID != item.VideoID
	if changed {
		a.finishEpisodeProgress(false)
		a.leaveEpisode()
	}
	a.current.Set(item)
	a.total.Set(parseDuration(item.Duration))
	a.loudness = 0
	a.loudnessOK.Set(false)
	startAt := time.Duration(0)
	switch {
	case a.resumeID == item.VideoID:
		startAt = time.Duration(a.scrub * float64(time.Second))
	case item.IsEpisode():
		startAt = a.takeEpisode(item.VideoID)
	}
	a.resumeID = ""
	a.scrub, a.rawPlayErr = startAt.Seconds(), ""
	a.playErr.Set("")
	a.seeking.stop()
	a.seekTarget = 0
	a.speeding.stop()
	a.preload.stop()
	a.preloaded, a.preloadFailed = preloadedAudio{}, ""
	a.beginListen(item, automatic)
	a.prefetchNextLyrics()
	return startAt, changed
}

func (a *app) afterEnter(item youtube.MusicItem, changed bool) {
	a.loadPlayingPlaylistRest()
	if changed {
		a.notch.resetLyrics()
	}
	a.ensureUpNext()
	a.loadPanel()
	if changed {
		if runtime.GOOS != "darwin" && a.settings.NotifyTrack {
			a.notifyTrack(item)
		} else {
			a.notificationArtwork.stop()
		}
	}
	a.syncSystemMedia()
}

func (a *app) notifyTrack(item youtube.MusicItem) {
	notices := a.trackNotices()
	if notices == nil {
		return
	}
	show := func(icon []byte) {
		if notices.appActive() {
			notices.dismissNotification()
			return
		}
		notices.notify(item, icon, func() { a.update(a.advance) })
	}
	if !a.notificationArtworkNeeded() {
		a.notificationArtwork.stop()
		show(nil)
		return
	}
	startTask(a, &a.notificationArtwork, 8*time.Second, func(ctx context.Context) ([]byte, error) {
		return a.thumbs.NotificationIcon(ctx, item.Thumbnail)
	}, func(icon []byte, err error) {
		if a.current.Peek().VideoID != item.VideoID {
			return
		}
		if err != nil {
			log.Printf("fetching track notification artwork: %v", err)
			icon = nil
		}
		show(icon)
	})
}

func (a *app) trackNotices() trackNotices {
	if a.notices != nil {
		return a.notices
	}
	if a.desktop == nil {
		return nil
	}
	return a.desktop
}

func (a *app) starting() bool { return a.aiCheck.busy() || a.stream.busy() }

func (a *app) loading() bool { return a.starting() || a.player.Buffering() }

func (a *app) enqueue(item youtube.MusicItem, playNext bool) int {
	if item.VideoID == "" {
		return -1
	}
	if a.excludesItem(item) {
		_, why := a.excludedReason(item)
		a.say("Skipped " + item.Title + ": " + why)
		return -1
	}
	if a.current.Peek().VideoID == "" || a.queue.len() == 0 {
		a.playFrom(item, nil, 0, youtube.UpNextOptions{}, "Queue")
		a.say("Playing " + item.Title)
		return a.queue.index()
	}
	index := a.queue.insert(item, playNext, a.settings.AutoPlay)
	a.clearQueueSelection()
	a.rememberQueued(item.VideoID)
	a.learnCredits(item)
	if playNext {
		a.say(item.Title + " will play next")
	} else {
		a.say("Added " + item.Title + " to the queue")
	}
	a.syncPreload()
	a.syncSystemMedia()
	return index
}

func (a *app) moveQueue(rows []int, to int) {
	if a.queue.moveRows(rows, to) {
		a.queueChanged()
	}
}

func (a *app) removeFromQueue(index int) {
	if index < 0 || index >= a.queue.len() {
		return
	}
	title := a.queue.at(index).Title
	if !a.queue.remove(index) {
		return
	}
	a.say("Removed " + title + " from the queue")
	a.queueChanged()
}

func (a *app) selectedQueueIndices() []int {
	var indices []int
	for row := a.queue.rows() - 1; row >= 0; row-- {
		index, ok := a.queue.trackAt(row)
		if !ok || index == a.queue.index() {
			continue
		}
		if a.nowPlaying.queueSelection.PeekHas(queueRowKey(&a.queue, row)) {
			indices = append(indices, index)
		}
	}
	return indices
}

func (a *app) removeSelectedFromQueue() {
	indices := a.selectedQueueIndices()
	if len(indices) == 0 {
		return
	}
	a.queue.removeAll(indices)
	a.say(fmt.Sprintf("Removed %d tracks from the queue", len(indices)))
	a.queueChanged()
}

func (a *app) shiftInQueue(index, delta int) {
	if a.queue.shift(index, delta) {
		a.queueChanged()
	}
}

func (a *app) playNextInQueue(index int) {
	if index < 0 || index >= a.queue.len() {
		return
	}
	a.enqueue(a.queue.at(index), true)
}

func (a *app) clearUpcoming() {
	a.queueRest.stop()
	if a.queue.clearUpcoming() {
		a.say("Cleared the queue")
		a.queueChanged()
	}
}

func (a *app) queueChanged() {
	a.clearQueueSelection()
	a.nowPlaying.queueFollow.Set(a.nowPlaying.queueFollow.Peek() + 1)
	a.warmNext()
	a.syncPreload()
	a.ensureUpNext()
	a.syncSystemMedia()
}

func (a *app) clearQueueSelection() {
	a.nowPlaying.queueSelection.Clear()
	a.nowPlaying.queueSelectionAnchor = -1
	a.nowPlaying.setCursor(-1)
}

func (a *app) playVideoID(id string) {
	if id == "" {
		return
	}
	if i := a.queue.find(id); i >= 0 {
		a.start(a.queue.moveTo(i))
		return
	}
	for i, item := range a.page.Peek().playable {
		if item.VideoID == id {
			a.playFrom(item, a.page.Peek().playable, i, youtube.UpNextOptions{}, a.queue.source())
			return
		}
	}
	a.play(youtube.MusicItem{VideoID: id}, nil)
}

const pollInterval = 250 * time.Millisecond

func (a *app) startTicker() {
	failure := ""
	a.every(pollInterval, func() {
		now := a.player.Failure()
		if a.player.Playing() || a.player.Ended() || now != failure {
			failure = now
			a.update(a.poll)
		}
	})
}

func (a *app) poll() {
	if a.aiCheck.busy() || !a.player.Active() {
		return
	}
	if tag, ok := a.player.Advanced(); ok {
		a.followed(tag)
		return
	}
	if failure := a.player.Failure(); failure != "" {
		if a.stream.busy() {
			return
		}
		if a.player.StreamFailed() {
			if a.atTrackEnd() {
				log.Printf("playback: stream broke off at the end of the track video_id=%s at=%s: %s", a.current.Peek().VideoID, a.player.Position().Round(time.Second), failure)
				a.trackEnded()
				return
			}
			if a.recoverStream(failure) {
				return
			}
		}
		if a.rawPlayErr != failure {
			a.failPlayback(a.current.Peek(), "player stopped", failure)
		}
		if a.player.StreamFailed() {
			a.skipUnplayable(a.current.Peek())
		}
		return
	}
	if a.player.Ended() {
		if !a.stream.busy() {
			a.trackEnded()
		}
		return
	}
	if a.player.Playing() {
		a.syncEpisodeProgress()
		if a.recoveries > 0 && a.player.Position() > a.recoveredFrom+recoveryHealthy {
			a.recoveries = 0
		}
		a.observeListen()
		a.syncPreload()
		if a.upNext.hold.over(a.client()) {
			a.ensureUpNext()
		}
		if !a.scrubbing {
			a.scrub = a.player.Position().Seconds()
		}
		a.syncSystemMedia()
	}
}

func (a *app) trackEnded() {
	if a.repeat.Peek() == repeatTrack {
		a.startNext(a.current.Peek())
		return
	}
	a.advance()
}

func (a *app) advance() {
	if next, ok := a.queue.nextEligible(a.settings.AutoPlay, a.repeat.Peek(), a.settings.AutoSkipDisliked); ok {
		a.startNext(a.queue.moveTo(next))
		return
	}
	if a.settings.AutoSkipDisliked && a.queue.remaining() > 0 &&
		(!a.settings.AutoPlay || a.upNext.fetched && a.upNext.token == "" && !a.upNext.load.busy()) {
		a.upNext.waiting = false
		limit := a.queue.limit(a.settings.AutoPlay)
		if a.queue.index() < limit && (a.queue.index()+1 < limit || a.repeat.Peek() == repeatQueue) {
			a.say("Playback stopped because every remaining track is disliked")
		}
		a.stopAtQueueEnd()
		return
	}
	if a.settings.AutoPlay {
		a.upNext.waiting = true
		a.finishEpisodeProgress(false)
		a.player.Stop()
		a.syncSystemMedia()
		a.ensureUpNext()
		return
	}
	a.stopAtQueueEnd()
}

func (a *app) stopAtQueueEnd() {
	a.aiCheck.stop()
	a.stream.stop()
	a.finishEpisodeProgress(false)
	a.player.Stop()
	a.syncSystemMedia()
}

func (a *app) previous() {
	if a.queue.index() == 0 && a.upNext.waiting {
		a.start(a.current.Peek()) // it ended, so there is nothing to seek in
		return
	}
	if a.queue.index() == 0 || a.player.Position() > 3*time.Second {
		a.seek(0)
		return
	}
	a.start(a.queue.moveTo(a.queue.index() - 1))
}

func (a *app) seek(position time.Duration) {
	a.scrobble.listen.Break()
	a.seekTarget = position
	if !a.seeking.busy() {
		a.applySeek()
	}
}

func (a *app) applySeek() {
	at, playing := a.seekTarget, a.playing
	startTask(a, &a.seeking, noTimeout, func(ctx context.Context) (time.Duration, error) {
		a.player.SeekContext(ctx, at, a.cachedCopy(playing))
		return at, nil
	}, func(applied time.Duration, _ error) {
		a.seekVersion++
		if state := a.episodeProgress; state != nil {
			state.lastReported, state.lastPosition, state.lastSample = applied, applied, time.Now()
			state.seekVersion = a.seekVersion
		}
		a.syncSystemMedia()
		if a.seekTarget != applied {
			a.applySeek()
		}
	})
}

// cachedCopy is the cached file of a song that started as a stream, once its
// download is complete. It touches the disk, so call it off the main thread.
func (a *app) cachedCopy(playing playingAudio) player.Copy {
	if playing.file {
		return player.Copy{}
	}
	path, _ := a.currentAudioCache().Get(playing.videoID)
	return player.Copy{URL: playing.url, Path: path}
}

func (a *app) togglePlay() {
	if a.starting() {
		return
	}
	if a.playErr.Peek() != "" || !a.player.Active() {
		if a.current.Peek().VideoID != "" {
			a.start(a.current.Peek())
		}
		return
	}
	if a.player.Playing() {
		a.pause()
	} else {
		a.resume()
	}
}

func (a *app) resume() {
	if a.starting() || a.player.Playing() {
		return
	}
	if a.playErr.Peek() != "" || !a.player.Active() || a.player.Ended() {
		if a.current.Peek().VideoID != "" {
			a.start(a.current.Peek())
		}
	} else {
		a.player.Resume()
		if a.current.Peek().IsEpisode() {
			a.beginEpisodeProgress(a.current.Peek(), a.player.Position(), a.total.Peek())
		}
	}
	a.syncSystemMedia()
}

func (a *app) pause() {
	a.player.Pause()
	a.finishEpisodeProgress(false)
	a.syncSystemMedia()
}

func (a *app) setShuffle(on bool) {
	a.clearQueueSelection()
	a.shuffle.Set(on)
	if on {
		a.queue.shuffleQueue()
	} else {
		a.queue.restoreQueue()
	}
	a.syncPreload()
	a.syncSystemMedia()
}

func (a *app) setVolume(v float64) {
	a.volume = min(max(v, 0), 100)
	if a.volume > 0 {
		a.muted.Set(a.volume)
	}
	a.pushVolume()
	a.settings.Volume = a.volume
	a.syncSystemMedia()
}

// restoreVolume takes the saved volume. The slider's signal must follow,
// or the slider, as it is made, sets the volume back to what it holds.
func (a *app) restoreVolume() {
	a.volume = a.settings.Volume
	a.vol.Set(a.volume)
	a.player.SetVolume(playbackVolume(a.volume, 0, false, a.settings.LogVolume))
}

var playbackSpeeds = []float64{0.5, 0.8, 1, 1.2, 1.5, 1.8, 2, 2.5, 3}

func (a *app) speedFor(item youtube.MusicItem) float64 {
	speed := a.settings.MusicSpeed
	if item.IsEpisode() {
		speed = a.settings.PodcastSpeed
	}
	if slices.Contains(playbackSpeeds, speed) {
		return speed
	}
	return 1
}

func (a *app) applyCrossfade() {
	var fade time.Duration
	if a.settings.Crossfade {
		fade = time.Duration(a.settings.CrossfadeSeconds) * time.Second
	}
	a.player.SetCrossfade(fade)
}

func (a *app) setSpeed(speed float64) {
	if a.current.Peek().IsEpisode() {
		a.settings.PodcastSpeed = speed
	} else {
		a.settings.MusicSpeed = speed
	}
	a.saveSettings()
	a.applySpeed()
}

func (a *app) applySpeed() {
	if a.starting() {
		return
	}
	speed, playing := a.speedFor(a.current.Peek()), a.playing
	startTask(a, &a.speeding, noTimeout, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, a.player.SetSpeed(ctx, speed, a.cachedCopy(playing))
	}, func(struct{}, error) {
		a.syncSystemMedia()
	})
}

const defaultUnmuteVolume = 40

func (a *app) toggleMute() {
	switch {
	case a.volume > 0:
		a.muted.Set(a.volume)
		a.setVolume(0)
	case a.muted.Peek() > 0:
		a.setVolume(a.muted.Peek())
	default:
		a.setVolume(defaultUnmuteVolume)
	}
}

func (a *app) cycleRepeat() {
	a.repeat.Set(a.repeat.Peek().next())
	a.syncPreload()
	a.syncSystemMedia()
}

func (a *app) setAudioCacheLimit(limit int) {
	a.settings.CacheSongs = audio.ValidLimit(limit)
	a.cacheSongsText = strconv.Itoa(a.settings.CacheSongs)
	a.touch(a.t.cache)
	cache, count := a.currentAudioCache(), a.settings.CacheSongs
	a.run(func() { cache.SetLimit(count) })
	a.saveSettings()
}

func parseDuration(text string) time.Duration {
	parts := strings.Split(strings.TrimSpace(text), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	total := time.Duration(0)
	for _, part := range parts {
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 {
			return 0
		}
		total = total*60 + time.Duration(value)*time.Second
	}
	return total
}

func clock(d time.Duration) string {
	total := int(max(d, 0).Seconds())
	hours, minutes, seconds := total/3600, (total%3600)/60, total%60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}

// editCurrent changes the track that plays in place.
func (a *app) editCurrent(fn func(*youtube.MusicItem)) {
	item := a.current.Peek()
	fn(&item)
	a.current.Set(item)
}
