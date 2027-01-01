package playerjs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

// fakeYouTube serves the iframe API, which names the current player, and the
// TV player, which carries the signature timestamp.
type fakeYouTube struct {
	mu        sync.Mutex
	hash      string
	broken    bool
	hold      chan struct{} // when set, the iframe API answers once it closes
	checks    atomic.Int32
	downloads atomic.Int32
}

func (f *fakeYouTube) set(hash string, broken bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hash, f.broken = hash, broken
}

func (f *fakeYouTube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	hash, broken, hold := f.hash, f.broken, f.hold
	f.mu.Unlock()
	switch {
	case r.URL.Path == "/iframe_api":
		f.checks.Add(1)
		if hold != nil {
			<-hold
		}
		_, _ = w.Write([]byte(`var scriptUrl = 'https:\/\/www.youtube.com\/s\/player\/` + hash + `\/www-widgetapi.vflset\/www-widgetapi.js';`))
	case strings.HasPrefix(r.URL.Path, "/s/player/"+hash+"/") && strings.HasSuffix(r.URL.Path, playerPath) && !broken:
		f.downloads.Add(1)
		_, _ = w.Write([]byte(`var config={signatureTimestamp:20795};`))
	default:
		http.Error(w, "unavailable", http.StatusInternalServerError)
	}
}

// addRuntime puts a stand-in JavaScript runtime on PATH. It checks that it was
// given the player, then answers with a rewrite whose n reverses its input and
// whose sig upper-cases it. Each run adds a line to the returned file.
func addRuntime(t testing.TB, names ...string) string {
	t.Helper()
	return addRuntimeFor(t, `_result.n = n => n.split("").reverse().join(""); _result.sig = s => { if (s === "bad") throw "no solutions"; return s.toUpperCase(); };`, names...)
}

// addRuntimeFor is addRuntime with another rewrite, which has no single quotes.
func addRuntimeFor(t testing.TB, rewrite string, names ...string) string {
	t.Helper()
	answer, err := json.Marshal(map[string]any{"type": "result", "responses": []any{}, "preprocessed_player": rewrite})
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in runtime is a shell script")
	}
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	script := `#!/bin/sh
case "$1" in --version) echo v24.1.0; exit 0;; esac
echo run >> '` + runs + `'
if [ "$(grep -c 'signatureTimestamp:20795' "$2")" = 0 ]; then echo '{"type":"error","error":"no player"}'; exit 0; fi
printf '%s\n' '` + string(answer) + `'
`
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return runs
}

func countRuns(t tear.TB, runs string) int {
	t.Helper()
	data, err := os.ReadFile(runs)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "run")
}

