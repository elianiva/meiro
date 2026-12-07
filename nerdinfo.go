package main

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/ytdlp"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/player"
)

type resolveTrace struct {
	VideoID     string
	Source      string
	Signed      bool
	URL         string
	DirectError string
	Elapsed     time.Duration
	Run         ytdlp.Run
}

const traceLimit = 16

type resolveTraces struct {
	mu    sync.Mutex
	items []resolveTrace
}

func (t *resolveTraces) put(trace resolveTrace) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, old := range t.items {
		if old.VideoID == trace.VideoID {
			t.items = append(t.items[:i], t.items[i+1:]...)
			break
		}
	}
	t.items = append(t.items, trace)
	if len(t.items) > traceLimit {
		t.items = t.items[1:]
	}
}

func (t *resolveTraces) get(videoID string) (resolveTrace, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, trace := range t.items {
		if trace.VideoID == videoID {
			return trace, true
		}
	}
	return resolveTrace{}, false
}

type playingAudio struct {
	videoID string
	url     string
	file    bool
}

type nerdState struct{ open bool }

var audioFormats = map[string]string{
	"139": "AAC, 48 kbps", "140": "AAC, 128 kbps", "141": "AAC, 256 kbps (Premium)",
	"249": "Opus, ~50 kbps", "250": "Opus, ~70 kbps", "251": "Opus, ~130 kbps", "774": "Opus, ~256 kbps (Premium)",
}

type detailRow struct{ label, value string }

func (a *app) streamAddress() string {
	if a.playing.videoID == a.current.Peek().VideoID {
		if a.playing.file {
			return ""
		}
		return a.playing.url
	}
	trace, _ := a.traces.get(a.current.Peek().VideoID)
	return trace.URL
}

func (a *app) playbackDetails() []detailRow {
	var rows []detailRow
	add := func(label, value string) {
		if value != "" {
			rows = append(rows, detailRow{label, value})
		}
	}
	add("Track", a.current.Peek().Title+" ("+a.current.Peek().VideoID+")")
	trace, traced := a.traces.get(a.current.Peek().VideoID)
	stream := a.streamAddress()
	if a.playing.videoID == a.current.Peek().VideoID && a.playing.file {
		add("Source", "File on disk")
		add("File", a.playing.url)
	} else if traced {
		add("Source", trace.Source)
		add("Resolved in", trace.Elapsed.Round(time.Millisecond).String())
		if trace.Signed {
			add("Account", "Signed in, cookies sent to yt-dlp")
		} else {
			add("Account", "Anonymous")
		}
		add("Player request failed", trace.DirectError)
		if trace.Run.Args != nil {
			add("yt-dlp", strings.Join(trace.Run.Args, " "))
			add("JS runtime", trace.Run.JSRuntime)
		}
	}
	for _, row := range streamRows(stream) {
		add(row.label, row.value)
	}
	add("Audio from account", map[bool]string{true: "On", false: "Off"}[a.settings.AccountAudio])
	add("Output", player.OutputFormat())
	add("Speed", strconv.FormatFloat(a.player.Speed(), 'f', -1, 64)+"×")
	add("Volume", strconv.Itoa(int(a.player.Volume()*100+0.5))+"%")
	if a.loudnessOK.Peek() {
		add("Loudness", fmt.Sprintf("%.1f dB", a.loudness))
	}
	add("Equaliser", map[bool]string{true: "On", false: "Off"}[a.settings.EQOn])
	return rows
}

func streamRows(stream string) []detailRow {
	parsed, err := url.Parse(stream)
	if err != nil || parsed.Host == "" {
		return nil
	}
	q := parsed.Query()
	var rows []detailRow
	rows = append(rows, detailRow{"Host", parsed.Host})
	if itag := q.Get("itag"); itag != "" {
		format := audioFormats[itag]
		if format == "" {
			format = "unknown"
		}
		rows = append(rows, detailRow{"Format", "itag " + itag + ": " + format})
	}
	if mime := q.Get("mime"); mime != "" {
		rows = append(rows, detailRow{"Container", mime})
	}
	size, _ := strconv.ParseFloat(q.Get("clen"), 64)
	seconds, _ := strconv.ParseFloat(q.Get("dur"), 64)
	if size > 0 {
		rows = append(rows, detailRow{"Size", fmt.Sprintf("%.2f MB", size/1e6)})
	}
	if size > 0 && seconds > 0 {
		rows = append(rows, detailRow{"Average bitrate", fmt.Sprintf("%.0f kbps", size*8/seconds/1000)})
	}
	return rows
}

// nerdDialog shows the playback details while a.nerd is open. It is made
// once per theme: its signal follows the plain field, and clears it when the
// dialog is closed. The rows are made as the dialog opens and follow what
// plays and the settings while it shows.
func (a *app) nerdDialog() {
	c := ui.Current()
	sc := m3.Live()
	open := ui.NewSignal(false)
	ui.Watch(func() bool { a.t.dialogs.Get(); return a.nerd != nil && a.nerd.open }, func(v, _ bool) { open.Set(v) })
	ui.Watch(open.Get, func(v, _ bool) {
		if !v && a.nerd != nil {
			a.on(func() { a.nerd = nil })()
		}
	})
	details := func() string {
		var out strings.Builder
		for _, row := range a.playbackDetails() {
			fmt.Fprintf(&out, "%s\x00%s\x00", row.label, row.value)
		}
		return out.String()
	}
	m3.Dialog(open, 560, func() {
		// The body is made as the dialog opens. The rows follow the player
		// (volume, speed, loudness) and what plays, frame by frame, as long
		// as it shows.
		shown := ui.NewSignal(details())
		ui.OnFrame(func(ui.Frame) bool {
			shown.Set(details())
			return true
		})
		m3.EmphasizedText(m3.HeadlineSmall, "Playback details")
		region(a, "the playback details", shown.Get, func(string) {
			ui.Column().Style(s.Padding(12, 16), s.Gap(8), s.Radius(m3.Large), s.Background(sc.SurfaceContainerHighest)).Children(func() {
				for i, row := range a.playbackDetails() {
					ui.Column().Style(s.Gap(0)).Key("nerd-" + strconv.Itoa(i)).Children(func() {
						m3.Text(m3.LabelSmall, row.label).Style(s.TextColor(sc.OnSurfaceVariant))
						m3.Text(m3.BodyMedium, row.value).Style(s.TextColor(sc.OnSurface))
					})
				}
			})
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			region(a, "the copy URL button", func() string { shown.Get(); return a.streamAddress() }, func(stream string) {
				if stream != "" {
					m3.Button(m3.ButtonSpec{Label: "Copy URL", Kind: m3.TextOnly, Key: "copy-nerd-url", OnClick: func() { c.Clipboard().SetText(stream) }})
				}
			})
			m3.Button(m3.ButtonSpec{Label: "Copy", Kind: m3.TextOnly, Key: "copy-nerd", OnClick: func() {
				var out strings.Builder
				for _, row := range a.playbackDetails() {
					fmt.Fprintf(&out, "%s: %s\n", row.label, row.value)
				}
				c.Clipboard().SetText(out.String())
			}})
			m3.Button(m3.ButtonSpec{Label: "Close", Key: "close-nerd", OnClick: func() { open.Set(false) }})
		})
	})
}
