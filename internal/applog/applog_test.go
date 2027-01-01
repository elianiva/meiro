package applog

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func read(t testing.TB, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRollsOverKeepingTheNewestFiles(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		dir := t.TempDir()
		f, err := open(dir, 100, 2, func() string { return "HEADER" })
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		for i := range 8 {
			fmt.Fprintf(f, "line %d %s\n", i, strings.Repeat("x", 30))
		}
		entries, _ := os.ReadDir(dir)
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		if want := "meiro.log meiro.log.1 meiro.log.2"; strings.Join(names, " ") != want {
			t.Fatalf("files = %v, want %s", names, want)
		}
		if got := read(t, filepath.Join(dir, "meiro.log")); !strings.Contains(got, "line 7") {
			t.Errorf("newest line is not in the current file: %q", got)
		}
		for _, name := range names {
			path := filepath.Join(dir, name)
			got := read(t, path)
			if !strings.HasPrefix(got, "HEADER\n") {
				t.Errorf("%s does not start with the header: %q", name, got)
			}
			if info, _ := os.Stat(path); info.Size() > 100 {
				t.Errorf("%s is %d bytes, over the cap", name, info.Size())
			}
		}
		if old := read(t, filepath.Join(dir, "meiro.log.2")); strings.Contains(old, "line 0") {
			t.Errorf("the oldest line should have been dropped: %q", old)
		}
	})
}

func TestRedactsSecrets(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		cases := []struct{ in, kept string }{
			{"request Cookie: SAPISID=abc123; HSID=zzz9 done", "request Cookie: " + Redacted},
			{"authorization=SAPISIDHASH 1_deadbeef", "authorization=" + Redacted},
			{"auth header SAPISID1PHASH 1_feed1p SAPISID3PHASH 1_feed3p", "SAPISID1PHASH"},
			{"SAPISID1PHASH=1_feed1p SAPISID3PHASH=1_feed3p", "SAPISID1PHASH=" + Redacted + " SAPISID3PHASH=" + Redacted},
			{"cookie file has __Secure-3PSID=g.a000secret; path=/", "__Secure-3PSID=" + Redacted},
			{"refresh_token=tok-123 ok", "refresh_token=" + Redacted + " ok"},
			{"playing track vid=abc, cookie jar empty", "playing track vid=abc, cookie jar empty"},
		}
		for _, c := range cases {
			got := Redact(c.in)
			if !strings.Contains(got, c.kept) {
				t.Errorf("Redact(%q) = %q, want it to contain %q", c.in, got, c.kept)
			}
			for _, secret := range []string{"abc123", "zzz9", "deadbeef", "feed1p", "feed3p", "a000secret", "tok-123"} {
				if strings.Contains(got, secret) {
					t.Errorf("Redact(%q) = %q still has %q", c.in, got, secret)
				}
			}
		}
	})
}

// However a secret is written, as JSON, Go syntax or a header, it goes.
func TestRedactsEveryFormOfASecret(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		key := tear.SampledFrom([]string{"access_token", "token", "api_key", "password", "client_secret", "SAPISID", "__Secure-3PSID", "Cookie", "Authorization"}).Draw(t, "key")
		form := tear.SampledFrom([]string{`K=V`, `K: V`, `map[K:V]`, `map[K:[V]]`, `{"K":"V"}`, `{"K": "V"}`, `K="V"`, `K:"V"`}).Draw(t, "form")
		in := strings.NewReplacer("K", key, "V", "hunter2").Replace(form)
		got := Redact(in)
		leaks := strings.Contains(got, "hunter2")
		t.KnownBug(leaks && strings.Contains(form, `"`), "redact-misses-quoted-secrets", "Redact(%q) = %q", in, got)
		t.KnownBug(leaks && strings.HasSuffix(key, "SID"), "redact-misses-session-cookie-after-colon", "Redact(%q) = %q", in, got)
		if leaks {
			t.Fatalf("Redact(%q) = %q", in, got)
		}
	})
}

func TestWriteRedactsBeforeItReachesTheFile(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		dir := t.TempDir()
		f, err := Open(dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		fmt.Fprintln(f, "Cookie: SAPISID=hunter2")
		if got := read(t, f.Path()); strings.Contains(got, "hunter2") {
			t.Errorf("the log has the secret: %q", got)
		}
	})
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }

func TestInstallKeepsLoggingWhenStandardErrorIsBroken(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		log.SetOutput(brokenWriter{})
		defer log.SetOutput(os.Stderr)
		dir := t.TempDir()
		f, err := open(dir, MaxSize, Keep, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		Install(f)
		log.Print("yt-dlp failed")
		if got := read(t, f.Path()); !strings.Contains(got, "yt-dlp failed") {
			t.Fatalf("log file = %q, want the line", got)
		}
	})
}
