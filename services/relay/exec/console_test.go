package exec

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeKubeVirt sends one message, collects input until it contains "exit", then drops the
// connection like KubeVirt does.
func fakeKubeVirt(t *testing.T, path chan<- string, input chan<- string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path <- r.URL.EscapedPath()
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"plain.kubevirt.io"}})
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		defer func() { _ = ws.CloseNow() }()
		_ = ws.Write(r.Context(), websocket.MessageBinary, []byte("login: "))
		var got []byte
		for !bytes.Contains(got, []byte("exit")) {
			_, data, err := ws.Read(r.Context())
			if err != nil {
				return
			}
			got = append(got, data...)
		}
		input <- string(got)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestConsole_connects_input_and_output(t *testing.T) {
	path, input := make(chan string, 1), make(chan string, 1)
	srv := fakeKubeVirt(t, path, input)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	stdin, typed := io.Pipe()
	go func() { _, _ = typed.Write([]byte("exit\r")) }()
	var stdout bytes.Buffer
	c := &Console{host: srv.URL + "/", client: srv.Client()}
	if err := c.Exec(ctx, Target{Namespace: "ns", AttemptID: "x1", Asset: "server-0"}, stdin, &stdout, nil, nil); err != nil {
		t.Errorf("a console closed by KubeVirt is not an error, got %v", err)
	}
	if got, want := <-path, "/apis/subresources.kubevirt.io/v1/namespaces/ns/virtualmachineinstances/a-x1-server-0/console"; got != want {
		t.Errorf("path: got %q, want %q", got, want)
	}
	if got, want := <-input, redraw+"exit\r"; got != want {
		t.Errorf("input: got %q, want %q", got, want)
	}
	if got := stdout.String(); got != "login: " {
		t.Errorf("output: got %q", got)
	}
}

func TestConsole_reports_a_machine_that_is_not_running(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "VMI is not running", http.StatusBadRequest)
	}))
	defer srv.Close()
	c := &Console{host: srv.URL, client: srv.Client()}
	if err := c.Exec(context.Background(), Target{}, bytes.NewReader(nil), io.Discard, nil, nil); err == nil {
		t.Error("expected an error")
	}
}

func TestConsoleURL_name_cannot_escape_its_path_segment(t *testing.T) {
	want := "https://api/apis/subresources.kubevirt.io/v1/namespaces/ns/virtualmachineinstances/a%2F..%2Fb/console"
	if got := consoleURL("https://api", "ns", "a/../b"); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
