package grader

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/alexsviridov/linuxlab/relay/pkg/relaybase"
	"github.com/coder/websocket"
)

type fakeStore struct {
	mu       sync.Mutex
	tasks    []Task
	passed   map[string][]string
	failSave bool
}

func (s *fakeStore) Load(_ context.Context, attemptID string) ([]Task, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if attemptID == "missing" {
		return nil, nil, errors.New("not found")
	}
	return s.tasks, s.passed[attemptID], nil
}

func (s *fakeStore) Save(_ context.Context, attemptID string, passed []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failSave {
		return errors.New("api server is down")
	}
	s.passed[attemptID] = slices.Clone(passed)
	return nil
}

func (s *fakeStore) saved(attemptID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.passed[attemptID]
}

func (s *fakeStore) setFailSave(fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failSave = fail
}

type fixture struct {
	t       *testing.T
	backend *Backend
	store   *fakeStore
	ws      string
	tcp     string
}

func newFixture(t *testing.T, tasks ...Task) *fixture {
	t.Helper()
	return newFixtureWithChecker(t, nil, tasks...)
}

func newFixtureWithChecker(t *testing.T, checker Checker, tasks ...Task) *fixture {
	t.Helper()
	store := &fakeStore{tasks: tasks, passed: map[string][]string{}}
	backend := NewBackend(store, checker)
	backend.checkRetry = 10 * time.Millisecond

	mux := http.NewServeMux()
	mux.HandleFunc("/{attempt}", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = backend.Serve(r.Context(), conn, relaybase.Session{AttemptID: r.PathValue("attempt")})
		_ = conn.CloseNow()
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go backend.ServeTerminals(ln)
	return &fixture{t: t, backend: backend, store: store, ws: srv.URL, tcp: ln.Addr().String()}
}

// browser connects a client that receives grades.
func (f *fixture) browser(attemptID string) *websocket.Conn {
	f.t.Helper()
	conn, _, err := websocket.Dial(context.Background(), f.ws+"/"+attemptID, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

// terminal connects like relay-exec does and sends output.
func (f *fixture) terminal(attemptID, asset, output string) net.Conn {
	f.t.Helper()
	conn, err := net.Dial("tcp", f.tcp)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = conn.Close() })
	header, _ := json.Marshal(map[string]string{"attempt": attemptID, "asset": asset})
	f.send(conn, string(header)+"\n"+output)
	return conn
}

func (f *fixture) send(conn net.Conn, output string) {
	f.t.Helper()
	if _, err := conn.Write([]byte(output)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) wantGrades(conn *websocket.Conn, want map[string]bool) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, msg, err := conn.Read(ctx)
	if err != nil {
		f.t.Fatalf("no grades received: %v", err)
	}
	var got map[string]bool
	if err := json.Unmarshal(msg, &got); err != nil {
		f.t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		f.t.Errorf("grades = %v, want %v", got, want)
	}
}

func (f *fixture) eventually(what string, check func() bool) {
	f.t.Helper()
	for range 200 {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("timeout waiting: %s", what)
}

func (f *fixture) attemptCount() int {
	f.backend.mu.Lock()
	defer f.backend.mu.Unlock()
	return len(f.backend.attempts)
}

func TestGrading(t *testing.T) {
	f := newFixture(t,
		Task{ID: "main", Type: "term", Asset: "main", Template: `chown\s+bob`},
		Task{ID: "any", Type: "term", Template: "hello"},
		Task{ID: "invalid", Type: "term", Template: "(unclosed"},
		Task{ID: "unknown", Type: "gui", Template: "hello"},
	)
	client := f.browser("attempt1")
	f.wantGrades(client, map[string]bool{"main": false, "any": false, "invalid": false, "unknown": false})

	// "chown bob" on another asset must not pass the task scoped to main.
	f.terminal("attempt1", "other", "chown bob\nhello\n")
	f.wantGrades(client, map[string]bool{"main": false, "any": true, "invalid": false, "unknown": false})

	f.terminal("attempt1", "main", "$ chown bob /tmp/x\n")
	f.wantGrades(client, map[string]bool{"main": true, "any": true, "invalid": false, "unknown": false})

	if got, want := f.store.saved("attempt1"), []string{"main", "any"}; !reflect.DeepEqual(got, want) {
		t.Errorf("saved = %v, want %v", got, want)
	}
}

func TestAttempts_are_isolated(t *testing.T) {
	f := newFixture(t, Task{ID: "1.1", Type: "term", Template: "DONE"})
	other := f.browser("attempt2")
	f.wantGrades(other, map[string]bool{"1.1": false})

	f.terminal("attempt1", "main", "DONE\n")
	f.eventually("attempt1 to pass", func() bool { return f.store.saved("attempt1") != nil })

	if got := f.store.saved("attempt2"); got != nil {
		t.Errorf("attempt2 passed %v through another attempt's terminal", got)
	}
	f.wantGrades(f.browser("attempt2"), map[string]bool{"1.1": false})
}

func TestPassed_tasks_survive_restart(t *testing.T) {
	f := newFixture(t, Task{ID: "1.1", Type: "term", Template: "DONE"}, Task{ID: "1.2", Type: "term", Template: "MORE"})
	f.store.passed["attempt1"] = []string{"1.1"}

	client := f.browser("attempt1")
	f.wantGrades(client, map[string]bool{"1.1": true, "1.2": false})
	f.terminal("attempt1", "main", "MORE\n")
	f.wantGrades(client, map[string]bool{"1.1": true, "1.2": true})
	if got, want := f.store.saved("attempt1"), []string{"1.1", "1.2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("saved = %v, want %v", got, want)
	}
}

func TestFailed_save_is_retried(t *testing.T) {
	f := newFixture(t, Task{ID: "1.1", Type: "term", Template: "DONE"})
	f.store.setFailSave(true)
	client := f.browser("attempt1")
	f.wantGrades(client, map[string]bool{"1.1": false})

	term := f.terminal("attempt1", "main", "DONE\n")
	f.wantGrades(client, map[string]bool{"1.1": true}) // shown even though saving failed

	f.store.setFailSave(false)
	f.send(term, "anything\n")
	f.eventually("save to be retried", func() bool { return f.store.saved("attempt1") != nil })
}

func TestState_is_released_after_last_connection(t *testing.T) {
	f := newFixture(t, Task{ID: "1.1", Type: "term", Template: "DONE"})
	client := f.browser("attempt1")
	f.wantGrades(client, map[string]bool{"1.1": false})
	term := f.terminal("attempt1", "main", "DONE\n")
	f.wantGrades(client, map[string]bool{"1.1": true})

	_ = client.CloseNow()
	time.Sleep(50 * time.Millisecond)
	if f.attemptCount() != 1 {
		t.Error("state was dropped while a terminal is open")
	}
	_ = term.Close()
	f.eventually("state to be released", func() bool { return f.attemptCount() == 0 })
}

func TestTerminal_rejects_bad_connections(t *testing.T) {
	f := newFixture(t, Task{ID: "1.1", Type: "term", Template: "DONE"})
	for name, data := range map[string]string{
		"not json":       "hello\n",
		"no attempt":     `{"asset":"main"}` + "\n",
		"unsafe attempt": `{"attempt":"../x","asset":"main"}` + "\n",
		"no asset":       `{"attempt":"attempt1"}` + "\n",
		"missing env":    `{"attempt":"missing","asset":"main"}` + "\n",
		"endless header": string(make([]byte, 64*1024)),
	} {
		t.Run(name, func(t *testing.T) {
			conn, err := net.Dial("tcp", f.tcp)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			_, _ = conn.Write([]byte(data))
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			_, err = conn.Read(make([]byte, 1))
			var timeout net.Error
			if errors.As(err, &timeout) && timeout.Timeout() {
				t.Error("connection was kept open")
			}
		})
	}
	if f.attemptCount() != 0 {
		t.Error("rejected connections left state behind")
	}
}
