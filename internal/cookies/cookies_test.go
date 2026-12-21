package cookies

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func TestHeaderTakesTheCookieFromWhatWasPasted(t *testing.T) {
	for _, pasted := range []string{
		"SAPISID=a; SID=b",
		"Cookie: SAPISID=a; SID=b",
		`curl 'https://music.youtube.com/' -H 'cookie: SAPISID=a; SID=b' -H 'x: y'`,
	} {
		if got := Header(pasted); got != "SAPISID=a; SID=b" {
			t.Errorf("Header(%q) = %q", pasted, got)
		}
	}
}

func TestFromNetscapeKeepsLiveYouTubeCookies(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	file := "# Netscape HTTP Cookie File\n" +
		".youtube.com\tTRUE\t/\tTRUE\t2000000\tSAPISID\tlive\n" +
		"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t0\tSID\tsession\n" +
		".youtube.com\tTRUE\t/\tTRUE\t10\tOLD\texpired\n" +
		".example.com\tTRUE\t/\tTRUE\t0\tOTHER\tnope\n"
	got, err := fromNetscape(file, now)
	if err != nil || got != "SAPISID=live; SID=session" {
		t.Errorf("fromNetscape = %q, %v", got, err)
	}
}

func TestZenProfileRootsPointAtTheFlatpakDataDirectory(t *testing.T) {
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
}

func TestBrowserCookiesScopeToMusicYouTubeRootAndPreferSpecificity(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now := time.Unix(1_000_000, 0)
		baseVal := rapid.StringMatching(`[a-z0-9]{3,8}`).Draw(t, "baseVal")
		musicVal := rapid.StringMatching(`[a-z0-9]{3,8}`).Draw(t, "musicVal")
		otherVal := rapid.StringMatching(`[a-z0-9]{3,8}`).Draw(t, "otherVal")
		musicFirst := rapid.Bool().Draw(t, "musicFirst")
		otherDomain := rapid.SampledFrom([]string{"accounts.youtube.com", "www.youtube.com", "studio.youtube.com", "notyoutube.com"}).Draw(t, "otherDomain")
		subPath := rapid.SampledFrom([]string{"/signin", "/youtubei", "/account"}).Draw(t, "subPath")

		devCookies := []devtoolsCookie{
			{Name: "S", Value: otherVal, Domain: otherDomain, Path: "/", Expires: 2_000_000},
			{Name: "S", Value: otherVal, Domain: "music.youtube.com", Path: subPath, Expires: 2_000_000},
		}
		netscapeLines := []string{
			"# Netscape HTTP Cookie File",
			fmt.Sprintf("%s\tFALSE\t/\tTRUE\t2000000\tS\t%s", otherDomain, otherVal),
			fmt.Sprintf("music.youtube.com\tFALSE\t%s\tTRUE\t2000000\tS\t%s", subPath, otherVal),
		}
		baseDev := devtoolsCookie{Name: "S", Value: baseVal, Domain: ".youtube.com", Path: "/", Expires: 2_000_000}
		musicDev := devtoolsCookie{Name: "S", Value: musicVal, Domain: "music.youtube.com", Path: "/", Expires: 2_000_000}
		baseLine := fmt.Sprintf(".youtube.com\tTRUE\t/\tTRUE\t2000000\tS\t%s", baseVal)
		musicLine := fmt.Sprintf("music.youtube.com\tFALSE\t/\tTRUE\t2000000\tS\t%s", musicVal)
		if musicFirst {
			devCookies = append(devCookies, musicDev, baseDev)
			netscapeLines = append(netscapeLines, musicLine, baseLine)
		} else {
			devCookies = append(devCookies, baseDev, musicDev)
			netscapeLines = append(netscapeLines, baseLine, musicLine)
		}
		want := "S=" + musicVal
		if got := youtubeHeader(devCookies, now); got != want {
			t.Fatalf("youtubeHeader = %q, want %q", got, want)
		}
		if got, err := fromNetscape(strings.Join(netscapeLines, "\n"), now); err != nil || got != want {
			t.Fatalf("fromNetscape = %q, %v; want %q", got, err, want)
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
