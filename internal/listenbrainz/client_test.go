package listenbrainz

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/lastfm"
	"pgregory.net/rapid"
)

type request struct {
	route string
	body  map[string]any
}

func server(t *rapid.T, status int, reply string) (*Client, *[]request) {
	var got []request
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := request{r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization"), nil}
		_ = json.NewDecoder(r.Body).Decode(&req.body)
		got = append(got, req)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(s.Close)
	return &Client{Root: s.URL + "/apis/listenbrainz", Version: "1.2.3"}, &got
}

func TestRootNormalizesWhatPeopleType(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		host := rapid.StringMatching(`[a-z][a-z0-9]{0,5}\.example`).Draw(t, "host")
		form := rapid.SampledFrom([][2]string{{"http://%s/api", "http://%s/api"}, {"%s/1/", "https://%s"}, {"  %s  ", "https://%s"}, {"https://%s/listenbrainz/1", "https://%s/listenbrainz"}, {"ftp://%s", ""}, {"https://%s?x=1", ""}}).Draw(t, "form")
		raw, want := strings.ReplaceAll(form[0], "%s", host), strings.ReplaceAll(form[1], "%s", host)
		if got, err := Root(raw); want == "" && err == nil || want != "" && (err != nil || got != want) {
			t.Fatalf("Root(%q) = %q, %v", raw, got, err)
		}
	})
}

func TestSubmitBuildsSingleImportAndPlayingNowPayloads(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		kind := rapid.SampledFrom([]string{"single", "import", "playing_now"}).Draw(t, "kind")
		n := rapid.IntRange(2, 5).Draw(t, "n")
		if kind != "import" {
			n = 1
		}
		plays := make([]lastfm.Scrobble, n)
		for i := range plays {
			plays[i] = lastfm.Scrobble{Track: lastfm.Track{Artist: rapid.String().Draw(t, "artist"), Title: rapid.String().Draw(t, "title"), Album: rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ ")), 1, 8, -1).Draw(t, "album"), Duration: time.Duration(rapid.IntRange(1, 500).Draw(t, "sec")) * time.Second}, Started: time.Unix(rapid.Int64Range(1, 2_000_000_000).Draw(t, "at"), 0)}
		}
		c, got := server(t, http.StatusOK, `{"status":"ok"}`)
		err := func() error {
			if kind == "playing_now" {
				return c.PlayingNow(context.Background(), "TOK", plays[0].Track)
			}
			return c.Submit(context.Background(), "TOK", plays)
		}()
		body := (*got)[0].body
		payload := body["payload"].([]any)
		if err != nil || len(*got) != 1 || (*got)[0].route != "POST /apis/listenbrainz/1/submit-listens Token TOK" || body["listen_type"] != kind || len(payload) != len(plays) {
			t.Fatalf("err = %v, body = %v", err, body)
		}
		for i, play := range plays {
			info := map[string]any{"duration_ms": float64(play.Duration.Milliseconds()), "media_player": "Meiro", "submission_client": "Meiro", "submission_client_version": c.Version, "music_service": "music.youtube.com"}
			meta := map[string]any{"artist_name": play.Artist, "track_name": play.Title, "release_name": play.Album, "additional_info": info}
			listen := payload[i].(map[string]any)
			var wantAt any
			wantLen := 1
			if kind != "playing_now" {
				wantAt, wantLen = float64(play.Started.Unix()), 2
			}
			if listen["listened_at"] != wantAt || len(listen) != wantLen || !reflect.DeepEqual(listen["track_metadata"], meta) {
				t.Fatalf("listen %d = %v", i, listen)
			}
		}
	})
}

func TestValidateTokenNamesTheUser(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		valid, user := rapid.Bool().Draw(t, "valid"), rapid.String().Draw(t, "user")
		reply, _ := json.Marshal(map[string]any{"valid": valid, "user_name": user})
		c, _ := server(t, http.StatusOK, string(reply))
		got, err := c.ValidateToken(context.Background(), "TOK")
		if (err == nil) != valid || (valid && got != user) || (!valid && (!InvalidToken(err) || got != "")) {
			t.Fatalf("user = %q, %v", got, err)
		}
	})
}

func TestErrorsSayWhetherToRetry(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		status := rapid.OneOf(rapid.SampledFrom([]int{401, 400, 429, 503}), rapid.IntRange(400, 599)).Draw(t, "status")
		c, _ := server(t, status, `{"error":"no"}`)
		err := c.Submit(context.Background(), "TOK", []lastfm.Scrobble{{Track: lastfm.Track{Artist: "A", Title: "T"}, Started: time.Unix(1, 0)}})
		var e *Error
		ok := errors.As(err, &e)
		if !ok || e.Status != status || e.Message != "no" || InvalidToken(err) != (status == http.StatusUnauthorized) || Transient(err) != (status >= 500 || status == http.StatusTooManyRequests) || !Transient(errors.New("connection refused")) || Transient(context.Canceled) || Transient(nil) || InvalidToken(errors.New("x")) {
			t.Fatalf("HTTP %d: %v, error %+v, invalid %t, transient %t", status, err, e, InvalidToken(err), Transient(err))
		}
	})
}
