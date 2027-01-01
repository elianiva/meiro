// Package tear runs Go tests on the Tear engine (https://github.com/anomalyco/tear).
//
// Check starts `tear test` with the running test binary as its host. Each Draw
// is one Tear step, so Tear picks every value, shrinks a failure by dropping or
// simplifying steps, and prints a token that replays it.
package tear

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

var (
	flagRuns   = flag.Int("tear.runs", 100, "trials for each check")
	flagSeed   = flag.Uint64("tear.seed", 0, "seed for every check (0 picks one)")
	flagTime   = flag.Duration("tear.time", 0, "stop starting new trials after this long")
	flagReplay = flag.String("tear.replay", "", "replay this token; add #2 for the second check in a test")
	flagArgs   = flag.String("tear.args", "", "more arguments for tear test, separated by spaces")
)

var (
	allSkipped  = regexp.MustCompile(`skipped +\d+ trials \(100\.0%\)`)
	skippedHere = regexp.MustCompile(`skipped here: *(.*?) +\d+ trials \(100\.0%\)`)
)

// checkEnv names the one check that a host process serves.
const checkEnv = "MEIRO_TEAR_CHECK"

var calls = struct {
	sync.Mutex
	n map[*testing.T]int
}{n: map[*testing.T]int{}}

// Check runs body once for each trial. Tear chooses what body draws.
func Check(tb *testing.T, body func(*T)) {
	tb.Helper()
	calls.Lock()
	if calls.n[tb] == 0 {
		tb.Cleanup(func() {
			calls.Lock()
			delete(calls.n, tb)
			calls.Unlock()
		})
	}
	calls.n[tb]++
	n := calls.n[tb]
	calls.Unlock()
	id := fmt.Sprintf("%s#%d", tb.Name(), n)
	if target, host := os.LookupEnv(checkEnv); host {
		if target != id {
			return
		}
		if err := serve(tb, id, body); err != nil {
			tb.Fatal(err)
		}
		// Only this check matters here, so leave out the rest of the test.
		tb.SkipNow()
	}
	run(tb, id, n)
}

func run(tb *testing.T, id string, n int) {
	tb.Helper()
	bin, err := binary()
	if err != nil {
		tb.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		tb.Fatal(err)
	}
	segments := strings.Split(tb.Name(), "/")
	for i, s := range segments {
		segments[i] = "^" + regexp.QuoteMeta(s) + "$"
	}
	host := quote(self) + " " + quote("-test.run="+strings.Join(segments, "/")) + " -test.timeout=0 -test.count=1"
	args := []string{"test", "--host", host, "--test", id}
	if *flagReplay != "" {
		token, check, _ := strings.Cut(*flagReplay, "#")
		if want := max(1, atoi(check)); want != n {
			return
		}
		args = append(args, "--replay", token)
	} else {
		seed := *flagSeed
		if seed == 0 {
			seed = rand.Uint64N(1<<53-1) + 1
		}
		args = append(args, "--runs", strconv.Itoa(*flagRuns), "--seed", strconv.FormatUint(seed, 10))
		if *flagTime > 0 {
			args = append(args, "--time", fmt.Sprintf("%.0fs", math.Ceil(flagTime.Seconds()))) // Tear refuses 5m0s
		}
	}
	args = append(args, strings.Fields(*flagArgs)...)
	ctx := context.Background()
	if end, ok := deadline(tb); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, end)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")
		// A host is not a test run of its own for Bazel to split or report.
		return slices.Contains([]string{"TEST_TOTAL_SHARDS", "TEST_SHARD_INDEX", "TEST_SHARD_STATUS_FILE", "XML_OUTPUT_FILE", "TESTBRIDGE_TEST_ONLY"}, key)
	}), checkEnv+"="+id, "GO_TEST_WRAP=0", "TEAR_CALL_TIMEOUT_MS=120000", "TEAR_OPEN_TIMEOUT_MS=120000",
		// A race must end the trial that has it. The exit code of a host is not read.
		"GORACE=halt_on_error=1 "+os.Getenv("GORACE"))
	out, err := cmd.CombinedOutput()
	if err == nil {
		if m := skippedHere.FindSubmatch(out); m != nil {
			tb.Skipf("%s", m[1])
		}
		if allSkipped.Match(out) {
			tb.Fatalf("tear: every trial skipped, so this checked nothing\n%s", out)
		}
		if testing.Verbose() {
			tb.Logf("%s", out)
		}
		return
	}
	text := strings.ReplaceAll(string(out), "       reply: null\n", "")
	if m := regexp.MustCompile(`tpbt1_[A-Za-z0-9_-]+`).FindString(text); m != "" {
		if n > 1 {
			m += "#" + strconv.Itoa(n)
		}
		text = regexp.MustCompile(`(?m)^.*replay: .*$\n?`).ReplaceAllString(text, "")
		text += "\n  replay: go test . -run '" + strings.Join(segments, "/") + "' -tear.replay " + m
	}
	tb.Fatalf("tear: %v\n%s", err, text)
}

