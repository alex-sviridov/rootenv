package exec

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexsviridov/linuxlab/relay/pkg/relaybase"
	"github.com/coder/websocket"
	"k8s.io/client-go/tools/remotecommand"
)

// openExecer reports when a terminal opens and keeps it open until its context is cancelled.
type openExecer struct{ opened chan struct{} }

func (o openExecer) Exec(ctx context.Context, _ Target, _ io.Reader, _ io.Writer, _ <-chan remotecommand.TerminalSize) error {
	o.opened <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

func openTerminal(t *testing.T, b *Backend, s relaybase.Session) <-chan error {
	t.Helper()
	ended := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ended <- b.Serve(r.Context(), conn, s)
		_ = conn.CloseNow()
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return ended
}

func wantFinished(t *testing.T, ended <-chan error) {
	t.Helper()
	select {
	case err := <-ended:
		if !errors.Is(err, relaybase.ErrFinished) {
			t.Errorf("the terminal ended with %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Error("the terminal is still open")
	}
}

func TestSessions_close_all_terminals_of_a_finished_lab(t *testing.T) {
	sessions := NewSessions(func(string) bool { return false })
	execer := openExecer{opened: make(chan struct{}, 3)}
	b := &Backend{Execer: execer, Sessions: sessions}
	first := openTerminal(t, b, relaybase.Session{AttemptID: "mine", Asset: "main"})
	second := openTerminal(t, b, relaybase.Session{AttemptID: "mine", Asset: "other"})
	foreign := openTerminal(t, b, relaybase.Session{AttemptID: "foreign", Asset: "main"})
	for range 3 {
		<-execer.opened
	}

	sessions.Close("mine")
	wantFinished(t, first)
	wantFinished(t, second)
	select {
	case err := <-foreign:
		t.Errorf("the terminal of another lab ended: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	if len(sessions.open) != 1 {
		t.Errorf("%d labs are remembered, want 1", len(sessions.open))
	}
}

func TestBackend_opens_no_terminal_in_a_finished_lab(t *testing.T) {
	b := &Backend{Execer: openExecer{}, Sessions: NewSessions(func(string) bool { return false })}
	wantFinished(t, openTerminal(t, b, relaybase.Session{AttemptID: "mine", Finished: true}))
}

// A lab may be finished at any moment while its terminal opens.
func TestSessions_miss_no_terminal(t *testing.T) {
	for range 2000 {
		var finished atomic.Bool
		sessions := NewSessions(func(string) bool { return finished.Load() })
		go func() {
			finished.Store(true)
			sessions.Close("mine")
		}()
		ctx, end := sessions.start(context.Background(), "mine")
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
			t.Fatal("the terminal stays open")
		}
		end()
	}
}
