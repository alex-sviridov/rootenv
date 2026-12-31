package grader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	finalDelay       = 3 * time.Second // for every relay-exec to close the terminals
	finalLimit       = 5 * time.Minute // for servers that do not answer
	finalConcurrency = 20              // scripts of all labs together
	finalRunTimeout  = time.Minute     // relay-exec gives up earlier

	finalRunning     = "running"
	finalFinished    = "finished"
	finalChecking    = "checking"
	finalPassed      = "passed"
	finalFailed      = "failed"
	finalUnreachable = "unreachable"
)

var (
	// ErrLabGone means that the LabEnvironment does not exist any more.
	ErrLabGone = errors.New("the lab is gone")
	// ErrNoResult means that a script will never have a result, so trying again is useless.
	ErrNoResult = errors.New("the script cannot run")
)

// FinalCheck is one check of spec.finalCheck.
type FinalCheck struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Scripts     []struct {
		Asset string `json:"asset"`
	} `json:"scripts"`
}

// FinalStatus is status.finalCheck.
type FinalStatus struct {
	State     string        `json:"state"`
	StartedAt time.Time     `json:"startedAt"`
	Checks    []FinalResult `json:"checks"`
}

type FinalResult struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	State       string `json:"state"`
}

// FinalStore holds the final check of a lab. Its methods return ErrLabGone if there is no lab.
type FinalStore interface {
	LoadFinal(ctx context.Context, attemptID string) ([]FinalCheck, *FinalStatus, error)
	SaveFinal(ctx context.Context, attemptID string, status FinalStatus) error
}

// FinalRunner runs one script of the final check, the one with this index. ErrLabGone and
// ErrNoResult are final, after other errors it is worth trying again.
type FinalRunner interface {
	RunFinal(ctx context.Context, attemptID, checkID string, script int) (passed bool, err error)
}

// FinalChecks runs the final checks of finished labs. Nobody has to be connected.
type FinalChecks struct {
	store      FinalStore
	runner     FinalRunner
	delay      time.Duration
	limit      time.Duration
	retryDelay time.Duration
	slots      chan struct{}
}

func NewFinalChecks(store FinalStore, runner FinalRunner) *FinalChecks {
	return &FinalChecks{
		store: store, runner: runner, delay: finalDelay, limit: finalLimit, retryDelay: defaultRetryDelay,
		slots: make(chan struct{}, finalConcurrency),
	}
}

// Run checks a finished lab and saves the progress. After a restart it continues: checks with a
// result keep it. It returns at once if the final check is over already.
func (f *FinalChecks) Run(ctx context.Context, attemptID string) {
	log := slog.With("attempt_id", attemptID)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var checks []FinalCheck
	var saved *FinalStatus
	if !f.retry(ctx, log, "load the final check", func() (err error) {
		checks, saved, err = f.store.LoadFinal(ctx, attemptID)
		return err
	}) {
		return
	}
	if saved != nil && saved.State == finalFinished {
		return
	}

	r := newFinalRun(f, attemptID, log, checks, saved)
	r.abort = cancel
	log.Info("final check started", "checks", len(checks), "continued", saved != nil)
	r.save(ctx)
	if !sleep(ctx, time.Until(r.status.StartedAt.Add(f.delay))) {
		return
	}

	var servers sync.WaitGroup
	for asset, scripts := range r.scripts {
		servers.Go(func() { r.checkServer(ctx, asset, scripts) })
	}
	servers.Wait()
	if ctx.Err() != nil {
		return
	}
	r.mu.Lock()
	r.status.State = finalFinished
	r.mu.Unlock()
	r.save(ctx)
	log.Info("final check ended", "result", r.status.Checks)
}

