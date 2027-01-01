package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

// damagedMusic is the fake YouTube with one or more values of each reply
// replaced, taken out or repeated, as a change at YouTube would.
type damagedMusic struct {
	t     *tear.T
	music http.RoundTripper
	did   []string
}

func (d *damagedMusic) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := d.music.RoundTrip(r)
	if err != nil || response.StatusCode != http.StatusOK {
		return response, err
	}
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	var reply any
	if json.Unmarshal(raw, &reply) == nil {
		for range tear.IntRange(0, 3).Draw(d.t, "damages") {
			d.damage(&reply)
		}
		if raw, err = json.Marshal(reply); err != nil {
			return nil, err
		}
	}
	response.Body = io.NopCloser(bytes.NewReader(raw))
	return response, nil
}

func (d *damagedMusic) damage(reply *any) {
	type place struct {
		path string
		get  any
		set  func(any)
	}
	var places []place
	var walk func(path string, v any, set func(any))
	walk = func(path string, v any, set func(any)) {
		places = append(places, place{path, v, set})
		switch v := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				walk(path+"."+k, v[k], func(to any) { v[k] = to })
			}
		case []any:
			for i := range v {
				walk(fmt.Sprintf("%s[%d]", path, i), v[i], func(to any) { v[i] = to })
			}
		}
	}
	walk("", *reply, func(to any) { *reply = to })
	p := places[tear.IntRange(0, len(places)-1).Draw(d.t, "place")]
	to := tear.SampledFrom([]string{"null", "{}", "[]", `""`, `" "`, `"-1"`, "-1", "1e300", "true", `[{}]`, `[null]`, "twice"}).Draw(d.t, "becomes")
	d.did = append(d.did, p.path+" became "+to)
	if to == "twice" {
		if list, ok := p.get.([]any); ok {
			p.set(slices.Concat(list, list))
		}
		return
	}
	var v any
	_ = json.Unmarshal([]byte(to), &v)
	p.set(v)
}

// No reply of YouTube crashes a page or the songs played from it.
func TestDamagedRepliesDoNotCrash(tb *testing.T) {
	rootUICheck(tb, func(t *tear.T, r *rootUITrialTB) {
		d := &damagedMusic{t: t, music: fakeMusic{}}
		a := changingApp(r, d)
		a.settings.AutoPlay = tear.Bool().Draw(t, "Auto-play")
		r.Cleanup(a.player.Stop)
		tt := newTester(r, a.view, 1000, 700)
		check := func() {
			tt.Frame()
			if c := a.crash.Peek(); c != nil {
				// The stack starts in the handler; the cause is further down.
				var at []string
				for line := range strings.Lines(c.details) {
					if strings.Contains(line, ".go:") && !strings.Contains(line, "/crash.go:") && !strings.Contains(line, "runtime/") {
						at = append(at, strings.TrimSpace(line))
					}
				}
				r.must(false, "a crash while %s: %s\nafter %s\nat %s", c.where, c.message, strings.Join(d.did, "; "), strings.Join(at[:min(len(at), 6)], "\n   "))
			}
		}
		for _, path := range []string{tear.SampledFrom([]string{"/home", "/explore", "/library", "/history", "/playlist/VLPLa", "/album/MPREb_1", "/artist/UC1", "/podcast/MPSP1"}).Draw(t, "page")} {
			a.router.Push(path)
			check()
			if p := a.page.Peek(); p.loaded() && len(d.did) > 0 {
				t.Label("damaged, and shows " + path)
			}
			playable := a.page.Peek().playable
			if len(playable) > 0 {
				t.Label("plays from " + path)
				i := tear.IntRange(0, len(playable)-1).Draw(t, "plays")
				a.on(func() { a.play(playable[i], playable) })()
				check()
				a.on(func() {
					a.openPlayer(tear.SampledFrom([]panelTab{tabQueue, tabLyrics, tabRelated}).Draw(t, "tab"), true)
				})()
				check()
				a.on(a.advance)()
				check()
			}
			a.router.Push("/search?q=x")
			check()
		}
	})
}
