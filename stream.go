package main

import (
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/playerjs"
	"github.com/elianiva/meiro/internal/ytdlp"
	"github.com/elianiva/meiro/player"
	"github.com/elianiva/meiro/youtube"
)

const (
	directSource = "YouTube player request"
	solvedSource = "YouTube TV player request, solved by Meiro"
)

func resolveAudio(client *youtube.Client, js *playerjs.Solver, auth *audioAuth, traces *resolveTraces, bans *anonymousBans) audio.Resolver {
	return func(ctx context.Context, videoID string) (string, time.Duration, error) {
		trace := resolveTrace{VideoID: videoID, Signed: false}
		started := time.Now()
		defer func() { trace.Elapsed = time.Since(started); traces.put(trace) }()
		cookie, signed := auth.get()
		// With "Audio from account" off, a track that YouTube does not serve
		// anonymously plays as the signed-in account anyway.
		account, accountClient := auth.account()
		if cookie == "" && account != "" && bans.banned(videoID) {
			log.Printf("playback: googlevideo refused the anonymous URL video_id=%s, resolving as the account", videoID)
			url, total, err := resolveWith(ctx, videoID, &trace, client, js, account, accountClient, bans)
			if err == nil || ctx.Err() != nil {
				return url, total, err
			}
			account = ""
		}
		url, total, err := resolveWith(ctx, videoID, &trace, client, js, cookie, signed, bans)
		if err == nil || cookie != "" || account == "" || ctx.Err() != nil ||
			!accountMayPlay(err) && !accountMayPlay(errors.New(trace.SolvedError)) {
			return url, total, err
		}
		log.Printf("playback: YouTube refused the anonymous request video_id=%s, retrying as the account", videoID)
		return resolveWith(ctx, videoID, &trace, client, js, account, accountClient, bans)
	}
}

func resolveWith(ctx context.Context, videoID string, trace *resolveTrace, client *youtube.Client, js *playerjs.Solver, cookie string, signed *youtube.Client, bans *anonymousBans) (string, time.Duration, error) {
	trace.Signed, trace.DirectError, trace.SolvedError = false, "", ""
	playback := client
	if cookie != "" {
		trace.Signed = true
		if signed != nil {
			playback = signed
		}
	}
	switch {
	case cookie != "":
		// The VisionOS client cannot ask as an account, so a signed-in
		// track starts with the TV player as its account.
	case bans.banned(videoID):
		trace.DirectError = "skipped: googlevideo refused an anonymous URL for this track"
	default:
		url, total, err := playback.AudioStream(ctx, videoID)
		if err == nil {
			trace.Source, trace.URL = directSource, url
			return url, total, nil
		}
		trace.DirectError = err.Error()
		if ctx.Err() != nil {
			return "", 0, err
		}
		log.Printf("playback: direct resolve failed video_id=%s, solving the TV player: %v", videoID, err)
	}
	player, err := js.Player(ctx)
	if err == nil {
		url, total, solveErr := playback.TVAudioStream(ctx, videoID, player)
		if solveErr != nil {
			// YouTube may refuse the player at hand when a newer one is out.
			if newer := js.Newer(ctx, player); newer != nil {
				player = newer
				url, total, solveErr = playback.TVAudioStream(ctx, videoID, player)
			}
		}
		trace.Player = player.Hash()
		if solveErr == nil {
			trace.Source, trace.URL = solvedSource, url
			return url, total, nil
		}
		err = solveErr
	}
	trace.SolvedError = err.Error()
	if ctx.Err() != nil {
		return "", 0, err
	}
	log.Printf("playback: solved resolve failed video_id=%s signed_in=%t, trying yt-dlp: %v", videoID, trace.Signed, err)
	trace.Source = "yt-dlp"
	url, total, run, err := ytdlp.Resolve(ctx, videoID, cookie, func(updated string) {
		if signed != nil && signed.CookieAuth() != nil {
			signed.CookieAuth().MergeHeader(updated)
		}
	})
	trace.Run, trace.URL = run, url
	return url, total, err
}

