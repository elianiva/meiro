package audio

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestProbeDuration(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want time.Duration
	}{
		{name: "mp4", data: mp4Fixture(), want: 2500 * time.Millisecond},
		{name: "webm", data: webmFixture(), want: 2500 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tear.Check(t, func(t *tear.T) {
				path := filepath.Join(t.TempDir(), "audio")
				if err := os.WriteFile(path, tt.data, 0o600); err != nil {
					t.Fatal(err)
				}
				got := Probe(context.Background(), path)
				if delta := got - tt.want; delta < -25*time.Millisecond || delta > 25*time.Millisecond {
					t.Errorf("Probe() = %v, want %v (±25ms)", got, tt.want)
				}
			})
		})
	}
}

func TestProbeDurationRejectsUnsupportedAndCanceled(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		path := filepath.Join(t.TempDir(), "audio")
		if err := os.WriteFile(path, []byte("not an audio file"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := Probe(context.Background(), path); got != 0 {
			t.Errorf("unsupported file duration = %v, want 0", got)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if got := Probe(ctx, path); got != 0 {
			t.Errorf("canceled probe duration = %v, want 0", got)
		}
	})
}

func mp4Fixture() []byte {
	mvhd := make([]byte, 20)
	binary.BigEndian.PutUint32(mvhd[12:], 1000)
	binary.BigEndian.PutUint32(mvhd[16:], 2500)
	return append(mp4BoxFixture("ftyp", []byte("M4A \x00\x00\x00\x00M4A ")),
		mp4BoxFixture("moov", mp4BoxFixture("mvhd", mvhd))...)
}

func mp4BoxFixture(kind string, body []byte) []byte {
	b := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	copy(b[4:], kind)
	copy(b[8:], body)
	return b
}

func webmFixture() []byte {
	timecodeScale := []byte{0x2a, 0xd7, 0xb1, 0x83, 0x0f, 0x42, 0x40}
	duration := make([]byte, 11)
	copy(duration, []byte{0x44, 0x89, 0x88})
	binary.BigEndian.PutUint64(duration[3:], math.Float64bits(2500))
	info := make([]byte, 0, len(timecodeScale)+len(duration))
	info = append(info, timecodeScale...)
	info = append(info, duration...)
	infoElement := append([]byte{0x15, 0x49, 0xa9, 0x66, byte(0x80 | len(info))}, info...)
	return append([]byte{0x1a, 0x45, 0xdf, 0xa3, 0x80, 0x18, 0x53, 0x80, 0x67, 0xff}, infoElement...)
}
