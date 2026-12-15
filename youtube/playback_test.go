package youtube

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestParseLoudnessReadsMetadataOrRejects(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		status, kind := rapid.SampledFrom([]string{"OK", "UNPLAYABLE", ""}).Draw(t, "status"), rapid.SampledFrom([]string{"full", "missing", "malformed"}).Draw(t, "kind")
		loud, perceptual := rapid.OneOf(rapid.Just(0), rapid.IntRange(1, 60), rapid.IntRange(-60, -1)).Draw(t, "loud"), rapid.OneOf(rapid.Just(0), rapid.IntRange(1, 60), rapid.IntRange(-60, -1)).Draw(t, "perceptual")
		body := map[string]string{"full": fmt.Sprintf(`{"playabilityStatus":{"status":%q},"playerConfig":{"audioConfig":{"loudnessDb":%d,"perceptualLoudnessDb":%d}}}`, status, loud, perceptual), "missing": fmt.Sprintf(`{"playabilityStatus":{"status":%q}}`, status), "malformed": `not json`}[kind]
		got, err := parseLoudness([]byte(body))
		if kind != "full" {
			loud, perceptual = 0, 0
		}
		wantErr := kind == "malformed" || status == "UNPLAYABLE" || (loud == 0 && perceptual == 0)
		want := float64(0)
		if !wantErr {
			want = float64(perceptual)
			if loud != 0 {
				want = float64(loud)
			}
		}
		if (err != nil) != wantErr || got.LoudnessDB != want {
			t.Fatalf("kind=%s status=%q loud=%d perceptual=%d: got %+v, %v; want %v, err=%t", kind, status, loud, perceptual, got, err, want, wantErr)
		}
	})
}

// xtags encodes an audio content tag the way YouTube sends it: a protobuf
// entry {1: "acont", 2: value} inside the outer list, in unpadded base64url.
func xtags(value string) string {
	entry := "\n\x05acont\x12" + string(rune(len(value))) + value
	return base64.RawURLEncoding.EncodeToString([]byte("\n" + string(rune(len(entry))) + entry))
}

func TestParseAudioStreamPrefersTheOriginalOpusTrack(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		status := rapid.SampledFrom([]string{"OK", "OK", "OK", "LOGIN_REQUIRED"}).Draw(t, "status")
		type drawn struct {
			url, mime, acont   string
			bitrate, ms, track int
		}
		var formats []string
		var playable []drawn
		for i := range rapid.IntRange(0, 6).Draw(t, "formats") {
			f := drawn{
				url:     fmt.Sprintf("https://v/%d", i),
				mime:    rapid.SampledFrom([]string{"audio/webm; codecs=\"opus\"", "audio/mp4; codecs=\"mp4a.40.2\"", "video/mp4"}).Draw(t, "mime"),
				acont:   rapid.SampledFrom([]string{"", "original", "dubbed-auto"}).Draw(t, "acont"),
				bitrate: rapid.IntRange(0, 300000).Draw(t, "bitrate"),
				ms:      rapid.IntRange(1, 600000).Draw(t, "ms"),
				track:   rapid.IntRange(0, 2).Draw(t, "track"),
			}
			urlPresent, drc := rapid.IntRange(0, 3).Draw(t, "url") > 0, rapid.IntRange(0, 3).Draw(t, "drc") == 0
			fields := fmt.Sprintf(`"mimeType":%q,"bitrate":%d,"isDrc":%t,"approxDurationMs":"%d"`, f.mime, f.bitrate, drc, f.ms)
			if urlPresent {
				fields += fmt.Sprintf(`,"url":%q`, f.url)
			}
			if f.acont != "" {
				fields += fmt.Sprintf(`,"xtags":%q`, xtags(f.acont))
			}
			fields += map[int]string{0: "", 1: `,"audioTrack":{"audioIsDefault":true}`, 2: `,"audioTrack":{"audioIsDefault":false}`}[f.track]
			formats = append(formats, "{"+fields+"}")
			if strings.HasPrefix(f.mime, "audio/") && urlPresent && !drc {
				playable = append(playable, f)
			}
		}
		// The original recording wins, then YouTube's default track, then any.
		candidates := playable
		for _, keep := range []func(drawn) bool{
			func(f drawn) bool { return f.acont == "original" },
			func(f drawn) bool { return f.track == 1 },
		} {
			var kept []drawn
			for _, f := range playable {
				if keep(f) {
					kept = append(kept, f)
				}
			}
			if len(kept) > 0 {
				candidates = kept
				break
			}
		}
		// Within them, Opus beats AAC at any bitrate; the first of equals wins.
		var want *drawn
		for i, f := range candidates {
			opus := strings.HasPrefix(f.mime, "audio/webm")
			if want == nil {
				want = &candidates[i]
				continue
			}
			wantOpus := strings.HasPrefix(want.mime, "audio/webm")
			if opus && !wantOpus || opus == wantOpus && f.bitrate > want.bitrate {
				want = &candidates[i]
			}
		}
		wantURL, wantMS := "", 0
		if status == "OK" && want != nil {
			wantURL, wantMS = want.url, want.ms
		}
		gotURL, length, err := parseAudioStream([]byte(fmt.Sprintf(`{"playabilityStatus":{"status":%q},"streamingData":{"adaptiveFormats":[%s]}}`, status, strings.Join(formats, ","))), nil)
		if (err != nil) != (wantURL == "") || gotURL != wantURL || length.Milliseconds() != int64(wantMS) {
			t.Fatalf("status=%q formats=%s: got %q %dms %v; want %q %dms", status, strings.Join(formats, ","), gotURL, length.Milliseconds(), err, wantURL, wantMS)
		}
	})
}