// doubtPlayer tells the solver that a URL it solved for this track broke off.
func (a *app) doubtPlayer(videoID string) {
	if trace, ok := a.traces.get(videoID); ok && trace.Source == solvedSource {
		a.playerJS.Doubt(trace.Player)
	}
}

const anonymousBanFor = 2 * time.Minute

// anonymousBans remembers for a while that googlevideo refused an anonymous
// URL for a track. Another one would likely be refused too, so recovery
// resolves as the signed-in account, or solves the TV player when signed out.
type anonymousBans struct {
	mu    sync.Mutex
	until map[string]time.Time
}

func (b *anonymousBans) ban(videoID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	for id, until := range b.until {
		if now.After(until) {
			delete(b.until, id)
		}
	}
	if b.until == nil {
		b.until = make(map[string]time.Time)
	}
	b.until[videoID] = now.Add(anonymousBanFor)
}

func (b *anonymousBans) banned(videoID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	until, ok := b.until[videoID]
	return ok && time.Now().Before(until)
}

func refused(failure string) bool {
	failure = strings.ToLower(failure)
	return strings.Contains(failure, "server returned 403") || strings.Contains(failure, "403 forbidden") || strings.Contains(failure, "http 403") || strings.Contains(failure, "http error 403")
}

// audioSession is a session's saved cookie and its client.
type audioSession struct {
	cookie string
	client *youtube.Client
}

// current is the session with the client's own cookie, which it renews.
func (s audioSession) current() (string, *youtube.Client) {
	if s.client != nil && s.client.CookieAuth() != nil {
		return s.client.CookieAuth().Cookie(), s.client
	}
	return s.cookie, s.client
}

// audioAuth holds the session that plays audio as the account, when
// "Audio from account" is on: its cookie for yt-dlp and its client.
type audioAuth struct {
	mu   sync.Mutex
	play audioSession

	// The signed-in session whatever the setting, for tracks YouTube only
	// plays to an account.
	signedIn audioSession
}

func (s *audioAuth) account() (string, *youtube.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signedIn.current()
}

func (s *audioAuth) get() (string, *youtube.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.play.current()
}

func (s *audioAuth) setAccount(cookie string, client *youtube.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.signedIn = audioSession{cookie, client}
}

func (s *audioAuth) set(cookie string, client *youtube.Client) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := audioSession{cookie, client}
	changed := s.play != next
	s.play = next
	return changed
}

func (a *app) syncAudioAuth() {
	cookie, client := "", (*youtube.Client)(nil)
	s := a.account.session.Peek()
	if s != nil {
		a.audioAuth.setAccount(s.currentCookie(), s.client)
	} else {
		a.audioAuth.setAccount("", nil)
	}
	if a.settings.AccountAudio && s != nil {
		cookie, client = s.currentCookie(), s.client
	}
	if a.audioAuth.set(cookie, client) {
		a.streams.Reset()
	}
}

type resolvedAudio struct {
	url          string
	total        time.Duration
	fromCache    bool
	playErr      error
	loudnessLate bool // the track started before its loudness came
}