// deadline is tb's, or none in a synctest bubble, where asking panics.
func deadline(tb *testing.T) (end time.Time, ok bool) {
	defer func() { _ = recover() }()
	return tb.Deadline()
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// bazelCLI is where Bazel keeps its CLI under TEST_SRCDIR. BUILD.bazel sets it.
var bazelCLI string

// binary finds the Tear CLI: TEAR_BIN, then Bazel's, then PATH.
func binary() (string, error) {
	if path := os.Getenv("TEAR_BIN"); path != "" {
		return filepath.Abs(path)
	}
	if bazelCLI != "" {
		return filepath.Join(os.Getenv("TEST_SRCDIR"), bazelCLI), nil
	}
	path, err := exec.LookPath("tear")
	if err != nil {
		return "", errors.New("the tests need the tear CLI: run scripts/install-tear.sh, or set TEAR_BIN")
	}
	return path, nil
}

// TB is what *T and *testing.T share.
type TB = testing.TB

// T is one trial. It is a testing.TB whose cleanups, temporary directories and
// environment last as long as the trial.
type T struct {
	testing.TB
	steps    int
	offers   chan []any
	offer    []any // what the body waits on; nil once it ended
	draws    chan []byte
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	failure  *failure
	cleanups []func()
	skipped  bool
	reason   string // why it was skipped
	labels   []string
}

type failure struct {
	Name     string `json:"name"`
	Message  string `json:"message"`
	KnownBug bool   `json:"knownBug,omitempty"`
}

// stop unwinds a trial that failed, was skipped, or that Tear closed.
type stop struct{}

func (t *T) Helper()                  {}
func (t *T) Logf(f string, a ...any)  { fmt.Printf(f+"\n", a...) }
func (t *T) Log(a ...any)             { fmt.Println(a...) }
func (t *T) Skipf(f string, a ...any) { t.Skip(fmt.Sprintf(f, a...)) }
func (t *T) Skip(a ...any)            { t.reason = strings.TrimSpace(fmt.Sprintln(a...)); t.SkipNow() }

func (t *T) SkipNow() { t.mu.Lock(); t.skipped = true; t.mu.Unlock(); panic(stop{}) }

func (t *T) Errorf(f string, a ...any) { t.fail(fmt.Sprintf(f, a...), false) }
func (t *T) Error(a ...any)            { t.fail(strings.TrimSuffix(fmt.Sprintln(a...), "\n"), false) }
func (t *T) Fail()                     { t.fail("the test failed", false) }
func (t *T) Fatalf(f string, a ...any) { t.Errorf(f, a...); panic(stop{}) }
func (t *T) Fatal(a ...any)            { t.Error(a...); panic(stop{}) }
func (t *T) FailNow()                  { t.Fail(); panic(stop{}) }

func (t *T) Failed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.failure != nil
}

// Context ends as the trial does, before its cleanups run.
func (t *T) Context() context.Context { return t.ctx }

// Cleanup runs f as the trial ends, last one first.
func (t *T) Cleanup(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cleanups = append(t.cleanups, f)
}

func (t *T) TempDir() string {
	dir, err := os.MkdirTemp("", "tear-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("TempDir: %v", err)
		}
	})
	return dir
}

func (t *T) Setenv(key, value string) {
	old, had := os.LookupEnv(key)
	if err := os.Setenv(key, value); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(key, old)
		} else {
			_ = os.Unsetenv(key)
		}
	})
}

