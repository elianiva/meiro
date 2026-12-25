package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	mygostyle "github.com/egoist/mygo/style"
	"pgregory.net/rapid"
)

func expect(t rapid.TB, ok bool, format string, args ...any) {
	if !ok {
		t.Fatalf(format, args...)
	}
}

func TestWriterAndLoadRoundTripGeneratedSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	rapid.Check(t, func(t *rapid.T) {
		s := Defaults()
		s.Seed, s.Mode, s.Zoom, s.Volume, s.CacheSongs, s.TrayMark = fmt.Sprintf("#%06x", rapid.IntRange(0, 0xffffff).Draw(t, "seed")), rapid.SampledFrom([]string{"system", "light", "dark"}).Draw(t, "mode"), rapid.IntRange(MinZoom, MaxZoom).Draw(t, "zoom"), rapid.Float64Range(0, 100).Draw(t, "volume"), rapid.IntRange(0, 100).Draw(t, "cache"), rapid.SampledFrom([]TrayMark{TrayMarkWordmark, TrayMarkOMark}).Draw(t, "mark")
		s.Recent, s.Shortcuts, s.CloseToTray, s.MCPControl, s.ShowTray, s.NotifyTrack = rapid.SliceOfN(rapid.String(), 0, maxRecent).Draw(t, "recent"), rapid.MapOfN(rapid.String(), rapid.String(), 0, 3).Draw(t, "shortcuts"), rapid.Ptr(rapid.Bool(), true).Draw(t, "close"), rapid.Bool().Draw(t, "mcp"), rapid.Bool().Draw(t, "tray"), rapid.Bool().Draw(t, "notify")
		w := &Writer{Path: path}
		w.Save(&s)
		w.Wait()
		s.ShowTray, s.NotifyTrack = s.ShowTray && runtime.GOOS != "darwin", s.NotifyTrack && runtime.GOOS != "darwin"
		got, _ := json.Marshal(Load(path))
		expected, _ := json.Marshal(s)
		expect(t, string(got) == string(expected), "loaded %s, want %s", got, expected)
	})
}

func TestLoadRepairsOutOfRangeGeneratedValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	rapid.Check(t, func(t *rapid.T) {
		zoom := rapid.OneOf(rapid.Just([2]int{0, DefaultZoom}), rapid.Map(rapid.IntRange(-500, -1), func(x int) [2]int { return [2]int{x, MinZoom} }), rapid.Map(rapid.IntRange(1, MinZoom-1), func(x int) [2]int { return [2]int{x, MinZoom} }), rapid.Map(rapid.IntRange(MaxZoom+1, 500), func(x int) [2]int { return [2]int{x, MaxZoom} })).Draw(t, "zoom")
		cross := rapid.OneOf(rapid.Just([2]int{0, DefaultCrossfade}), rapid.Map(rapid.IntRange(-10, -1), func(x int) [2]int { return [2]int{x, MinCrossfade} }), rapid.Map(rapid.IntRange(MaxCrossfade+1, 50), func(x int) [2]int { return [2]int{x, MaxCrossfade} })).Draw(t, "cross")
		recent := rapid.SliceOfN(rapid.String(), maxRecent, maxRecent+3).Draw(t, "recent")
		bad := Settings{Volume: rapid.OneOf(rapid.Float64Range(-100, -0.01), rapid.Float64Range(100.01, 200)).Draw(t, "volume"), Zoom: zoom[0], CrossfadeSeconds: cross[0], Recent: recent, CacheSongs: rapid.IntRange(-10, -1).Draw(t, "cache"), Seed: rapid.SampledFrom([]string{"", "red", "#12345", "#gggggg"}).Draw(t, "seed"), TrayMark: rapid.SampledFrom([]TrayMark{"", "unexpected"}).Draw(t, "mark")}
		data, _ := json.Marshal(bad)
		expect(t, os.WriteFile(path, data, 0o600) == nil, "write settings")
		d, got := Defaults(), Load(path)
		expect(t, got.Volume == d.Volume && got.CacheSongs == d.CacheSongs && got.Seed == d.Seed && got.TrayMark == d.TrayMark && got.Zoom == zoom[1] && got.CrossfadeSeconds == cross[1] && slices.Equal(got.Recent, recent[:maxRecent]), "repaired %+v", got)
	})
}

