package listenbrainz

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/elianiva/meiro/internal/lastfm"
)

func TestRootAcceptsWhatPeopleType(t *testing.T) {
	for in, want := range map[string]string{
		"":                                       DefaultRoot,
		"https://api.listenbrainz.org/1/":        DefaultRoot,
		"listen.example.org":                     "https://listen.example.org",
		"http://10.0.0.2:4110/apis/listenbrainz": "http://10.0.0.2:4110/apis/listenbrainz",
		"https://koito.example/apis/listenbrainz/1": "https://koito.example/apis/listenbrainz",
		"https://example.org/1a":                    "https://example.org/1a",
	} {
		if got, err := Root(in); err != nil || got != want {
			t.Errorf("Root(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	if got, _ := Root("  listen.example.org/  "); got != "https://listen.example.org" {
		t.Errorf("surrounding spaces were kept: %q", got)
	}
	for _, in := range []string{"ftp://example.org", "https://", "https://example.org/?token=x"} {
		if got, err := Root(in); err == nil {
			t.Errorf("Root(%q) = %q, want an error", in, got)
		}
	}
}

type request struct {
	method, path, auth string
	body               map[string]any
}

func server(t *testing.T, status int, reply string) (*Client, *[]request) {
	var got []request
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		req := request{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization")}
		_ = json.Unmarshal(data, &req.body)
		got = append(got, req)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(s.Close)
	return &Client{Root: s.URL + "/apis/listenbrainz", Version: "1.2.3"}, &got
}

func TestSubmitSendsOneListenAsSingleAndMoreAsImport(t *testing.T) {
	c, got := server(t, http.StatusOK, `{"status":"ok"}`)
	started := time.Unix(1700000000, 0)
	one := lastfm.Scrobble{Track: lastfm.Track{Artist: "A", Title: "One", Album: "Al", Duration: 215 * time.Second}, Started: started}
	two := lastfm.Scrobble{Track: lastfm.Track{Artist: "B", Title: "Two"}, Started: started.Add(time.Minute)}
	if err := c.Submit(context.Background(), "TOK", []lastfm.Scrobble{one}); err != nil {
		t.Fatal(err)
	}
	if err := c.Submit(context.Background(), "TOK", []lastfm.Scrobble{one, two}); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 2 {
		t.Fatalf("%d requests", len(*got))
	}
	first := (*got)[0]
	if first.method != http.MethodPost || first.path != "/apis/listenbrainz/1/submit-listens" || first.auth != "Token TOK" {
		t.Errorf("request = %s %s %q", first.method, first.path, first.auth)
	}
	if first.body["listen_type"] != "single" || (*got)[1].body["listen_type"] != "import" {
		t.Errorf("listen types %v and %v", first.body["listen_type"], (*got)[1].body["listen_type"])
	}
	payload := first.body["payload"].([]any)[0].(map[string]any)
	meta := payload["track_metadata"].(map[string]any)
	info := meta["additional_info"].(map[string]any)
	if payload["listened_at"] != 1700000000.0 || meta["artist_name"] != "A" || meta["track_name"] != "One" || meta["release_name"] != "Al" ||
		info["duration_ms"] != 215000.0 || info["submission_client"] != "Meiro" || info["submission_client_version"] != "1.2.3" {
		t.Errorf("listen = %v", payload)
	}
	second := (*got)[1].body["payload"].([]any)[1].(map[string]any)
	if second["listened_at"] != 1700000060.0 {
		t.Errorf("second listen = %v", second)
	}
	if _, has := second["track_metadata"].(map[string]any)["release_name"]; has {
		t.Error("an empty album was sent")
	}
}

func TestPlayingNowHasNoTimestamp(t *testing.T) {
	c, got := server(t, http.StatusOK, `{"status":"ok"}`)
	if err := c.PlayingNow(context.Background(), "TOK", lastfm.Track{Artist: "A", Title: "One"}); err != nil {
		t.Fatal(err)
	}
	body := (*got)[0].body
	listen := body["payload"].([]any)[0].(map[string]any)
	if body["listen_type"] != "playing_now" || listen["listened_at"] != nil {
		t.Errorf("body = %v", body)
	}
}

func TestValidateTokenNamesTheUser(t *testing.T) {
	c, got := server(t, http.StatusOK, `{"code":200,"message":"Token valid.","valid":true,"user_name":"neo"}`)
	user, err := c.ValidateToken(context.Background(), "TOK")
	if err != nil || user != "neo" {
		t.Errorf("user %q, %v", user, err)
	}
	if r := (*got)[0]; r.method != http.MethodGet || r.path != "/apis/listenbrainz/1/validate-token" || r.auth != "Token TOK" {
		t.Errorf("request = %+v", r)
	}

	c, _ = server(t, http.StatusOK, `{"code":200,"message":"Token invalid.","valid":false}`)
	if _, err := c.ValidateToken(context.Background(), "BAD"); !InvalidToken(err) {
		t.Errorf("an invalid token gave %v", err)
	}
}

func TestErrorsSayWhetherToRetry(t *testing.T) {
	for _, tc := range []struct {
		status           int
		invalid, retries bool
	}{
		{http.StatusUnauthorized, true, false},
		{http.StatusBadRequest, false, false},
		{http.StatusTooManyRequests, false, true},
		{http.StatusServiceUnavailable, false, true},
	} {
		c, _ := server(t, tc.status, `{"code":0,"error":"no"}`)
		err := c.Submit(context.Background(), "TOK", []lastfm.Scrobble{{Track: lastfm.Track{Artist: "A", Title: "T"}, Started: time.Unix(1, 0)}})
		var e *Error
		if !errors.As(err, &e) || e.Message != "no" || InvalidToken(err) != tc.invalid || Transient(err) != tc.retries {
			t.Errorf("HTTP %d: %v, invalid %t, transient %t", tc.status, err, InvalidToken(err), Transient(err))
		}
	}
	if !Transient(errors.New("connection refused")) || Transient(context.Canceled) {
		t.Error("a network failure retries; a cancelled call does not")
	}
}
