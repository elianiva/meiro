package main

import (
	"cmp"
	"context"
	"log"
	"reflect"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/elianiva/meiro/internal/lyrics"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

type lyricsState struct {
	load    task
	videoID string
	total   time.Duration
	text    string
	synced  []lyrics.Line
	version int // counts the changes of synced
	footer  string
	err     string
	explain *ui.Signal[bool]
}

// lyricFollow is where one window's synced lyrics are: the mini player and
// Now Playing show the same song and each scrolls its own list.
type lyricFollow struct {
	scroll        *ui.ScrollState
	followed      int
	centerPending bool
	settled       bool
}

func newLyricFollow() lyricFollow { return lyricFollow{scroll: ui.NewScrollState()} }

func (f *lyricFollow) reset() {
	f.scroll.ScrollTo(0, 0)
	f.followed, f.centerPending, f.settled = -1, false, false
}

func (f *lyricFollow) refollow() {
	f.followed, f.settled = -1, false
}

type loadedLyrics struct {
	text, footer string
	synced       []lyrics.Line
}

func (a *app) loadLyrics() {
	l := &a.nowPlaying.lyrics
	id := a.current.Peek().VideoID
	sameTrack := l.videoID == id
	lookupIsFinal := l.total > 0 || a.total.Peek() <= 0
	if id == "" || (sameTrack && lookupIsFinal) {
		return
	}
	if !sameTrack {
		l.text, l.footer, l.err, l.synced = "", "", "", nil
		a.nowPlaying.lyricsFollow.reset()
		a.nowPlaying.miniLyricsFollow.reset()
	}
	client, total := a.client(), a.total.Peek()
	item := a.current.Peek()
	if item.Artist == "" {
		item = a.withKnownCredits(item)
	}
	l.videoID, l.total = id, total
	a.touch(a.t.lyrics)
	startTask(a, &l.load, panelTimeout, func(ctx context.Context) (loadedLyrics, error) {
		ctx = lyrics.WithEarly(ctx, func(r lyrics.Result) {
			a.update(func() {
				// Text without timing gains nothing from an upgrade that moves it.
				if ctx.Err() == nil && !a.settings.StaticLyrics {
					a.showLyrics(loadedLyrics{text: cmp.Or(strings.TrimSpace(r.Plain), lyrics.Text(r.Synced)), footer: "Source: " + cmp.Or(r.Source, "Better Lyrics"), synced: r.Synced})
					a.touch(a.t.lyrics)
				}
			})
		})
		return findLyrics(ctx, a.lyricsSource, client, item, total)
	}, func(found loadedLyrics, err error) {
		defer a.touch(a.t.lyrics)
		a.showLyrics(found)
		switch {
		case l.text != "" || len(l.synced) > 0:
		case err != nil:
			l.err, l.videoID = "Couldn't load lyrics. Try again in a moment.", ""
		default:
			l.err = "No lyrics for this song."
		}
	})
}

func (a *app) showLyrics(found loadedLyrics) {
	l := &a.nowPlaying.lyrics
	if !reflect.DeepEqual(l.synced, found.synced) {
		l.version++
		a.nowPlaying.lyricsFollow.refollow()
		a.nowPlaying.miniLyricsFollow.refollow()
	}
	l.text, l.footer, l.synced, l.err = found.text, found.footer, found.synced, ""
}

func (a *app) refreshLyrics() {
	l := &a.nowPlaying.lyrics
	lookedUpWithoutLength := l.videoID == a.current.Peek().VideoID && l.total <= 0
	lengthNowKnown := a.total.Peek() > 0
	if !lookedUpWithoutLength || !lengthNowKnown {
		return
	}
	a.loadLyrics()
}

// prefetchNextLyrics warms the engine's cache for the track that will play
// next, so its lyrics open from the cache instead of the network.
func (a *app) prefetchNextLyrics() {
	if a.lyricsSource == nil {
		return
	}
	index, ok := a.queue.next(a.settings.AutoPlay, a.repeat.Peek())
	if !ok {
		return
	}
	item := a.queue.at(index)
	if item.VideoID == "" || item.VideoID == a.current.Peek().VideoID || item.IsEpisode() {
		return
	}
	if item.Artist == "" {
		item = a.withKnownCredits(item)
	}
	startTask(a, &a.lyricsPrefetch, panelTimeout, func(ctx context.Context) (lyrics.Result, error) {
		return a.lyricsSource(ctx, lyrics.Query{Title: item.Title, Artist: item.Artist, Album: item.Album, Duration: parseDuration(item.Duration)})
	}, func(lyrics.Result, error) {})
}

func findLyrics(ctx context.Context, lookup lyrics.Source, client *youtube.Client, item youtube.MusicItem, total time.Duration) (loadedLyrics, error) {
	var found, plain loadedLyrics
	var lookupErr error
	// The engine keys its cache by whole seconds, and the prefetch knew only the
	// listed length, which the player's can miss by a second.
	if listed := parseDuration(item.Duration); total <= 0 || listed > 0 && (total-listed).Abs() < 2*time.Second {
		total = listed
	}
	if lookup != nil {
		got, err := lookup(ctx, lyrics.Query{Title: item.Title, Artist: item.Artist, Album: item.Album, Duration: total})
		source := "Source: " + cmp.Or(got.Source, "Better Lyrics")
		switch {
		case err != nil:
			log.Printf("lyrics: lookup failed: %v", err)
			lookupErr = err
		case len(got.Synced) > 0:
			found.synced, found.footer = got.Synced, source
			if got.Plain != "" {
				plain = loadedLyrics{text: strings.TrimSpace(got.Plain), footer: source}
			}
		case got.Plain != "":
			plain = loadedLyrics{text: strings.TrimSpace(got.Plain), footer: source}
		}
	}
	if ctx.Err() != nil {
		return found, ctx.Err()
	}
	if len(found.synced) == 0 {
		footer := "Source: YouTube Music"
		tab, err := client.GetLyrics(ctx, item.VideoID)
		switch {
		case err == nil:
			footer = cmp.Or(tab.Footer, footer)
			text := strings.TrimSpace(tab.Description)
			var synced []lyrics.Line
			for _, line := range tab.Timed {
				synced = append(synced, lyrics.Line{At: line.Start, Text: line.Text})
			}
			switch {
			case len(synced) > 0:
				found.synced, found.footer = synced, footer
				plain = loadedLyrics{text: text, footer: footer}
			case text != "" && plain.text == "":
				plain = loadedLyrics{text: text, footer: footer}
				found.footer = footer
			case plain.text == "":
				found.footer = footer
			}
		case ctx.Err() != nil:
			return found, ctx.Err()
		case plain.text == "":
			found.footer = footer
		}
	}
	found.text, found.footer = plain.text, cmp.Or(found.footer, plain.footer)
	defer func() {
		log.Printf("lyrics: video_id=%s title=%q artist=%q album=%q total=%s -> %s, synced_lines=%d plain_chars=%d",
			item.VideoID, item.Title, item.Artist, item.Album, total, found.footer, len(found.synced), len(found.text))
	}()
	if found.text == "" && len(found.synced) > 0 {
		found.text = lyrics.Text(found.synced)
	}
	if found.text == "" && len(found.synced) == 0 {
		return found, lookupErr
	}
	return found, nil
}

// lyricsKey decides the structure of the lyrics tab.
type lyricsKey struct {
	state         int // 0 loading, 1 error, 2 lyrics
	err, videoID  string
	timed, synced bool
	footer        string
	textLen       int
	version       int
}

func (a *app) lyricsView(follow *lyricFollow) {
	l := &a.nowPlaying.lyrics
	region(a, "the lyrics tab", func() lyricsKey {
		a.t.lyrics.Get()
		a.t.settings.Get()
		switch {
		case l.load.busy() && len(l.synced) == 0:
			return lyricsKey{}
		case l.err != "":
			return lyricsKey{state: 1, err: l.err}
		}
		timed := len(l.synced) > 0
		return lyricsKey{state: 2, videoID: l.videoID, timed: timed, synced: timed && !a.settings.StaticLyrics, footer: l.footer, textLen: len(l.text), version: l.version}
	}, func(k lyricsKey) {
		sc := m3.Live()
		switch k.state {
		case 0:
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { m3.LoadingIndicator(56, true) })
		case 1:
			a.message(m3.IconLyrics, k.err, "", "", nil)
		default:
			if k.timed {
				a.lyricsModes()
			}
			if k.synced {
				a.syncedLyrics(follow)
				return
			}
			ui.ScrollView().Style(s.Grow(1), s.Padding(16, 24, 40)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(lyricMeasure), s.AlignSelf(s.Center)).Children(func() {
					m3.Text(m3.BodyLarge, l.text).Style(s.LineHeight(1.7), s.TextColor(sc.OnSurface)).Selectable()
					if l.footer != "" && !k.timed {
						m3.Text(m3.BodySmall, l.footer).Style(s.TextColor(sc.OnSurfaceVariant), s.Margin(16, 0, 0))
					}
				})
			})
		}
	})
}

