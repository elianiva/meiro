// Package playerjs solves the signature and n challenges in YouTube's stream
// URLs without yt-dlp. yt-dlp's challenge solver (yt-dlp/ejs) rewrites each new
// player once in Node.js or QuickJS, which takes seconds; the rewrite is kept
// on disk by player hash and then runs in goja, where a challenge takes about a
// millisecond. Of the player's 15,000 functions about 200 ever run, so goja gets
// a trimmed copy; see trim.
package playerjs

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"

	"github.com/elianiva/meiro/internal/fsutil"
	"github.com/elianiva/meiro/internal/proc"
	"github.com/elianiva/meiro/youtube"
)

// The solver scripts come from the yt-dlp-ejs release that yt-dlp 2026.12.12
// ships (0.9.0). Update them together with yt-dlp.
var (
	//go:embed ejs/lib.min.js
	libScript string
	//go:embed ejs/core.min.js
	coreScript string
)

const (
	playerPath     = "tv-player-ias.vflset/tv-player-ias.js"
	hashCheckEvery = 55 * time.Minute // so every second half-hourly Prepare checks
	checkTimeout   = 15 * time.Second
	refreshTimeout = 90 * time.Second
	keepPlayers    = 2
	maxPlayerBytes = 16 << 20
	solveTimeout   = 5 * time.Second
	compileTimeout = 30 * time.Second
)

// Origin is where the player and the iframe API live.
const Origin = "https://www.youtube.com"

var ErrNoRuntime = errors.New("solving YouTube's challenges needs Node.js or QuickJS")

var (
	playerHashPattern = regexp.MustCompile(`player\\?/([0-9a-fA-F]{8})\\?/`)
	stsPattern        = regexp.MustCompile(`(?:signatureTimestamp|sts)\s*:\s*([0-9]{5})`)
	savedPattern      = regexp.MustCompile(`^([0-9a-f]{8})-([0-9]{5})\.js$`)
)

// Solver keeps a compiled player at hand and brings in a new version behind it.
type Solver struct {
	http   *http.Client
	origin string

	mu      sync.Mutex
	dir     string
	player  *Player // the last one that worked, not always the current version
	hash    string  // the version YouTube named at checked
	checked time.Time
	doubted string // the hash of a player whose stream broke off
	running *refresh
}

// refresh is one run of the work behind the current player.
type refresh struct {
	ready  chan struct{} // closes when Solver.player is as new as this run gets it
	done   chan struct{} // closes after the trimming too
	err    error         // set before ready closes
	waited bool          // a track waits for ready; guarded by Solver.mu
}

// New returns a solver that reads players from origin, which is Origin outside tests.
func New(origin string) *Solver {
	return &Solver{http: &http.Client{Transport: youtube.Transport}, origin: origin, turn: make(chan struct{}, 1)}
}

// UseDir keeps rewritten players in dir, so a new session skips the rewrite.
func (s *Solver) UseDir(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dir = dir
}

