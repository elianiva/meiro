package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elianiva/meiro/internal/audio"
	"github.com/elianiva/meiro/internal/settings"
	"github.com/elianiva/meiro/internal/tear"
	"github.com/elianiva/meiro/player"
	"github.com/elianiva/meiro/youtube"
)

// simulation runs the whole app on one schedule. Time is that of a synctest
// bubble. A background goroutine stops where it starts, where it waits for the
// network and where a timer wakes it, and what it posts to the main thread
// waits there. One of them goes on at a time, and the caller picks which.
type simulation struct {
	t *tear.T
	*process
	began time.Time
	log   []string

	// What YouTube Music and the network do.
	offline bool
	replies int

	over bool // the trial takes no more actions

	// wanted says that the user asked for sound and did not pause it.
	wanted bool
	wrong  string // the song heard in the last tick while another was shown
	past   []moment

	heard map[string]int // bytes of each song that the speakers took in the last tick

	// The goroutines of the app write here, and settle hands it on.
	mu      sync.Mutex
	arrived []*stop
	left    []*stop // no longer waiting: the deadline came first
	queued  []func()
	sounded map[string]int
}

// process is one run of Meiro, from its start until it is killed.
type process struct {
	*app
	dir     string
	dead    bool
	stops   []*stop
	posted  []func()
	sources []*source
}

// stop is a place where a goroutine waits for the simulation.
type stop struct {
	name    string
	network bool // it waits for a reply, which can take any time
	lost    bool // the reply never comes
	resume  chan error
}

// moment is what played at a time.
type moment struct {
	at       time.Time
	song     string
	position time.Duration
}

const (
	// A tick is a little longer than the app's own poll, so that the simulation
	// never acts at the same instant as a timer of the app.
	simTick = pollInterval + time.Microsecond
	// simSaved is how long a change can take to reach the disk: a wait for
	// persistPlayback, and one write that is under way before its own.
	simSaved = persistInterval + 2*2*time.Second + time.Second
)

var errKilled = errors.New("killed")

func (s *simulation) note(format string, args ...any) {
	s.log = append(s.log, fmt.Sprintf("%8.3fs ", time.Since(s.began).Seconds())+fmt.Sprintf(format, args...))
}

// wait parks a goroutine of p until the simulation resumes it.
func (s *simulation) wait(ctx context.Context, p *process, name string, network bool) error {
	here := &stop{name: name, network: network, resume: make(chan error, 1)}
	s.mu.Lock()
	dead := p.dead
	if !dead {
		s.arrived = append(s.arrived, here)
	}
	s.mu.Unlock()
	if dead {
		runtime.Goexit()
	}
	var err error
	select {
	case err = <-here.resume:
	case <-ctx.Done():
		s.mu.Lock()
		gone := func(other *stop) bool { return other == here }
		s.arrived, s.left = slices.DeleteFunc(s.arrived, gone), append(s.left, here)
		s.mu.Unlock()
		// The goroutine goes on when the simulation says so, like any other.
		_ = s.wait(context.WithoutCancel(ctx), p, name+" gives up", false)
		return ctx.Err()
	}
	if errors.Is(err, errKilled) {
		runtime.Goexit()
	}
	return err
}

// settle returns once every goroutine waits for the simulation or a timer. It
// takes a nanosecond, because on a real clock no two steps happen at one time.
func (s *simulation) settle() {
	time.Sleep(time.Nanosecond)
	synctest.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	// Goroutines that stop at the same instant do so in any order.
	slices.SortStableFunc(s.arrived, func(a, b *stop) int { return cmp.Compare(a.name, b.name) })
	s.stops = slices.DeleteFunc(s.stops, func(at *stop) bool { return slices.Contains(s.left, at) })
	s.stops = append(s.stops, s.arrived...)
	s.posted = append(s.posted, s.queued...)
	s.left, s.queued = nil, nil
	for _, at := range s.arrived {
		s.note("   waits: %s", at.name)
	}
	s.arrived = nil
}