func (t *T) Chdir(dir string) {
	old, err := os.Getwd()
	if err == nil {
		err = os.Chdir(dir)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
}

func (t *T) Skipped() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.skipped
}

// Bubble runs f in a synctest bubble of its own, so that every trial starts at
// the same time on the clock. What f leaves to Cleanup ends in the bubble too,
// and a goroutine that stays blocked after it fails the trial.
func (t *T) Bubble(f func()) {
	tb, ok := t.TB.(*testing.T)
	if !ok {
		t.Fatal("Bubble needs a *testing.T")
	}
	t.ctx.Done() // makes its channel outside the bubble, where the trial ends
	before, finished := t.cleanups, false
	t.cleanups = nil
	synctest.Test(tb, func(*testing.T) {
		t.guard(func() { f(); finished = true })
		t.cleanup()
	})
	t.cleanups = before
	if !finished {
		panic(stop{})
	}
}

// Label counts the trials that reach a point: the report of a verbose run
// says how many did.
func (t *T) Label(tag string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !slices.Contains(t.labels, tag) {
		t.labels = append(t.labels, tag)
	}
}

// KnownBug ends the trial without a failure when bad is true, so that the
// other trials look past a bug that is already filed. Pass
// -tear.args='--masks run' to make it fail.
func (t *T) KnownBug(bad bool, name, format string, args ...any) {
	if !bad {
		return
	}
	t.mu.Lock()
	if t.failure == nil {
		t.failure = &failure{name, fmt.Sprintf(format, args...), true}
	}
	t.mu.Unlock()
	panic(stop{})
}

func (t *T) fail(message string, known bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.failure == nil {
		t.failure = &failure{where(), message, known}
	}
}

// where names a failure after the line of the test it came from: Tear shrinks
// toward the same name, and groups failures by it.
func where() string {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	first := ""
	for {
		f, more := frames.Next()
		at := fmt.Sprintf("%s:%d", filepath.Base(f.File), f.Line)
		_, fn, _ := strings.Cut(filepath.Base(f.Function), ".")
		if strings.HasPrefix(fn, "Test") {
			return at
		}
		if first == "" && !strings.HasPrefix(fn, "(*T).") {
			first = at
		}
		if !more {
			return first
		}
	}
}

// Repeat runs a random series of actions. The one named "" checks the state
// before the first action and after each one. An action that skips before it
// draws did not apply, and another takes its place.
func (t *T) Repeat(actions map[string]func(*T)) {
	check := actions[""]
	if check == nil {
		check = func(*T) {}
	}
	names := make([]string, 0, len(actions))
	for name := range actions {
		if name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	check(t)
	weight := max(1, 30/len(names))
	for range 100 {
		choices := []any{map[string]any{"weight": 1, "action": map[string]any{"end": true}}}
		for _, name := range names {
			choices = append(choices, map[string]any{"weight": weight, "action": map[string]any{"do": name}})
		}
		var picked struct{ Do string }
		t.next(choices, &picked)
		if picked.Do == "" {
			return
		}
		if t.try(actions[picked.Do]) {
			check(t)
		}
	}
}

func (t *T) try(action func(*T)) (ran bool) {
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		t.mu.Lock()
		skipped := t.skipped && t.failure == nil
		t.skipped = false
		t.mu.Unlock()
		if _, ok := p.(stop); !ok || !skipped {
			panic(p)
		}
		ran = false
	}()
	action(t)
	return true
}

// Action is a step that a model can take now.
type Action struct {
	Name   string
	Weight int // 1 when left out
	Do     func()
}

// Model takes up to steps actions. It asks for the possible ones before each
// step, so they can follow from the state, and checks the state after it.
func (t *T) Model(steps int, actions func() []Action, check func()) {
	check()
	for range steps {
		offered := actions()
		if len(offered) == 0 {
			return
		}
		choices := make([]any, len(offered))
		for i, a := range offered {
			choices[i] = map[string]any{"weight": max(a.Weight, 1), "action": map[string]any{"do": a.Name, "at": i}}
		}
		var picked struct{ At int }
		t.next(choices, &picked)
		offered[picked.At].Do()
		check()
	}
}