func (a *app) streamAudio(item youtube.MusicItem, startAt time.Duration, changed bool) {
	cache := a.currentAudioCache()
	accountProgress := a.signedIn()
	lookup, requestLoudness := a.lookUpLoudness(item.VideoID)
	known, knownOK := a.knownLoudness(item.VideoID)
	volume, normalize, logarithmic := a.volume, a.settings.NormalizeLoudness, a.settings.LogVolume
	speed := a.speedFor(item)
	streams := a.streams
	local := a.downloaded(item.VideoID)
	log.Printf("playback: resolving video_id=%s", item.VideoID)
	startTask(a, &a.stream, audio.ResolveTimeout, func(ctx context.Context) (resolvedAudio, error) {
		if err := a.player.StopContext(ctx); err != nil {
			return resolvedAudio{}, err
		}
		wait, cancel := context.WithTimeout(ctx, loudnessWait)
		defer cancel()
		if requestLoudness != nil {
			go requestLoudness()
		}
		if err := a.player.SetSpeed(ctx, speed, player.Copy{}); err != nil {
			return resolvedAudio{}, err
		}
		found, err := findAudio(ctx, streams, item, local, cache)
		if err != nil || ctx.Err() != nil {
			return found, err
		}
		switch {
		case lookup == nil:
		case lookup.wait(wait):
			known, knownOK = lookup.value, lookup.err == nil
		case ctx.Err() != nil:
			return found, ctx.Err()
		default:
			found.loudnessLate = true
		}
		a.player.SetVolume(playbackVolume(volume, known.LoudnessDB, knownOK && normalize, logarithmic))
		if accountProgress && item.IsEpisode() {
			startAt = max(startAt, episodeProgressPosition(item, found.total))
		}
		found.playErr = a.player.PlayAtContext(ctx, found.url, startAt, false)
		return found, nil
	}, func(found resolvedAudio, err error) {
		if err != nil {
			a.failPlayback(item, "audio resolution failed", err.Error())
			a.skipUnplayable(item)
			return
		}
		if found.loudnessLate {
			a.pushVolume() // a value that came since must not change a track already heard
		} else {
			a.applyLoudness()
		}
		if found.total > 0 {
			a.total.Set(found.total)
			a.refreshLyrics()
		}
		if found.playErr != nil {
			a.failPlayback(item, "player could not open", found.playErr.Error())
			a.skipUnplayable(item)
			return
		}
		log.Printf("playback: audio started video_id=%s from_cache=%t duration=%s", item.VideoID, found.fromCache, found.total)
		a.applySpeed()
		a.audioStarted(item, found, a.player.Position(), changed, cache)
		a.syncSystemMedia()
	})
}

func (a *app) audioStarted(item youtube.MusicItem, found resolvedAudio, position time.Duration, changed bool, cache *audio.Cache) {
	a.skipped = 0
	a.aiRefills = 0
	a.recordHistory(item)
	if item.IsEpisode() {
		a.beginEpisodeProgress(item, position, found.total)
	} else if changed {
		a.reportPlayback(item)
	}
	a.playing = playingAudio{videoID: item.VideoID, url: found.url, file: found.fromCache}
	if !found.fromCache {
		cache.Add(item.VideoID, found.url)
	}
	a.warmNext()
}

const preloadLead = 20 * time.Second

const probeTimeout = 15 * time.Second

type preloadedAudio struct {
	id string
	resolvedAudio
}

// following is the song that plays after this one, and the queue indexes that
// lead to it: first those of the excluded songs that skipExcluded would pass on
// the way, then its own. There are none when the track repeats.
func (a *app) following() (path []int, next youtube.MusicItem, ok bool) {
	if a.repeat.Peek() == repeatTrack {
		return nil, a.current.Peek(), a.current.Peek().VideoID != ""
	}
	q := a.queue.data() // moveTo on this copy leaves the queue as it is
	i, ok := q.nextEligible(a.settings.AutoPlay, a.repeat.Peek(), a.settings.AutoSkipDisliked)
	for ok && len(path) < len(q.items) {
		path, next = append(path, i), q.moveTo(i)
		if !a.excludesItem(next) {
			return path, next, true
		}
		i, ok = q.next(a.settings.AutoPlay, a.repeat.Peek())
	}
	return nil, youtube.MusicItem{}, false
}

// holdsPrefetch reports whether next may yet be skipped, so nothing of it is
// fetched ahead. Unlike excludesItem it holds a song whose AI status is not
// known yet.
func (a *app) holdsPrefetch(next youtube.MusicItem) bool {
	return a.settings.ExcludeAIGenerated && isMusicTrack(next) && a.aiDisclosure(next) != youtube.AINone || a.artistBlocks(next)
}

