package ytdlp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestMain lets the test binary act as the yt-dlp stand-in when it re-executes.
func TestMain(m *testing.M) {
	if os.Getenv("MEIRO_FAKE_YTDLP") == "1" {
		fmt.Println("https://example.com/audio")
		return
	}
	os.Exit(m.Run())
}

func TestResolveUsesNodeAndNeverBun(t *testing.T) {
	dir := t.TempDir()
	node := addTool(t, dir, "node")
	addTool(t, dir, "bun")
	addTool(t, dir, "yt-dlp")
	t.Setenv("MEIRO_FAKE_YTDLP", "1")
	t.Setenv("PATH", dir)
	resetRuntime := func() {
		jsRuntime.mu.Lock()
		jsRuntime.found, jsRuntime.name, jsRuntime.args = false, "", nil
		jsRuntime.mu.Unlock()
	}
	resetRuntime()
	t.Cleanup(resetRuntime)

	_, _, run, err := Resolve(context.Background(), "video", "cookie=value")
	if err != nil {
		t.Fatal(err)
	}
	if run.JSRuntime != "node" {
		t.Errorf("with node and bun on PATH, yt-dlp ran with %q, want node", run.JSRuntime)
	}

	if err := os.Remove(node); err != nil {
		t.Fatal(err)
	}
	resetRuntime()
	_, _, run, err = Resolve(context.Background(), "video", "cookie=value")
	if err != nil {
		t.Fatal(err)
	}
	if run.JSRuntime == "bun" {
		t.Errorf("with only bun on PATH, yt-dlp ran with %q", run.JSRuntime)
	}
}

// addTool writes a stand-in tool and returns its path. Windows finds tools by
// their .exe name and cannot run a shell script, so there the yt-dlp stand-in
// is the test binary itself, which TestMain turns into a URL printer.
func addTool(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		path += ".exe"
		if name == "yt-dlp" {
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(exe)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o755); err != nil {
				t.Fatal(err)
			}
			return path
		}
	}
	writeTool(t, path)
	return path
}

func writeTool(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho https://example.com/audio\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}
