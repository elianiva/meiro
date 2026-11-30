package main

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/internal/together"
	"github.com/elianiva/meiro/m3"
	"github.com/elianiva/meiro/youtube"
)

const (
	togetherTick   = time.Second
	togetherRepeat = 5 * time.Second // the host sends its state at least this often
	togetherDrift  = 2 * time.Second // a listener seeks when it is further off than this
	togetherSource = "Listen together"
)

// togetherState is a listen-together room: the host sends what it plays, and
// a listener plays the same track at the same position.
type togetherState struct {
	conn       *together.Conn
	left       chan struct{}
	code       string
	host       bool
	listeners  int
	joining    task
	codeText   string
	serverText string
	err        string

	// The host: what it sent last, and when.
	sent   together.Playback
	sentAt time.Time

	// A listener: what the host plays, when that arrived, and the host's queue
	// it last took.
	target        *together.Playback
	targetAt      time.Time
	followedQueue []string
}

type togetherJoin struct {
	conn *together.Conn
	code string
}

func (a *app) createRoom() {
	server := a.saveTogetherServer()
	a.together.err = ""
	startTask(a, &a.together.joining, 20*time.Second, func(ctx context.Context) (togetherJoin, error) {
		room, err := together.Create(ctx, http.DefaultClient, server)
		if err != nil {
			return togetherJoin{}, err
		}
		return joinRoom(ctx, server, room.Code, room.Token)
	}, func(join togetherJoin, err error) { a.enterRoom(join, true, err) })
}

func (a *app) joinRoom() {
	server := a.saveTogetherServer()
	code, ok := together.NormalizeCode(a.together.codeText)
	if !ok {
		a.together.err = "Enter the 6-character room code."
		return
	}
	a.together.err = ""
	startTask(a, &a.together.joining, 20*time.Second, func(ctx context.Context) (togetherJoin, error) {
		return joinRoom(ctx, server, code, "")
	}, func(join togetherJoin, err error) { a.enterRoom(join, false, err) })
}

func joinRoom(ctx context.Context, server, code, token string) (togetherJoin, error) {
	conn, err := together.Join(ctx, server, code, token)
	if err != nil {
		return togetherJoin{}, err
	}
	if err := ctx.Err(); err != nil {
		conn.Close()
		return togetherJoin{}, err
	}
	return togetherJoin{conn, code}, nil
}

func (a *app) saveTogetherServer() string {
	server := strings.TrimSpace(a.together.serverText)
	if server == "" {
		server = settings.DefaultTogetherServer
		a.together.serverText = server
	}
	if server != a.settings.TogetherServer {
		a.settings.TogetherServer = server
		a.saveSettings()
	}
	return server
}

func (a *app) enterRoom(join togetherJoin, host bool, err error) {
	t := &a.together
	if err != nil {
		t.err = firstLine(err.Error())
		return
	}
	left := make(chan struct{})
	t.conn, t.left, t.code, t.host, t.listeners = join.conn, left, join.code, host, 0
	t.codeText = ""
	conn := join.conn
	a.run(func() { _ = conn.Write() })
	a.run(func() {
		for {
			message, err := conn.Read()
			a.update(func() { a.roomMessage(conn, message, err) })
			if err != nil {
				return
			}
		}
	})
	a.run(func() {
		ticker := time.NewTicker(togetherTick)
		defer ticker.Stop()
		for {
			select {
			case <-a.stop:
				return
			case <-left:
				return
			case <-ticker.C:
				a.update(a.syncRoom)
			}
		}
	})
	a.syncRoom()
}

func (a *app) leaveRoom() {
	t := &a.together
	t.joining.stop()
	if t.conn != nil {
		t.conn.Close()
		close(t.left)
	}
	t.conn, t.left, t.code, t.host, t.listeners = nil, nil, "", false, 0
	t.sent, t.sentAt, t.target, t.followedQueue = together.Playback{}, time.Time{}, nil, nil
}

