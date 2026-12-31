package grader

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"k8s.io/client-go/rest"
)

// Task is one gradeable exercise of a lab.
type Task struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Asset    string `json:"asset"`
	Template string `json:"template"`
}

// Store holds the tasks of an attempt and remembers which of them have passed.
type Store interface {
	Load(ctx context.Context, attemptID string) (tasks []Task, passed []string, err error)
	Save(ctx context.Context, attemptID string, passed []string) error
}

// KubeStore reads tasks from the attempt's LabEnvironment (spec.exercises) and
// keeps passed task IDs in its status (status.passedExercises). It uses plain
// HTTP because the typed Kubernetes clients add about 10 MB to the binary.
type KubeStore struct {
	baseURL string
	http    *http.Client
}

func NewKubeStore(namespace string) (*KubeStore, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	cfg.Timeout = 5 * time.Second
	client, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, err
	}
	return newKubeStore(cfg.Host, namespace, client), nil
}

func newKubeStore(host, namespace string, client *http.Client) *KubeStore {
	return &KubeStore{
		baseURL: strings.TrimRight(host, "/") + "/apis/lab.rootenv.io/v1alpha1/namespaces/" + url.PathEscape(namespace) + "/labenvironments/",
		http:    client,
	}
}

func (s *KubeStore) Load(ctx context.Context, attemptID string) ([]Task, []string, error) {
	var env struct {
		Spec struct {
			Exercises []Task `json:"exercises"`
		} `json:"spec"`
		Status struct {
			PassedExercises []string `json:"passedExercises"`
		} `json:"status"`
	}
	if err := s.do(ctx, http.MethodGet, url.PathEscape(attemptID), nil, &env); err != nil {
		return nil, nil, err
	}
	return env.Spec.Exercises, env.Status.PassedExercises, nil
}

func (s *KubeStore) Save(ctx context.Context, attemptID string, passed []string) error {
	patch, err := json.Marshal(map[string]any{"status": map[string]any{"passedExercises": passed}})
	if err != nil {
		return err
	}
	return s.do(ctx, http.MethodPatch, url.PathEscape(attemptID)+"/status", patch, nil)
}

func (s *KubeStore) do(ctx context.Context, method, path string, patch []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, bytes.NewReader(patch))
	if err != nil {
		return err
	}
	if method == http.MethodPatch {
		req.Header.Set("Content-Type", "application/merge-patch+json")
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%s labenvironment %s: %w", method, path, ErrLabGone)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s labenvironment %s: status %d", method, path, resp.StatusCode)
	}
	if out == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
