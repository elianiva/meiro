package keymap

import (
	"math/bits"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/egoist/mygo/ui"
)

func TestLabelsNameModifiersTheWayEachPlatformDoes(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b := Binding{
			Cmd:  rapid.Bool().Draw(t, "cmd"),
			Mods: rapid.SampledFrom([]ui.Modifiers{0, ui.Ctrl, ui.Alt, ui.Shift, ui.Super, ui.Alt | ui.Super}).Draw(t, "mods"),
			Key:  ui.KeyK,
		}
		if b.Mods&ui.Super != 0 || b.Cmd {
			for goos, name := range map[string]string{"darwin": "⌘", "linux": "Super", "windows": "Win"} {
				if b.Cmd && goos != "darwin" {
					name = "Ctrl"
				}
				if label := b.Label(goos); !strings.Contains(label, name) {
					t.Fatalf("%v on %s reads %q, want it to name %q", b, goos, label, name)
				}
			}
		}
		if label := b.Label("darwin"); strings.ContainsAny(label, "CSW") {
			t.Fatalf("%v on darwin reads %q, want glyphs only", b, label)
		}
		if label := b.Label("linux"); strings.ContainsAny(label, "⌘⌥⌃⇧") {
			t.Fatalf("%v on linux reads %q, want words only", b, label)
		}
	})
}

func expect(t rapid.TB, ok bool, format string, args ...any) {
	if !ok {
		t.Fatalf(format, args...)
	}
}

func TestParseRoundTripsGeneratedBindings(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		idx := rapid.IntRange(0, len(keyNames)-1).Draw(t, "key")
		b := Binding{Cmd: rapid.Bool().Draw(t, "cmd"), Mods: ui.Modifiers(rapid.IntRange(0, 15).Draw(t, "mods")) &^ ui.Cmd, Key: keyNames[idx].key}
		got, ok := Parse(b.String())
		expect(t, ok && got == b, "%s parsed as %+v, %v; want %+v", b.String(), got, ok, b)
		got, ok = Parse(strings.ToLower(b.String()))
		expect(t, ok && got == b, "lowercase %s parsed as %+v, %v; want %+v", strings.ToLower(b.String()), got, ok, b)
		_, ok = Parse("Hyper+" + b.String())
		expect(t, !ok, "unknown modifier parsed")
	})
}

func TestDefaultBindingsAreUniqueAndBindable(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		seen := map[Binding]Action{}
		for _, info := range Actions {
			expect(t, len(info.Defaults) > 0, "%s has no default", info.Action)
			for _, b := range info.Defaults {
				expect(t, Known(b.Key), "%s: key %d has no name", info.Action, b.Key)
				expect(t, info.Group != "Playback" || (b.Key != ui.KeyLeft && b.Key != ui.KeyRight && b.Key != ui.KeyUp && b.Key != ui.KeyDown), "%s uses an arrow key: %s", info.Action, b)
				other, dup := seen[b]
				expect(t, !dup, "%s and %s share %s", info.Action, other, b)
				seen[b] = info.Action
				got, ok := Parse(b.String())
				expect(t, ok && got == b, "%s default %s parsed as %+v, %v", info.Action, b, got, ok)
			}
		}
	})
}

func TestHintPartsNeverRepeatsTheHeldModifier(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		goos := rapid.SampledFrom([]string{"darwin", "linux", "windows"}).Draw(t, "goos")
		mask := ui.Cmd | ui.Ctrl
		if goos == "darwin" {
			mask = ui.Cmd | ui.Super
		}
		idx := rapid.IntRange(0, len(keyNames)-1).Draw(t, "key")
		b := Binding{Cmd: rapid.Bool().Draw(t, "cmd"), Mods: ui.Modifiers(rapid.IntRange(0, 15).Draw(t, "mods")) &^ mask, Key: keyNames[idx].key}
		got := b.HintParts(goos)
		if !b.Cmd {
			expect(t, got == nil, "%s on %s has hints %v", b, goos, got)
			return
		}
		held := "Ctrl"
		if goos == "darwin" {
			held = "⌘"
		}
		expect(t, len(got) == 1+bits.OnesCount8(uint8(b.Mods)), "%s on %s: %v", b, goos, got)
		seen := map[Part]bool{}
		for _, p := range got[:len(got)-1] {
			expect(t, p.Text != held && !seen[p], "%s on %s repeats a modifier: %v", b, goos, got)
			seen[p] = true
		}
	})
}

func TestOverridesReplaceDefaultsAndConflict(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		idx := rapid.IntRange(0, len(Actions)-1).Draw(t, "action")
		info, other := Actions[idx], Actions[(idx+1)%len(Actions)]
		b := Binding{Cmd: true, Mods: ui.Alt, Key: keyNames[rapid.IntRange(0, len(keyNames)-1).Draw(t, "key")].key}
		m := New(map[string]string{string(info.Action): b.String(), string(other.Action): "nonsense"})
		got := m.Bindings(info.Action)
		expect(t, len(got) == 1 && got[0] == b, "override %q left %+v", b.String(), got)
		expect(t, slices.Equal(m.Bindings(other.Action), other.Defaults), "%s unreadable override changed defaults: %+v", other.Action, m.Bindings(other.Action))
		_, self := m.Conflict(info.Action, b)
		conflict, taken := m.Conflict(other.Action, b)
		expect(t, !self && taken && conflict == info.Action, "conflict self=%v other=%q %v", self, conflict, taken)
	})
}