func (a *app) syncPreload() {
	_, next, ok := a.following()
	if ok && a.holdsPrefetch(next) {
		ok = false
		defer a.askAIAhead(next)
	}
	if held := a.player.Preloaded(); held != "" && (!ok || held != next.VideoID) {
		a.player.CancelPreload()
		a.preloaded = preloadedAudio{}
	}
	if !ok || a.preload.busy() && a.preloadFor != next.VideoID {
		a.preload.stop()
	}
	speedChangesAtNext := ok && a.speedFor(next) != a.speedFor(a.current.Peek())
	if !ok || a.starting() || a.preload.busy() || a.preloadFailed == next.VideoID || speedChangesAtNext ||
		a.player.Preloaded() == next.VideoID || a.total.Peek() <= 0 || !a.player.Playing() ||
		a.total.Peek()-a.player.Position() > preloadLead {
		return
	}
	cache := a.currentAudioCache()
	local := a.downloaded(next.VideoID)
	a.preloadFor = next.VideoID
	a.fetchLoudness(next)
	startTask(a, &a.preload, audio.ResolveTimeout, func(ctx context.Context) (preloadedAudio, error) {
		found, err := findAudio(ctx, a.streams, next, local, cache)
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return preloadedAudio{}, err
		}
		return preloadedAudio{next.VideoID, found}, a.player.PreloadContext(ctx, next.VideoID, found.url)
	}, func(found preloadedAudio, err error) {
		if err != nil {
			log.Printf("playback: could not preload video_id=%s: %v", next.VideoID, err)
			a.preloadFailed = next.VideoID
			return
		}
		log.Printf("playback: preloaded video_id=%s from_cache=%t", next.VideoID, found.fromCache)
		a.preloaded = found
	})
}

func (a *app) followed(tag string) {
	path, next, ok := a.following()
	if !ok || next.VideoID != tag || a.preloaded.id != tag {
		a.trackEnded()
		return
	}
	found := a.preloaded
	item := next
	if len(path) > 1 {
		a.sayExcluded(a.queue.at(path[0]))
	}
	for _, i := range path {
		item = a.queue.moveTo(i)
	}
	startAt, changed := a.enterTrack(item, true)
	a.applyLoudness()
	if found.total > 0 {
		a.total.Set(found.total)
	}
	if item.IsEpisode() {
		if a.signedIn() {
			startAt = max(startAt, episodeProgressPosition(item, found.total))
		}
		if startAt > 0 {
			a.seek(startAt)
		}
	}
	log.Printf("playback: audio followed on video_id=%s from_cache=%t duration=%s", item.VideoID, found.fromCache, found.total)
	a.audioStarted(item, found.resolvedAudio, startAt, changed, a.currentAudioCache())
	a.afterEnter(item, changed)
	a.syncSystemMedia()
}

func (a *app) failPlayback(item youtube.MusicItem, what, raw string) {
	log.Printf("playback: %s video_id=%s: %s", what, item.VideoID, raw)
	a.rawPlayErr = raw
	a.playErr.Set(playErrorMessage(raw))
	a.syncSystemMedia()
}

const (
	maxRecoveries   = 3
	recoveryHealthy = 10 * time.Second
	recoveryBackoff = 500 * time.Millisecond
	endOfTrackLead  = 3 * time.Second
)

func (a *app) atTrackEnd() bool {
	if a.total.Peek() <= 0 || a.player.Paused() {
		return false
	}
	return a.total.Peek()-a.player.Position() <= endOfTrackLead
}

