//go:build windows && (amd64 || arm64)

package systemmedia

import (
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func TestWindowsSessionHotkey(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		var toggled, next, prev, stopped bool
		s := &windowsSession{
			controls: Controls{
				Toggle:   func() { toggled = true },
				Next:     func() { next = true },
				Previous: func() { prev = true },
				Stop:     func() { stopped = true },
			},
		}

		s.hotkey(hotkeyPlayPause)
		if !toggled {
			t.Error("hotkeyPlayPause did not invoke Toggle")
		}

		s.hotkey(hotkeyNextTrack)
		if !next {
			t.Error("hotkeyNextTrack did not invoke Next")
		}

		s.hotkey(hotkeyPrevTrack)
		if !prev {
			t.Error("hotkeyPrevTrack did not invoke Previous")
		}

		s.hotkey(hotkeyStop)
		if !stopped {
			t.Error("hotkeyStop did not invoke Stop")
		}

		s.hotkey(9999)
	})
}

func TestWindowsSessionAppCommand(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		var toggled, played, paused, next, prev, stopped bool
		s := &windowsSession{
			controls: Controls{
				Toggle:   func() { toggled = true },
				Play:     func() { played = true },
				Pause:    func() { paused = true },
				Next:     func() { next = true },
				Previous: func() { prev = true },
				Stop:     func() { stopped = true },
			},
		}

		if !s.appCommand(appCommandMediaPlayPause) || !toggled {
			t.Error("appCommandMediaPlayPause failed")
		}
		if !s.appCommand(appCommandMediaPlay) || !played {
			t.Error("appCommandMediaPlay failed")
		}
		if !s.appCommand(appCommandMediaPause) || !paused {
			t.Error("appCommandMediaPause failed")
		}
		if !s.appCommand(appCommandMediaNextTrack) || !next {
			t.Error("appCommandMediaNextTrack failed")
		}
		if !s.appCommand(appCommandMediaPrevTrack) || !prev {
			t.Error("appCommandMediaPrevTrack failed")
		}
		if !s.appCommand(appCommandMediaStop) || !stopped {
			t.Error("appCommandMediaStop failed")
		}

		if s.appCommand(9999) {
			t.Error("unknown app command should return false")
		}
	})
}