// retry returns false if ctx is cancelled or the lab is gone.
func (f *FinalChecks) retry(ctx context.Context, log *slog.Logger, what string, do func() error) bool {
	for {
		err := do()
		if err == nil {
			return true
		}
		if errors.Is(err, ErrLabGone) {
			log.Warn("the lab is gone before the end of the final check")
			return false
		}
		if ctx.Err() == nil {
			log.Error("failed to "+what, "err", err)
		}
		if !sleep(ctx, f.retryDelay) {
			return false
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return ctx.Err() == nil
	}
}

type finalScript struct {
	check int // index in status.Checks
	index int // in the check
}

// finalRun is the final check of one lab.
type finalRun struct {
	*FinalChecks
	id      string
	log     *slog.Logger
	scripts map[string][]finalScript // by server
	abort   context.CancelFunc       // called when the lab is gone

	mu     sync.Mutex // also held while saving, which keeps the updates in order
	status FinalStatus
	open   []int // scripts without a result, by check
}

func newFinalRun(f *FinalChecks, id string, log *slog.Logger, checks []FinalCheck, saved *FinalStatus) *finalRun {
	r := &finalRun{
		FinalChecks: f, id: id, log: log, scripts: make(map[string][]finalScript),
		status: FinalStatus{State: finalRunning, StartedAt: time.Now().UTC().Truncate(time.Second), Checks: []FinalResult{}},
		open:   make([]int, len(checks)),
	}
	known := make(map[string]string)
	if saved != nil {
		r.status.StartedAt = saved.StartedAt
		for _, check := range saved.Checks {
			known[check.ID] = check.State
		}
	}
	for i, check := range checks {
		result := FinalResult{ID: check.ID, Description: check.Description, State: finalChecking}
		if state := known[check.ID]; state != "" {
			result.State = state
		}
		r.status.Checks = append(r.status.Checks, result)
		r.open[i] = len(check.Scripts)
		for j, script := range check.Scripts {
			r.scripts[script.Asset] = append(r.scripts[script.Asset], finalScript{i, j})
		}
	}
	return r
}

// checkServer runs the scripts of one server one after another.
func (r *finalRun) checkServer(ctx context.Context, asset string, scripts []finalScript) {
	reachable := true
	for _, script := range scripts {
		if r.decided(script.check) {
			continue // a script of this check has failed, maybe on another server
		}
		state := finalUnreachable
		if reachable {
			state = r.runScript(ctx, script)
			reachable = state != finalUnreachable
		}
		if ctx.Err() != nil {
			return
		}
		if state == finalUnreachable {
			r.log.Warn("no result of the final check", "asset", asset, "check", r.status.Checks[script.check].ID)
		}
		r.record(ctx, script.check, state)
	}
}

// runScript tries at least once, even if the time was used up by a restart or by other labs.
func (r *finalRun) runScript(ctx context.Context, script finalScript) string {
	for {
		passed, err := r.runOnce(ctx, script)
		switch {
		case err == nil && passed:
			return finalPassed
		case err == nil:
			return finalFailed
		case errors.Is(err, ErrLabGone):
			r.abort()
			return finalUnreachable
		case errors.Is(err, ErrNoResult), time.Since(r.status.StartedAt) > r.limit:
			return finalUnreachable
		}
		r.log.Debug("final script has to wait", "err", err)
		if !sleep(ctx, r.retryDelay) {
			return finalUnreachable
		}
	}
}

func (r *finalRun) runOnce(ctx context.Context, script finalScript) (bool, error) {
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	return r.runner.RunFinal(ctx, r.id, r.status.Checks[script.check].ID, script.index)
}

func (r *finalRun) decided(check int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status.Checks[check].State != finalChecking
}

func (r *finalRun) record(ctx context.Context, check int, state string) {
	r.mu.Lock()
	result := &r.status.Checks[check]
	r.open[check]--
	if result.State != finalChecking || (state == finalPassed && r.open[check] > 0) {
		r.mu.Unlock()
		return
	}
	result.State = state
	r.mu.Unlock()
	r.save(ctx)
}

func (r *finalRun) save(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.retry(ctx, r.log, "save the final check", func() error { return r.store.SaveFinal(ctx, r.id, r.status) }) {
		r.abort()
	}
}

func (s *KubeStore) LoadFinal(ctx context.Context, attemptID string) ([]FinalCheck, *FinalStatus, error) {
	var env struct {
		Spec struct {
			FinalCheck []FinalCheck `json:"finalCheck"`
		} `json:"spec"`
		Status struct {
			FinalCheck *FinalStatus `json:"finalCheck"`
		} `json:"status"`
	}
	if err := s.do(ctx, http.MethodGet, url.PathEscape(attemptID), nil, &env); err != nil {
		return nil, nil, err
	}
	return env.Spec.FinalCheck, env.Status.FinalCheck, nil
}

func (s *KubeStore) SaveFinal(ctx context.Context, attemptID string, status FinalStatus) error {
	patch, err := json.Marshal(map[string]any{"status": map[string]any{"finalCheck": status}})
	if err != nil {
		return err
	}
	return s.do(ctx, http.MethodPatch, url.PathEscape(attemptID)+"/status", patch, nil)
}

// RunFinal asks relay-exec, the only service that may run commands in labs.
func (c RelayChecker) RunFinal(ctx context.Context, attemptID, checkID string, script int) (bool, error) {
	if c.BaseURL == "" {
		return false, fmt.Errorf("%w: RELAY_CHECKS_URL is not set", ErrNoResult)
	}
	ctx, cancel := context.WithTimeout(ctx, finalRunTimeout)
	defer cancel()
	address := strings.TrimRight(c.BaseURL, "/") + "/final/" + url.PathEscape(attemptID) + "/" + url.PathEscape(checkID) + "/" + strconv.Itoa(script)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, nil)
	if err != nil {
		return false, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return false, ErrLabGone // the script itself exists: it cannot change after finishing
	case http.StatusGone, http.StatusNotImplemented:
		return false, fmt.Errorf("%w: status %d", ErrNoResult, resp.StatusCode)
	default:
		return false, fmt.Errorf("relay-exec: status %d", resp.StatusCode)
	}
	var result struct {
		Passed *bool `json:"passed"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return false, err
	}
	if result.Passed == nil {
		return false, errors.New("relay-exec: an answer without a result")
	}
	return *result.Passed, nil
}