func (a *app) lyricsModes() {
	sc := m3.Live()
	l := &a.nowPlaying.lyrics
	ui.Row().Style(s.Padding(0, 16, 0), s.Gap(18), s.Align(s.Center)).Children(func() {
		ui.Icon(m3.IconSchedule).Style(s.FontSize(18), s.TextColor(sc.OnSurfaceVariant))
		on := settingSignal(a, func() bool { return !a.settings.StaticLyrics }, func(v bool) {
			a.settings.StaticLyrics = !v
			if v {
				a.nowPlaying.lyricsFollow.refollow()
				a.nowPlaying.miniLyricsFollow.refollow()
			}
			a.saveSettings()
		})
		m3.CompactSwitch(on, "Synced lyrics").Tooltip("Synced lyrics")
		ui.Box().Style(s.Grow(1))
		if l.footer != "" {
			m3.IconButton(m3.IconButtonSpec{
				Icon: m3.IconHelp, Label: "Where these lyrics come from", Key: "lyrics-source",
				OnClick: func() { l.explain.Set(true) },
			})
		}
	})
}

func (a *app) lyricsSourceDialog() {
	l := &a.nowPlaying.lyrics
	sc := m3.Live()
	m3.Dialog(l.explain, 460, func() {
		m3.EmphasizedText(m3.HeadlineSmall, "Where these lyrics come from")
		if source := strings.TrimPrefix(l.footer, "Source: "); source != "" {
			m3.Text(m3.BodyLarge, source).Style(s.TextColor(sc.OnSurface))
		}
		m3.Text(m3.BodyMedium, "Meiro prefers word-synced lyrics from Better Lyrics, Unison, LyricsPlus, KuGou and LRCLIB, then falls back to YouTube Music.").
			Style(s.TextColor(sc.OnSurfaceVariant))
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			m3.Button(m3.ButtonSpec{Label: "Close", Key: "close-lyrics-source", OnClick: func() { l.explain.Set(false) }})
		})
	})
}

