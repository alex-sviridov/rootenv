package grader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// finalStore keeps the final check of one lab and every saved state, e.g. "running 1=checking".
type finalStore struct {
	mu      sync.Mutex
	checks  []FinalCheck
	status  *FinalStatus
	history []string
	errs    []error // returned first by SaveFinal
}

func (s *finalStore) LoadFinal(context.Context, string) ([]FinalCheck, *FinalStatus, error) {
	return s.checks, s.status, nil
}

func (s *finalStore) SaveFinal(_ context.Context, _ string, status FinalStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.errs) > 0 {
		err := s.errs[0]
		s.errs = s.errs[1:]
		return err
	}
	line := status.State
	for _, check := range status.Checks {
		line += " " + check.ID + "=" + check.State
	}
	s.history = append(s.history, line)
	status.Checks = slices.Clone(status.Checks)
	s.status = &status
	return nil
}

func (s *finalStore) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.history) == 0 {
		return ""
	}
	return s.history[len(s.history)-1]
}

// finalRunner answers with the results of "<check>/<script>" one after another, the last one
// forever. Without any the script passes.
type finalRunner struct {
	mu      sync.Mutex
	results map[string][]error
	calls   []string
}

var errScriptFailed = errors.New("exit status 1")

func (r *finalRunner) RunFinal(_ context.Context, _, checkID string, script int) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := fmt.Sprintf("%s/%d", checkID, script)
	r.calls = append(r.calls, key)
	results := r.results[key]
	if len(results) == 0 {
		return true, nil
	}
	if len(results) > 1 {
		r.results[key] = results[1:]
	}
	switch results[0] {
	case nil:
		return true, nil
	case errScriptFailed:
		return false, nil
	}
	return false, results[0]
}

// final describes a check by its servers, one script on each.
func final(id string, assets ...string) FinalCheck {
	check := FinalCheck{ID: id, Description: "check " + id}
	for _, asset := range assets {
		check.Scripts = append(check.Scripts, struct {
			Asset string `json:"asset"`
		}{asset})
	}
	return check
}

func runFinal(store *finalStore, runner *finalRunner) {
	f := NewFinalChecks(store, runner)
	f.delay, f.retryDelay, f.limit = 0, time.Millisecond, 1500*time.Millisecond
	f.Run(context.Background(), "x1")
}

func TestFinalChecks(t *testing.T) {
	booting := errors.New("booting")
	for name, c := range map[string]struct {
		checks  []FinalCheck
		results map[string][]error
		want    string
	}{
		"all passed":              {[]FinalCheck{final("1", "a", "b"), final("2", "a")}, nil, "finished 1=passed 2=passed"},
		"one script fails":        {[]FinalCheck{final("1", "a", "b"), final("2", "a")}, map[string][]error{"1/1": {errScriptFailed}}, "finished 1=failed 2=passed"},
		"a machine boots":         {[]FinalCheck{final("1", "a")}, map[string][]error{"1/0": {booting, booting, nil}}, "finished 1=passed"},
		"a server has stopped":    {[]FinalCheck{final("1", "a"), final("2", "b")}, map[string][]error{"1/0": {ErrNoResult}}, "finished 1=unreachable 2=passed"},
		"a server never answers":  {[]FinalCheck{final("1", "a"), final("2", "a"), final("3", "b")}, map[string][]error{"1/0": {booting}}, "finished 1=unreachable 2=unreachable 3=passed"},
		"a lab without any check": {nil, nil, "finished"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := &finalStore{checks: c.checks}
			runFinal(store, &finalRunner{results: c.results})
			if got := store.last(); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
			if !strings.HasPrefix(store.history[0], "running") {
				t.Errorf("the first state is %q", store.history[0])
			}
		})
	}
}

func TestFinalChecks_skip_a_check_that_has_failed(t *testing.T) {
	runner := &finalRunner{results: map[string][]error{"1/0": {errScriptFailed}}}
	runFinal(&finalStore{checks: []FinalCheck{final("1", "a", "a")}}, runner)
	if want := []string{"1/0"}; !slices.Equal(runner.calls, want) {
		t.Errorf("ran %v, want %v", runner.calls, want)
	}
}

func TestFinalChecks_continue_after_a_restart(t *testing.T) {
	started := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	store := &finalStore{
		checks: []FinalCheck{final("1", "a"), final("2", "a"), final("3", "b")},
		status: &FinalStatus{State: finalRunning, StartedAt: started, Checks: []FinalResult{{ID: "1", State: finalFailed}, {ID: "2", State: finalChecking}}},
	}
	runner := &finalRunner{results: map[string][]error{"3/0": {errors.New("frozen")}}}
	runFinal(store, runner)
	if want := "finished 1=failed 2=passed 3=unreachable"; store.last() != want {
		t.Errorf("got %q, want %q", store.last(), want)
	}
	slices.Sort(runner.calls)
	if want := []string{"2/0", "3/0"}; !slices.Equal(runner.calls, want) { // the time is over, so only one try
		t.Errorf("ran %v, want %v", runner.calls, want)
	}
	if !store.status.StartedAt.Equal(started) {
		t.Errorf("the start moved to %s", store.status.StartedAt)
	}

	store.history = nil
	runFinal(store, runner)
	if len(store.history) != 0 {
		t.Errorf("a final check that is over was changed: %v", store.history)
	}
}