func (s *simulation) resume(at *stop, err error) {
	s.note("%s: %v", at.name, err)
	s.stops = slices.DeleteFunc(s.stops, func(other *stop) bool { return other == at })
	at.resume <- err
	s.settle()
}

func (s *simulation) runPosted() {
	fn := s.posted[0]
	s.posted = s.posted[1:]
	fn()
	s.settle()
}

// reply answers a request as the network is now.
func (s *simulation) reply(at *stop) {
	if s.offline {
		s.resume(at, errors.New("network is unreachable"))
		return
	}
	s.resume(at, nil)
}

// runReady runs what needs only the processor.
func (s *simulation) runReady(serve bool) {
	for n := 0; ; n++ {
		must(s.t, n < 1000, "Meiro never comes to rest: %s", s)
		ready := slices.IndexFunc(s.stops, func(at *stop) bool { return !at.network || serve && !at.lost })
		switch {
		case len(s.posted) > 0:
			s.runPosted()
		case ready >= 0 && s.stops[ready].network:
			s.reply(s.stops[ready])
		case ready >= 0:
			s.resume(s.stops[ready], nil)
		default:
			return
		}
	}
}

// pass lets time go by. Requests get their replies when serve is set.
func (s *simulation) pass(d time.Duration, serve bool) {
	for end := time.Now().Add(d); time.Now().Before(end); {
		s.runReady(serve)
		before := s.current.Peek().VideoID
		s.hear()
		time.Sleep(simTick)
		s.settle()
		s.runReady(serve)
		s.hear()
		s.checkSound(before)
		s.past = append(s.past, moment{time.Now(), s.current.Peek().VideoID, s.playbackPosition()})
	}
}

// hear takes what sounded since the last call.
func (s *simulation) hear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heard, s.sounded = s.sounded, map[string]int{}
}

// checkSound fails once a song sounds for two ticks while another is shown.
func (s *simulation) checkSound(before string) {
	wrong := ""
	for _, id := range slices.Sorted(maps.Keys(s.heard)) {
		s.note("heard %d bytes of %s at %v", s.heard[id], id, s.player.Position().Round(time.Millisecond))
		if id != before && id != s.current.Peek().VideoID {
			wrong = id
		}
	}
	must(s.t, wrong == "" || wrong != s.wrong, "%s sounds while Meiro shows %s: %s", wrong, s.current.Peek().VideoID, s)
	s.wrong = wrong
}

// open starts Meiro on what the disk holds.
func (s *simulation) open(dir string) {
	p := &process{app: newTestApp(s.t), dir: dir}
	a := p.app
	s.process, s.wanted, s.wrong = p, false, ""
	a.run = func(work func()) {
		name := caller()
		go func() {
			_ = s.wait(context.Background(), p, name, false)
			work()
		}()
	}
	a.post = func(fn func()) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !p.dead {
			s.queued = append(s.queued, fn)
		}
	}
	a.sleep = func(ctx context.Context, d time.Duration) error {
		if err := sleep(ctx, d); err != nil {
			return err
		}
		return s.wait(ctx, p, "timer", false)
	}
	a.account.public = youtube.NewClient(youtube.Options{HTTPClient: &http.Client{Transport: roundTrips(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		if err := s.wait(r.Context(), p, "reply "+path.Base(r.URL.Path), true); err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(s.answer(r, string(body)))), Request: r}, nil
	})}})
	a.streams = audio.NewURLs(func(ctx context.Context, id string) (string, time.Duration, error) {
		err := s.wait(ctx, p, "stream of "+id, true)
		return "https://stream.test/" + id, songLength(id), err
	})
	a.player = player.New(player.WithDecoder(func(url string, at time.Duration, speed float64, stderr io.Writer) (player.Decoder, error) {
		return s.decode(p, path.Base(url), at, speed, stderr), nil
	}))
	a.saver.Path = filepath.Join(dir, "settings.json")
	a.settings = settings.Load(a.saver.Path)
	a.restorePlayback(filepath.Join(dir, "playback.json"))
	a.startTicker()
	time.Sleep(300 * time.Nanosecond) // keeps the two timers apart
	a.every(persistInterval, func() { a.update(a.persistPlayback) })
	s.settle()
	s.past = []moment{{time.Now(), a.current.Peek().VideoID, a.playbackPosition()}}
}

