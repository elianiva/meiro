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
	"github.com/elianiva/meiro/internal/tear"
)

func expect(t tear.TB, ok bool, format string, args ...any) {
	if !ok {
		t.Fatalf(format, args...)
	}
}

func TestWriterAndLoadRoundTripGeneratedSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	tear.Check(t, func(t *tear.T) {
		s := Defaults()
		s.Seed, s.Mode, s.Zoom, s.Volume, s.CacheSongs, s.TrayMark = fmt.Sprintf("#%06x", tear.IntRange(0, 0xffffff).Draw(t, "seed")), tear.SampledFrom([]string{"system", "light", "dark"}).Draw(t, "mode"), tear.IntRange(MinZoom, MaxZoom).Draw(t, "zoom"), tear.Float64Range(0, 100).Draw(t, "volume"), tear.IntRange(0, 100).Draw(t, "cache"), tear.SampledFrom([]TrayMark{TrayMarkWordmark, TrayMarkOMark}).Draw(t, "mark")
		s.Recent, s.Shortcuts, s.CloseToTray, s.MCPControl, s.ShowTray, s.NotifyTrack = tear.SliceOfN(tear.String(), 0, maxRecent).Draw(t, "recent"), tear.MapOfN(tear.String(), tear.String(), 0, 3).Draw(t, "shortcuts"), tear.Ptr(tear.Bool(), true).Draw(t, "close"), tear.Bool().Draw(t, "mcp"), tear.Bool().Draw(t, "tray"), tear.Bool().Draw(t, "notify")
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
	tear.Check(t, func(t *tear.T) {
		zoom := tear.OneOf(tear.Just([2]int{0, DefaultZoom}), tear.Map(tear.IntRange(-500, -1), func(x int) [2]int { return [2]int{x, MinZoom} }), tear.Map(tear.IntRange(1, MinZoom-1), func(x int) [2]int { return [2]int{x, MinZoom} }), tear.Map(tear.IntRange(MaxZoom+1, 500), func(x int) [2]int { return [2]int{x, MaxZoom} })).Draw(t, "zoom")
		cross := tear.OneOf(tear.Just([2]int{0, DefaultCrossfade}), tear.Map(tear.IntRange(-10, -1), func(x int) [2]int { return [2]int{x, MinCrossfade} }), tear.Map(tear.IntRange(MaxCrossfade+1, 50), func(x int) [2]int { return [2]int{x, MaxCrossfade} })).Draw(t, "cross")
		recent := tear.SliceOfN(tear.String(), maxRecent, maxRecent+3).Draw(t, "recent")
		bad := Settings{Volume: tear.OneOf(tear.Float64Range(-100, -0.01), tear.Float64Range(100.01, 200)).Draw(t, "volume"), Zoom: zoom[0], CrossfadeSeconds: cross[0], Recent: recent, CacheSongs: tear.IntRange(-10, -1).Draw(t, "cache"), Seed: tear.SampledFrom([]string{"", "red", "#12345", "#gggggg"}).Draw(t, "seed"), TrayMark: tear.SampledFrom([]TrayMark{"", "unexpected"}).Draw(t, "mark")}
		data, _ := json.Marshal(bad)
		expect(t, os.WriteFile(path, data, 0o600) == nil, "write settings")
		d, got := Defaults(), Load(path)
		expect(t, got.Volume == d.Volume && got.CacheSongs == d.CacheSongs && got.Seed == d.Seed && got.TrayMark == d.TrayMark && got.Zoom == zoom[1] && got.CrossfadeSeconds == cross[1] && slices.Equal(got.Recent, recent[:maxRecent]), "repaired %+v", got)
	})
}

func TestRememberKeepsRecentsUniqueNewestFirstAndCapped(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		queries := tear.SliceOfN(tear.SampledFrom([]string{"a", "A", "b", "B", "c", "d", "e", "f", "g", "h", "i", "j"}), 0, 30).Draw(t, "queries")
		s, want := Settings{}, []string(nil)
		for _, q := range queries {
			s.Remember(q)
			want = slices.DeleteFunc(want, func(old string) bool { return strings.EqualFold(old, q) })
			want = want[:min(len(want), maxRecent-1)]
			want = append([]string{q}, want...)
		}
		target := tear.SampledFrom(append(queries, "z")).Draw(t, "forget")
		s.Forget(target)
		want = slices.DeleteFunc(want, func(old string) bool { return old == target })
		expect(t, slices.Equal(s.Recent, want), "recent %v, want %v", s.Recent, want)
	})
}

func TestParseColorsAcceptsMatugenOutputAndRejectsTypos(t *testing.T) {
	roles, hex := []string{"primary", "on_primary", "surface_container_high", "inverse_primary", "error"}, tear.Map(tear.IntRange(0, 0xffffff), func(n int) string { return fmt.Sprintf("#%06x", n) })
	tear.Check(t, func(t *tear.T) {
		marshal := func(v any) []byte { b, _ := json.Marshal(v); return b }
		light, dark := tear.MapOfN(tear.SampledFrom(roles), hex, 1, 3).Draw(t, "light"), tear.MapOfN(tear.SampledFrom(roles), hex, 0, 3).Draw(t, "dark")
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
		role, bad := tear.SampledFrom(roles).Draw(t, "role"), tear.SampledFrom([]string{"teal", "#12345", "#gggggg", ""}).Draw(t, "bad")
		for _, in := range []string{fmt.Sprintf(`{"light":{%q:"#000000"}}`, role+"x"), fmt.Sprintf(`{"dark":{%q:%q}}`, role, bad), fmt.Sprintf(`{"light":{},"dusk":{%q:"#000000"}}`, role), string(data[:len(data)-1])} {
			_, err := ParseColors([]byte(in))
			expect(t, err != nil, "accepted %q", in)
		}
	})
}

func TestZeroZoomIsTheDefault(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		expect(t, ClampZoom(0) == DefaultZoom, "ClampZoom(0) = %d, want %d", ClampZoom(0), DefaultZoom)
	})
}

func TestASaveKeepsTheEQBandsItWasGiven(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	tear.Check(t, func(t *tear.T) {
		bands := tear.SliceOfN(tear.Float64Range(-12, 12), 1, 10).Draw(t, "bands")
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
