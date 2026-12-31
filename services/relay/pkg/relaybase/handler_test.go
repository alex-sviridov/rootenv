package relaybase

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alexsviridov/linuxlab/relay/pkg/pbclient"
	"github.com/coder/websocket"
)

// echoBackend reports each session and then holds the connection open.
type echoBackend struct {
	sessions chan Session
	err      error
	ended    chan struct{}
}

func newEchoBackend() *echoBackend {
	return &echoBackend{sessions: make(chan Session, 10), ended: make(chan struct{}, 10)}
}

func (b *echoBackend) Serve(ctx context.Context, conn *websocket.Conn, s Session) error {
	b.sessions <- s
	if b.err != nil {
		return b.err
	}
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			b.ended <- struct{}{}
			return nil
		}
	}
}

// fakeAuth knows one user, "user1" with token "good", who owns attempt1.
type fakeAuth struct{}

func (fakeAuth) Authorize(_ context.Context, token, attemptID string) (pbclient.Access, error) {
	switch {
	case token == "outage":
		return pbclient.Access{}, errors.New("pocketbase is down")
	case token != "good":
		return pbclient.Access{}, pbclient.ErrUnauthorized
	case attemptID != "attempt1":
		return pbclient.Access{}, pbclient.ErrForbidden
	}
	return pbclient.Access{UserID: "user1"}, nil
}

func newServer(t *testing.T, h *Handler) string {
	t.Helper()
	h.Authorizer = fakeAuth{}
	if h.Limiter == nil {
		h.Limiter = NewConnLimiter(10)
	}
	mux := http.NewServeMux()
	mux.Handle("/relay/exec/{attempt}/{asset}/{$}", h)
	mux.Handle("/relay/grade/{attempt}/{$}", h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func dial(t *testing.T, url, token string, header http.Header) (*websocket.Conn, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if header == nil {
		header = http.Header{}
	}
	if token != "" {
		header.Set("Cookie", "pb_auth="+token)
	}
	conn, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: header})
	if resp == nil {
		t.Fatalf("dial %s: %v", url, err)
	}
	if err == nil {
		t.Cleanup(func() { _ = conn.CloseNow() })
	}
	return conn, resp.StatusCode
}

func TestHandler_passes_session_to_backend(t *testing.T) {
	b := newEchoBackend()
	url := newServer(t, &Handler{Backend: b})

	dial(t, url+"/relay/exec/attempt1/server-0/", "good", nil)
	if got, want := <-b.sessions, (Session{UserID: "user1", AttemptID: "attempt1", Asset: "server-0"}); got != want {
		t.Errorf("session = %+v, want %+v", got, want)
	}
	dial(t, url+"/relay/grade/attempt1/", "good", nil)
	if got, want := <-b.sessions, (Session{UserID: "user1", AttemptID: "attempt1"}); got != want {
		t.Errorf("session = %+v, want %+v", got, want)
	}
}

func TestHandler_refuses_before_upgrade(t *testing.T) {
	tests := []struct {
		name, path, token string
		header            http.Header
		want              int
	}{
		{"no cookie", "/relay/exec/attempt1/main/", "", nil, 401},
		{"bad token", "/relay/exec/attempt1/main/", "bad", nil, 401},
		{"someone else's attempt", "/relay/exec/attempt2/main/", "good", nil, 403},
		{"spoofed identity headers", "/relay/exec/attempt1/main/", "", http.Header{"X-User-Id": {"user1"}, "X-Attempt-Id": {"attempt1"}}, 401},
		{"pocketbase outage", "/relay/exec/attempt1/main/", "outage", nil, 502},
		{"foreign origin", "/relay/exec/attempt1/main/", "good", http.Header{"Origin": {"https://evil.example"}}, 403},
		{"path traversal to another pod", "/relay/exec/attempt1/x%2F..%2Fa-attempt2-main/", "good", nil, 400},
		{"query in asset", "/relay/exec/attempt1/main%3Fcontainer=x/", "good", nil, 400},
		{"uppercase asset", "/relay/exec/attempt1/Main/", "good", nil, 400},
		{"trailing newline in asset", "/relay/exec/attempt1/main%0A/", "good", nil, 400},
		{"hyphen in attempt", "/relay/exec/attempt1-x/main/", "good", nil, 400},
		{"dots as attempt", "/relay/grade/%2E%2E%2Fx/", "good", nil, 400},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := newEchoBackend()
			_, status := dial(t, newServer(t, &Handler{Backend: b})+tc.path, tc.token, tc.header)
			if status != tc.want {
				t.Errorf("status = %d, want %d", status, tc.want)
			}
			if len(b.sessions) != 0 {
				t.Error("backend was called for a refused request")
			}
		})
	}
}

