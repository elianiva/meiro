package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/youtube"
)

func resetAIFilterApp(t *tear.T, a *app, r *resolved) {
	resetFakes()
	t.Cleanup(resetFakes)
	a.player.Stop()
	a.aiCheck.stop()
	a.aiAhead.stop()
	a.aiAheadOf = nil
	a.preload.stop()
	a.streams.Reset()
	a.aiFilter, a.run = newAIFilter(), func(work func()) { work() }
	a.settings.ExcludeAIGenerated, a.settings.AutoPlay = false, false
	r.mu.Lock()
	r.ids = nil
	r.mu.Unlock()
}

func TestExcludeAIGeneratedSettingIsSearchableAndSaved(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		a := newTestApp(t)
		a.saver.Path = filepath.Join(t.TempDir(), "settings.json")
		a.router.Push("/settings")
		tt := newTester(t, a.view, 1000, 900)
		if err := tt.Click("Search settings"); err != nil {
			t.Fatal(err)
		}
		tt.Type("artificial intelligence")
		mustShow(t, tt, "Exclude AI-generated songs")
		if err := tt.Click("Exclude AI-generated songs"); err != nil {
			t.Fatal(err)
		}
		a.saver.Wait()
		if !a.settings.ExcludeAIGenerated || !settings.Load(a.saver.Path).ExcludeAIGenerated {
			t.Fatal("the switch did not enable and save the AI filter")
		}
	})
}

func TestExcludedSongsAreSkippedBeforeAudio(t *testing.T) {
	a, r := playbackApp(t)
	tear.Check(t, func(t *tear.T) {
		resetAIFilterApp(t, a, r)
		n, exclude := tear.IntRange(2, 5).Draw(t, "tracks"), tear.Bool().Draw(t, "exclude")
		items := tracks("s0", "s1", "s2", "s3", "s4")[:n]
		marked := append([]bool{true}, tear.SliceOfN(tear.Bool(), n-2, n-2).Draw(t, "marked")...)
		marked = append(marked, false)
		for i, it := range items {
			if marked[i] {
				markFakeAI(it.VideoID)
			}
		}
		target, checks := 0, 0
		if exclude {
			target = slices.IndexFunc(marked, func(m bool) bool { return !m })
			checks = target + 1
		}
		a.settings.ExcludeAIGenerated = exclude
		a.play(items[0], items)
		if a.current.Peek().VideoID != items[target].VideoID || !r.asked(items[target].VideoID) || exclude && len(r.ids) != 1 || int(aiChecks.Load()) != checks {
			t.Fatalf("exclude=%v: current %q resolved %v lookups %d; want %q (marked=%v)", exclude, a.current.Peek().VideoID, r.ids, aiChecks.Load(), items[target].VideoID, marked)
		}
	})
}

func TestAIFilterWaitsForTheNextTrackBeforeAnotherEnd(t *testing.T) {
	a, r := tonesApp(t, 2)
	tear.Check(t, func(t *tear.T) {
		resetAIFilterApp(t, a, r)
		n := tear.IntRange(3, 5).Draw(t, "tracks")
		items := tracks("w0", "w1", "w2", "w3", "w4")[:n]
		markFakeAI(items[1].VideoID)
		a.settings.ExcludeAIGenerated = true
		a.resumeID, a.scrub = items[0].VideoID, 1.95
		a.play(items[0], items)
		drain := deferredRunner(a)
		for deadline := time.Now().Add(5 * time.Second); !a.player.Ended(); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the first track did not finish")
			}
		}
		a.update(a.poll)
		a.update(a.poll)
		a.update(a.poll)
		if a.queue.index() != 1 || !a.aiCheck.busy() || len(r.ids) != 1 {
			t.Fatalf("pending lookup: index %d checking %v resolved %v; want only the next track pending", a.queue.index(), a.aiCheck.busy(), r.ids)
		}
		for range 20 {
			drain()
		}
		if a.current.Peek().VideoID != items[2].VideoID || len(r.ids) != 2 || !r.asked(items[2].VideoID) || int(aiChecks.Load()) != 3 {
			t.Fatalf("after lookup: current %q resolved %v lookups %d; want %q", a.current.Peek().VideoID, r.ids, aiChecks.Load(), items[2].VideoID)
		}
	})
}