// kill ends the process as the system does, at any point of its work. Its disk
// stays as it was: what the old goroutines still write goes to a folder that
// nobody reads again.
func (s *simulation) kill() {
	p := s.process
	s.mu.Lock()
	p.dead = true
	stops := slices.Concat(p.stops, s.arrived)
	p.stops, p.posted, s.arrived, s.left, s.queued = nil, nil, nil, nil, nil
	s.mu.Unlock()
	for _, at := range stops {
		at.resume <- errKilled
	}
	p.stopTicking()
	p.player.Stop()
	synctest.Wait()
}

func (s *simulation) killAndOpen() {
	killed, past, old, folder := time.Now(), s.past, s.process, filepath.Join(s.t.TempDir(), "data")
	if _, err := os.Stat(old.dir); err == nil {
		must(s.t, os.CopyFS(folder, os.DirFS(old.dir)) == nil, "copying the disk")
	}
	s.kill()
	s.open(folder)
	s.checkRestored(killed, past)
}

// checkRestored fails when Meiro opens with a song that did not play lately.
func (s *simulation) checkRestored(killed time.Time, past []moment) {
	got, since := s.current.Peek().VideoID, killed.Add(-simSaved)
	var lately []string
	for i, m := range past {
		if i+1 == len(past) || past[i+1].at.After(since) {
			lately = append(lately, m.song)
		}
	}
	lately = slices.Compact(lately)
	must(s.t, slices.Contains(lately, got), "Meiro opened with %q, and %q played in the last %v: %s", got, lately, simSaved, s)
}

// answer is what YouTube Music says: an Up next without end, two songs a page.
func (s *simulation) answer(r *http.Request, body string) string {
	if path.Base(r.URL.Path) != "next" {
		return `{}`
	}
	s.replies++
	song := func(n int) string {
		id := fmt.Sprintf("mix-%d-%d", s.replies, n)
		return fmt.Sprintf(`{"playlistPanelVideoRenderer":{"videoId":%q,"title":{"runs":[{"text":%q}]},"lengthText":{"runs":[{"text":%q}]}}}`, id, id, clock(songLength(id)))
	}
	panel := fmt.Sprintf(`{"playlistId":"RD","contents":[%s,%s],"continuations":[{"nextRadioContinuationData":{"continuation":"page %d"}}]}`, song(1), song(2), s.replies)
	if strings.Contains(body+r.URL.RawQuery, "continuation") {
		return `{"continuationContents":{"playlistPanelContinuation":` + panel + `}}`
	}
	return `{"contents":{"playlistPanelRenderer":` + panel + `}}`
}

// songLength is 25 to 64 seconds, on both sides of preloadLead and of the
// length from which a play counts.
func songLength(id string) time.Duration {
	n := 0
	for _, c := range []byte(id) {
		n = n*7 + int(c)
	}
	return time.Duration(25+n%40) * time.Second
}

// caller names the function that asked for background work.
func caller() string {
	pcs := make([]uintptr, 16)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	for {
		f, more := frames.Next()
		_, name, _ := strings.Cut(path.Base(f.Function), ".")
		if !strings.HasPrefix(name, "startTask") && !strings.HasPrefix(name, "spawn") || !more {
			return strings.TrimPrefix(name, "(*app).")
		}
	}
}

// source is the sound of one song as ffmpeg gives it.
type source struct {
	s      *simulation
	id     string
	left   int
	stderr io.Writer

	mu     sync.Mutex
	broken bool
	over   error
	exited chan struct{}
}

func (s *simulation) decode(p *process, id string, at time.Duration, speed float64, stderr io.Writer) *source {
	const second = 48000 * 2 * 2 // as the player asks ffmpeg for it
	left := int(max(songLength(id)-at, 0).Seconds()/speed*second) &^ 3
	d := &source{s: s, id: id, left: left, stderr: stderr, exited: make(chan struct{}), broken: s.offline}
	s.mu.Lock()
	defer s.mu.Unlock()
	p.sources = append(p.sources, d)
	return d
}

