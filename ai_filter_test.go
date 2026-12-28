package main

import (
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/youtube"
)

func resetAIFilterApp(t *rapid.T, a *app, r *resolved) {
	resetFakes()
	t.Cleanup(resetFakes)
	a.player.Stop()
	a.aiCheck.stop()
	a.preload.stop()
	a.streams.Reset()
	a.aiFilter, a.run = newAIFilter(), func(work func()) { work() }
	a.settings.ExcludeAIGenerated, a.settings.AutoPlay = false, false
	r.mu.Lock()
	r.ids = nil
	r.mu.Unlock()
}

func TestExcludeAIGeneratedSettingIsSearchableAndSaved(t *testing.T) {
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
}

func TestExcludedSongsAreSkippedBeforeAudio(t *testing.T) {
	a, r := playbackApp(t)
	rapid.Check(t, func(t *rapid.T) {
		resetAIFilterApp(t, a, r)
		n, exclude := rapid.IntRange(2, 5).Draw(t, "tracks"), rapid.Bool().Draw(t, "exclude")
		items := tracks("s0", "s1", "s2", "s3", "s4")[:n]
		marked := append([]bool{true}, rapid.SliceOfN(rapid.Bool(), n-2, n-2).Draw(t, "marked")...)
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
	rapid.Check(t, func(t *rapid.T) {
		resetAIFilterApp(t, a, r)
		n := rapid.IntRange(3, 5).Draw(t, "tracks")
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
	rapid.Check(t, func(t *rapid.T) {
		resetAIFilterApp(t, a, r)
		pending := rapid.Bool().Draw(t, "pending")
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
	rapid.Check(t, func(t *rapid.T) {
		resetAIFilterApp(t, a, r)
		n := rapid.IntRange(1, 4).Draw(t, "tracks")
		items := tracks("p0", "p1", "p2", "p3")[:n]
		a.settings.ExcludeAIGenerated = true
		drain := deferredRunner(a)
		a.play(items[0], items)
		if !a.aiCheck.busy() || len(r.ids) != 0 {
			t.Fatalf("lookup not pending: busy %v resolved %v", a.aiCheck.busy(), r.ids)
		}
		next := 0
		if n > 1 {
			next = rapid.IntRange(1, n-1).Draw(t, "next")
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
	rapid.Check(t, func(t *rapid.T) {
		resetAIFilterApp(t, a, r)
		failure := rapid.SampledFrom([]string{"server", "offline", "empty"}).Draw(t, "failure")
		sw.set(failure)
		n := rapid.IntRange(1, 4).Draw(t, "tracks")
		index := rapid.IntRange(0, n-1).Draw(t, "index")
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
	rapid.Check(t, func(t *rapid.T) {
		resetAIFilterApp(t, a, r)
		aiCount, humanBatch := rapid.IntRange(1, 6).Draw(t, "source"), rapid.IntRange(0, 3).Draw(t, "human batch")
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
	rapid.Check(t, func(t *rapid.T) {
		resetAIFilterApp(t, a, r)
		aiCount, human, repeat := rapid.IntRange(4, 8).Draw(t, "marked"), rapid.Bool().Draw(t, "human"), rapid.SampledFrom([]repeatMode{repeatOff, repeatQueue, repeatTrack}).Draw(t, "repeat")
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