// expire waits for the work behind the player and makes the next check due.
func expire(s *Solver) {
	s.mu.Lock()
	run := s.running
	s.mu.Unlock()
	if run != nil {
		<-run.done
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checked = time.Time{}
}

// challenge draws a challenge the way YouTube writes them: URL-safe base64.
var challenge = tear.StringMatching(`[A-Za-z0-9_-]{1,40}`)

func TestAPlayerIsRewrittenOncePerVersion(t *testing.T) {
	runs := addRuntime(t, "node")
	youtube := &fakeYouTube{hash: "1a2b3c4d"}
	server := httptest.NewServer(youtube)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	ctx := context.Background()

	first := New(server.URL)
	first.UseDir(dir)
	player, err := first.Player(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if player.SignatureTimestamp() != 20795 {
		t.Fatalf("signature timestamp %d, want 20795", player.SignatureTimestamp())
	}
	tear.Check(t, func(t *tear.T) {
		in := challenge.Draw(t, "challenge")
		reversed := []rune(in)
		slices.Reverse(reversed)
		n, nErr := player.N(in)
		sig, sigErr := player.Signature(in)
		if n != string(reversed) || nErr != nil || sig != strings.ToUpper(in) || sigErr != nil {
			t.Fatalf("N(%q) = %q, %v; Signature = %q, %v", in, n, nErr, sig, sigErr)
		}
	})
	if _, err := player.Signature("bad"); err == nil {
		t.Error("a challenge the player throws on returned no error")
	}

	again := New(server.URL)
	again.UseDir(dir)
	if player, err := again.Player(ctx); err != nil || player.Hash() != "1a2b3c4d" {
		t.Fatalf("a new session got player %v, %v", player, err)
	}
	if got, downloads := countRuns(t, runs), youtube.downloads.Load(); got != 1 || downloads != 1 {
		t.Errorf("two sessions rewrote the player %d times and downloaded it %d times; want once each", got, downloads)
	}

	for _, next := range []struct {
		hash   string
		broken bool
	}{{"5e6f7a8b", true}, {"5e6f7a8b", false}, {"9c0d1e2f", false}} {
		youtube.set(next.hash, next.broken)
		expire(again)
		old, err := again.Player(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if newer := again.Newer(ctx, old); next.broken && newer != nil || !next.broken && (newer == nil || newer.Hash() != next.hash) {
			t.Fatalf("after player %s, YouTube's player %s (unavailable: %t) brought %v", old.Hash(), next.hash, next.broken, newer)
		}
	}
	expire(again)
	saved := savedPlayers(dir)
	if len(saved) != keepPlayers || strings.Contains(strings.Join(saved, " "), "1a2b3c4d") {
		t.Errorf("after three players the cache holds %v; want the two newest", saved)
	}
}

func TestThePlayerAtHandPlaysWhileTheNextOneIsPrepared(t *testing.T) {
	const old, next = "1a2b3c4d", "5e6f7a8b"
	runs := addRuntime(t, "node")
	tear.Check(t, func(t *tear.T) {
		dir, err := os.MkdirTemp("", "playerjs")
		if err != nil {
			t.Fatal(err)
		}
		youtube := &fakeYouTube{hash: old}
		server := httptest.NewServer(youtube)
		hold := make(chan struct{})
		release := sync.OnceFunc(func() { close(hold) })
		defer func() { release(); server.Close(); _ = os.RemoveAll(dir) }()
		// A regression waits for the held check, so the deadline only ends a failure.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		solver := New(server.URL)
		solver.UseDir(dir)
		if err := solver.Prepare(ctx); err != nil {
			t.Fatal(err)
		}
		if tear.Bool().Draw(t, "unusable") {
			// A version between them whose rewrite does not run must not push out the old one.
			if err := save(dir, "0f0f0f0f-20795.js", "(("); err != nil {
				t.Fatal(err)
			}
		}
		if tear.Bool().Draw(t, "relaunched") {
			solver = New(server.URL)
			solver.UseDir(dir)
		}
		expire(solver)

		changed, broken := tear.Bool().Draw(t, "changed"), tear.Bool().Draw(t, "broken")
		youtube.mu.Lock()
		youtube.hold, youtube.broken = hold, broken
		if changed {
			youtube.hash = next
		}
		youtube.mu.Unlock()
		youtube.checks.Store(0)
		ran := countRuns(t, runs)

		var used *Player
		for range tear.IntRange(1, 4).Draw(t, "songs") {
			if used, err = solver.Player(ctx); err != nil || used.Hash() != old {
				t.Fatalf("during the check, got player %v, %v; want the one at hand", used, err)
			}
		}
		doubted := tear.Bool().Draw(t, "doubted")
		waited := make(chan string, 1)
		if doubted {
			solver.Doubt(old)
			go func() {
				player, err := solver.Player(ctx)
				if err != nil {
					waited <- err.Error()
					return
				}
				waited <- player.Hash()
			}()
			runtime.Gosched()
			select {
			case got := <-waited:
				t.Fatalf("a doubted player did not wait for the check: got %s", got)
			default:
			}
		}
		release()

		want, wantRuns := old, 0
		if changed && !broken {
			want, wantRuns = next, 1
		}
		got := old
		if newer := solver.Newer(ctx, used); newer != nil {
			got = newer.Hash()
		}
		if got != want {
			t.Fatalf("changed=%t broken=%t: the check brought player %s, want %s", changed, broken, got, want)
		}
		if doubted {
			if got := <-waited; got != want {
				t.Fatalf("changed=%t broken=%t: after a doubt, got player %s, want %s", changed, broken, got, want)
			}
		}
		expire(solver)
		if youtube.checks.Load() != 1 || countRuns(t, runs)-ran != wantRuns {
			t.Fatalf("made %d checks and %d rewrites; want 1 and %d", youtube.checks.Load(), countRuns(t, runs)-ran, wantRuns)
		}
		for _, hash := range []string{old, want} {
			if _, err := loadTrimmed(dir, hash); err != nil {
				t.Fatalf("player %s is no longer saved: %v", hash, err)
			}
		}
	})
}

// trimmablePlayer reverses n and upper-cases sig, but doubles a challenge that
// starts with zz, through functions only such a challenge calls. It hides their
// errors the way YouTube's code does.
const trimmablePlayer = `
(function () {
  "use strict"
  const unused = function () { "use strict"; return "NEVER CALLED".repeat(3); };
  function rare(s) { const twice = () => { return s + s; }; return twice(); }
  class Text {
    constructor(s) { this.s = s; }
    get reversed() { return this.s.split("").reverse().join(""); }
    unused() { return unused() + "ALSO NEVER CALLED"; }
    *letters() { for (const letter of this.s) { yield letter.toUpperCase(); } }
  }
  const solve = (s, usual) => {
    if (!s.startsWith("zz")) { return usual(new Text(s)); }
    try { return rare(s); } catch (e) { return "wrong"; }
  };
  _result.n = n => solve(n, text => text.reversed);
  _result.sig = sig => solve(sig, text => { return [...text.letters()].join(""); });
}).call(this);`

func TestATrimmedPlayerAnswersLikeTheWholeOne(t *testing.T) {
	runs := addRuntimeFor(t, trimmablePlayer, "node")
	server := httptest.NewServer(&fakeYouTube{hash: "1a2b3c4d"})
	t.Cleanup(server.Close)
	dir := t.TempDir()
	ctx := context.Background()
	if err := func() error { s := New(server.URL); s.UseDir(dir); return s.Prepare(ctx) }(); err != nil {
		t.Fatal(err)
	}
	trimmed, err := os.ReadFile(filepath.Join(dir, "1a2b3c4d-20795.trimmed.js"))
	if err != nil || strings.Contains(string(trimmed), "NEVER CALLED") {
		t.Fatalf("the trimmed player is %q, %v; want no function that never runs", trimmed, err)
	}
	tear.Check(t, func(t *tear.T) {
		solver := New(server.URL)
		solver.UseDir(dir)
		if tear.Bool().Draw(t, "prepared") {
			if err := solver.Prepare(ctx); err != nil {
				t.Fatal(err)
			}
		}
		player, err := solver.Player(ctx)
		if err != nil || player.SignatureTimestamp() != 20795 {
			t.Fatalf("got player %v, %v", player, err)
		}
		for _, in := range tear.SliceOfN(tear.StringMatching(`(zz)?[A-Za-z0-9_-]{1,40}`), 1, 6).Draw(t, "challenges") {
			reversed := []rune(in)
			slices.Reverse(reversed)
			wantN, wantSig := string(reversed), strings.ToUpper(in)
			if strings.HasPrefix(in, "zz") {
				wantN, wantSig = in+in, in+in
			}
			sig, sigErr := player.Signature(in)
			n, nErr := player.N(in)
			if n != wantN || nErr != nil || sig != wantSig || sigErr != nil {
				t.Fatalf("N(%q) = %q, %v, want %q; Signature = %q, %v, want %q", in, n, nErr, wantN, sig, sigErr, wantSig)
			}
		}
	})
	if got := countRuns(t, runs); got != 1 {
		t.Errorf("the player was rewritten %d times; want once", got)
	}
}

func TestQuickJSRewritesThePlayerWithoutNode(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		runs := addRuntime(t, "qjs")
		server := httptest.NewServer(&fakeYouTube{hash: "1a2b3c4d"})
		t.Cleanup(server.Close)
		player, err := New(server.URL).Player(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n, err := player.N("abc"); n != "cba" || err != nil || countRuns(t, runs) != 1 {
			t.Errorf("N = %q, %v after %d QuickJS runs; want cba after one", n, err, countRuns(t, runs))
		}
	})
}

func TestNoRuntimeIsReported(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		t.Setenv("PATH", t.TempDir())
		server := httptest.NewServer(&fakeYouTube{hash: "1a2b3c4d"})
		t.Cleanup(server.Close)
		if _, err := New(server.URL).Player(context.Background()); err == nil || !strings.Contains(err.Error(), ErrNoRuntime.Error()) {
			t.Errorf("without Node.js or QuickJS, Player returned %v; want %v", err, ErrNoRuntime)
		}
	})
}
