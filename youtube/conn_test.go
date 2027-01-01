package youtube

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

// wire is one end of a connection in memory. What it is given arrives delay
// later. Once cut, nothing does, as on a network that forgot the connection.
type wire struct {
	net.Conn
	delay time.Duration
	sent  chan parcel
	gone  chan struct{} // closed when the test is over
}

type parcel struct {
	data []byte
	due  time.Time
}

func newWire(end net.Conn, delay time.Duration, cut *atomic.Bool) wire {
	w := wire{end, delay, make(chan parcel, 1<<10), make(chan struct{})}
	go func() {
		for {
			select {
			case p := <-w.sent:
				time.Sleep(time.Until(p.due))
				if !cut.Load() {
					_, _ = w.Conn.Write(p.data)
				}
			case <-w.gone:
				return
			}
		}
	}()
	return w
}

func (w wire) Write(p []byte) (int, error) {
	w.sent <- parcel{bytes.Clone(p), time.Now().Add(w.delay)}
	return len(p), nil
}

type listener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *listener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *listener) Addr() net.Addr { return &net.TCPAddr{} }

// A connection that dies without a word costs a read less than patience, and
// one that still answers, however late, stays open. The clock is synctest's.
func TestReadsOutliveADeadConnectionAndKeepASlowOne(t *testing.T) {
	tear.Check(t, func(rt *tear.T) {
		idle := time.Duration(tear.IntRange(0, 80_000).Draw(rt, "idleMS")) * time.Millisecond
		delay := time.Duration(tear.IntRange(0, 4_000).Draw(rt, "delayMS")) * time.Millisecond
		dies := tear.Bool().Draw(rt, "dies")
		var dials int
		var took time.Duration
		var failure error
		synctest.Test(t, func(*testing.T) {
			var h2 http.Protocols
			h2.SetUnencryptedHTTP2(true)
			l := &listener{conns: make(chan net.Conn, 8), closed: make(chan struct{})}
			server := &http.Server{Protocols: &h2, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "answer") })}
			go func() { _ = server.Serve(l) }()
			var ends []wire
			cuts := []*atomic.Bool{new(atomic.Bool)}
			transport := Transport.Clone()
			transport.Protocols = &h2
			transport.DialContext = func(context.Context, string, string) (net.Conn, error) {
				near, far := net.Pipe()
				cut := cuts[len(cuts)-1]
				cuts = append(cuts, new(atomic.Bool))
				toServer, toClient := newWire(near, delay, cut), newWire(far, delay, cut)
				ends = append(ends, toServer, toClient)
				dials++
				l.conns <- toClient
				return toServer, nil
			}
			client := &http.Client{Transport: transport}
			ask := func() error {
				req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://music.test/", strings.NewReader("question"))
				if err != nil {
					return err
				}
				resp, err := DoRead(client, req, 64)
				if err == nil {
					_ = resp.Body.Close()
				}
				return err
			}
			if failure = ask(); failure == nil {
				time.Sleep(idle)
				cuts[0].Store(dies)
				started := time.Now()
				failure = ask()
				took = time.Since(started)
			}
			for _, end := range ends {
				_ = end.Close()
			}
			_ = server.Close()
			time.Sleep(time.Minute) // both sides notice
			for _, end := range ends {
				close(end.gone)
			}
		})
		if failure != nil {
			rt.Fatalf("the read failed: %v", failure)
		}
		if dies && took >= patience {
			rt.Fatalf("the read took %v on a dead connection", took)
		}
		if !dies && dials != 1 {
			rt.Fatalf("a connection that answers after %v was dropped: %d dials", 2*delay, dials)
		}
	})
}

// A read goes out once more only after its connection broke, with the same
// body, and never a third time.
func TestReadAsksOnceMoreOnlyAfterABreak(t *testing.T) {
	const unreachable, beforeAnswer, inAnswer, fine = "unreachable", "before the answer", "in the answer", "fine"
	tear.Check(t, func(t *tear.T) {
		fates := tear.SliceOfN(tear.SampledFrom([]string{unreachable, beforeAnswer, inAnswer, fine}), 3, 3).Draw(t, "fates")
		question := tear.StringMatching(`[a-z]{0,40}`).Draw(t, "question")
		dials := 0
		asked := make(chan string, len(fates))
		transport := &http.Transport{DisableKeepAlives: true, DialContext: func(context.Context, string, string) (net.Conn, error) {
			fate := fates[dials]
			dials++
			if fate == unreachable {
				return nil, errors.New("no route")
			}
			near, far := net.Pipe()
			l := &listener{conns: make(chan net.Conn, 1), closed: make(chan struct{})}
			l.conns <- far
			go func() {
				_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					defer func() { _ = l.Close() }()
					body, _ := io.ReadAll(r.Body)
					asked <- string(body)
					w.Header().Set("Content-Length", "6")
					switch fate {
					case beforeAnswer:
						panic(http.ErrAbortHandler)
					case inAnswer:
						_, _ = io.WriteString(w, "ans")
						_ = http.NewResponseController(w).Flush()
						panic(http.ErrAbortHandler)
					}
					_, _ = io.WriteString(w, "answer")
				}))
			}()
			return near, nil
		}}
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://music.test/", strings.NewReader(question))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := DoRead(&http.Client{Transport: transport}, req, 64)
		last := fates[0]
		wantDials := 1
		if last == beforeAnswer || last == inAnswer {
			last, wantDials = fates[1], 2
		}
		if dials != wantDials || (err == nil) != (last == fine) {
			t.Fatalf("fates %v: %d connections and error %v, want %d", fates, dials, err, wantDials)
		}
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if string(body) != "answer" {
				t.Fatalf("fates %v: read %q", fates, body)
			}
		}
		for range len(asked) {
			if got := <-asked; got != question {
				t.Fatalf("asked %q, want %q", got, question)
			}
		}
	})
}

