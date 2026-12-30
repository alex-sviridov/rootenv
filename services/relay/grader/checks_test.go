package grader

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

type fakeChecker func(ctx context.Context, attemptID, asset string, passed func(string)) error

func (f fakeChecker) Watch(ctx context.Context, attemptID, asset string, passed func(string)) error {
	return f(ctx, attemptID, asset, passed)
}

func TestChecks_pass_only_tasks_of_their_server(t *testing.T) {
	start := make(chan struct{})
	checker := fakeChecker(func(ctx context.Context, _, asset string, passed func(string)) error {
		if asset != "main" {
			<-ctx.Done()
			return ctx.Err()
		}
		<-start
		for _, id := range []string{"other", "term", "nonsense", "main"} {
			passed(id)
		}
		<-ctx.Done()
		return ctx.Err()
	})
	f := newFixtureWithChecker(t, checker,
		Task{ID: "main", Type: "check", Asset: "main", Template: "true"},
		Task{ID: "other", Type: "check", Asset: "other", Template: "true"},
		Task{ID: "term", Type: "term", Asset: "main", Template: "DONE"},
	)
	client := f.browser("attempt1")
	f.wantGrades(client, map[string]bool{"main": false, "other": false, "term": false})
	close(start)
	f.wantGrades(client, map[string]bool{"main": true, "other": false, "term": false})
	if got, want := f.store.saved("attempt1"), []string{"main"}; !reflect.DeepEqual(got, want) {
		t.Errorf("saved = %v, want %v", got, want)
	}
}

func TestChecks_reconnect_until_everything_passed(t *testing.T) {
	var calls atomic.Int32
	checker := fakeChecker(func(_ context.Context, _, _ string, passed func(string)) error {
		if calls.Add(1) < 3 {
			return errors.New("the server is not ready")
		}
		passed("1.1")
		return nil
	})
	f := newFixtureWithChecker(t, checker, Task{ID: "1.1", Type: "check", Asset: "main"})
	client := f.browser("attempt1")
	f.wantGrades(client, map[string]bool{"1.1": false})
	f.wantGrades(client, map[string]bool{"1.1": true})

	stopped := calls.Load()
	time.Sleep(5 * f.backend.retryDelay)
	if calls.Load() != stopped {
		t.Error("checks run although all of them have passed")
	}
}

func TestChecks_stop_after_last_connection(t *testing.T) {
	running := make(chan struct{})
	stopped := make(chan struct{})
	checker := fakeChecker(func(ctx context.Context, _, _ string, _ func(string)) error {
		close(running)
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	})
	f := newFixtureWithChecker(t, checker, Task{ID: "1.1", Type: "check", Asset: "main"})
	client := f.browser("attempt1")
	<-running
	_ = client.CloseNow()
	<-stopped
}

func TestChecks_disconnect_when_everything_passed(t *testing.T) {
	stopped := make(chan struct{})
	checker := fakeChecker(func(ctx context.Context, _, _ string, passed func(string)) error {
		passed("1.1")
		<-ctx.Done() // like the script in the server, which waits for the client to go
		close(stopped)
		return ctx.Err()
	})
	f := newFixtureWithChecker(t, checker, Task{ID: "1.1", Type: "check", Asset: "main"})
	f.browser("attempt1")
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Error("the checks still run")
	}
}

func TestRelayChecker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/checks/x1/main" {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "1.1\n2.1\n")
	}))
	defer srv.Close()

	var got []string
	collect := func(id string) { got = append(got, id) }
	checker := RelayChecker{BaseURL: srv.URL}
	if err := checker.Watch(context.Background(), "x1", "main", collect); err != nil {
		t.Fatal(err)
	}
	if want := []string{"1.1", "2.1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if err := checker.Watch(context.Background(), "x1", "other", collect); err == nil {
		t.Error("a refused request is not reported")
	}
}
