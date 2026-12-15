package report

import (
	"cmp"
	"net/url"
	"testing"

	"pgregory.net/rapid"
)

func TestParseFFmpegAndYtDlp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ver := rapid.StringMatching(`[0-9][0-9a-zA-Z.\-]*`).Draw(t, "version")
		good := "ffmpeg version " + ver + rapid.SampledFrom([]string{"", " Copyright", "\nsecond line"}).Draw(t, "tail")
		bad := rapid.SampledFrom([]string{"", "ffmpeg", "ffmpeg version", "ffmpeg version ", "FFmpeg version 1", "ffmpeg\nversion 1", "x" + rapid.String().Draw(t, "junk")}).Draw(t, "bad")
		ws := rapid.SampledFrom([]string{" ", "\t", "\n"}).Draw(t, "ws")
		if ffGood, ffBad, yt := ParseFFmpeg(good), ParseFFmpeg(bad), ParseYtDlp(ws+"2025.01.15"+ws+"\nsecond"); ffGood != ver || ffBad != "" || yt != "2025.01.15" {
			t.Fatalf("ParseFFmpeg(%q) = %q (want %q), ParseFFmpeg(%q) = %q (want empty), ParseYtDlp = %q", good, ffGood, ver, bad, ffBad, yt)
		}
	})
}

func TestURLCarriesTheFormFields(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		i := Info{App: rapid.StringN(0, 3, 5).Draw(t, "app"), OS: rapid.StringN(0, 3, 5).Draw(t, "os"), Arch: rapid.StringN(0, 3, 5).Draw(t, "arch"), YtDlp: rapid.StringN(0, 3, 5).Draw(t, "yt"), FFmpeg: rapid.StringN(0, 3, 5).Draw(t, "ff")}
		want := issuesURL + "?" + url.Values{"template": {"bug_report.yml"}, "version": {cmp.Or(i.App, "development build")}, "os-version": {i.OS + " " + i.Arch}, "tools": {"yt-dlp: " + cmp.Or(i.YtDlp, Unknown) + "\nffmpeg: " + cmp.Or(i.FFmpeg, Unknown)}}.Encode()
		if got := i.URL(); got != want {
			t.Fatalf("URL = %q, want %q", got, want)
		}
	})
}
