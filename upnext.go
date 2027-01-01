package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/youtube"
)

type upNextState struct {
	load    task
	options youtube.UpNextOptions
	fetched bool
	token   string
	seen    map[string]struct{}
	err     *ui.Signal[string]
	waiting bool
	hold    upNextHold
}

// upNextHold keeps the ticker from asking again right after a reply that
// brought no song to play next. Only the ticker heeds it: a song that starts
// or ends, Next, and an edited queue call ensureUpNext themselves.
type upNextHold struct {
	until time.Time
	wait  time.Duration
	// empty counts the replies in a row that brought no song.
	empty int
	// client and answered tell when the account changed or, if unreachable,
	// when YouTube Music answered some other request.
	client      *youtube.Client
	answered    uint64
	unreachable bool
}

const (
	// A failure can pass at any moment. Its longest wait stays under
	// preloadLead, so a network that returns before then still leaves time to
	// ready the next song.
	upNextFailedWait    = time.Second
	upNextFailedWaitMax = 15 * time.Second
	// YouTube Music did answer, and the same question soon after most likely
	// gets the same answer.
	upNextEmptyWait    = 15 * time.Second
	upNextEmptyWaitMax = 2 * time.Minute
	// maxEmptyUpNext bounds the empty replies followed at once by a different
	// question, such as the next page, so that pages without end cannot loop.
	maxEmptyUpNext = 3
)

func (h *upNextHold) after(client *youtube.Client, first, longest, atLeast time.Duration) {
	h.wait = min(max(2*h.wait, first), longest)
	h.until = time.Now().Add(max(h.wait, atLeast))
	h.client, h.answered, h.unreachable = client, client.Answered(), false
}

func (h *upNextHold) over(client *youtube.Client) bool {
	return !time.Now().Before(h.until) || client != h.client || h.unreachable && client.Answered() != h.answered
}

func (h *upNextHold) failed(client *youtube.Client, err error) {
	atLeast := time.Duration(0)
	var status *youtube.HTTPStatusError
	if errors.As(err, &status) && status.Code == http.StatusTooManyRequests {
		atLeast = status.RetryAfter
	}
	h.after(client, upNextFailedWait, upNextFailedWaitMax, atLeast)
	h.unreachable = errors.Is(err, youtube.ErrUnreachable) || errors.Is(err, context.DeadlineExceeded)
}

// cameEmpty takes a reply without songs. sameNext tells that the next request
// would ask the same question.
func (h *upNextHold) cameEmpty(client *youtube.Client, sameNext bool) {
	h.empty++
	if sameNext || h.empty > maxEmptyUpNext {
		h.after(client, upNextEmptyWait, upNextEmptyWaitMax, 0)
	}
}

func (a *app) resetUpNext(options youtube.UpNextOptions) {
	u := &a.upNext
	u.load.stop()
	u.options, u.fetched, u.token, u.waiting = options, false, "", false
	u.err.Set("")
	u.seen = map[string]struct{}{}
}

const upNextTimeout = 45 * time.Second

func (a *app) ensureUpNext() {
	u := &a.upNext
	if a.queue.playlistMore() != "" || a.queueRest.busy() || !a.settings.AutoPlay || a.current.Peek().VideoID == "" || u.load.busy() || a.queue.len() == 0 {
		return
	}
	client := a.client()
	continuation := ""
	if u.fetched {
		switch {
		case u.token == "":
			if a.queue.remaining() > 0 {
				return
			}
			u.seen = map[string]struct{}{}
			u.options = youtube.UpNextOptions{VideoID: a.current.Peek().VideoID}
		case a.queue.remaining() > 1 && !u.waiting:
			return
		default:
			continuation = u.token
			if u.seen == nil {
				u.seen = map[string]struct{}{}
			}
			if _, seen := u.seen[continuation]; seen {
				u.token = ""
				a.stopWaiting()
				return
			}
			u.seen[continuation] = struct{}{}
		}
	}
	u.fetched = true
	options := u.options
	startTask(a, &u.load, upNextTimeout, func(ctx context.Context) (*youtube.BrowseResult, error) {
		ctx = youtube.PrivateRequest(ctx) // its errors carry Retry-After
		if continuation == "" {
			return client.GetUpNext(ctx, options)
		}
		return client.ContinueUpNext(ctx, options, continuation)
	}, func(result *youtube.BrowseResult, err error) {
		if err != nil {
			u.hold.failed(client, err)
			u.err.Set(err.Error())
			u.token = ""
			a.stopWaiting()
			return
		}
		u.err.Set("")
		if result.QueuePlaylistID != "" {
			if u.options.PlaylistID != "" && u.options.PlaylistID != result.QueuePlaylistID {
				u.options.PlaylistIndex = nil
			}
			u.options.PlaylistID = result.QueuePlaylistID
		}
		a.learnLikes(result.Items)
		a.learnCredits(result.Items...)
		u.token = result.ContinuationToken
		if u.token == continuation {
			u.token = ""
		}
		a.clearQueueSelection()
		upcoming := a.queue.remaining()
		a.queue.appendGenerated(a.visibleItems(result.Items))
		if a.queue.remaining() > upcoming {
			u.hold = upNextHold{}
		} else {
			freshMix := youtube.UpNextOptions{VideoID: a.current.Peek().VideoID}
			u.hold.cameEmpty(client, u.token == "" && continuation == "" && options == freshMix)
		}
		a.warmNext()
		if !u.waiting {
			return
		}
		_, eligible := a.queue.nextEligible(a.settings.AutoPlay, a.repeat.Peek(), a.settings.AutoSkipDisliked)
		switch {
		case a.queue.remaining() > 0 && eligible:
			u.waiting = false
			a.advance()
		case a.settings.AutoSkipDisliked && u.token != "":
			a.ensureUpNext()
		case !a.settings.AutoSkipDisliked && continuation != "":
			a.ensureUpNext()
		case a.settings.AutoSkipDisliked && a.queue.remaining() > 0:
			u.waiting = false
			a.advance()
		default:
			u.waiting = false
			a.stopAtQueueEnd()
		}
	})
}

// stopWaiting ends the wait for a song from Up next, which brought none. A song
// that the user queued meanwhile plays.
func (a *app) stopWaiting() {
	if !a.upNext.waiting {
		return
	}
	a.upNext.waiting = false
	if _, ok := a.queue.nextEligible(a.settings.AutoPlay, a.repeat.Peek(), a.settings.AutoSkipDisliked); ok {
		a.advance()
		return
	}
	a.stopAtQueueEnd()
}

func (a *app) setAutoPlay(enabled bool) {
	if a.settings.AutoPlay == enabled {
		return
	}
	a.settings.AutoPlay = enabled
	a.saveSettings()
	a.upNext.load.stop()
	a.upNext.err.Set("")
	a.upNext.waiting = false
	if enabled {
		a.upNext.fetched, a.upNext.token = false, ""
		a.upNext.seen = map[string]struct{}{}
		a.upNext.options.VideoID = a.current.Peek().VideoID
		a.queue.regenerate()
		a.ensureUpNext()
	}
	a.syncPreload()
	a.syncSystemMedia()
}
