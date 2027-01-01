package tear

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
)

// maxSteps is above what any body draws: a trial ends when its body does.
const maxSteps = 4000

type request struct {
	ID     uint64          `json:"id"`
	Op     string          `json:"op"`
	Action json.RawMessage `json:"action"`
}

func channel() (io.Reader, io.Writer, error) {
	if fds := strings.Split(os.Getenv("TEAR_CHANNEL_FDS"), ","); len(fds) == 2 {
		in, err := strconv.Atoi(fds[0])
		if err != nil {
			return nil, nil, err
		}
		out, err := strconv.Atoi(fds[1])
		if err != nil {
			return nil, nil, err
		}
		return os.NewFile(uintptr(in), "tear-in"), os.NewFile(uintptr(out), "tear-out"), nil
	}
	if addr := os.Getenv("TEAR_CHANNEL_ADDR"); addr != "" {
		conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", addr)
		return conn, conn, err
	}
	return nil, nil, errors.New("tear gave this host no channel")
}

// serve answers Tear's JSON-lines protocol, version 4, until Tear hangs up.
func serve(tb *testing.T, id string, body func(*T)) error {
	in, out, err := channel()
	if err != nil {
		return err
	}
	lines, replies := bufio.NewReader(in), json.NewEncoder(out)
	replies.SetEscapeHTML(false)
	var trial *T
	// A body that draws nothing does the same in each trial, so it runs once.
	fixed, last := false, (*T)(nil)
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			if trial != nil {
				trial.close()
			}
			return nil
		}
		var r request
		if err := json.Unmarshal(line, &r); err != nil {
			return fmt.Errorf("%w: %s", err, line)
		}
		none := map[string]any{"decisions": []any{}}
		reply := map[string]any{
			"v": 4, "id": r.ID, "ok": true, "idle": true, "out": []any{}, "nextTimerNs": nil,
			"timers": map[string]any{"app": nil}, "events": []any{}, "done": []any{},
			"decisions": map[string]any{"platform": none, "runtime": none}, "nodes": []any{}, "commands": []any{},
		}
		fail := func() {
			if f := trial.failure; f != nil {
				reply["ok"] = false
				delete(reply, "result")
				reply["error"] = map[string]any{"kind": "assert", "message": f.Message, "failure": f}
			}
		}
		switch r.Op {
		case "describe":
			reply["result"] = map[string]any{"tests": []any{map[string]any{"id": id, "maxSteps": maxSteps + 1, "hosts": []string{"app"}}}}
		case "open":
			if fixed {
				body = func(*T) {}
				if last.skipped {
					body = func(t *T) { t.Skip(last.reason) }
				}
			}
			trial = start(tb, body)
			trial.wait()
			fixed = trial.offer == nil && trial.failure == nil
			last = trial
			fail()
		case "choices":
			reply["result"] = map[string]any{"choices": trial.choices()}
		case "act":
			reply["result"] = nil
			trial.draws <- r.Action
			trial.wait()
			fail()
		case "check":
			switch {
			case trial.Skipped() && trial.steps == 0:
				trial.Label("skipped here: " + trial.reason)
			case trial.Skipped():
				trial.Label("skipped")
			}
			labels := []any{}
			for _, tag := range trial.labels {
				labels = append(labels, map[string]any{"tag": tag})
			}
			reply["labels"] = labels
		case "settle":
			reply["result"] = nil
		case "close":
			if trial != nil {
				ended := trial.offer == nil
				trial.close()
				if !ended {
					fail()
				}
				trial = nil
			}
		}
		if err := replies.Encode(reply); err != nil {
			return err
		}
	}
}

func start(tb testing.TB, body func(*T)) *T {
	t := &T{TB: tb, offers: make(chan []any), draws: make(chan []byte)}
	t.ctx, t.cancel = context.WithCancel(context.Background())
	go func() {
		defer close(t.offers)
		t.guard(func() { body(t) })
		t.cancel()
		t.cleanup()
	}()
	return t
}

func (t *T) cleanup() {
	for len(t.cleanups) > 0 {
		f := t.cleanups[len(t.cleanups)-1]
		t.cleanups = t.cleanups[:len(t.cleanups)-1]
		t.guard(f)
	}
}

// guard turns a panic in the code under test into a failure of the trial.
func (t *T) guard(f func()) {
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		if _, ok := p.(stop); ok {
			return
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.failure == nil {
			t.failure = &failure{Name: "panic", Message: fmt.Sprintf("panic: %v\n%s", p, debug.Stack())}
		}
	}()
	f()
}

// wait returns once the body asks for a value or ends.
func (t *T) wait() { t.offer = <-t.offers }

func (t *T) choices() []any {
	if t.offer == nil {
		return []any{}
	}
	return t.offer
}

func (t *T) close() {
	if t.offer == nil {
		return
	}
	close(t.draws)
	for range t.offers {
	}
}

// next offers choices to Tear and reads its pick into v.
func (t *T) next(choices []any, v any) {
	if t.Failed() {
		panic(stop{})
	}
	select {
	case <-t.ctx.Done():
		panic(stop{}) // a cleanup cannot draw
	default:
	}
	if t.steps++; t.steps > maxSteps {
		t.Fatalf("a trial draws more than %d values: draw them as one slice", maxSteps)
	}
	t.offers <- choices
	picked, ok := <-t.draws
	if !ok {
		panic(stop{})
	}
	if err := json.Unmarshal(picked, v); err != nil {
		panic(fmt.Sprintf("tear picked %s: %v", picked, err))
	}
}
