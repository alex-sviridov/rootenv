package exec_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	relayexec "github.com/alexsviridov/linuxlab/relay/exec"
	"github.com/coder/websocket"
	"k8s.io/client-go/tools/remotecommand"
)

// recordingExecer captures what Serve passes to the underlying exec call.
type recordingExecer struct {
	resizes    []remotecommand.TerminalSize
	returnErr  error
	outputData []byte
}

func (e *recordingExecer) Exec(ctx context.Context, target relayexec.Target, stdin io.Reader, stdout, stderr io.Writer, resize <-chan remotecommand.TerminalSize) error {
	// Drain stdin and resize in background — don't block on either.
	go io.Copy(io.Discard, stdin) //nolint
	go func() {
		for sz := range resize {
			e.resizes = append(e.resizes, sz)
		}
	}()
	if e.outputData != nil {
		_, _ = stdout.Write(e.outputData)
	}
	return e.returnErr
}

func newTestBackend(ex relayexec.Execer) (*relayexec.Backend, *httptest.Server) {
	b := &relayexec.Backend{Namespace: "test-ns", Execer: ex}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		_ = b.Serve(r.Context(), conn, testSession)
	}))
	return b, srv
}

func dialTest(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	return conn
}

// TestBackend_exec_error_propagated verifies Serve returns the error from Exec.
func TestBackend_exec_error_propagated(t *testing.T) {
	want := errors.New("pod crashed")
	ex := &recordingExecer{returnErr: want}

	done := make(chan error, 1)
	b := &relayexec.Backend{Namespace: "ns", Execer: ex}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _ := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		done <- b.Serve(r.Context(), conn, testSession)
	}))
	defer srv.Close()

	conn := dialTest(t, srv)
	defer func() { _ = conn.CloseNow() }()

	select {
	case got := <-done:
		if !errors.Is(got, want) {
			t.Errorf("Serve error: got %v, want %v", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for Serve to return")
	}
}

// TestBackend_stdin_forwarded verifies client input reaches the exec stdin.
func TestBackend_stdin_forwarded(t *testing.T) {
	// stdinExecer reads all stdin before returning so we can inspect it.
	ex := &stdinCaptureExecer{done: make(chan struct{})}
	_, srv := newTestBackend(ex)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	if err := conn.Write(ctx, websocket.MessageBinary, []byte("ls -la\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = conn.CloseNow()

	select {
	case <-ex.done:
	case <-ctx.Done():
		t.Fatal("timeout waiting for exec to finish")
	}
	if !bytes.Contains(ex.stdinData, []byte("ls -la\n")) {
		t.Errorf("stdin not forwarded: got %q", ex.stdinData)
	}
}

// TestBackend_resize_decoded verifies resize frames are decoded and forwarded correctly.
func TestBackend_resize_decoded(t *testing.T) {
	resizeDone := make(chan []remotecommand.TerminalSize, 1)
	ex := &blockingExecer{resizeDone: resizeDone}

	_, srv := newTestBackend(ex)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	// send resize: cols=120, rows=40  (\x01 + uint16LE cols + uint16LE rows)
	frame := []byte{0x01, 120, 0, 40, 0}
	if err := conn.Write(ctx, websocket.MessageBinary, frame); err != nil {
		t.Fatalf("write resize: %v", err)
	}
	_ = conn.CloseNow()

	select {
	case got := <-resizeDone:
		if len(got) == 0 {
			t.Fatal("no resize events received")
		}
		if got[0].Width != 120 || got[0].Height != 40 {
			t.Errorf("resize: got cols=%d rows=%d, want cols=120 rows=40", got[0].Width, got[0].Height)
		}
	case <-ctx.Done():
		t.Fatal("timeout waiting for resize")
	}
}

// TestBackend_resize_burst_keeps_the_last verifies that sizes nobody has read yet are
// replaced by newer ones and never block the terminal.
func TestBackend_resize_burst_keeps_the_last(t *testing.T) {
	// slowExecer never reads from resize until unblocked, so the channel fills.
	slow := &slowResizeExecer{unblock: make(chan struct{}), done: make(chan struct{})}
	_, srv := newTestBackend(slow)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	for i := range 3 {
		cols := uint16(80 + i)
		frame := []byte{0x01, byte(cols), 0, 24, 0}
		if err := conn.Write(ctx, websocket.MessageBinary, frame); err != nil {
			t.Fatalf("write resize %d: %v", i, err)
		}
	}

	// The ping is answered only after all frames before it have been read.
	go func() { _, _, _ = conn.Read(ctx) }()
	if err := conn.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	close(slow.unblock)
	_ = conn.CloseNow()

	select {
	case <-slow.done:
	case <-ctx.Done():
		t.Fatal("deadlock: Serve blocked on full resize channel")
	}
	if len(slow.sizes) != 1 || slow.sizes[0].Width != 82 {
		t.Errorf("got sizes %v, want only the last one, 82 columns", slow.sizes)
	}
}

// TestBackend_short_resize_frame_treated_as_stdin verifies that a frame starting
// with \x01 but shorter than 5 bytes is forwarded to stdin, not parsed as resize.
func TestBackend_short_resize_frame_treated_as_stdin(t *testing.T) {
	ex := &stdinCaptureExecer{done: make(chan struct{})}
	_, srv := newTestBackend(ex)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	// 3-byte frame starting with 0x01 — too short to be a resize frame.
	short := []byte{0x01, 0x02, 0x03}
	if err := conn.Write(ctx, websocket.MessageBinary, short); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = conn.CloseNow()

	select {
	case <-ex.done:
	case <-ctx.Done():
		t.Fatal("timeout waiting for exec to finish")
	}
	if !bytes.Equal(ex.stdinData, short) {
		t.Errorf("short \x01 frame not forwarded to stdin: got %q", ex.stdinData)
	}
}

// TestBackend_large_output_forwarded verifies chunks larger than 32 KB are
// forwarded in full across multiple WebSocket messages.
func TestBackend_large_output_forwarded(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 100*1024) // 100 KB
	ex := &fakeExecer{output: big}
	_, srv := newTestBackend(ex)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	var received []byte
	for len(received) < len(big) {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			break
		}
		received = append(received, msg...)
	}
	if !bytes.Equal(received, big) {
		t.Errorf("large output: got %d bytes, want %d bytes", len(received), len(big))
	}
}

// TestBackend_ws_disconnect_unblocks_serve verifies that closing the WebSocket
// causes Serve to return rather than hang waiting on exec.
func TestBackend_ws_disconnect_unblocks_serve(t *testing.T) {
	// hangExecer blocks until its context is cancelled.
	hang := &hangExecer{ready: make(chan struct{})}
	b := &relayexec.Backend{Namespace: "ns", Execer: hang}

	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _ := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		b.Serve(r.Context(), conn, testSession) //nolint
		close(done)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	// Wait until exec goroutine has started before disconnecting.
	select {
	case <-hang.ready:
	case <-ctx.Done():
		t.Fatal("timeout waiting for exec to start")
	}

	_ = conn.CloseNow()

	select {
	case <-done:
		// Serve returned after ws disconnect — good.
	case <-ctx.Done():
		t.Fatal("Serve did not return after WebSocket disconnect")
	}
}

// TestBackend_ws_disconnect_stops_output verifies that a program which never stops printing
// does not keep the session open after the browser is gone.
func TestBackend_ws_disconnect_stops_output(t *testing.T) {
	done := make(chan struct{})
	b := &relayexec.Backend{Namespace: "ns", Execer: noisyExecer{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _ := websocket.Accept(w, r, nil)
		_ = b.Serve(r.Context(), conn, testSession)
		close(done)
	}))
	defer srv.Close()

	_ = dialTest(t, srv).CloseNow()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not return after WebSocket disconnect")
	}
}

