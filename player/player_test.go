package player

import (
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestStreamArgsWhitelistsRemoteProtocols(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		url := tear.SampledFrom([]string{"http://", "https://", "HTTP://", "file://", "ftp://"}).Draw(t, "scheme") + tear.StringMatching(`[a-z0-9.-]+/[a-z0-9._-]*`).Draw(t, "url")
		args := streamArgs(url, 0, true, 1)
		i, remote := slices.Index(args, "-protocol_whitelist"), strings.HasPrefix(strings.ToLower(url), "http")
		if remote != (i >= 0) || slices.Contains(args, "-af") || slices.Contains(args, "-filter_complex") {
			t.Fatalf("streamArgs(%q) whitelist index %d, remote %v: %v", url, i, remote, args)
		}
		if allowed := strings.Split(args[min(i+1, len(args)-1)], ","); remote && (!slices.Contains(allowed, "http") || !slices.Contains(allowed, "https") || slices.Contains(allowed, "file")) {
			t.Fatalf("streamArgs(%q) whitelist = %q", url, args[i+1])
		}
	})
}

func TestReapObservesExitWithUnreadOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test command uses sh")
	}
	tear.Check(t, func(t *tear.T) {
		payload, code := tear.StringMatching(`[a-z0-9]{0,12}`).Draw(t, "output"), tear.SampledFrom([]string{"0", "7"}).Draw(t, "exit")
		cmd := exec.Command("sh", "-c", `printf %s "$1"; exit "$2"`, "sh", payload, code)
		pipe, writer, _ := os.Pipe()
		cmd.Stdout = writer
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		_ = writer.Close()
		s := &session{decoder: &ffmpegProcess{pipe, cmd}, stderr: &boundedBuffer{limit: 16}, done: make(chan struct{}), quit: make(chan struct{}), source: newCountingReader(pipe, nil)}
		p := &Player{session: s}
		go p.reap(s)
		select {
		case <-s.done:
		case <-time.After(time.Second):
			t.Fatal("process exit was not observed while the reader was paused")
		}
		if code == "0" && (!p.pendingSamples(s) || p.Failure() != "" || p.StreamFailed()) || code != "0" && p.Failure() == "" {
			t.Fatalf("exit %s: pending %v, failure %q", code, p.pendingSamples(s), p.Failure())
		}
		data, err := io.ReadAll(s.source)
		if err != nil || string(data) != payload || p.pendingSamples(s) {
			t.Fatalf("read %q, %v; pending %v, want %q", data, err, p.pendingSamples(s), payload)
		}
	})
}