var lyricScroll = ui.Smooth

const lyricMeasure = 600

const lyricFade = 48

// syncedLyrics shows the lines of the song. The line sung is a memo of the
// position signal, and each line follows it: its look, its words, and the
// scroll that keeps the line in the middle.
func (a *app) syncedLyrics(follow *lyricFollow) {
	sc := m3.Live()
	l := &a.nowPlaying.lyrics
	scroll := follow.scroll
	now := ui.NewMemo(func() int { return lyrics.IndexAt(l.synced, a.followPos()) })
	if cur := now.Peek(); follow.followed != cur {
		follow.followed, follow.centerPending = cur, true
	}
	if now.Peek() <= 0 && follow.centerPending {
		follow.centerPending, follow.settled = false, false
		scroll.ScrollTo(0, 0)
	}
	rows := make([]ui.Element, len(l.synced))
	var view ui.Element
	// The centring runs frame by frame while a line moves: until the line
	// is in the middle it corrects the scroll at once (the first time), then
	// it glides there once.
	centring := ui.OnFrame(func(ui.Frame) bool {
		if !follow.centerPending {
			return false
		}
		i := now.Peek()
		if i < 0 || i >= len(rows) {
			return true
		}
		b, v := rows[i].LayoutBounds(), view.LayoutBounds()
		if b.H <= 0 || v.H <= 0 {
			return true
		}
		off := (b.Y + b.H/2) - (v.Y + v.H/2)
		target := max(scroll.Y()+off, 0)
		switch {
		case !follow.settled:
			if max(target-scroll.Y(), scroll.Y()-target) > centeredWithinDIPs {
				scroll.ScrollTo(0, target)
			} else {
				follow.settled, follow.centerPending = true, false
			}
		default:
			follow.centerPending = false
			scroll.ScrollTo(0, target, lyricScroll)
		}
		return follow.centerPending
	})
	ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		view = ui.ScrollView().Key("lyrics").TrackScroll(scroll).Style(s.Grow(1))
		vsize := view.Size()
		view.Style(s.Dynamic(func() s.Attr {
			end := max(vsize.Get().Height/2-40, 40)
			if now.Get() <= 0 {
				end = 16
			}
			return s.Padding(16, 16, end)
		}))
		view.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(lyricMeasure), s.AlignSelf(s.Center)).Children(func() {
				for i, line := range l.synced {
					rows[i] = a.lyricLine(line, i, now)
				}
			})
		})
		ui.Watch(now.Get, func(v, _ int) {
			if v == follow.followed {
				return
			}
			follow.followed, follow.centerPending = v, true
			if v <= 0 {
				follow.centerPending, follow.settled = false, false
				scroll.ScrollTo(0, 0)
				return
			}
			centring.Start()
		})
		surface := panelSurface(sc)
		ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(lyricFade), s.Dynamic(func() s.Attr {
			return ui.GradientFill(ui.LinearGradient{From: surface(), To: s.Transparent, Angle: 180})
		})).PassThrough(true)
		ui.Box().Style(s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.Height(lyricFade), s.Dynamic(func() s.Attr {
			return ui.GradientFill(ui.LinearGradient{From: s.Transparent, To: surface(), Angle: 180})
		})).PassThrough(true)
	})
}

