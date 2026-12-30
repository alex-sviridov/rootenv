package exec_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	relayexec "github.com/alexsviridov/linuxlab/relay/exec"
	"github.com/alexsviridov/linuxlab/relay/pkg/relaybase"
	"github.com/coder/websocket"
	"k8s.io/client-go/tools/remotecommand"
)

var testSession = relaybase.Session{UserID: "user1", AttemptID: "attempt1", Asset: "workstation"}

type fakeExecer struct {
	output []byte
}

func (f *fakeExecer) Exec(ctx context.Context, target relayexec.Target, stdin io.Reader, stdout, stderr io.Writer, resize <-chan remotecommand.TerminalSize) error {
	if f.output != nil {
		_, _ = stdout.Write(f.output)
	}
	return nil
}

func TestBackend_routes_output_to_websocket(t *testing.T) {
	fb := &fakeExecer{output: []byte("hello from pod")}
	b := &relayexec.Backend{
		Namespace: "rootenv-labs",
		Execer:    fb,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		_ = b.Serve(r.Context(), conn, testSession)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	_, msg, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(msg) != "hello from pod" {
		t.Errorf("got %q, want %q", string(msg), "hello from pod")
	}
}

func TestBackend_resize_frame_does_not_crash(t *testing.T) {
	fb := &fakeExecer{}
	b := &relayexec.Backend{
		Namespace: "rootenv-labs",
		Execer:    fb,
	}

	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		_ = b.Serve(r.Context(), conn, testSession)
		close(done)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	// send resize frame: \x01 + cols (uint16 LE 80) + rows (uint16 LE 24)
	frame := []byte{0x01, 80, 0, 24, 0}
	if err := conn.Write(ctx, websocket.MessageBinary, frame); err != nil {
		t.Fatalf("write: %v", err)
	}

	_ = conn.CloseNow()

	select {
	case <-done:
		// Serve returned cleanly
	case <-ctx.Done():
		t.Fatal("timeout waiting for Serve to return")
	}
}

type targetExecer struct{ target chan string }

func (e *targetExecer) Exec(_ context.Context, target relayexec.Target, _ io.Reader, _, _ io.Writer, _ <-chan remotecommand.TerminalSize) error {
	e.target <- target.Namespace + "/" + target.Name()
	return nil
}

func TestBackend_execs_into_the_pod_of_the_session_attempt(t *testing.T) {
	ex := &targetExecer{target: make(chan string, 1)}
	_, srv := newTestBackend(ex)
	defer srv.Close()
	conn := dialTest(t, srv)
	defer func() { _ = conn.CloseNow() }()

	select {
	case got := <-ex.target:
		if want := "test-ns/a-attempt1-workstation"; got != want {
			t.Errorf("exec target: got %q, want %q", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("exec was not called")
	}
}

func TestBackend_forwards_output_to_grader(t *testing.T) {
	ln := listen(t)
	b := &relayexec.Backend{Namespace: "ns", Execer: &fakeExecer{output: []byte("hello\n")}, GraderAddr: ln.Addr().String()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = b.Serve(r.Context(), conn, testSession)
	}))
	defer srv.Close()
	conn := dialTest(t, srv)
	defer func() { _ = conn.CloseNow() }()

	if got, want := receive(t, ln), "{\"asset\":\"workstation\",\"attempt\":\"attempt1\"}\nhello\n"; got != want {
		t.Errorf("grader received %q, want %q", got, want)
	}
}

func TestBackend_lets_the_relay_tell_the_browser_why_a_session_ended(t *testing.T) {
	b := &relayexec.Backend{Namespace: "ns", Execer: &fakeExecer{output: []byte("bye")}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = b.Serve(r.Context(), conn, testSession)
		time.Sleep(20 * time.Millisecond) // enough for a cancelled read to drop the connection
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}))
	defer srv.Close()
	conn := dialTest(t, srv)
	defer func() { _ = conn.CloseNow() }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			if got := websocket.CloseStatus(err); got != websocket.StatusNormalClosure {
				t.Errorf("close status %d (%v), want %d", got, err, websocket.StatusNormalClosure)
			}
			return
		}
	}
}