// exit ends the process once. The caller holds mu.
func (d *source) exit(err error) {
	select {
	case <-d.exited:
	default:
		d.over = err
		close(d.exited)
	}
}

func (d *source) Read(b []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	select {
	case <-d.exited:
		return 0, io.EOF
	default:
	}
	switch {
	case d.broken:
		_, _ = io.WriteString(d.stderr, "Connection reset by peer")
		d.exit(errors.New("exit status 1"))
		return 0, io.EOF
	case d.left == 0:
		d.exit(nil)
		return 0, io.EOF
	}
	n := min(len(b), d.left)
	clear(b[:n])
	d.left -= n
	d.s.mu.Lock()
	d.s.sounded[d.id] += n
	d.s.mu.Unlock()
	return n, nil
}

func (d *source) Close() error { return nil }
func (d *source) Wait() error  { <-d.exited; return d.over }
func (d *source) Kill()        { d.mu.Lock(); d.exit(errors.New("killed")); d.mu.Unlock() }
func (d *source) fail()        { d.mu.Lock(); d.broken = true; d.mu.Unlock() }

func (s *simulation) breakStreams() {
	for _, d := range s.sources {
		d.fail()
	}
}

func (s *simulation) String() string {
	var waits []string
	for _, at := range s.stops {
		waits = append(waits, at.name)
	}
	return fmt.Sprintf("queue %v at %d, current %q at %v, playing %v, error %q, Up next %q, offline %v, %d posted, waiting for %v\n%s",
		ids(s.queue.items()), s.queue.index(), s.current.Peek().VideoID, s.player.Position().Round(time.Millisecond), s.player.Playing(), s.rawPlayErr, s.upNext.err.Peek(), s.offline, len(s.posted), waits,
		strings.Join(s.log[max(len(s.log)-40, 0):], "\n"))
}

// actions are what can happen now: to the user, the network, the clock and
// each goroutine that waits.
func (s *simulation) actions() []tear.Action {
	if s.over {
		return nil
	}
	var out []tear.Action
	add := func(weight int, name string, do func()) {
		out = append(out, tear.Action{Name: name, Weight: weight, Do: func() { s.note("== %s", name); do(); s.settle() }})
	}
	click := func(weight int, name string, wanted bool, do func()) {
		add(weight, name, func() { s.on(do)(); s.wanted = wanted })
	}
	// First, so that a shrunk failure ends right after the steps it needs.
	add(1, "end", func() { s.over = true })
	songs := tracks("a", "b", "c", "d")
	for i := range songs {
		songs[i].Duration = clock(songLength(songs[i].VideoID))
	}
	for _, i := range []int{0, 2} {
		click(2, "play "+songs[i].VideoID, true, func() { s.playFrom(songs[i], songs, i, youtube.UpNextOptions{}, "") })
	}
	if s.queue.len() > 0 {
		click(2, "next", true, s.advance)
		back := s.queue.index() == 0 && !s.upNext.waiting || s.player.Position() > 3*time.Second // in the same song
		click(1, "previous", s.wanted || !back, s.previous)
		click(1, "shuffle", s.wanted, func() { s.setShuffle(!s.shuffle.Peek()) })
		click(1, "add to queue", s.wanted, func() { s.enqueue(songs[1], true) })
		click(1, "clear", s.wanted, s.clearUpcoming)
		add(2, "play or pause", func() {
			loading := s.starting()
			s.on(s.togglePlay)()
			s.wanted = loading && s.wanted || !loading && !s.player.Paused()
		})
		if s.player.Active() && s.total.Peek() > 0 {
			click(1, "seek to the end", s.wanted, func() { s.seek(s.total.Peek() - 4*time.Second) })
		}
	}
	if len(s.posted) > 0 {
		add(6, "main thread", s.runPosted)
	}
	for _, at := range s.stops {
		switch {
		case at.lost:
		case at.network:
			add(2, "answer "+at.name, func() { s.reply(at) })
			add(1, "drop "+at.name, func() { s.resume(at, errors.New("connection reset by peer")) })
			add(1, "lose "+at.name, func() { at.lost = true })
		default:
			add(3, "run "+at.name, func() { s.resume(at, nil) })
		}
	}
	add(2, "a tick passes, no replies", func() { s.pass(simTick, false) })
	add(1, "a minute passes, no replies", func() { s.pass(time.Minute, false) })
	add(4, "2s pass", func() { s.pass(2*time.Second, true) })
	add(3, "20s pass", func() { s.pass(20*time.Second, true) })
	add(1, "streams break", s.breakStreams)
	if s.offline {
		add(3, "online", func() { s.offline = false })
	} else {
		add(1, "offline", func() { s.offline = true; s.breakStreams() })
	}
	add(1, "kill and open", s.killAndOpen)
	return out
}