func (a *app) roomMessage(conn *together.Conn, message together.Message, err error) {
	t := &a.together
	if conn != t.conn {
		return
	}
	if err != nil {
		a.leaveRoom()
		t.err = "Lost the connection to the room."
		return
	}
	switch message.Type {
	case "listeners":
		t.listeners = message.Count
	case "ended":
		a.leaveRoom()
		t.err = "The host ended the room."
	case "state":
		if !t.host {
			playback := message.Playback
			t.target, t.targetAt = &playback, time.Now()
			a.followHost()
		}
	}
}

func (a *app) syncRoom() {
	switch {
	case a.together.conn == nil:
	case a.together.host:
		a.publishPlayback(time.Now())
	default:
		a.followHost()
	}
}

// hostPlayback is what the host plays now, and the tracks it will play next.
func (a *app) hostPlayback() together.Playback {
	p := together.Playback{
		Queue:    []together.Track{},
		Playing:  a.player.Playing() && !a.loading(),
		Position: min(86400, max(0, a.playbackPosition().Seconds())),
	}
	if track, ok := roomTrack(a.current); ok {
		p.Track = &track
	}
	for index := a.queue.index + 1; index < a.queue.limit(a.settings.AutoPlay) && len(p.Queue) < together.MaxQueue; index++ {
		if track, ok := roomTrack(a.queue.at(index)); ok {
			p.Queue = append(p.Queue, track)
		}
	}
	return p
}

// roomTrack is the item as a room shares it. The server drops a whole playback
// that holds anything but a song, so podcast episodes stay out.
func roomTrack(item youtube.MusicItem) (together.Track, bool) {
	if !item.IsTrack() || item.IsEpisode() || !mcpID.MatchString(item.VideoID) {
		return together.Track{}, false
	}
	return together.Track{VideoID: item.VideoID, Title: clipRunes(item.Title, 100), Artists: clipRunes(shownArtist(item), 100)}, true
}

func roomItem(track together.Track) youtube.MusicItem {
	return youtube.MusicItem{VideoID: track.VideoID, Title: track.Title, Artists: track.Artists}
}

// roomQueue is the queue a listener plays: the host's track, then the host's queue.
func roomQueue(p together.Playback) []youtube.MusicItem {
	items := make([]youtube.MusicItem, 0, 1+len(p.Queue))
	items = append(items, roomItem(*p.Track))
	for _, track := range p.Queue {
		items = append(items, roomItem(track))
	}
	return items
}

func queueIDs(queue []together.Track) []string {
	ids := make([]string, len(queue))
	for i, track := range queue {
		ids[i] = track.VideoID
	}
	return ids
}

func (a *app) publishPlayback(now time.Time) {
	t := &a.together
	if p := a.hostPlayback(); t.due(p, now) {
		t.conn.Publish(p)
		t.sent, t.sentAt = p, now
	}
}

// due reports whether the host should send p: at once when the track, the
// queue, play or pause, or the position changed, and otherwise every few seconds.
func (t *togetherState) due(p together.Playback, now time.Time) bool {
	expected := t.sent.Position
	if t.sent.Playing {
		expected += now.Sub(t.sentAt).Seconds()
	}
	changed := trackID(p.Track) != trackID(t.sent.Track) || p.Playing != t.sent.Playing ||
		math.Abs(p.Position-expected) > togetherDrift.Seconds() || !slices.Equal(queueIDs(p.Queue), queueIDs(t.sent.Queue))
	return t.sentAt.IsZero() || changed || now.Sub(t.sentAt) >= togetherRepeat
}

// followHost plays the host's track at the host's position.
func (a *app) followHost() {
	t := &a.together
	if t.target == nil {
		return
	}
	p := *t.target
	if p.Track == nil {
		if a.player.Playing() {
			a.pause()
		}
		return
	}
	want := p.Position
	if p.Playing {
		want += time.Since(t.targetAt).Seconds()
	}
	queue := queueIDs(p.Queue)
	if a.current.VideoID != p.Track.VideoID {
		a.resumeID, a.scrub = p.Track.VideoID, want
		a.playFrom(roomItem(*p.Track), roomQueue(p), 0, youtube.UpNextOptions{}, togetherSource)
		if a.shuffle {
			// playFrom shuffles the queue; the room's order wins.
			a.queue.replace(a.current, roomQueue(p), 0, togetherSource)
			a.syncPreload()
		}
		t.followedQueue = queue
		return
	}
	// The room's queue comes first: a change the host makes replaces the
	// listener's own queue without restarting the song.
	if !slices.Equal(queue, t.followedQueue) {
		a.clearQueueSelection()
		a.queue.replace(a.current, roomQueue(p), 0, togetherSource)
		a.syncPreload()
		t.followedQueue = queue
	}
	if a.loading() || a.seeking.busy() || !a.player.Active() {
		return
	}
	if math.Abs(a.player.Position().Seconds()-want) > togetherDrift.Seconds() {
		a.seek(time.Duration(want * float64(time.Second)))
	}
	if p.Playing && !a.player.Playing() {
		a.resume()
	} else if !p.Playing && a.player.Playing() {
		a.pause()
	}
}