func TestEnablingAIFilterCancelsAnExcludedPreload(t *testing.T) {
	a, r := tonesApp(t, 5)
	tear.Check(t, func(t *tear.T) {
		resetAIFilterApp(t, a, r)
		pending := tear.Bool().Draw(t, "pending")
		items := tracks("cur", "pre-marked", "after")
		a.rememberAIDisclosure("pre-marked", youtube.AIAlteredOrGenerated)
		a.play(items[0], items)
		var drain func()
		if pending {
			drain = deferredRunner(a)
		}
		a.update(a.poll)
		if pending != a.preload.busy() || (!pending) != (a.player.Preloaded() == "pre-marked") {
			t.Fatalf("pending %v: busy %v preloaded %q", pending, a.preload.busy(), a.player.Preloaded())
		}
		a.togglePlay()
		a.setExcludeAIGenerated(true)
		if pending {
			drain()
		}
		if a.queue.find("pre-marked") >= 0 || a.preload.busy() || a.player.Preloaded() != "" || a.queue.at(a.queue.index()+1).VideoID != "after" || a.excludesItem(a.queue.at(a.queue.index()+1)) {
			t.Fatalf("pending %v: queue %v, preload busy %v held %q", pending, ids(a.queue.items()), a.preload.busy(), a.player.Preloaded())
		}
	})
}

func TestAIFilterDropsASupersededLookup(t *testing.T) {
	a, r := playbackApp(t)
	tear.Check(t, func(t *tear.T) {
		resetAIFilterApp(t, a, r)
		n := tear.IntRange(1, 4).Draw(t, "tracks")
		items := tracks("p0", "p1", "p2", "p3")[:n]
		a.settings.ExcludeAIGenerated = true
		drain := deferredRunner(a)
		a.play(items[0], items)
		if !a.aiCheck.busy() || len(r.ids) != 0 {
			t.Fatalf("lookup not pending: busy %v resolved %v", a.aiCheck.busy(), r.ids)
		}
		next := 0
		if n > 1 {
			next = tear.IntRange(1, n-1).Draw(t, "next")
			a.play(items[next], items[next:])
		} else {
			a.trackEnded()
		}
		for range 20 {
			drain()
		}
		if r.asked(items[0].VideoID) || n > 1 && (a.current.Peek().VideoID != items[next].VideoID || len(r.ids) != 1 || !r.asked(items[next].VideoID)) ||
			n == 1 && (len(r.ids) != 0 || a.player.Active() || a.aiCheck.busy()) {
			t.Fatalf("after supersede: current %q resolved %v active %v checking %v", a.current.Peek().VideoID, r.ids, a.player.Active(), a.aiCheck.busy())
		}
	})
}

func TestAFailedDisclosureRequestStillPlaysTheTrack(t *testing.T) {
	a, r := playbackApp(t)
	sw := &switchable{}
	a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: sw}})
	tear.Check(t, func(t *tear.T) {
		resetAIFilterApp(t, a, r)
		failure := tear.SampledFrom([]string{"server", "offline", "empty"}).Draw(t, "failure")
		sw.set(failure)
		n := tear.IntRange(1, 4).Draw(t, "tracks")
		index := tear.IntRange(0, n-1).Draw(t, "index")
		items := tracks("f0", "f1", "f2", "f3")[:n]
		a.settings.ExcludeAIGenerated = true
		a.playFrom(items[index], items, index, youtube.UpNextOptions{}, "")
		status, ok := a.aiFilter.get(items[index].VideoID)
		if a.current.Peek().VideoID != items[index].VideoID || len(r.ids) != 1 || !r.asked(items[index].VideoID) || a.starting() || a.playErr.Peek() != "" || ok || status != youtube.AIUnknown || a.aiDisclosure(a.current.Peek()) != youtube.AIUnknown {
			t.Fatalf("%s: current %q resolved %v starting %v error %q cache %v (%v); want the track to play without a remembered label", failure, a.current.Peek().VideoID, r.ids, a.starting(), a.playErr.Peek(), status, ok)
		}
	})
}

