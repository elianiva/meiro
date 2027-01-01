package player

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
	"weak"

	"github.com/elianiva/meiro/internal/tear"
)

func newTestPlayerWithDuration(t testing.TB, seconds int) (*Player, string) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	wav := filepath.Join(t.TempDir(), "tone.wav")
	source := "sine=frequency=440:duration=" + strconv.Itoa(seconds)
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", source, wav).CombinedOutput(); err != nil {
		t.Fatalf("making a tone: %v: %s", err, out)
	}
	p := New(WithFFmpeg(ffmpeg), WithNullAudio())
	t.Cleanup(p.Stop)
	return p, wav
}

func TestSeekPauseAndSpeedKeepPositionAndRestartDecode(t *testing.T) {
	p0, wav := newTestPlayerWithDuration(t, 60)
	ffmpeg := p0.ffmpegPath
	tear.Check(t, func(t *tear.T) {
		p := New(WithFFmpeg(ffmpeg), WithNullAudio())
		p.lookDone = true
		t.Cleanup(p.Stop)
		if err := p.Play(wav); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "sound", func() bool { return p.Position() > 0 })
		speed, last := 1.0, p.Position()
		for _, op := range tear.SliceOfN(tear.IntRange(0, 99), 1, 2).Draw(t, "ops") {
			session, decoder := p.session, p.session.decoder
			before, wasPaused := p.Position(), p.Paused()
			switch op % 3 {
			case 0:
				if wasPaused {
					p.Resume()
					waitFor(t, "resumed sound", func() bool { return p.Position() > before })
				} else {
					p.Pause()
					if !p.Paused() || p.Playing() {
						t.Fatal("pause did not hold the stream")
					}
				}
			case 1:
				at := time.Duration(op%80+1) * 100 * time.Millisecond
				p.Seek(at)
				if p.session == session || p.session.decoder == decoder || p.session.offset != at || p.Paused() != wasPaused {
					t.Fatalf("seek to %v landed at %v", at, p.session.offset)
				}
				last = at
			default:
				next := tear.SampledFrom([]float64{0.5, 1, 1.5, 2}).Draw(t, "speed")
				_ = p.SetSpeed(context.Background(), next, Copy{})
				if next != speed && (p.session == session || p.session.decoder == decoder || p.session.offset < before) || p.Speed() != next || p.Paused() != wasPaused {
					t.Fatalf("speed %v: offset %v, paused %v", next, p.session.offset, p.Paused())
				}
				speed = next
			}
			got := p.Position()
			if got < last || p.Failure() != "" {
				t.Fatalf("position %v after %v, failure %q", got, last, p.Failure())
			}
			last = got
		}
	})
}

func TestACopyReplacesOnlyItsOwnStream(t *testing.T) {
	p, wav := newTestPlayerWithDuration(t, 60)
	copied := filepath.Join(t.TempDir(), "copy.wav")
	if err := os.Link(wav, copied); err != nil {
		t.Skip("no hard links here:", err)
	}
	tear.Check(t, func(t *tear.T) {
		if err := p.Play(wav); err != nil {
			t.Fatal(err)
		}
		// The song may change between the lookup of the file and the seek.
		local, want := Copy{URL: "another song", Path: copied}, ""
		if tear.Bool().Draw(t, "same song") {
			local.URL, want = wav, copied
		}
		at := time.Duration(tear.IntRange(1, 20).Draw(t, "second")) * time.Second
		p.SeekContext(context.Background(), at, local)
		if got := p.CopyInUse(); got != want {
			t.Fatalf("after the seek the player reads the copy %q, want %q", got, want)
		}
		waitFor(t, "sound", func() bool { return p.Position() > at })
		p.Seek(at)
		if got := p.CopyInUse(); got != "" || p.Failure() != "" {
			t.Fatalf("without a copy the player reads %q, failure %q", got, p.Failure())
		}
	})
}

func TestPlayCanceledThenPauseResumeAndHTTPToEnd(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		p, wav := newTestPlayerWithDuration(t, 3)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := p.PlayAtContext(ctx, wav, 0, false); !errors.Is(err, context.Canceled) {
			t.Fatalf("Play with a canceled context = %v", err)
		}
		if err := p.Play(wav); err != nil || !p.Active() {
			t.Fatalf("retry: %v, active %v", err, p.Active())
		}
		waitFor(t, "sound", func() bool { return p.Position() > 0 })
		p.Pause()
		time.Sleep(50 * time.Millisecond)
		held := p.Position()
		time.Sleep(50 * time.Millisecond)
		if p.Position() != held || p.Ended() || !p.Paused() || p.Playing() {
			t.Fatalf("a paused stream moved: %v -> %v", held, p.Position())
		}
		p.Resume()
		waitFor(t, "the resumed track to end", p.Ended)
		if pos := p.Position(); pos < 2700*time.Millisecond || pos > 3300*time.Millisecond || p.Playing() || p.Failure() != "" {
			t.Fatalf("ended: position %v, playing %v, failure %q", pos, p.Playing(), p.Failure())
		}
		server := httptest.NewServer(http.FileServer(http.Dir(filepath.Dir(wav))))
		defer server.Close()
		if err := p.Play(server.URL + "/tone.wav"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the streamed track to end", p.Ended)
		if pos := p.Position(); pos < 2700*time.Millisecond || pos > 3300*time.Millisecond {
			t.Fatalf("streamed position = %v, want about 3s", pos)
		}
	})
}

