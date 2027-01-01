package ytdlp

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestJSRuntimePrefersNodeThenQuickJSAndNeverBun(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	tear.Check(t, func(t *tear.T) {
		hasNode, hasQjs := tear.Bool().Draw(t, "node"), tear.Bool().Draw(t, "qjs")
		for name, present := range map[string]bool{"node": hasNode, "qjs": hasQjs, "bun": tear.Bool().Draw(t, "bun")} {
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

func TestDurationFromAGarbageURLNeverPanics(t *testing.T) {
	tear.Check(t, func(t *tear.T) { durationFromURL(tear.String().Draw(t, "url")) })
}

func TestParseNetscapeCookiesFiltersAndPrefersMusicDomain(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		now := time.Unix(1_000_000, 0)
		baseVal := tear.StringMatching(`[a-z0-9]{3,8}`).Draw(t, "baseVal")
		musicVal := tear.StringMatching(`[a-z0-9]{3,8}`).Draw(t, "musicVal")
		otherVal := tear.StringMatching(`[a-z0-9]{3,8}`).Draw(t, "otherVal")
		musicFirst := tear.Bool().Draw(t, "musicFirst")
		otherDomain := tear.SampledFrom([]string{"accounts.youtube.com", "www.youtube.com", "example.com"}).Draw(t, "otherDomain")
		subPath := tear.SampledFrom([]string{"/signin", "/watch"}).Draw(t, "subPath")

		lines := []string{
			"# Netscape HTTP Cookie File",
			fmt.Sprintf("%s\tFALSE\t/\tTRUE\t2000000\tSIDCC\t%s", otherDomain, otherVal),
			fmt.Sprintf(".youtube.com\tTRUE\t%s\tTRUE\t2000000\tSIDCC\t%s", subPath, otherVal),
			".youtube.com\tTRUE\t/\tTRUE\t500\tEXPIRED\told",
			"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t0\tEMPTY\t",
			"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t0\tKEEP\tok",
		}
		baseLine := fmt.Sprintf(".youtube.com\tTRUE\t/\tTRUE\t2000000\tSIDCC\t%s", baseVal)
		musicLine := fmt.Sprintf("music.youtube.com\tFALSE\t/\tTRUE\t2000000\tSIDCC\t%s", musicVal)
		if musicFirst {
			lines = append(lines, musicLine, baseLine)
		} else {
			lines = append(lines, baseLine, musicLine)
		}
		got := parseNetscapeCookies(strings.Join(lines, "\n"), now)
		if got != "KEEP=ok; SIDCC="+musicVal {
			t.Fatalf("parseNetscapeCookies = %q, want %q", got, "KEEP=ok; SIDCC="+musicVal)
		}
	})
}