// --- helpers ---

// noisyExecer prints until its output is closed.
type noisyExecer struct{}

func (noisyExecer) Exec(_ context.Context, _ relayexec.Target, _ io.Reader, stdout, _ io.Writer, _ <-chan remotecommand.TerminalSize) error {
	for {
		if _, err := stdout.Write([]byte("spam\n")); err != nil {
			return err
		}
	}
}

// blockingExecer drains resize then signals completion; used to capture resize events.
type blockingExecer struct {
	resizeDone chan []remotecommand.TerminalSize
}

func (e *blockingExecer) Exec(_ context.Context, _ relayexec.Target, stdin io.Reader, _, _ io.Writer, resize <-chan remotecommand.TerminalSize) error {
	go io.Copy(io.Discard, stdin) //nolint
	var sizes []remotecommand.TerminalSize
	for sz := range resize {
		sizes = append(sizes, sz)
	}
	e.resizeDone <- sizes
	return nil
}

// stdinCaptureExecer reads all stdin before returning and signals done when finished.
type stdinCaptureExecer struct {
	stdinData []byte
	done      chan struct{}
}

func (e *stdinCaptureExecer) Exec(_ context.Context, _ relayexec.Target, stdin io.Reader, _, _ io.Writer, resize <-chan remotecommand.TerminalSize) error {
	defer close(e.done)
	go func() {
		for range resize {
		}
	}()
	e.stdinData, _ = io.ReadAll(stdin)
	return nil
}

// slowResizeExecer blocks reading from resize until unblocked.
type slowResizeExecer struct {
	sizes   []remotecommand.TerminalSize
	unblock chan struct{}
	done    chan struct{}
}

func (e *slowResizeExecer) Exec(ctx context.Context, _ relayexec.Target, stdin io.Reader, _, _ io.Writer, resize <-chan remotecommand.TerminalSize) error {
	defer close(e.done)
	go io.Copy(io.Discard, stdin) //nolint
	select {
	case <-e.unblock:
	case <-ctx.Done():
	}
	for size := range resize {
		e.sizes = append(e.sizes, size)
	}
	return nil
}

// hangExecer blocks until its context is cancelled; signals ready when entered.
type hangExecer struct {
	ready chan struct{}
}

func (e *hangExecer) Exec(ctx context.Context, _ relayexec.Target, stdin io.Reader, _, _ io.Writer, resize <-chan remotecommand.TerminalSize) error {
	go io.Copy(io.Discard, stdin) //nolint
	go func() {
		for range resize {
		}
	}()
	close(e.ready)
	<-ctx.Done()
	return ctx.Err()
}