func TestOnlyNewRecommendationBatchesAreBounded(t *testing.T) {
	a, r := playbackApp(t)
	music := &aiQueueMusic{}
	a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: music}})
	tear.Check(t, func(t *tear.T) {
		resetAIFilterApp(t, a, r)
		aiCount, humanBatch := tear.IntRange(1, 6).Draw(t, "source"), tear.IntRange(0, 3).Draw(t, "human batch")
		items := tracks("b0", "b1", "b2", "b3", "b4", "b5")[:aiCount]
		for _, it := range items {
			markFakeAI(it.VideoID)
		}
		music.batches, music.humanBatch = 0, humanBatch
		a.settings.ExcludeAIGenerated, a.settings.AutoPlay = true, true
		a.play(items[0], items)
		want := fmt.Sprintf("rec-%d-4", humanBatch)
		if humanBatch == 0 {
			if music.batches == 0 || music.batches > 3 || a.upNext.waiting || a.starting() || a.player.Active() || len(r.ids) != 0 {
				t.Fatalf("AI batches: batches %d waiting %v starting %v active %v resolved %v; want new batches bounded", music.batches, a.upNext.waiting, a.starting(), a.player.Active(), r.ids)
			}
		} else if a.current.Peek().VideoID != want || len(r.ids) != 1 || !r.asked(want) {
			t.Fatalf("human batch %d: batches %d current %q resolved %v; want %q", humanBatch, music.batches, a.current.Peek().VideoID, r.ids, want)
		}
	})
}

func TestAIFilterScansTheQueuePastFourMarkedSongs(t *testing.T) {
	a, r := playbackApp(t)
	tear.Check(t, func(t *tear.T) {
		resetAIFilterApp(t, a, r)
		aiCount, human, repeat := tear.IntRange(4, 8).Draw(t, "marked"), tear.Bool().Draw(t, "human"), tear.SampledFrom([]repeatMode{repeatOff, repeatQueue, repeatTrack}).Draw(t, "repeat")
		items := tracks("m0", "m1", "m2", "m3", "m4", "m5", "m6", "m7")[:aiCount]
		for _, it := range items {
			markFakeAI(it.VideoID)
		}
		if human {
			items = append(items, youtube.MusicItem{VideoID: "scan-human", Title: "Human"})
		}
		a.settings.ExcludeAIGenerated = true
		a.repeat.Set(repeat)
		a.play(items[0], items)
		if int(aiChecks.Load()) != len(items) || human && (a.current.Peek().VideoID != "scan-human" || len(r.ids) != 1 || !r.asked("scan-human")) ||
			!human && (a.player.Active() || a.aiCheck.busy() || len(r.ids) != 0) {
			t.Fatalf("human=%v repeat=%v: lookups %d of %d, current %q resolved %v active %v checking %v", human, repeat, aiChecks.Load(), len(items), a.current.Peek().VideoID, r.ids, a.player.Active(), a.aiCheck.busy())
		}
	})
}

// aiAsks answers as fakeMusic does and counts, by song, the AI lookups that
// reach YouTube. hold, if set, runs before each answer.
type aiAsks struct {
	mu    sync.Mutex
	count map[string]int
	hold  func(videoID string) error
}

func (m *aiAsks) RoundTrip(request *http.Request) (*http.Response, error) {
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	if request.Header.Get("X-YouTube-Client-Name") == "1" {
		body, _ := io.ReadAll(request.Body)
		request.Body = io.NopCloser(bytes.NewReader(body))
		id := nextVideoID(string(body))
		m.mu.Lock()
		m.count[id]++
		m.mu.Unlock()
		if m.hold != nil {
			if err := m.hold(id); err != nil {
				return nil, err
			}
		}
	}
	return fakeMusic{}.RoundTrip(request)
}

func aiAheadApp(t testing.TB) (*app, *resolved, *aiAsks) {
	a, r := tonesApp(t, 60)
	asks := &aiAsks{}
	a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: asks}})
	return a, r, asks
}

func resetAIAhead(t *tear.T, a *app, r *resolved, asks *aiAsks) {
	resetAIFilterApp(t, a, r)
	a.stream.stop()
	a.settings.ExcludeAIGenerated = true
	a.shuffle.Set(false)
	a.repeat.Set(repeatOff)
	a.notice = ""
	asks.count, asks.hold = map[string]int{}, nil
}

