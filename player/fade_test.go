package player

import (
	"bytes"
	"io"
	"math"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func drain(r io.Reader, chunk int) []byte {
	out, buf := []byte{}, make([]byte, chunk)
	for {
		n, err := r.Read(buf)
		out = append(out, buf[:n]...)
		if err != nil {
			return out
		}
	}
}

func TestFadeOutputKeepsInputLengthAndReadsWithinTracks(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		f := newFadeReader(nil, nil)
		f.setHold(time.Duration(tear.IntRange(0, 20).Draw(t, "fadeMs")) * time.Millisecond)
		hold := int(f.hold.Load())
		oldFrames := hold/bytesPerFrame + tear.IntRange(0, 200).Draw(t, "oldExtra")
		nextFrames := tear.IntRange(0, 400).Draw(t, "nextFrames")
		fill := tear.Byte().Draw(t, "fill")
		oldPCM := bytes.Repeat([]byte{fill, fill + 1}, oldFrames*channelCount)
		nextPCM := bytes.Repeat([]byte{fill + 2, fill + 3}, nextFrames*channelCount)
		next := &session{source: newCountingReader(bytes.NewReader(nextPCM), nil)}
		old := newCountingReader(bytes.NewReader(oldPCM), nil)
		f.src, f.upcoming = old, func() *session { return next }
		out := drain(f, tear.IntRange(1, 64).Draw(t, "chunk")*bytesPerFrame)
		if len(out) != len(oldPCM) || old.read.Load() != int64(len(oldPCM)) {
			t.Fatalf("fade output %d bytes, old read %d, want input %d", len(out), old.read.Load(), len(oldPCM))
		}
		got, want := next.source.read.Load(), int64(min(hold, len(nextPCM)))
		if got > want || oldFrames >= 2*(hold/bytesPerFrame) && got != want || hold > 0 && nextFrames > 0 && got == 0 {
			t.Fatalf("next track read %d bytes, want %d (fade window %d, track %d)", got, want, hold, len(nextPCM))
		}
		if hold == 0 && !bytes.Equal(out, oldPCM) {
			t.Fatal("gapless output changed the samples")
		}
	})
}

func TestFadeStartsAtOldGainAndEndsAtNextGain(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		f := newFadeReader(nil, nil)
		f.setHold(time.Duration(tear.IntRange(4, 20).Draw(t, "fadeMs")) * time.Millisecond)
		hold := int(f.hold.Load())
		a := int16(tear.IntRange(-8000, 8000).Draw(t, "oldSample"))
		b := int16(tear.IntRange(-8000, 8000).Draw(t, "nextSample"))
		pcm := func(sample int16, frames int) []byte {
			v := uint16(sample)
			return bytes.Repeat([]byte{byte(v), byte(v >> 8)}, frames*channelCount)
		}
		oldPCM := pcm(a, 2*(hold/bytesPerFrame)+tear.IntRange(0, 100).Draw(t, "oldExtra"))
		nextPCM := pcm(b, hold/bytesPerFrame+tear.IntRange(0, 100).Draw(t, "nextExtra"))
		next := &session{source: newCountingReader(bytes.NewReader(nextPCM), nil)}
		f.src = newCountingReader(bytes.NewReader(oldPCM), nil)
		f.upcoming = func() *session { return next }
		out := drain(f, tear.IntRange(1, 64).Draw(t, "chunk")*bytesPerFrame)
		prefix := len(out) - hold
		if !bytes.Equal(out[:prefix], oldPCM[:prefix]) {
			t.Fatal("the output changed before the fade")
		}
		fade := out[prefix:]
		for i := 0; i < len(fade); i += 2 {
			frac := float64(i) / float64(len(fade))
			want := int16(math.Round(float64(a)*math.Cos(frac*math.Pi/2) + float64(b)*math.Sin(frac*math.Pi/2)))
			if got := int16(uint16(fade[i]) | uint16(fade[i+1])<<8); got != want {
				t.Fatalf("fade sample %d = %d, want %d", i/2, got, want)
			}
		}
		first, last := int16(uint16(fade[0])|uint16(fade[1])<<8), int16(uint16(fade[len(fade)-2])|uint16(fade[len(fade)-1])<<8)
		if first != a || math.Abs(float64(last-b)) > 0.01*max(math.Abs(float64(a)), math.Abs(float64(b)))+2 {
			t.Fatalf("fade from %d to %d, want old %d to next %d", first, last, a, b)
		}
	})
}
