package grader

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	storeTimeout  = 5 * time.Second
	clientTimeout = 2 * time.Second

	defaultRetryDelay = 2 * time.Second

	typeTerm  = "term"
	typeCheck = "check"
)

// attempt is the grading state of one lab attempt. Its lock is held during store
// and client writes: that keeps updates in order, and a slow write delays only
// this attempt.
type attempt struct {
	id         string
	store      Store
	checker    Checker       // nil turns "check" tasks off
	retryDelay time.Duration // for saving and for connecting to checks
	refs       int           // guarded by Backend.mu

	ctx  context.Context // cancelled by stop when the attempt is released
	stop context.CancelFunc

	checks     context.Context // cancelled earlier than ctx if the lab is finished
	stopChecks context.CancelFunc

	mu       sync.Mutex
	frozen   bool // the lab is finished, nothing passes any more
	loaded   bool
	tasks    []Task
	patterns map[string]*regexp.Regexp // by task ID; tasks that cannot be graded are absent
	passed   map[string]bool
	retrying bool // a failed save will be repeated
	clients  map[*websocket.Conn]struct{}
}

func (a *attempt) load() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.loaded {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	tasks, passed, err := a.store.Load(ctx, a.id)
	if err != nil {
		return err
	}

	a.tasks = tasks
	a.patterns = make(map[string]*regexp.Regexp)
	a.passed = make(map[string]bool)
	a.clients = make(map[*websocket.Conn]struct{})
	watched := make(map[string]bool)
	for _, task := range tasks {
		if task.Type == typeCheck && a.checker != nil {
			watched[task.Asset] = true
			continue
		}
		if task.Type != typeTerm || task.Template == "" {
			slog.Error("task cannot be graded", "attempt_id", a.id, "task_id", task.ID, "type", task.Type)
			continue
		}
		pattern, err := regexp.Compile(task.Template)
		if err != nil {
			slog.Error("task has an invalid template", "attempt_id", a.id, "task_id", task.ID, "err", err)
			continue
		}
		a.patterns[task.ID] = pattern
	}
	for _, id := range passed {
		a.passed[id] = true
	}
	a.loaded = true
	if a.frozen {
		return nil
	}
	for asset := range watched {
		go a.watch(asset)
	}
	return nil
}

// grade checks the recent output of one terminal. A passed task stays passed.
func (a *attempt) grade(asset, output string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.frozen {
		return
	}

	changed := false
	for _, task := range a.tasks {
		pattern := a.patterns[task.ID]
		if pattern == nil || a.passed[task.ID] || (task.Asset != "" && task.Asset != asset) {
			continue
		}
		if pattern.MatchString(output) {
			a.passed[task.ID] = true
			changed = true
		}
	}

	if changed {
		a.publish()
	}
}

// freeze ends the grading of exercises. The results stay as they are.
func (a *attempt) freeze() {
	a.stopChecks()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.frozen = true
}

// publish saves passed tasks and shows them in the browser.
func (a *attempt) publish() {
	a.save()
	for conn := range a.clients {
		if err := a.sendGrades(conn); err != nil {
			slog.Warn("failed to send grades to the browser", "attempt_id", a.id, "err", err)
			delete(a.clients, conn)
			_ = conn.CloseNow()
		}
	}
}

// save stores passed tasks, and tries again later if that fails.
func (a *attempt) save() {
	var passed []string
	for _, task := range a.tasks {
		if a.passed[task.ID] {
			passed = append(passed, task.ID)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	if err := a.store.Save(ctx, a.id, passed); err != nil {
		slog.Error("failed to save passed tasks", "attempt_id", a.id, "err", err)
		if !a.retrying {
			a.retrying = true
			time.AfterFunc(a.retryDelay, a.retrySave)
		}
	}
}

func (a *attempt) retrySave() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.retrying = false
	if a.ctx.Err() == nil {
		a.save()
	}
}

// subscribe sends the current grades to conn and then every change.
func (a *attempt) subscribe(conn *websocket.Conn) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.sendGrades(conn); err != nil {
		return err
	}
	a.clients[conn] = struct{}{}
	return nil
}

func (a *attempt) unsubscribe(conn *websocket.Conn) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.clients, conn)
}

func (a *attempt) sendGrades(conn *websocket.Conn) error {
	grades := make(map[string]bool, len(a.tasks))
	for _, task := range a.tasks {
		grades[task.ID] = a.passed[task.ID]
	}
	payload, err := json.Marshal(grades)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), clientTimeout)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, payload)
}
