package together

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func TestHostAndListenerTalkToTheRoom(t *testing.T) {
	received := make(chan Playback, 4)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /rooms", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":"ABC234","token":"secret"}`))
	})
	mux.HandleFunc("GET /rooms/{code}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("code") != "ABC234" {
			http.Error(w, "No room with this code", http.StatusNotFound)
			return
		}
		websocket.Handler(func(ws *websocket.Conn) {
			if ws.Request().URL.Query().Get("token") == "secret" {
				var p Playback
				for websocket.JSON.Receive(ws, &p) == nil {
					received <- p
				}
				return
			}
			_ = websocket.JSON.Send(ws, map[string]any{"type": "state", "track": map[string]string{"videoId": "dQw4w9WgXcQ"}, "playing": true, "position": 12.5})
			_ = websocket.JSON.Send(ws, map[string]any{"type": "listeners", "count": 2})
		}).ServeHTTP(w, r)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	room, err := Create(ctx, server.Client(), server.URL+"/")
	if err != nil || room != (Room{"ABC234", "secret"}) {
		t.Fatalf("Create = %+v, %v", room, err)
	}

	host, err := Join(ctx, server.URL, room.Code, room.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	// Only the newest playback is sent when the writer has not caught up.
	host.Publish(Playback{Position: 1})
	host.Publish(Playback{Track: &Track{VideoID: "dQw4w9WgXcQ"}, Playing: true, Position: 2})
	go func() { _ = host.Write() }()
	select {
	case p := <-received:
		if p.Track == nil || p.Track.VideoID != "dQw4w9WgXcQ" || !p.Playing || p.Position != 2 {
			t.Fatalf("server received %+v", p)
		}
	case <-ctx.Done():
		t.Fatal("the host's playback never arrived")
	}

	listener, err := Join(ctx, server.URL, "ABC234", "")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	state, err := listener.Read()
	if err != nil || state.Type != "state" || state.Track.VideoID != "dQw4w9WgXcQ" || state.Position != 12.5 {
		t.Fatalf("first message = %+v, %v", state, err)
	}
	count, err := listener.Read()
	if err != nil || count.Type != "listeners" || count.Count != 2 {
		t.Fatalf("second message = %+v, %v", count, err)
	}

	if _, err := Join(ctx, server.URL, "ZZZ999", ""); err == nil || err.Error() != "no room with this code, or the room is full" {
		t.Fatalf("joining a missing room: %v", err)
	}
}

func TestNormalizeCode(t *testing.T) {
	for _, c := range []struct {
		input string
		want  bool
	}{{" abc 234 ", true}, {"ABC23", false}, {"ABCI23", false}, {"ABC2340", false}} {
		if _, ok := NormalizeCode(c.input); ok != c.want {
			t.Errorf("NormalizeCode(%q) ok = %v, want %v", c.input, ok, c.want)
		}
	}
	if code, _ := NormalizeCode("abc 234"); code != "ABC234" {
		t.Errorf("NormalizeCode = %q", code)
	}
}