func TestRememberKeepsRecentsUniqueNewestFirstAndCapped(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		queries := rapid.SliceOfN(rapid.SampledFrom([]string{"a", "A", "b", "B", "c", "d", "e", "f", "g", "h", "i", "j"}), 0, 30).Draw(t, "queries")
		s, want := Settings{}, []string(nil)
		for _, q := range queries {
			s.Remember(q)
			want = slices.DeleteFunc(want, func(old string) bool { return strings.EqualFold(old, q) })
			want = want[:min(len(want), maxRecent-1)]
			want = append([]string{q}, want...)
		}
		target := rapid.SampledFrom(append(queries, "z")).Draw(t, "forget")
		s.Forget(target)
		want = slices.DeleteFunc(want, func(old string) bool { return old == target })
		expect(t, slices.Equal(s.Recent, want), "recent %v, want %v", s.Recent, want)
	})
}

func TestParseColorsAcceptsMatugenOutputAndRejectsTypos(t *testing.T) {
	roles, hex := []string{"primary", "on_primary", "surface_container_high", "inverse_primary", "error"}, rapid.Map(rapid.IntRange(0, 0xffffff), func(n int) string { return fmt.Sprintf("#%06x", n) })
	rapid.Check(t, func(t *rapid.T) {
		marshal := func(v any) []byte { b, _ := json.Marshal(v); return b }
		light, dark := rapid.MapOfN(rapid.SampledFrom(roles), hex, 1, 3).Draw(t, "light"), rapid.MapOfN(rapid.SampledFrom(roles), hex, 0, 3).Draw(t, "dark")
		data := marshal(map[string]any{"light": light, "dark": dark})
		got, err := ParseColors(data)
		expect(t, err == nil, "matugen output rejected: %v", err)
		check := func(side map[string]mygostyle.Color, want map[string]string) {
			expect(t, len(side) == len(want), "read %d roles, want %d", len(side), len(want))
			for role, text := range want {
				expect(t, SeedHex(side[role]) == text, "%s = %s, want %s", role, SeedHex(side[role]), text)
			}
		}
		check(got.Light, light)
		check(got.Dark, dark)
		role, bad := rapid.SampledFrom(roles).Draw(t, "role"), rapid.SampledFrom([]string{"teal", "#12345", "#gggggg", ""}).Draw(t, "bad")
		for _, in := range []string{fmt.Sprintf(`{"light":{%q:"#000000"}}`, role+"x"), fmt.Sprintf(`{"dark":{%q:%q}}`, role, bad), fmt.Sprintf(`{"light":{},"dusk":{%q:"#000000"}}`, role), string(data[:len(data)-1])} {
			_, err := ParseColors([]byte(in))
			expect(t, err != nil, "accepted %q", in)
		}
	})
}

func TestClampZoomStaysInRangeAndIsMonotone(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a, b := rapid.OneOf(rapid.IntRange(-500, -1), rapid.IntRange(1, 500)).Draw(t, "a"), rapid.OneOf(rapid.IntRange(-500, -1), rapid.IntRange(1, 500)).Draw(t, "b")
		a, b = min(a, b), max(a, b)
		gotA, gotB := ClampZoom(a), ClampZoom(b)
		expect(t, gotA == min(max(a, MinZoom), MaxZoom) && gotB == min(max(b, MinZoom), MaxZoom) && gotA >= MinZoom && gotB <= MaxZoom && gotA <= gotB && ClampZoom(0) == DefaultZoom, "ClampZoom(%d)=%d, ClampZoom(%d)=%d, zero=%d", a, gotA, b, gotB, ClampZoom(0))
	})
}

func TestASaveKeepsTheEQBandsItWasGiven(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	rapid.Check(t, func(t *rapid.T) {
		bands := rapid.SliceOfN(rapid.Float64Range(-12, 12), 1, 10).Draw(t, "bands")
		s := Defaults()
		s.EQBands = slices.Clone(bands)
		w := &Writer{Path: path}
		w.Save(&s)
		for i := range s.EQBands {
			s.EQBands[i] = 99
		}
		w.Wait()
		expect(t, slices.Equal(Load(path).EQBands, bands), "saved %v, want %v", Load(path).EQBands, bands)
	})
}
