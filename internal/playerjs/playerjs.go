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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"

	"github.com/elianiva/meiro/internal/proc"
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
	hashCheckEvery = time.Hour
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

// Solver keeps the compiled player of the current YouTube player version.
type Solver struct {
	http   *http.Client
	origin string

	mu  sync.Mutex
	dir string

	turn    chan struct{}
	checked time.Time
	hash    string
	player  *Player

	untrimmable string // the hash of a player that trim could not handle
}

// New returns a solver that reads players from origin, which is Origin outside tests.
func New(origin string) *Solver {
	return &Solver{http: http.DefaultClient, origin: origin, turn: make(chan struct{}, 1)}
}

// UseDir keeps rewritten players in dir, so a new session skips the rewrite.
func (s *Solver) UseDir(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dir = dir
}

func (s *Solver) cacheDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dir
}

func (s *Solver) acquire(ctx context.Context) error {
	select {
	case s.turn <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Solver) release() { <-s.turn }

// Prepare rewrites, trims and compiles the current player as far as earlier
// sessions have not, so the first track that needs it does not wait. Tracks can
// use the solver while it trims.
func (s *Solver) Prepare(ctx context.Context) error {
	dir := s.cacheDir()
	if dir == "" {
		return errors.New("playerjs: no directory to prepare the player in")
	}
	if err := s.acquire(ctx); err != nil {
		return err
	}
	hash, err := s.currentHash(ctx)
	if err != nil || hash == s.untrimmable || s.player != nil && s.player.hash == hash && s.player.full != nil {
		s.release()
		return err
	}
	if player, err := loadTrimmed(dir, hash); err == nil {
		s.player = player
		s.release()
		return nil
	}
	script, sts, err := s.rewritten(ctx, hash)
	s.release()
	if err != nil {
		return err
	}
	var player *Player
	trimmed, trimErr := trim(hash, sts, script)
	if trimErr == nil {
		if trimErr = save(dir, trimmedName(hash, sts), trimmed); trimErr == nil {
			player, trimErr = loadTrimmed(dir, hash)
		}
	}
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	if trimErr != nil {
		s.untrimmable = hash
		return trimErr
	}
	if s.hash == hash {
		s.player = player
	}
	return nil
}

// Player returns the compiled current player. When YouTube's player changed but
// the new one cannot be prepared, it keeps the previous one, which YouTube
// still accepts for a while.
func (s *Solver) Player(ctx context.Context) (*Player, error) {
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()
	hash, err := s.currentHash(ctx)
	if err == nil && s.player != nil && s.player.hash == hash {
		return s.player, nil
	}
	if err == nil {
		var player *Player
		if player, err = s.compiled(ctx, hash); err == nil {
			s.player = player
			return player, nil
		}
	}
	if s.player != nil && ctx.Err() == nil {
		return s.player, nil
	}
	return nil, err
}

func (s *Solver) compiled(ctx context.Context, hash string) (*Player, error) {
	if player, err := loadTrimmed(s.cacheDir(), hash); err == nil {
		return player, nil
	}
	script, sts, err := s.rewritten(ctx, hash)
	if err != nil {
		return nil, err
	}
	return compile(hash, sts, script, nil)
}

func (s *Solver) currentHash(ctx context.Context) (string, error) {
	if s.hash != "" && time.Since(s.checked) < hashCheckEvery {
		return s.hash, nil
	}
	body, err := s.get(ctx, s.origin+"/iframe_api", 1<<20)
	if err != nil {
		return "", fmt.Errorf("playerjs: find the player version: %w", err)
	}
	match := playerHashPattern.FindSubmatch(body)
	if match == nil {
		return "", errors.New("playerjs: the iframe API names no player version")
	}
	s.hash, s.checked = strings.ToLower(string(match[1])), time.Now()
	return s.hash, nil
}

// rewritten returns the solver's rewrite of the player and its signature
// timestamp, from disk when an earlier session saved them.
func (s *Solver) rewritten(ctx context.Context, hash string) (string, int, error) {
	dir := s.cacheDir()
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
	resp, err := s.http.Do(req)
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
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".player-*")
	if err != nil {
		return err
	}
	_, writeErr := temp.WriteString(script)
	closeErr := temp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(temp.Name())
		return err
	}
	path := filepath.Join(dir, name)
	if err := os.Rename(temp.Name(), path); err != nil {
		_ = os.Remove(temp.Name())
		return err
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now)
	prune(dir)
	return nil
}

// prune keeps the most recently used players. YouTube rolls a new player out
// gradually, so the one before the newest may still come back.
func prune(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type saved struct {
		path string
		used time.Time
	}
	var players []saved
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !savedPattern.MatchString(entry.Name()) {
			continue
		}
		players = append(players, saved{filepath.Join(dir, entry.Name()), info.ModTime()})
	}
	slices.SortFunc(players, func(a, b saved) int { return b.used.Compare(a.used) })
	for _, old := range players[min(keepPlayers, len(players)):] {
		_ = os.Remove(old.path)
		_ = os.Remove(strings.TrimSuffix(old.path, ".js") + trimmedSuffix)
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
