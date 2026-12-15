package ytdlp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestJSRuntimePrefersNodeThenQuickJSAndNeverBun(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	rapid.Check(t, func(t *rapid.T) {
		hasNode, hasQjs := rapid.Bool().Draw(t, "node"), rapid.Bool().Draw(t, "qjs")
		for name, present := range map[string]bool{"node": hasNode, "qjs": hasQjs, "bun": rapid.Bool().Draw(t, "bun")} {
			path := filepath.Join(dir, name)
			if runtime.GOOS == "windows" {
				path += ".exe"
			}
			_ = os.Remove(path)
			if present {
				if err := os.WriteFile(path, nil, 0o755); err != nil {
					t.Fatal(err)
				}
			}
		}
		name, args := lookupJSRuntime()
		want := map[[2]bool]string{{false, false}: "none", {true, false}: "node", {false, true}: "quickjs", {true, true}: "node"}[[2]bool{hasNode, hasQjs}]
		if name != want || (args != nil) != (want != "none") {
			t.Fatalf("node=%t qjs=%t: runtime = %q %v, want %q", hasNode, hasQjs, name, args, want)
		}
	})
}

func TestGarbageOutputNeverPanics(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		output := rapid.String().Draw(t, "output")
		if reason := LastError(output); reason != "" && !strings.Contains(output, reason) {
			t.Fatalf("LastError(%q) = %q", output, reason)
		}
		netscape(output)
		durationFromURL(rapid.String().Draw(t, "url"))
	})
}