func newSimulation(t *tear.T, seed uint64) *simulation {
	before := dice
	dice = rand.New(rand.NewPCG(seed, 0))
	t.Cleanup(func() { dice = before })
	s := &simulation{t: t, began: time.Now(), sounded: map[string]int{}}
	s.open(filepath.Join(t.TempDir(), "data"))
	t.Cleanup(func() {
		s.kill()
		// The clock stops with the trial, so what has a deadline must reach it.
		time.Sleep(2 * audio.ResolveTimeout)
	})
	return s
}

func (s *simulation) check() {
	must(s.t, s.queue.len() == 0 || s.queue.current().VideoID == s.current.Peek().VideoID, "the queue is at another song than the player: %s", s)
}

// checkRecovers ends the faults. Within three minutes Meiro plays, or shows
// why it does not. Then the Play button brings sound.
func (s *simulation) checkRecovers() {
	s.offline = false
	s.note("== the faults end")
	s.pass(3*time.Minute, true)
	if s.current.Peek().VideoID == "" {
		return
	}
	sounds := func() bool { s.pass(time.Second, true); return len(s.heard) > 0 }
	if sounds() {
		return
	}
	must(s.t, !s.wanted || s.playErr.Peek() != "" || s.upNext.err.Peek() != "", "silence without a reason: %s", s)
	s.on(s.togglePlay)()
	s.settle()
	s.pass(10*time.Second, true)
	must(s.t, sounds(), "the Play button brings no sound: %s", s)
}

// warmUp does the work that a process does once, which a bubble cannot hold.
func warmUp(t *testing.T) {
	p := player.New(player.WithFFmpeg(filepath.Join(t.TempDir(), "none")))
	_ = p.Play("none")
	newTestApp(t)
}

// Whatever the user, the network and the scheduler do, and wherever a crash
// hits, Meiro shows the song that sounds, opens with the song that played, and
// plays again once the faults end.
func TestSimulationRecoversFromFaults(t *testing.T) {
	warmUp(t)
	tear.Check(t, func(t *tear.T) {
		seed := tear.IntRange(0, 1000).Draw(t, "shuffle seed")
		t.Bubble(func() {
			s := newSimulation(t, uint64(seed))
			t.Model(40, s.actions, s.check)
			s.checkRecovers()
		})
	})
}

// The same choices give the same run, or a replay would not show the failure.
func TestSimulationRepeats(t *testing.T) {
	warmUp(t)
	tear.Check(t, func(t *tear.T) {
		picks := tear.SliceOfN(tear.IntRange(0, 9999), 40, 40).Draw(t, "picks")
		run := func() (log []string) {
			t.Bubble(func() {
				s := newSimulation(t, 1)
				for _, pick := range picks {
					s.over = false
					var all []tear.Action
					for _, a := range s.actions() {
						all = append(all, slices.Repeat([]tear.Action{a}, a.Weight)...)
					}
					all[pick%len(all)].Do()
				}
				log = s.log
			})
			return log
		}
		first, again := run(), run()
		for i := range min(len(first), len(again)) {
			must(t, first[i] == again[i], "step %d of the log was %q, then %q, after\n%s", i, first[i], again[i], strings.Join(first[max(i-15, 0):i], "\n"))
		}
		must(t, len(first) == len(again), "the log had %d steps, then %d", len(first), len(again))
	})
}