func trackID(track *together.Track) string {
	if track == nil {
		return ""
	}
	return track.VideoID
}

func clipRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:limit])
}

func (a *app) togetherCard(c *ui.Context) {
	t := &a.together
	sc := m3.Of(c).Scheme
	a.settingsCard(c, "Listen together", m3.IconGroup, func() {
		switch {
		case t.conn != nil && t.host:
			ui.Row(c).Gap(16).AlignItems(ui.Center).Wrap().Children(func() {
				listeners := "No one has joined yet"
				if t.listeners > 0 {
					listeners = fmt.Sprintf("%d listening", t.listeners)
				}
				settingLabel(c, "Room "+t.code, listeners).Grow(1)
				if m3.Button(c, m3.ButtonSpec{Label: "Copy code", Icon: m3.IconCopy, Kind: m3.Tonal, Key: "together-copy"}).Clicked() {
					c.WriteClipboard(t.code)
					c.Toast("Room code copied")
				}
				if m3.Button(c, m3.ButtonSpec{Label: "End room", Kind: m3.Outlined, Key: "together-end"}).Clicked() {
					a.leaveRoom()
				}
			})
		case t.conn != nil:
			ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
				settingLabel(c, "Listening in room "+t.code, "Meiro plays what the host plays.").Grow(1)
				if m3.Button(c, m3.ButtonSpec{Label: "Leave", Kind: m3.Outlined, Key: "together-leave"}).Clicked() {
					a.leaveRoom()
				}
			})
		case t.joining.busy():
			ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
				settingLabel(c, "Connecting", "").Grow(1)
				m3.LoadingIndicator(c, 40, false)
				if m3.Button(c, m3.ButtonSpec{Label: "Cancel", Kind: m3.Outlined, Key: "together-cancel"}).Clicked() {
					a.leaveRoom()
				}
			})
		default:
			a.togetherForm(c)
		}
		if t.err != "" {
			m3.Text(c, m3.BodyMedium, t.err).TextColor(sc.Error).MaxLines(3)
		}
	})
}

func (a *app) togetherForm(c *ui.Context) {
	t := &a.together
	sc := m3.Of(c).Scheme
	field := func(key string, value *string, label, placeholder string) ui.Element {
		return ui.TextInputBase(c.Key(key), value).Height(48).MinWidth(0).Padding(12).Radius(m3.Medium).
			Background(sc.SurfaceContainerHigh).TextColor(sc.OnSurface).FontSize(16).Label(label).Placeholder(placeholder)
	}
	ui.Column(c).Gap(8).Children(func() {
		settingLabel(c, "Server", "")
		if field("together-server", &t.serverText, "Server address", settings.DefaultTogetherServer).Grow(1).Submitted() {
			a.saveTogetherServer()
		}
	})
	ui.Row(c).Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
		if m3.Button(c, m3.ButtonSpec{Label: "Create room", Kind: m3.Filled, Key: "together-create"}).Clicked() {
			a.createRoom()
		}
		code := field("together-code", &t.codeText, "Room code", "Room code").Width(160).Shrink(0)
		join := m3.Button(c, m3.ButtonSpec{Label: "Join", Kind: m3.Tonal, Key: "together-join", Disabled: strings.TrimSpace(t.codeText) == ""}).Clicked()
		if join || code.Submitted() {
			a.joinRoom()
		}
	})
}
