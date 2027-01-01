package report

import (
	"cmp"
	"net/url"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func TestParseFFmpegAndYtDlp(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		ver := tear.StringMatching(`[0-9][0-9a-zA-Z.\-]*`).Draw(t, "version")
		good := "ffmpeg version " + ver + tear.SampledFrom([]string{"", " Copyright", "\nsecond line"}).Draw(t, "tail")
		bad := tear.SampledFrom([]string{"", "ffmpeg", "ffmpeg version", "ffmpeg version ", "FFmpeg version 1", "ffmpeg\nversion 1", "x" + tear.String().Draw(t, "junk")}).Draw(t, "bad")
		ws := tear.SampledFrom([]string{" ", "\t", "\n"}).Draw(t, "ws")
		if ffGood, ffBad, yt := ParseFFmpeg(good), ParseFFmpeg(bad), ParseYtDlp(ws+"2025.01.15"+ws+"\nsecond"); ffGood != ver || ffBad != "" || yt != "2025.01.15" {
			t.Fatalf("ParseFFmpeg(%q) = %q (want %q), ParseFFmpeg(%q) = %q (want empty), ParseYtDlp = %q", good, ffGood, ver, bad, ffBad, yt)
		}
	})
}

func TestURLCarriesTheFormFields(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		i := Info{App: tear.StringN(0, 3, 5).Draw(t, "app"), OS: tear.StringN(0, 3, 5).Draw(t, "os"), Arch: tear.StringN(0, 3, 5).Draw(t, "arch"), YtDlp: tear.StringN(0, 3, 5).Draw(t, "yt"), FFmpeg: tear.StringN(0, 3, 5).Draw(t, "ff")}
		want := issuesURL + "?" + url.Values{"template": {"bug_report.yml"}, "version": {cmp.Or(i.App, "development build")}, "os-version": {i.OS + " " + i.Arch}, "tools": {"yt-dlp: " + cmp.Or(i.YtDlp, Unknown) + "\nffmpeg: " + cmp.Or(i.FFmpeg, Unknown)}}.Encode()
		if got := i.URL(); got != want {
			t.Fatalf("URL = %q, want %q", got, want)
		}
	})
}