const centeredWithinDIPs = 0.5

const (
	nearUnsungOpacity = 0.4
	opacityFalloff    = 0.12
	farUnsungOpacity  = 0.14
	nearUnsungSize    = 0.8
	sizeFalloff       = 0.04
	farUnsungSize     = 0.6
)

func lyricLook(distance int) (opacity, size float32) {
	if distance == 0 {
		return 1, 1
	}
	k := float32(distance - 1)
	return max(nearUnsungOpacity-opacityFalloff*k, farUnsungOpacity), max(nearUnsungSize-sizeFalloff*k, farUnsungSize)
}

const unsungWord = 0.35

func lyricWords(line lyrics.Line, at time.Duration, lit s.Color) []ui.Span {
	sung := lyrics.IndexWordAt(line.Words, at)
	spans := make([]ui.Span, len(line.Words))
	for i, word := range line.Words {
		color := lit.Alpha(unsungWord)
		if i <= sung {
			color = lit
		}
		spans[i] = ui.Span{Text: word.Text, Style: s.TextColor(color)}
	}
	return spans
}

func (a *app) lyricLine(line lyrics.Line, i int, now *ui.Memo[int]) ui.Element {
	distance := func() int {
		d := i - now.Get()
		if d < 0 {
			d = -d
		}
		return d
	}
	opacity := m3.Animate(func() float32 { o, _ := lyricLook(distance()); return o }, m3.EffectsDefault)
	size := m3.Animate(func() float32 { _, z := lyricLook(distance()); return z }, m3.EffectsSlow)
	lit := func() s.Color {
		if now.Get() == i {
			return a.scheme().Primary
		}
		return a.scheme().OnSurface
	}
	text := line.Text
	if text == "" {
		text = "♪"
	}
	row := ui.ButtonBase().Key(i)
	row.Style(s.Width(s.Fill), s.Padding(8, 14), s.Radius(m3.Large), s.Justify(s.Start), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			return stateFills(row, s.Transparent, lit())
		}),
		ui.LiveOpacity(opacity), s.Origin(0, 0.5), ui.LivePose(ui.AnimatedPose{Scale: size})).Label(text)
	row.Children(func() {
		if len(line.Words) > 0 {
			spans := func() []ui.Span {
				cur := now.Get()
				var at time.Duration
				switch {
				case cur == i:
					at = a.followPos()
				case i < cur:
					at = time.Duration(1<<62 - 1)
				}
				return lyricWords(line, at, lit())
			}
			m3.HeadlineSmall.Style(ui.Spans(spans), true).Style(s.TextColor(lit), s.FontWeight(800), s.LineHeight(1.25))
			return
		}
		m3.EmphasizedText(m3.HeadlineSmall, text).Style(s.FontWeight(800), s.LineHeight(1.25), s.TextColor(lit))
	})
	row.OnClick(func() {
		a.seek(line.At)
		a.sync()
	})
	return row
}

// followPos is the position the lyrics follow: the player's, read
// again as the playback ticks (a.pos moves with each tick).
func (a *app) followPos() time.Duration {
	a.pos.Get()
	a.current.Get()
	a.engine.Get()
	return a.playbackPosition()
}