func TestAudioStreamAsksVisionOSAndProbesMedia(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		suffix := rapid.StringMatching(`[A-Za-z0-9]{1,8}`).Draw(t, "suffix")
		video, visitor, media, refuse := "vid-"+suffix, "V"+suffix, "https://media.test/m"+suffix, rapid.Bool().Draw(t, "refuse")
		calls, playerBody, playerVisitor, probeRange := []string{}, "", "", ""
		client := NewClient(Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls = append(calls, r.URL.Path)
			data := []byte{}
			if r.Body != nil {
				data, _ = io.ReadAll(r.Body)
			}
			body := fmt.Sprintf(`{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"mimeType":"audio/webm","bitrate":1,"url":%q,"approxDurationMs":"2000"}]}}`, media)
			status := http.StatusOK
			switch r.URL.Path {
			case "/youtubei/v1/player":
				playerBody, playerVisitor = string(data), r.Header.Get("X-Goog-Visitor-Id")
			case "/m" + suffix:
				probeRange = r.Header.Get("Range")
				status = http.StatusPartialContent
				if refuse {
					status = http.StatusForbidden
				}
			case "/youtubei/v1/visitor_id":
				body = fmt.Sprintf(`{"responseContext":{"visitorData":%q}}`, visitor)
			}
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		gotURL, length, err := client.AudioStream(context.Background(), video)
		if (err != nil) != refuse || (!refuse && (gotURL != media || length.Milliseconds() != 2000)) || len(calls) != 3 || calls[0] != "/youtubei/v1/visitor_id" || calls[1] != "/youtubei/v1/player" || calls[2] != "/m"+suffix || playerVisitor != visitor || probeRange != "bytes=0-0" || !strings.Contains(playerBody, `"clientName":"VISIONOS"`) || !strings.Contains(playerBody, fmt.Sprintf(`"videoId":%q`, video)) || !strings.Contains(playerBody, fmt.Sprintf(`"visitorData":%q`, visitor)) {
			t.Fatalf("refuse=%t got %q %dms %v calls=%v visitor=%q range=%q body=%s", refuse, gotURL, length.Milliseconds(), err, calls, playerVisitor, probeRange, playerBody)
		}
	})
}

// shoutBack solves a challenge by upper-casing the signature and reversing n.
type shoutBack struct{ sts int }

func (s shoutBack) SignatureTimestamp() int          { return s.sts }
func (shoutBack) Signature(v string) (string, error) { return strings.ToUpper(v), nil }
func (shoutBack) N(v string) (string, error) {
	r := []rune(v)
	slices.Reverse(r)
	return string(r), nil
}

func TestTVAudioStreamSolvesTheSignatureAndN(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sig, n := rapid.StringMatching(`[a-z0-9]{1,20}`).Draw(t, "sig"), rapid.StringMatching(`[A-Za-z0-9_-]{1,20}`).Draw(t, "n")
		param, sts := rapid.SampledFrom([]string{"", "sig", "lsig"}).Draw(t, "sp"), rapid.IntRange(10000, 99999).Draw(t, "sts")
		ciphered := rapid.Bool().Draw(t, "ciphered")
		media := "https://media.test/m?id=1&n=" + url.QueryEscape(n)
		format := fmt.Sprintf(`"url":%q`, media)
		if ciphered {
			cipher := url.Values{"s": {sig}, "url": {media}}
			if param != "" {
				cipher.Set("sp", param)
			}
			format = fmt.Sprintf(`"signatureCipher":%q`, cipher.Encode())
		}
		reversed := []rune(n)
		slices.Reverse(reversed)
		playerBody, probed := "", url.Values(nil)
		client := NewClient(Options{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			data := []byte{}
			if r.Body != nil {
				data, _ = io.ReadAll(r.Body)
			}
			body, status := `{"responseContext":{"visitorData":"V"}}`, http.StatusOK
			switch r.URL.Path {
			case "/youtubei/v1/player":
				playerBody = string(data)
				body = `{"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"mimeType":"audio/webm","bitrate":1,"approxDurationMs":"2000",` + format + `}]}}`
			case "/m":
				probed, status = r.URL.Query(), http.StatusPartialContent
			}
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		got, length, err := client.TVAudioStream(context.Background(), "vid", shoutBack{sts})
		if err != nil || length.Milliseconds() != 2000 {
			t.Fatalf("got %q %v %v", got, length, err)
		}
		if !strings.Contains(playerBody, `"clientName":"TVHTML5"`) || !strings.Contains(playerBody, fmt.Sprintf(`"signatureTimestamp":%d`, sts)) {
			t.Fatalf("player request %s lacks the TV client or signature timestamp %d", playerBody, sts)
		}
		wantSig := map[bool]string{true: strings.ToUpper(sig)}[ciphered]
		key := param
		if key == "" {
			key = "signature"
		}
		if probed.Get("n") != string(reversed) || probed.Get("id") != "1" || probed.Get(key) != wantSig {
			t.Fatalf("ciphered=%t sp=%q: probed %v; want n=%q %s=%q", ciphered, param, probed, string(reversed), key, wantSig)
		}
	})
}
