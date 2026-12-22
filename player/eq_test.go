package player

import (
	"bytes"
	"io"
	"math"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func waitFor(t rapid.TB, why string, ok func() bool) {
	for start := time.Now(); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatalf("timed out waiting for %s", why)
		}
	}
}

func TestEQChangeKeepsTheDecoderAndUpdatesThePreload(t *testing.T) {
	p, wav := newTestPlayerWithDuration(t, 60)
	if p.Play(wav) != nil || p.Preload("next", wav) != nil {
		t.Fatal("could not start the player")
	}
	waitFor(t, "sound", func() bool { return p.Position() > 0 })
	var prev []float64
	rapid.Check(t, func(t *rapid.T) {
		gains := rapid.SliceOfN(rapid.Float64Range(-12, 12), EQBandCount, EQBandCount).Draw(t, "gains")
		session, process, next, before := p.session, p.session.cmd.Process, p.next, p.next.eq.target.Load()
		p.SetEQ(gains)
		same := p.session == session && p.session.cmd.Process == process && p.next == next
		if !same || !slices.Equal(gains, prev) && next.eq.target.Load() == before || !p.Playing() || p.Failure() != "" {
			t.Fatalf("EQ change: same %v, playing %v, failure %q", same, p.Playing(), p.Failure())
		}
		prev = slices.Clone(gains)
	})
}

func TestEqualizerShapesTheChosenBandOnly(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		band := rapid.IntRange(0, EQBandCount-1).Draw(t, "band")
		gain, other := rapid.SampledFrom([]float64{-12, -9, -6, -4, 4, 6, 9, 12}).Draw(t, "gain"), (band+3)%EQBandCount
		gains := make([]float64, EQBandCount)
		gains[band] = gain
		measure := func(hz float64) float64 {
			in := make([]byte, sampleRate*3/10*bytesPerFrame)
			for i := range len(in) / bytesPerFrame {
				v, o := uint16(int16(math.Sin(2*math.Pi*hz*float64(i)/sampleRate)*12000)), i*bytesPerFrame
				in[o], in[o+1], in[o+2], in[o+3] = byte(v), byte(v>>8), byte(v), byte(v>>8)
			}
			out := make([]byte, len(in))
			if _, err := io.ReadFull(newEQReader(bytes.NewReader(in), newEqualizer(gains)), out); err != nil {
				t.Fatal(err)
			}
			var sum float64
			for i := len(out) / 3; i < len(out); i += 2 {
				v := float64(int16(uint16(out[i])|uint16(out[i+1])<<8)) / 32768
				sum += v * v
			}
			return sum
		}
		if want, got := math.Pow(10, gain/20), math.Sqrt(measure(EQFrequencies[band])/measure(EQFrequencies[other])); math.Abs(got-want) > want*0.25 {
			t.Fatalf("band %d at %g dB shaped the chosen frequency by %.3f relative to band %d, want %.3f", band, gain, got, other, want)
		}
	})
}

func TestEQBlendStaysBetweenTheTwoSettings(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a := rapid.SliceOfN(rapid.Float64Range(-12, 12), EQBandCount, EQBandCount).Draw(t, "from")
		b := rapid.SliceOfN(rapid.Float64Range(-12, 12), EQBandCount, EQBandCount).Draw(t, "to")
		eq := newEqualizer(a)
		from, reader := eq.target.Load(), newEQReader(bytes.NewReader(nil), eq)
		eq.Set(b)
		to := eq.target.Load()
		reader.refreshTarget()
		span := func(v, x, y float64) bool { return v >= min(x, y)-1e-9 && v <= max(x, y)+1e-9 }
		pcm := make([]byte, eqBlockFrames*bytesPerFrame)
		for range (eqTransitionFrames + eqBlockFrames - 1) / eqBlockFrames {
			reader.process(pcm)
			for i, c := range reader.coeffs {
				x, y := from.bands[i], to.bands[i]
				if !span(c.b0, x.b0, y.b0) || !span(c.b1, x.b1, y.b1) || !span(c.b2, x.b2, y.b2) || !span(c.a1, x.a1, y.a1) || !span(c.a2, x.a2, y.a2) || !span(reader.gain, from.gain, to.gain) {
					t.Fatalf("band %d coeffs %+v outside %+v..%+v, gain %g", i, c, x, y, reader.gain)
				}
			}
		}
		if reader.remaining != 0 || reader.coeffs != to.bands || reader.gain != to.gain {
			t.Fatal("the blend did not finish at the new setting")
		}
	})
}

func TestEqualizerMatchesASampleBySampleFilter(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		gain := rapid.OneOf(rapid.Just(0.0), rapid.Float64Range(-12, 12))
		eq := newEqualizer(rapid.SliceOfN(gain, EQBandCount, EQBandCount).Draw(t, "gains"))
		frames := rapid.IntRange(1, 3*eqBlockFrames).Draw(t, "frames")
		samples := rapid.SliceOfN(rapid.Int16(), frames*channelCount, frames*channelCount).Draw(t, "samples")
		in, want, config := []byte{}, []int{}, eq.target.Load()
		var x1, x2, y1, y2 [channelCount][EQBandCount]float64
		for i, sample := range samples {
			in = append(in, byte(sample), byte(sample>>8))
			value, ch := float64(sample), i%channelCount
			for band, c := range config.bands {
				out := c.b0*value + c.b1*x1[ch][band] + c.b2*x2[ch][band] - c.a1*y1[ch][band] - c.a2*y2[ch][band]
				x1[ch][band], x2[ch][band], y1[ch][band], y2[ch][band] = value, x1[ch][band], out, y1[ch][band]
				value = out
			}
			want = append(want, int(math.Round(min(max(value*config.gain, math.MinInt16), math.MaxInt16))))
		}
		got := make([]byte, len(in))
		reader := newEQReader(bytes.NewReader(in), eq)
		for read := 0; read < len(got); {
			n, err := reader.Read(got[read:min(len(got), read+rapid.IntRange(1, 700).Draw(t, "read"))])
			if err != nil {
				t.Fatal(err)
			}
			read += n
		}
		for i := range want {
			// Two forms of one filter round differently, by one step at most.
			if sample := int(int16(uint16(got[2*i]) | uint16(got[2*i+1])<<8)); sample < want[i]-1 || sample > want[i]+1 {
				t.Fatalf("sample %d is %d, want %d", i, sample, want[i])
			}
		}
	})
}
