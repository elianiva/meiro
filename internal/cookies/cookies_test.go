package cookies

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/tear"
)

func TestHeaderTakesTheCookieFromWhatWasPasted(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		for _, pasted := range []string{
			"SAPISID=a; SID=b",
			"Cookie: SAPISID=a; SID=b",
			`curl 'https://music.youtube.com/' -H 'cookie: SAPISID=a; SID=b' -H 'x: y'`,
		} {
			if got := Header(pasted); got != "SAPISID=a; SID=b" {
				t.Errorf("Header(%q) = %q", pasted, got)
			}
		}
	})
}

func TestZenProfileRootsPointAtTheFlatpakDataDirectory(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		home := t.TempDir()
		roots := zenProfileRoots(home, "", "linux")
		want := filepath.Join(home, ".var", "app", zenFlatpak, ".zen")
		if !slices.Contains(roots, want) {
			t.Fatalf("zenProfileRoots = %v, want %s", roots, want)
		}
		wrong := filepath.Join(home, ".var", "app", zenFlatpak, "zen")
		if slices.Contains(roots, wrong) {
			t.Errorf("zenProfileRoots still holds %s", wrong)
		}
		profile := filepath.Join(want, "abc123.default-release")
		if err := os.MkdirAll(profile, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(profile, "cookies.sqlite"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if profiles := firefoxProfiles(roots); !slices.Contains(profiles, profile) {
			t.Errorf("firefoxProfiles = %v, want %s", profiles, profile)
		}
	})
}

func TestBrowserCookiesScopeToMusicYouTubeRootAndPreferSpecificity(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		now := time.Unix(1_000_000, 0)
		baseVal := tear.StringMatching(`[a-z0-9]{3,8}`).Draw(t, "baseVal")
		musicVal := tear.StringMatching(`[a-z0-9]{3,8}`).Draw(t, "musicVal")
		otherVal := tear.StringMatching(`[a-z0-9]{3,8}`).Draw(t, "otherVal")
		musicFirst := tear.Bool().Draw(t, "musicFirst")
		otherDomain := tear.SampledFrom([]string{"accounts.youtube.com", "www.youtube.com", "studio.youtube.com", "notyoutube.com"}).Draw(t, "otherDomain")
		subPath := tear.SampledFrom([]string{"/signin", "/youtubei", "/account"}).Draw(t, "subPath")

		devCookies := []devtoolsCookie{
			{Name: "S", Value: otherVal, Domain: otherDomain, Path: "/", Expires: 2_000_000},
			{Name: "S", Value: otherVal, Domain: "music.youtube.com", Path: subPath, Expires: 2_000_000},
		}
		baseDev := devtoolsCookie{Name: "S", Value: baseVal, Domain: ".youtube.com", Path: "/", Expires: 2_000_000}
		musicDev := devtoolsCookie{Name: "S", Value: musicVal, Domain: "music.youtube.com", Path: "/", Expires: 2_000_000}
		if musicFirst {
			devCookies = append(devCookies, musicDev, baseDev)
		} else {
			devCookies = append(devCookies, baseDev, musicDev)
		}
		want := "S=" + musicVal
		if got := youtubeHeader(devCookies, now); got != want {
			t.Fatalf("youtubeHeader = %q, want %q", got, want)
		}
		if hasSession([]devtoolsCookie{{Name: "SAPISID", Value: "v", Domain: otherDomain, Path: "/"}}) {
			t.Fatalf("hasSession accepted %s", otherDomain)
		}
		if hasSession([]devtoolsCookie{{Name: "SAPISID", Value: "v", Domain: "music.youtube.com", Path: subPath}}) {
			t.Fatalf("hasSession accepted path %s", subPath)
		}
		if !hasSession([]devtoolsCookie{{Name: "SAPISID", Value: "v", Domain: "music.youtube.com", Path: "/"}}) {
			t.Fatal("hasSession rejected music.youtube.com root cookie")
		}
	})
}