// When the connection breaks after a request went out, a read goes out once
// more and a request that changes the account never does: YouTube may have
// acted on it already.
func TestOnlyReadsGoOutAgainAfterABrokenConnection(t *testing.T) {
	type call struct {
		name  string
		write string // the path of the request that changes something
		run   func(context.Context, *Client) error
	}
	calls := []call{
		{name: "home", run: func(ctx context.Context, c *Client) error { _, err := c.GetHomeFeed(ctx); return err }},
		{name: "search suggestions", run: func(ctx context.Context, c *Client) error { _, err := c.GetSearchSuggestions(ctx, "x"); return err }},
		{name: "loudness", run: func(ctx context.Context, c *Client) error { _, err := c.Loudness(ctx, "vid"); return err }},
		{name: "subscribe", write: "/youtubei/v1/subscription/subscribe", run: func(ctx context.Context, c *Client) error { return c.Subscribe(ctx, "UCx") }},
		{name: "create playlist", write: "/youtubei/v1/playlist/create", run: func(ctx context.Context, c *Client) error { _, err := c.CreatePlaylist(ctx, "x"); return err }},
		{name: "add to playlist", write: "/youtubei/v1/browse/edit_playlist", run: func(ctx context.Context, c *Client) error { _, err := c.AddToPlaylist(ctx, "PLx", "vid"); return err }},
		{name: "delete playlist", write: "/youtubei/v1/playlist/delete", run: func(ctx context.Context, c *Client) error { return c.DeletePlaylist(ctx, "PLx") }},
		{name: "rate", write: "/youtubei/v1/like/like", run: func(ctx context.Context, c *Client) error { return c.RateTrack(ctx, "vid", Liked) }},
		{name: "report a play", write: "/api/stats/playback", run: func(ctx context.Context, c *Client) error { return c.ReportPlayback(ctx, "vid") }},
	}
	tear.Check(t, func(t *tear.T) {
		c := tear.SampledFrom(calls).Draw(t, "call")
		breaks := tear.IntRange(1, 3).Draw(t, "breaks") // of each path
		auth, err := NewCookieAuth("SID=s; SAPISID=abc/def", CookieOptions{})
		if err != nil {
			t.Fatal(err)
		}
		asked := make(map[string]int)
		client := NewClient(Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if trace := httptrace.ContextClientTrace(r.Context()); trace != nil {
				trace.GotConn(httptrace.GotConnInfo{})
			}
			asked[r.URL.Path]++
			// A play is reported only after its player request got through.
			if asked[r.URL.Path] <= breaks && (c.name != "report a play" || r.URL.Path == c.write) {
				return nil, errors.New("connection lost")
			}
			body := `{"playabilityStatus":{"status":"OK"},"playbackTracking":{"videostatsPlaybackUrl":{"baseUrl":"https://s.youtube.com/api/stats/playback"}},"playerConfig":{"audioConfig":{"loudnessDb":1}}}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		err = c.run(context.Background(), client)
		if c.write != "" {
			if asked[c.write] != 1 || err == nil {
				t.Fatalf("%s: sent %v, error %v; want the write once and its failure told", c.name, asked, err)
			}
			return
		}
		for path, n := range asked {
			if n != 2 {
				t.Fatalf("%s: asked %s %d times, want 2", c.name, path, n)
			}
		}
		if (err == nil) != (breaks == 1) || len(asked) == 0 {
			t.Fatalf("%s after %d breaks: error %v", c.name, breaks, err)
		}
		if err != nil && !errors.Is(err, ErrUnreachable) {
			t.Fatalf("%s: %v is not ErrUnreachable", c.name, err)
		}
	})
}