func (a *app) recoverStream(failure string) bool {
	item := a.current.Peek()
	if item.VideoID == "" || a.recoveries >= maxRecoveries {
		return false
	}
	a.recoveries++
	attempt := a.recoveries
	// Signed out, only a refused VisionOS URL has another client to turn to.
	account, _ := a.audioAuth.account()
	if trace, ok := a.traces.get(item.VideoID); ok && !trace.Signed && (trace.viaVisionOS() || account != "") && refused(failure) {
		log.Printf("playback: googlevideo refused the URL from %s video_id=%s, avoiding anonymous URLs for %s", trace.Source, item.VideoID, anonymousBanFor)
		a.anonymousBans.ban(item.VideoID)
	}
	a.doubtPlayer(item.VideoID)
	at := a.player.Position()
	if attempt == 1 {
		a.recoveredFrom = at
	}
	paused, bySleep := a.player.Paused(), a.suspendedWhilePlaying
	badCopy := a.player.CopyInUse()
	cache := a.currentAudioCache()
	local := a.downloaded(item.VideoID)
	log.Printf("playback: stream broke off video_id=%s at=%s attempt=%d/%d: %s", item.VideoID, at.Round(time.Second), attempt, maxRecoveries, failure)
	a.fetchCurrentLoudness()
	startTask(a, &a.stream, audio.ResolveTimeout+time.Duration(attempt)*recoveryBackoff, func(ctx context.Context) (resolvedAudio, error) {
		if badCopy != "" {
			cache.Drop(item.VideoID, badCopy)
		}
		// When only the cached file failed, the stream is worth trying at once.
		if badCopy == "" || attempt > 1 {
			if err := a.sleep(ctx, time.Duration(attempt)*recoveryBackoff); err != nil {
				return resolvedAudio{}, err
			}
			a.streams.Forget(item.VideoID)
		}
		found, err := findAudio(ctx, a.streams, item, local, cache)
		if err != nil || ctx.Err() != nil {
			return found, err
		}
		found.playErr = a.player.PlayAtContext(ctx, found.url, at, paused)
		return found, nil
	}, func(found resolvedAudio, err error) {
		if err == nil {
			err = found.playErr
		}
		if err != nil {
			log.Printf("playback: recovery failed video_id=%s attempt=%d/%d: %v", item.VideoID, attempt, maxRecoveries, err)
			if !a.recoverStream(err.Error()) {
				a.failPlayback(item, "recovery failed", err.Error())
				a.skipUnplayable(item)
			}
			return
		}
		a.playing = playingAudio{videoID: item.VideoID, url: found.url, file: found.fromCache}
		a.applyLoudness()
		a.applySpeed()
		if paused && bySleep && !a.suspendedWhilePlaying {
			a.player.Resume()
		}
		a.syncSystemMedia()
	})
	return true
}

func findAudio(ctx context.Context, streams *audio.URLs, item youtube.MusicItem, local string, cache *audio.Cache) (resolvedAudio, error) {
	found := resolvedAudio{total: parseDuration(item.Duration)}
	if local != "" {
		if _, err := os.Stat(local); err != nil {
			log.Printf("playback: downloaded audio unavailable video_id=%s: %v", item.VideoID, err)
			local = ""
		}
	}
	path, ok := local, local != ""
	if ok {
		log.Printf("playback: playing downloaded audio video_id=%s", item.VideoID)
	} else if path, ok = cache.Get(item.VideoID); ok {
		log.Printf("playback: audio cache hit video_id=%s", item.VideoID)
	}
	if ok {
		found.url, found.fromCache = path, true
		if found.total <= 0 {
			probe, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()
			found.total = audio.Probe(probe, path)
		}
		return found, nil
	}
	url, total, err := streams.Get(ctx, item.VideoID)
	found.url = url
	if total > 0 {
		found.total = total
	}
	return found, err
}

func (a *app) warmNext() {
	_, next, ok := a.following()
	a.currentAudioCache().Want(a.current.Peek().VideoID, next.VideoID)
	if !ok {
		return
	}
	if a.holdsPrefetch(next) {
		return
	}
	if next.VideoID == "" || next.VideoID == a.current.Peek().VideoID {
		return
	}
	a.fetchLoudness(next)
	if a.isDownloaded(next.VideoID) {
		return
	}
	cache := a.currentAudioCache()
	a.run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), audio.ResolveTimeout)
		defer cancel()
		url, _, err := a.streams.Get(ctx, next.VideoID)
		if err != nil {
			log.Printf("playback: could not resolve next video_id=%s: %v", next.VideoID, err)
			return
		}
		if cache.Warmable() {
			cache.Add(next.VideoID, url)
		}
	})
}

func (a *app) offerPremium() {
	s := a.account.session.Peek()
	if s == nil || a.settings.AccountAudio || a.settings.PremiumOffered {
		return
	}
	hasPremium := a.hasPremium
	cookie := s.currentCookie()
	spawn(a, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		premium, err := hasPremium(ctx, cookie, s.mergeCookies)
		if err != nil {
			log.Printf("account: premium check failed: %v", err)
		}
		return premium
	}, func(premium bool) {
		if !premium || a.account.session.Peek() != s || a.settings.AccountAudio || a.settings.PremiumOffered {
			return
		}
		a.settings.PremiumOffered = true
		a.saveSettings()
		a.noticePremium = true
		a.say("YouTube Premium found. Play audio as your account for higher bitrate?")
	})
}