func TestUnreachableAndFailedPreloadStreamsDoNotTakeOver(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		p, wav := newTestPlayerWithDuration(t, 3)
		if err := p.Play(filepath.Join(t.TempDir(), "missing.wav")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the failure", func() bool { return p.Failure() != "" })
		if !p.StreamFailed() {
			t.Fatal("an unreadable stream was not reported as a stream failure")
		}
		if p.Play(wav) != nil || p.Preload("next", filepath.Join(t.TempDir(), "missing.wav")) != nil {
			t.Fatal("could not start the track and preload the missing one")
		}
		waitFor(t, "the first track to end", p.Ended)
		if _, ok := p.Advanced(); ok || p.Failure() != "" {
			t.Fatalf("preload: advanced %v, failure %q", ok, p.Failure())
		}
	})
}

func TestAPreloadedStreamTakesOverWithoutEnding(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		p, wav := newTestPlayerWithDuration(t, 3)
		if p.Play(wav) != nil || p.Preload("next", wav) != nil || p.Preloaded() != "next" {
			t.Fatalf("start/preload failed: Preloaded = %q", p.Preloaded())
		}
		var tag string
		waitFor(t, "the hand over", func() bool { tag, _ = p.Advanced(); return tag != "" || p.Ended() })
		if tag != "next" || p.Preloaded() != "" {
			t.Fatalf("handed over %q with preload %q", tag, p.Preloaded())
		}
		if again, ok := p.Advanced(); ok || p.Position() > time.Second {
			t.Fatalf("hand over repeated %v at %v", again, p.Position())
		}
		waitFor(t, "the second track to end", p.Ended)
		if pos := p.Position(); pos < 2700*time.Millisecond || pos > 3300*time.Millisecond || p.Failure() != "" {
			t.Fatalf("second track: position %v, failure %q", pos, p.Failure())
		}
	})
}

func TestPlaySeekStopAndCancelDropThePreload(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		p, wav := newTestPlayerWithDuration(t, 3)
		for _, drop := range []func(){
			func() { _ = p.Play(wav) },
			func() { p.Seek(time.Second) },
			p.Stop,
			p.CancelPreload,
		} {
			err := p.Play(wav)
			p.Pause()
			if err != nil || p.Preload("next", wav) != nil {
				t.Fatal("could not start and preload the tracks")
			}
			drop()
			if p.Preloaded() != "" {
				t.Fatal("preload survived")
			}
		}
	})
}

// keepingDevice never lets go of a reader, as oto does not while the reader
// leads to its player. The test reads the sound itself.
type keepingDevice struct{ readers []io.Reader }

type readByTest struct{ nullOutput }

func (*readByTest) Play() {}

func (d *keepingDevice) Err() error { return nil }
func (d *keepingDevice) newPlayer(r io.Reader) output {
	d.readers = append(d.readers, r)
	return &readByTest{}
}

func TestPlayedSongsCanBeFreed(t *testing.T) {
	p0, wav := newTestPlayerWithDuration(t, 1)
	tear.Check(t, func(t *tear.T) {
		dev := &keepingDevice{}
		p := New(WithFFmpeg(p0.ffmpegPath), func(p *Player) {
			p.audio = &sharedAudio{open: func() (device, error) { return dev, nil }}
		})
		p.lookDone = true
		t.Cleanup(p.Stop)
		p.SetCrossfade(time.Duration(tear.SampledFrom([]int{0, 100, 300}).Draw(t, "fadeMs")) * time.Millisecond)

		var opened []weak.Pointer[session]
		play := func() {
			if err := p.Play(wav); err != nil {
				t.Fatal(err)
			}
			opened = append(opened, weak.Make(p.session))
		}
		preload := func() {
			if err := p.Preload("next", wav); err != nil {
				t.Fatal(err)
			}
			opened = append(opened, weak.Make(p.next))
		}
		buf := make([]byte, 8192)
		read := func() error {
			_, err := dev.readers[len(dev.readers)-1].Read(buf)
			return err
		}
		onlyThePlayingSongStays := func() bool {
			runtime.GC()
			for _, s := range opened {
				if s := s.Value(); s != nil && s != p.session {
					return false
				}
			}
			return true
		}

		play()
		for _, op := range tear.SliceOfN(tear.SampledFrom([]string{"follow", "seek", "skip"}), 1, 4).Draw(t, "ops") {
			switch op {
			case "follow":
				preload()
				for tag := ""; tag == ""; tag, _ = p.Advanced() {
					if err := read(); err != nil {
						t.Fatal("the next song did not follow:", err)
					}
				}
			case "seek":
				p.Seek(100 * time.Millisecond)
				opened = append(opened, weak.Make(p.session))
			case "skip":
				preload()
				for range tear.IntRange(0, 40).Draw(t, "reads") {
					_ = read()
				}
				play()
			}
		}
		waitFor(t, "the songs that ended to be freed", onlyThePlayingSongStays)
		p.Stop()
		waitFor(t, "the last song to be freed", onlyThePlayingSongStays)
	})
}