func TestFinalChecks_save_again_after_an_error(t *testing.T) {
	down := errors.New("api server is down")
	store := &finalStore{checks: []FinalCheck{final("1", "a")}, errs: []error{down, down}}
	runFinal(store, &finalRunner{})
	if want := []string{"running 1=checking", "running 1=passed", "finished 1=passed"}; !slices.Equal(store.history, want) {
		t.Errorf("saved %v, want %v", store.history, want)
	}
}

func TestFinalChecks_stop_when_the_lab_is_gone(t *testing.T) {
	store := &finalStore{checks: []FinalCheck{final("1", "a"), final("2", "a")}}
	runner := &finalRunner{results: map[string][]error{"1/0": {ErrLabGone}}}
	runFinal(store, runner)
	if store.last() != "running 1=checking 2=checking" || len(runner.calls) != 1 {
		t.Errorf("saved %v, ran %v", store.history, runner.calls)
	}

	runner = &finalRunner{}
	runFinal(&finalStore{checks: store.checks, errs: []error{ErrLabGone}}, runner)
	if len(runner.calls) != 0 {
		t.Errorf("ran %v in a lab that is gone", runner.calls)
	}
}

func TestFreeze(t *testing.T) {
	stopped := make(chan struct{})
	checker := fakeChecker(func(ctx context.Context, _, _ string, passed func(string)) error {
		<-ctx.Done()
		passed("check") // may already be on its way
		close(stopped)
		return ctx.Err()
	})
	f := newFixtureWithChecker(t, checker,
		Task{ID: "term", Type: "term", Template: "DONE"}, Task{ID: "check", Type: "check", Asset: "main"})
	client := f.browser("attempt1")
	f.wantGrades(client, map[string]bool{"term": false, "check": false})

	f.backend.Freeze("attempt1")
	f.backend.Freeze("unknown")
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("the checks still run")
	}
	f.terminal("attempt1", "main", "DONE\n")
	time.Sleep(50 * time.Millisecond)
	if saved := f.store.saved("attempt1"); len(saved) != 0 {
		t.Errorf("passed after finishing: %v", saved)
	}
}

func TestFinished_lab_starts_no_checks(t *testing.T) {
	checker := fakeChecker(func(ctx context.Context, _, _ string, _ func(string)) error {
		t.Error("checks run in a finished lab")
		return nil
	})
	f := newFixtureWithChecker(t, checker, Task{ID: "1.1", Type: "check", Asset: "main"})
	f.backend.Finished = func(string) bool { return true }
	f.store.passed["attempt1"] = []string{"1.1"}
	f.wantGrades(f.browser("attempt1"), map[string]bool{"1.1": true}) // earlier results stay visible
	f.store.passed["attempt2"] = nil
	f.wantGrades(f.browser("attempt2"), map[string]bool{"1.1": false})
	time.Sleep(50 * time.Millisecond)
}

func TestRelayChecker_RunFinal(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		passed bool
		err    string
	}{
		"passed":     {http.StatusOK, `{"passed":true}`, true, ""},
		"failed":     {http.StatusOK, `{"passed":false}`, false, ""},
		"no answer":  {http.StatusOK, `{}`, false, "without a result"},
		"lab gone":   {http.StatusNotFound, "", false, ErrLabGone.Error()},
		"stopped":    {http.StatusGone, "", false, ErrNoResult.Error()},
		"no ssh key": {http.StatusNotImplemented, "", false, ErrNoResult.Error()},
		"booting":    {http.StatusServiceUnavailable, "", false, "status 503"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/final/x1/2/1" {
					t.Errorf("%s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			}))
			defer srv.Close()
			passed, err := RelayChecker{BaseURL: srv.URL}.RunFinal(context.Background(), "x1", "2", 1)
			if passed != c.passed || (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
				t.Errorf("got %v, %v", passed, err)
			}
		})
	}
	if _, err := (RelayChecker{}).RunFinal(context.Background(), "x1", "2", 1); !errors.Is(err, ErrNoResult) {
		t.Errorf("without a URL: %v", err)
	}
}

func TestKubeStore_final(t *testing.T) {
	const path = "/apis/lab.rootenv.io/v1alpha1/namespaces/labs/labenvironments/x1"
	var saved string
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"spec":{"finalCheck":[{"id":"1","description":"d","scripts":[{"asset":"a","script":"true"}]}]},
			"status":{"finalCheck":{"state":"running","startedAt":"2026-12-31T12:00:00Z","checks":[{"id":"1","description":"d","state":"checking"}]}}}`)
	})
	mux.HandleFunc("PATCH "+path+"/status", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		saved = string(body)
		_, _ = io.WriteString(w, "{}")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	store := newKubeStore(srv.URL, "labs", srv.Client())

	checks, status, err := store.LoadFinal(context.Background(), "x1")
	if err != nil || len(checks) != 1 || checks[0].Scripts[0].Asset != "a" || status.State != finalRunning {
		t.Fatalf("got %+v, %+v, %v", checks, status, err)
	}
	if err := store.SaveFinal(context.Background(), "x1", *status); err != nil {
		t.Fatal(err)
	}
	want := `{"status":{"finalCheck":{"state":"running","startedAt":"2026-12-31T12:00:00Z","checks":[{"id":"1","description":"d","state":"checking"}]}}}`
	if !json.Valid([]byte(saved)) || saved != want {
		t.Errorf("saved %s", saved)
	}
	if _, _, err := store.LoadFinal(context.Background(), "x2"); !errors.Is(err, ErrLabGone) {
		t.Errorf("err = %v", err)
	}
}