func TestHandler_allows_configured_origin(t *testing.T) {
	url := newServer(t, &Handler{Backend: newEchoBackend(), AllowedOrigins: []string{"dev.example"}})
	_, status := dial(t, url+"/relay/exec/attempt1/main/", "good", http.Header{"Origin": {"https://dev.example"}})
	if status != http.StatusSwitchingProtocols {
		t.Errorf("status = %d, want 101", status)
	}
}

func TestHandler_only_attempt(t *testing.T) {
	url := newServer(t, &Handler{Backend: newEchoBackend(), OnlyAttempt: "attempt9"})
	if _, status := dial(t, url+"/relay/exec/attempt1/main/", "good", nil); status != http.StatusForbidden {
		t.Errorf("status = %d, want 403 for an attempt served by another relay", status)
	}
	url = newServer(t, &Handler{Backend: newEchoBackend(), OnlyAttempt: "attempt1"})
	if _, status := dial(t, url+"/relay/exec/attempt1/main/", "good", nil); status != http.StatusSwitchingProtocols {
		t.Errorf("status = %d, want 101", status)
	}
}

func TestHandler_limits_connections_and_frees_slots(t *testing.T) {
	b := newEchoBackend()
	h := &Handler{Backend: b, Limiter: NewConnLimiter(1)}
	url := newServer(t, h) + "/relay/exec/attempt1/main/"

	first, _ := dial(t, url, "good", nil)
	if _, status := dial(t, url, "good", nil); status != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", status)
	}
	_ = first.CloseNow()
	h.active.Wait()
	if _, status := dial(t, url, "good", nil); status != http.StatusSwitchingProtocols {
		t.Errorf("status after release = %d, want 101", status)
	}
}

func TestHandler_reports_failed_session(t *testing.T) {
	b := newEchoBackend()
	b.err = errors.New("no such pod: internal details")
	conn, _ := dial(t, newServer(t, &Handler{Backend: b})+"/relay/exec/attempt1/main/", "good", nil)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _, err := conn.Read(ctx)
	if got := websocket.CloseStatus(err); got != websocket.StatusInternalError {
		t.Errorf("close status = %v, want %v", got, websocket.StatusInternalError)
	}
	if err != nil && strings.Contains(err.Error(), "internal details") {
		t.Errorf("internal error leaked to the client: %v", err)
	}
}

func TestHandler_pings(t *testing.T) {
	b := newEchoBackend()
	url := newServer(t, &Handler{Backend: b, PingInterval: 50 * time.Millisecond}) + "/relay/exec/attempt1/main/"

	alive, _ := dial(t, url, "good", nil)
	alive.CloseRead(context.Background()) // reads, and so answers pings
	select {
	case <-b.ended:
		t.Fatal("a client that answers pings was disconnected")
	case <-time.After(300 * time.Millisecond):
	}
	_ = alive.CloseNow()
	<-b.ended

	dial(t, url, "good", nil) // never reads, so never answers
	select {
	case <-b.ended:
	case <-time.After(2 * time.Second):
		t.Fatal("a client that does not answer pings was kept")
	}
}

func TestHandler_tells_the_browser_that_the_lab_is_finished(t *testing.T) {
	backend := newEchoBackend()
	backend.err = ErrFinished
	conn, _ := dial(t, newServer(t, &Handler{Backend: backend})+"/relay/exec/attempt1/main/", "good", nil)
	if conn == nil {
		t.Fatal("no connection")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != StatusFinished {
		t.Errorf("read: %v, want close code %d", err, StatusFinished)
	}
}
