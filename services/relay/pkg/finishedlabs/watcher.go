// Package finishedlabs tells which labs their users have finished (spec.finished of a
// LabEnvironment). It uses plain HTTP because the typed Kubernetes clients add about 10 MB to
// the binary.
package finishedlabs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"k8s.io/client-go/rest"
)

const (
	listTimeout       = 10 * time.Second
	watchDuration     = 5 * time.Minute // then everything is listed again
	defaultRetryDelay = time.Second
)

// Watcher follows the finished labs of a namespace.
type Watcher struct {
	url        string
	client     *http.Client
	retryDelay time.Duration

	mu       sync.Mutex
	finished map[string]bool // by attempt ID
}

// New uses the in-cluster ServiceAccount.
func New(namespace string) (*Watcher, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	client, err := rest.HTTPClientFor(cfg) // without a timeout, which would also end the watch
	if err != nil {
		return nil, err
	}
	return newWatcher(cfg.Host, namespace, client), nil
}

func newWatcher(host, namespace string, client *http.Client) *Watcher {
	return &Watcher{
		url:        strings.TrimRight(host, "/") + "/apis/lab.rootenv.io/v1alpha1/namespaces/" + url.PathEscape(namespace) + "/labenvironments",
		client:     client,
		retryDelay: defaultRetryDelay,
	}
}

// Finished reports whether the lab of an attempt is known to be finished.
func (w *Watcher) Finished(attemptID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.finished[attemptID]
}

// Run calls onFinished once for every finished lab, also for those that were finished before the
// start, until ctx is cancelled. Finished already reports the lab at that moment. onFinished must
// not block.
func (w *Watcher) Run(ctx context.Context, onFinished func(attemptID string)) {
	for ctx.Err() == nil {
		if err := w.follow(ctx, onFinished); err != nil && ctx.Err() == nil {
			slog.Error("cannot watch finished labs, trying again", "err", err)
			select {
			case <-ctx.Done():
			case <-time.After(w.retryDelay):
			}
		}
	}
}

type object struct {
	Metadata struct {
		Name            string `json:"name"`
		ResourceVersion string `json:"resourceVersion"`
	} `json:"metadata"`
}

// follow lists the finished labs and then watches for changes until the watch ends.
func (w *Watcher) follow(ctx context.Context, onFinished func(string)) error {
	version, err := w.list(ctx, onFinished)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, watchDuration+listTimeout)
	defer cancel()
	body, err := w.get(ctx, url.Values{
		"watch":           {"true"},
		"resourceVersion": {version},
		"timeoutSeconds":  {strconv.Itoa(int(watchDuration.Seconds()))},
	})
	if err != nil {
		return err
	}
	defer body.close()
	started := time.Now()
	for {
		var event struct {
			Type   string `json:"type"`
			Object object `json:"object"`
		}
		if err := body.Decode(&event); err != nil {
			if time.Since(started) >= watchDuration {
				return nil
			}
			return fmt.Errorf("the watch was interrupted: %w", err)
		}
		switch event.Type {
		case "ADDED", "MODIFIED":
			w.add(event.Object.Metadata.Name, onFinished)
		case "DELETED":
			w.mu.Lock()
			delete(w.finished, event.Object.Metadata.Name)
			w.mu.Unlock()
		default:
			return fmt.Errorf("unexpected watch event %q", event.Type)
		}
	}
}

func (w *Watcher) list(ctx context.Context, onFinished func(string)) (resourceVersion string, err error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	body, err := w.get(ctx, url.Values{})
	if err != nil {
		return "", err
	}
	defer body.close()
	var list struct {
		object
		Items []object `json:"items"`
	}
	if err := body.Decode(&list); err != nil {
		return "", err
	}

	current := make(map[string]bool, len(list.Items))
	for _, lab := range list.Items {
		current[lab.Metadata.Name] = true
	}
	w.mu.Lock()
	known := w.finished
	w.finished = current
	w.mu.Unlock()
	for name := range current {
		if !known[name] {
			onFinished(name)
		}
	}
	return list.Metadata.ResourceVersion, nil
}

func (w *Watcher) add(name string, onFinished func(string)) {
	w.mu.Lock()
	known := w.finished[name]
	w.finished[name] = true
	w.mu.Unlock()
	if !known {
		onFinished(name)
	}
}

type jsonBody struct {
	*json.Decoder
	close func()
}

func (w *Watcher) get(ctx context.Context, query url.Values) (*jsonBody, error) {
	query.Set("fieldSelector", "spec.finished=true")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.url+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("get labenvironments: status %d", resp.StatusCode)
	}
	return &jsonBody{json.NewDecoder(resp.Body), func() { _ = resp.Body.Close() }}, nil
}
