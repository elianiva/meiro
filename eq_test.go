package main

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/tear"

	"github.com/elianiva/meiro/internal/settings"
)

func TestEQPresetsAndBandsSurviveARestart(tb *testing.T) {
	path := filepath.Join(tb.TempDir(), "eq.json")
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		a := newTestApp(r)
		a.saver.Path = path
		a.router.Push("/settings")
		tt := newTester(r, a.view, 1000, 900)
		r.must(tt.Click("Search settings") == nil, "no settings search")
		tt.Type("equaliser")
		preset := eqPresets[tear.IntRange(0, len(eqPresets)-1).Draw(t, "preset")]
		r.must(tt.Click("Equaliser on") == nil && tt.Click(preset.name) == nil, "no equaliser switch or preset %s", preset.name)
		r.must(a.settings.EQOn && slices.Equal(a.settings.EQBands, preset.bands) && slices.Equal(a.eqApplied[:], preset.bands) && slices.Equal(a.eqBands(), preset.bands), "preset %s: settings %v applied %v", preset.name, a.settings.EQBands, a.eqApplied)
		bands := make([]float64, len(preset.bands))
		for i := range bands {
			bands[i] = tear.Float64Range(-eqBoostRangeDB, eqBoostRangeDB).Draw(t, "band")
		}
		on := tear.Bool().Draw(t, "on")
		a.settings.EQOn, a.settings.EQBands = on, bands
		a.applyEQ()
		a.saver.Wait()
		saved, restarted, want := settings.Load(path), newTestApp(r), bands
		restarted.settings = saved
		restarted.loadEQ()
		if !on {
			want = nil
		}
		r.must(slices.Equal(saved.EQBands, bands) && saved.EQOn == on && slices.Equal(restarted.eqApplied[:], bands) && slices.Equal(restarted.eqBands(), want), "round trip: saved %v/%v, applied %v, bands %v; want %v/%v %v", saved.EQOn, saved.EQBands, restarted.eqApplied, restarted.eqBands(), on, bands, want)
	})
}

func TestCrossfadeSwitchAndSliderStayInBounds(tb *testing.T) {
	path := filepath.Join(tb.TempDir(), "crossfade.json")
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		a := newTestApp(r)
		defer a.saver.Wait()
		a.saver.Path = path
		a.router.Push("/settings")
		tt := newTester(r, a.view, 1000, 700)
		r.must(tt.Click("Search settings") == nil, "no settings search")
		tt.Type("crossfade")
		r.must(a.player.Crossfade() == 0 && tt.Click("Crossfade on") == nil && a.player.Crossfade() == settings.DefaultCrossfade*time.Second, "crossfade on gave %v, want off then default", a.player.Crossfade())
		rect, _ := tt.Find("Crossfade duration")
		frac := tear.Float32Range(0, 1).Draw(t, "fraction")
		tt.ClickAt(ui.Point{X: rect.X + rect.W*(0.02+0.96*frac), Y: rect.Y + rect.H/2})
		seconds := a.settings.CrossfadeSeconds
		r.must(seconds >= settings.MinCrossfade && seconds <= settings.MaxCrossfade && (frac < 0.5 || seconds > settings.DefaultCrossfade) && a.player.Crossfade() == time.Duration(seconds)*time.Second, "slider at %v set %d s, player %v", frac, seconds, a.player.Crossfade())
		a.saver.Wait()
		saved := settings.Load(path)
		restarted := newTestApp(r)
		restarted.settings = saved
		restarted.applyCrossfade()
		r.must(saved.CrossfadeSeconds == seconds && saved.Crossfade && restarted.player.Crossfade() == time.Duration(seconds)*time.Second, "restart: saved %+v, player %v", saved, restarted.player.Crossfade())
		r.must(tt.Click("Crossfade on") == nil && a.player.Crossfade() == 0 && a.settings.CrossfadeSeconds == seconds, "crossfade off: player %v, seconds %d, want 0 and %d kept", a.player.Crossfade(), a.settings.CrossfadeSeconds, seconds)
	})
}