func TestTheNextSongIsCheckedWhileOnePlays(t *testing.T) {
	a, r, asks := aiAheadApp(t)
	tear.Check(t, func(t *tear.T) {
		resetAIAhead(t, a, r, asks)
		marked := append([]bool{false}, tear.SliceOfN(tear.Bool(), 1, 6).Draw(t, "marked")...)
		loop := tear.Bool().Draw(t, "repeat queue")
		items := tracks("n0", "n1", "n2", "n3", "n4", "n5", "n6")[:len(marked)]
		wantAsks := map[string]int{}
		want := -1
		for i, item := range items {
			if marked[i] {
				markFakeAI(item.VideoID)
			}
			if want < 0 {
				wantAsks[item.VideoID] = 1
				if i > 0 && !marked[i] {
					want = i
				}
			}
		}
		if want < 0 && loop {
			want = 0
		}
		if loop {
			a.repeat.Set(repeatQueue)
		}
		a.play(items[0], items)
		a.update(a.poll)
		a.update(a.poll)
		ready := ""
		if want >= 0 {
			ready = items[want].VideoID
		}
		if a.player.Preloaded() != ready || !maps.Equal(asks.count, wantAsks) || a.notice != "" || a.current.Peek().VideoID != "n0" || !slices.Equal(ids(a.queue.items()), ids(items)) {
			t.Fatalf("marked %v: readied %q, want %q; asked %v, want %v; notice %q, current %q, queue %v", marked, a.player.Preloaded(), ready, asks.count, wantAsks, a.notice, a.current.Peek().VideoID, ids(a.queue.items()))
		}
		if want < 0 {
			a.trackEnded()
			if a.player.Active() || a.starting() {
				t.Fatalf("marked %v: playback went on after the last song", marked)
			}
		} else {
			a.followed(ready)
			if a.current.Peek().VideoID != ready || a.queue.index() != want || a.playing.videoID != ready {
				t.Fatalf("marked %v: current %q at %d, want %q", marked, a.current.Peek().VideoID, a.queue.index(), ready)
			}
		}
		notice := ""
		if marked[1] {
			notice = "Skipped Track n1: YouTube marks it as made with AI"
		}
		if a.notice != notice || !maps.Equal(asks.count, wantAsks) {
			t.Fatalf("marked %v: notice %q, want %q; asked %v, want %v", marked, a.notice, notice, asks.count, wantAsks)
		}
		for _, id := range r.ids {
			if fakeMarksAI(id) {
				t.Fatalf("marked %v: fetched the audio of %s", marked, id)
			}
		}
	})
}

func TestNextWaitsForTheLookupThatIsOut(t *testing.T) {
	a, r, asks := aiAheadApp(t)
	tear.Check(t, func(t *tear.T) {
		resetAIAhead(t, a, r, asks)
		answer := tear.SampledFrom([]string{"marked", "clean", "failed"}).Draw(t, "answer")
		items := tracks("o0", "o1", "o2")
		if answer == "marked" {
			markFakeAI("o1")
		}
		arrived, release := make(chan struct{}), make(chan struct{})
		asks.hold = func(id string) error {
			if id != "o1" {
				return nil
			}
			close(arrived)
			<-release
			if answer == "failed" {
				return errors.New("connection reset")
			}
			return nil
		}
		a.play(items[0], items)
		var pending []func()
		a.run = func(work func()) { pending = append(pending, work) }
		a.update(a.poll)
		if len(pending) != 1 {
			t.Fatalf("%d jobs after a poll, want the lookup of the next song", len(pending))
		}
		answered := make(chan struct{})
		go func() { defer close(answered); pending[0]() }()
		<-arrived
		a.run = func(work func()) { pending = append(pending, work) }
		a.advance()
		early, busy := r.asked("o1"), a.starting()
		close(release)
		<-answered
		for i := 1; i < len(pending); i++ {
			pending[i]()
		}
		want := "o1"
		if answer == "marked" {
			want = "o2"
		}
		if early || !busy || asks.count["o1"] != 1 || a.current.Peek().VideoID != want || a.playing.videoID != want || r.asked("o1") != (want == "o1") {
			t.Fatalf("%s: fetched before the answer %v, loading %v, asked %v, plays %q, fetched %v", answer, early, busy, asks.count, a.playing.videoID, r.ids)
		}
	})
}