// Prepare rewrites, compiles and trims the current player as far as earlier
// sessions have not, so tracks get it without waiting.
func (s *Solver) Prepare(ctx context.Context) error {
	s.mu.Lock()
	if s.dir == "" {
		s.mu.Unlock()
		return errors.New("playerjs: no directory to prepare the player in")
	}
	_, run := s.atHand(ctx)
	s.mu.Unlock()
	if run == nil {
		return nil
	}
	select {
	case <-run.done:
		return run.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Player returns the player at hand without waiting for the network. When it
// may be out of date, a refresh starts behind it, since YouTube accepts the
// previous player for a while; see Newer for when it does not. Only without a
// usable player does Player wait for that refresh.
func (s *Solver) Player(ctx context.Context) (*Player, error) {
	s.mu.Lock()
	player, run := s.atHand(ctx)
	wait := run != nil && (player == nil || player.hash == s.doubted)
	if wait {
		run.waited = true
	}
	s.mu.Unlock()
	if !wait {
		return player, nil
	}
	select {
	case <-run.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.player == nil {
		return nil, run.err
	}
	return s.player, nil
}

// Newer returns the player that replaces old after a request with old failed,
// or nil when there is none. It waits for a refresh that is running, but starts
// none, so a track pays for at most one.
func (s *Solver) Newer(ctx context.Context, old *Player) *Player {
	s.mu.Lock()
	run := s.running
	if run != nil {
		run.waited = true
	}
	s.mu.Unlock()
	if run != nil {
		select {
		case <-run.ready:
		case <-ctx.Done():
			return nil
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.player.hash == old.hash {
		return nil
	}
	return s.player
}

// Doubt reports that a stream solved by the player with this hash broke off,
// which a wrong n can cause. Unless that player is current, Player waits for a
// refresh before it hands it out again.
func (s *Solver) Doubt(hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.current() {
		s.doubted = hash
	}
}

// current reports whether the player at hand is the version YouTube named less
// than hashCheckEvery ago. It needs s.mu.
func (s *Solver) current() bool {
	return s.player != nil && s.player.hash == s.hash && time.Since(s.checked) < hashCheckEvery
}

// atHand returns the last player that worked, from disk in a new session, and
// the refresh to wait for unless that player is current. It needs s.mu.
func (s *Solver) atHand(ctx context.Context) (*Player, *refresh) {
	if s.player == nil {
		s.player = loadNewest(s.dir)
	}
	if s.current() {
		return s.player, nil
	}
	if s.running == nil {
		s.running = &refresh{ready: make(chan struct{}), done: make(chan struct{})}
		go s.refresh(context.WithoutCancel(ctx), s.running, s.dir, s.player)
	}
	return s.player, s.running
}

// refresh has its own deadline, since the track that started it may be skipped.
func (s *Solver) refresh(ctx context.Context, run *refresh, dir string, player *Player) {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	var next *Player
	script, sts := "", 0
	hash, err := s.currentHash(ctx)
	if err == nil && (player == nil || player.hash != hash) {
		if player != nil {
			savedPath(dir, player.hash) // marks it as used, so prune keeps it
		}
		if next, err = loadTrimmed(dir, hash); err != nil {
			if script, sts, err = s.rewritten(ctx, dir, hash); err == nil {
				next, err = s.compiled(run, dir, player == nil, hash, sts, script)
			}
		}
	}
	s.mu.Lock()
	if err == nil && next != nil {
		s.player = next
	}
	s.doubted, run.err = "", err
	s.mu.Unlock()
	close(run.ready)

	if next != nil && next.full == nil && dir != "" {
		trimmed, err := prepareTrimmed(dir, hash, sts, script)
		if err != nil {
			log.Print(err)
		} else {
			s.mu.Lock()
			s.player = trimmed
			s.mu.Unlock()
		}
	}
	if script != "" {
		// Trimming takes over 100 MB for a moment.
		debug.FreeOSMemory()
	}
	s.mu.Lock()
	s.running = nil
	s.mu.Unlock()
	close(run.done)
}

// compiled returns the whole player when a track waits for it, since trimming
// first takes longer. Otherwise it returns the trimmed one, which saves memory.
func (s *Solver) compiled(run *refresh, dir string, first bool, hash string, sts int, script string) (*Player, error) {
	s.mu.Lock()
	waited := run.waited
	s.mu.Unlock()
	if !first && !waited && dir != "" {
		if player, err := prepareTrimmed(dir, hash, sts, script); err == nil {
			return player, nil
		}
	}
	return compile(hash, sts, script, nil)
}

// currentHash is only for the refresh that is running.
func (s *Solver) currentHash(ctx context.Context) (string, error) {
	s.mu.Lock()
	hash, checked := s.hash, s.checked
	s.mu.Unlock()
	if hash != "" && time.Since(checked) < hashCheckEvery {
		return hash, nil
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	body, err := s.get(ctx, s.origin+"/iframe_api", 1<<20)
	if err != nil {
		return "", fmt.Errorf("playerjs: find the player version: %w", err)
	}
	match := playerHashPattern.FindSubmatch(body)
	if match == nil {
		return "", errors.New("playerjs: the iframe API names no player version")
	}
	hash = strings.ToLower(string(match[1]))
	s.mu.Lock()
	s.hash, s.checked = hash, time.Now()
	s.mu.Unlock()
	return hash, nil
}

// rewritten returns the solver's rewrite of the player and its signature
// timestamp, from disk when an earlier session saved them.
func (s *Solver) rewritten(ctx context.Context, dir, hash string) (string, int, error) {
	if script, sts, ok := loadSaved(dir, hash); ok {
		return script, sts, nil
	}
	player, err := s.get(ctx, s.origin+"/s/player/"+hash+"/"+playerPath, maxPlayerBytes)
	if err != nil {
		return "", 0, fmt.Errorf("playerjs: download player %s: %w", hash, err)
	}
	match := stsPattern.FindSubmatch(player)
	if match == nil {
		return "", 0, fmt.Errorf("playerjs: player %s has no signature timestamp", hash)
	}
	sts, _ := strconv.Atoi(string(match[1]))
	started := time.Now()
	script, err := rewrite(ctx, string(player))
	if err != nil {
		return "", 0, fmt.Errorf("playerjs: prepare player %s: %w", hash, err)
	}
	log.Printf("playerjs: prepared player %s in %s", hash, time.Since(started).Round(time.Millisecond))
	if dir != "" {
		if err := save(dir, fmt.Sprintf("%s-%d.js", hash, sts), script); err != nil {
			log.Printf("playerjs: could not save player %s: %v", hash, err)
		}
	}
	return script, sts, nil
}

func rewrite(ctx context.Context, player string) (string, error) {
	input, err := json.Marshal(map[string]any{"type": "player", "player": player, "requests": []any{}, "output_preprocessed": true})
	if err != nil {
		return "", err
	}
	script := libScript + "\nfunction require(name) { return lib.lib[name]; }\n" +
		"globalThis.structuredClone ??= value => JSON.parse(JSON.stringify(value));\n" + coreScript +
		"\nconsole.log(JSON.stringify(jsc.default(" + string(input) + ")));\n"
	output, err := runScript(ctx, script)
	if err != nil {
		return "", err
	}
	var result struct {
		Type         string `json:"type"`
		Error        string `json:"error"`
		Preprocessed string `json:"preprocessed_player"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		return "", fmt.Errorf("read the solver's output: %w", err)
	}
	if result.Type != "result" || result.Preprocessed == "" {
		return "", fmt.Errorf("the solver failed: %s", result.Error)
	}
	return result.Preprocessed, nil
}

func (s *Solver) get(ctx context.Context, target string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	resp, err := youtube.DoRead(s.http, req, limit+1)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("response exceeds %d bytes", limit)
	}
	return body, nil
}

// savedPath finds the saved rewrite of a player and marks it as used.
func savedPath(dir, hash string) (string, int, bool) {
	if dir == "" {
		return "", 0, false
	}
	matches, _ := filepath.Glob(filepath.Join(dir, hash+"-*.js"))
	for _, path := range matches {
		if parts := savedPattern.FindStringSubmatch(filepath.Base(path)); parts != nil {
			now := time.Now()
			_ = os.Chtimes(path, now, now)
			sts, _ := strconv.Atoi(parts[2])
			return path, sts, true
		}
	}
	return "", 0, false
}

func loadSaved(dir, hash string) (string, int, bool) {
	path, sts, ok := savedPath(dir, hash)
	if !ok {
		return "", 0, false
	}
	data, err := os.ReadFile(path)
	return string(data), sts, err == nil && len(data) > 0
}

func save(dir, name, script string) error {
	path := filepath.Join(dir, name)
	if err := fsutil.WriteFileAtomic(path, []byte(script), 0o600); err != nil {
		return err
	}
	// The kernel stamps files from a coarser clock than time.Now, which
	// savedPath uses, so prune could take this player for an older one.
	now := time.Now()
	_ = os.Chtimes(path, now, now)
	prune(dir)
	return nil
}

// savedPlayers lists the rewrites in dir, the most recently used first.
func savedPlayers(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	used := make(map[string]time.Time)
	var paths []string
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !savedPattern.MatchString(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		paths, used[path] = append(paths, path), info.ModTime()
	}
	slices.SortFunc(paths, func(a, b string) int { return used[b].Compare(used[a]) })
	return paths
}

// prune keeps the most recently used players. YouTube rolls a new player out
// gradually, so the one before the newest may still come back.
func prune(dir string) {
	players := savedPlayers(dir)
	for _, path := range players[min(keepPlayers, len(players)):] {
		_ = os.Remove(path)
		_ = os.Remove(strings.TrimSuffix(path, ".js") + trimmedSuffix)
	}
}

// Player solves the challenges of one player version. It is safe for
// concurrent use; calls take turns in one goja runtime.
type Player struct {
	hash string
	sts  int

	mu     sync.Mutex
	vm     *goja.Runtime
	n, sig goja.Callable

	// A trimmed player sets cut when it reaches a function that trim left out,
	// and full compiles the whole player to take over.
	cut  bool
	full func() (*Player, error)
}

// compile runs script, which finds hook under the name _meiro.
func compile(hash string, sts int, script string, hook func(goja.FunctionCall) goja.Value) (player *Player, err error) {
	vm := goja.New()
	timer := time.AfterFunc(compileTimeout, func() { vm.Interrupt("timed out") })
	defer timer.Stop()
	defer func() {
		if r := recover(); r != nil {
			player, err = nil, fmt.Errorf("playerjs: compile player %s: %v", hash, r)
		}
	}()
	setup, err := vm.RunString("(function (_result, _meiro) {\n" + script + "\n})")
	if err != nil {
		return nil, fmt.Errorf("playerjs: compile player %s: %w", hash, err)
	}
	run, ok := goja.AssertFunction(setup)
	if !ok {
		return nil, fmt.Errorf("playerjs: player %s did not compile to a function", hash)
	}
	result := vm.NewObject()
	if _, err := run(goja.Undefined(), result, vm.ToValue(hook)); err != nil {
		return nil, fmt.Errorf("playerjs: run player %s: %w", hash, err)
	}
	player = &Player{hash: hash, sts: sts, vm: vm}
	player.n, _ = goja.AssertFunction(result.Get("n"))
	player.sig, _ = goja.AssertFunction(result.Get("sig"))
	if player.n == nil && player.sig == nil {
		return nil, fmt.Errorf("playerjs: the solver found no challenge functions in player %s", hash)
	}
	return player, nil
}

func (p *Player) Hash() string { return p.hash }

func (p *Player) SignatureTimestamp() int { return p.sts }

func (p *Player) N(challenge string) (string, error) { return p.solve("n", challenge) }

func (p *Player) Signature(challenge string) (string, error) { return p.solve("sig", challenge) }

func (p *Player) solve(kind, challenge string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cut = false
	answer, err := p.run(kind, challenge)
	if !p.cut {
		return answer, err
	}
	log.Printf("playerjs: %s needs more of player %s than its trimmed copy has", kind, p.hash)
	whole, err := p.full()
	if err != nil {
		return "", err
	}
	p.vm, p.n, p.sig, p.cut = whole.vm, whole.n, whole.sig, false
	return p.run(kind, challenge)
}

func (p *Player) run(kind, challenge string) (answer string, err error) {
	fn := p.n
	if kind == "sig" {
		fn = p.sig
	}
	if fn == nil {
		return "", fmt.Errorf("playerjs: player %s has no %s function", p.hash, kind)
	}
	timer := time.AfterFunc(solveTimeout, func() { p.vm.Interrupt("timed out") })
	defer func() {
		timer.Stop()
		p.vm.ClearInterrupt()
		if r := recover(); r != nil {
			answer, err = "", fmt.Errorf("playerjs: solve %s: %v", kind, r)
		}
	}()
	value, err := fn(goja.Undefined(), p.vm.ToValue(challenge))
	if err != nil {
		return "", fmt.Errorf("playerjs: solve %s: %w", kind, err)
	}
	answer, _ = value.Export().(string)
	if answer == "" {
		return "", fmt.Errorf("playerjs: the %s function of player %s returned no answer", kind, p.hash)
	}
	return answer, nil
}

// runScript runs script in Node.js when it is installed, which is faster,
// and otherwise in the QuickJS that Meiro bundles.
func runScript(ctx context.Context, script string) ([]byte, error) {
	if node, err := exec.LookPath("node"); err == nil {
		if flag, ok := nodePermissionFlag(ctx, node); ok {
			cmd := proc.Command(ctx, node, flag, "-")
			cmd.Stdin = strings.NewReader(script)
			return output(cmd, "node")
		}
	}
	qjs, err := proc.Tool("qjs")
	if err != nil {
		return nil, ErrNoRuntime
	}
	dir, err := proc.MkdirTemp("meiro-playerjs-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, "solve.js")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		return nil, err
	}
	return output(proc.Command(ctx, qjs, "--script", file), "QuickJS")
}

// nodePermissionFlag returns the flag that denies the player file and network
// access. It became stable in Node.js 23.5; Node.js before 20 lacks it.
func nodePermissionFlag(ctx context.Context, node string) (string, bool) {
	out, err := proc.Command(ctx, node, "--version").Output()
	if err != nil {
		return "", false
	}
	var major, minor int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "v%d.%d", &major, &minor); err != nil {
		return "", false
	}
	switch {
	case major > 23 || major == 23 && minor >= 5:
		return "--permission", true
	case major >= 20:
		return "--experimental-permission", true
	}
	return "", false
}

func output(cmd *exec.Cmd, name string) ([]byte, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		message := strings.TrimSpace(stderr.String())
		if len(message) > 300 {
			message = message[:300]
		}
		return nil, fmt.Errorf("%s failed: %w: %s", name, err, message)
	}
	return out, nil
}
