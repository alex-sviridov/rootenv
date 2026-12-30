package grader

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultCheckRetry = 5 * time.Second

// Checker runs the "check" tasks of a server and reports the ID of each one that passes. It
// returns when the connection to the server ends.
type Checker interface {
	Watch(ctx context.Context, attemptID, asset string, passed func(id string)) error
}

// RelayChecker asks relay-exec, the only service that may run commands in labs.
type RelayChecker struct {
	BaseURL string
}

func (c RelayChecker) Watch(ctx context.Context, attemptID, asset string, passed func(id string)) error {
	address := strings.TrimRight(c.BaseURL, "/") + "/checks/" + url.PathEscape(attemptID) + "/" + url.PathEscape(asset)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("relay-exec: status %d", resp.StatusCode)
	}
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() {
		passed(lines.Text())
	}
	return lines.Err()
}

// watch follows the checks of one server until all of them have passed or the attempt is
// released. After a lost connection the checks run again, so changes meanwhile are not missed.
func (a *attempt) watch(asset string) {
	for a.hasOpenChecks(asset) {
		err := a.checker.Watch(a.ctx, a.id, asset, func(id string) { a.pass(asset, id) })
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Debug("checks are not running", "attempt_id", a.id, "asset", asset, "err", err)
		}
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(a.checkRetry):
		}
	}
}

func (a *attempt) hasOpenChecks(asset string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, task := range a.tasks {
		if task.Type == typeCheck && task.Asset == asset && !a.passed[task.ID] {
			return true
		}
	}
	return false
}

// pass marks a task of the server as passed. The ID comes from the lab, so it is not trusted.
func (a *attempt) pass(asset, id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return // somebody else may have loaded the attempt already
	}
	for _, task := range a.tasks {
		if task.ID == id && task.Type == typeCheck && task.Asset == asset && !a.passed[id] {
			a.passed[id] = true
			a.publish(true)
		}
	}
}