func TestAFailedLookupAheadIsNotRepeatedUntilTheSongStarts(t *testing.T) {
	a, r, asks := aiAheadApp(t)
	tear.Check(t, func(t *tear.T) {
		resetAIAhead(t, a, r, asks)
		polls, recovers := tear.IntRange(1, 5).Draw(t, "polls"), tear.Bool().Draw(t, "recovers")
		items := tracks("q0", "q1", "q2")
		markFakeAI("q1")
		asks.hold = func(id string) error {
			if id == "q1" && (!recovers || asks.count["q1"] == 1) {
				return errors.New("no route to host")
			}
			return nil
		}
		a.play(items[0], items)
		for range polls {
			a.update(a.poll)
		}
		if asks.count["q1"] != 1 || r.asked("q1") {
			t.Fatalf("after %d polls: asked %v, fetched %v", polls, asks.count, r.ids)
		}
		a.trackEnded()
		want := "q1" // a song YouTube says nothing about still plays
		if recovers {
			want = "q2"
		}
		if asks.count["q1"] != 2 || a.playing.videoID != want {
			t.Fatalf("recovers %v: asked %v, plays %q, want %q", recovers, asks.count, a.playing.videoID, want)
		}
	})
}

func TestNoMarkedSongIsFetchedWhateverTheListenerDoes(t *testing.T) {
	a, r, asks := aiAheadApp(t)
	tear.Check(t, func(t *tear.T) {
		resetAIAhead(t, a, r, asks)
		fresh := 0
		song := func() youtube.MusicItem {
			item := tracks(fmt.Sprintf("r%d", fresh))[0]
			fresh++
			if tear.Bool().Draw(t, "marked") {
				markFakeAI(item.VideoID)
			}
			return item
		}
		var items []youtube.MusicItem
		for range tear.IntRange(1, 6).Draw(t, "songs") {
			items = append(items, song())
		}
		var pending []func()
		a.run = func(work func()) { pending = append(pending, work) }
		work := func() {
			if len(pending) > 0 {
				first := pending[0]
				pending = pending[1:]
				first()
			}
		}
		index := func() int { return tear.IntRange(0, a.queue.len()-1).Draw(t, "index") }
		a.play(items[0], items)
		for range tear.IntRange(5, 40).Draw(t, "steps") {
			step := tear.SampledFrom([]string{"work", "work", "finish work", "finish work", "poll", "poll", "hand over", "next", "hand over", "choose", "play next", "remove", "move", "shuffle", "repeat"}).Draw(t, "step")
			switch step {
			case "work":
				work()
			case "finish work":
				for len(pending) > 0 {
					work()
				}
			case "poll":
				a.update(a.poll)
			case "next":
				a.advance()
			case "hand over":
				if tag := a.player.Preloaded(); tag != "" && !a.starting() {
					a.followed(tag)
				}
			case "choose":
				a.playVideoID(a.queue.at(index()).VideoID)
			case "play next":
				a.enqueue(song(), true)
			case "remove":
				a.removeFromQueue(index())
			case "move":
				a.shiftInQueue(index(), 1)
			case "shuffle":
				a.setShuffle(!a.shuffle.Peek())
			case "repeat":
				a.cycleRepeat()
			}
			for _, id := range r.ids {
				if fakeMarksAI(id) || asks.count[id] == 0 {
					t.Fatalf("after %q: fetched %s, marked %v, asked %d times", step, id, fakeMarksAI(id), asks.count[id])
				}
			}
			for id, n := range asks.count {
				if n > 1 {
					t.Fatalf("after %q: asked %d times about %s", step, n, id)
				}
			}
			if a.aiCheck.busy() && a.aiAhead.busy() && a.aiAheadOf.videoID != a.current.Peek().VideoID {
				t.Fatalf("after %q: two lookups at once", step)
			}
		}
	})
}
