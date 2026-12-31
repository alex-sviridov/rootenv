package exec

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// localRunner runs commands on this machine instead of a lab server.
type localRunner struct{ ended chan struct{} }

func (l localRunner) Run(ctx context.Context, _ Target, stdin io.Reader, stdout io.Writer) error {
	defer close(l.ended)
	cmd := osexec.Command("/bin/sh")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	go func() { _, _ = io.Copy(in, stdin) }()
	cmd.Stdout = stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	// Kubernetes closes stdin of the command when the connection is lost.
	context.AfterFunc(ctx, func() { _ = in.Close() })
	return cmd.Wait()
}

// serveChecks returns the URL of Checks for a lab with the given exercises.
func serveChecks(t *testing.T, runner Runner, ready bool, passed []string, exercises ...exercise) string {
	var env labEnvironment
	env.Spec.Exercises = exercises
	env.Status.PassedExercises = passed
	body, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	fields["status"]["assets"] = []map[string]any{{"name": "main", "ready": ready}}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/lab.rootenv.io/v1alpha1/namespaces/ns/labenvironments/x1" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(fields)
	}))
	t.Cleanup(api.Close)
	mux := http.NewServeMux()
	mux.Handle("GET /checks/{attempt}/{asset}", &Checks{
		Namespace: "ns", Labs: &LabEnvironments{host: api.URL, client: api.Client()}, Containers: runner,
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/checks/"
}

func TestChecks_follow_a_file(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs stat of Linux")
	}
	file := filepath.Join(t.TempDir(), "it's a file")
	runs := filepath.Join(t.TempDir(), "runs")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runner := localRunner{ended: make(chan struct{})}
	url := serveChecks(t, runner, true, []string{"passed"},
		exercise{ID: "content", Type: "check", Asset: "main", Path: file, Template: "read -r line < " + shellQuote(file) + "\n[ \"$line\" = 'it works' ]"},
		exercise{ID: "mode", Type: "check", Asset: "main", Path: file, Template: "date +%s%N >> " + shellQuote(runs) + "\n" + `[ "$(stat -c %a ` + shellQuote(file) + `)" = 640 ]`},
		exercise{ID: "state", Type: "check", Asset: "main", Template: "echo noise; true"},
		exercise{ID: "passed", Type: "check", Asset: "main", Template: "true"},
		exercise{ID: "elsewhere", Type: "check", Asset: "other", Template: "true"},
		exercise{ID: "term", Type: "term", Asset: "main", Template: "true"},
	)

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"x1/main", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	lines := bufio.NewScanner(resp.Body)
	want := func(id string) {
		t.Helper()
		if !lines.Scan() || lines.Text() != id {
			t.Fatalf("got %q (%v), want %q", lines.Text(), lines.Err(), id)
		}
	}

	want("state")
	write(file, "wrong")
	time.Sleep(11 * time.Second) // the check sees the wrong content, and may run again after that
	changed := time.Now()
	write(file+".new", "it works\n")
	if err := os.Rename(file+".new", file); err != nil {
		t.Fatal(err)
	}
	want("content")
	if delay := time.Since(changed); delay > 3*time.Second {
		t.Errorf("the change was noticed after %s", delay)
	}
	if err := os.Chmod(file, 0o640); err != nil {
		t.Fatal(err)
	}
	want("mode")

	times, err := os.ReadFile(runs)
	if err != nil {
		t.Fatal(err)
	}
	var last int64
	for _, line := range strings.Fields(string(times)) {
		now, err := strconv.ParseInt(line, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		if gap := time.Duration(now - last); gap < 4900*time.Millisecond {
			t.Errorf("the script ran again after %s", gap)
		}
		last = now
	}

	cancel()
	select {
	case <-runner.ended:
	case <-time.After(5 * time.Second):
		t.Error("the script still runs after the client has gone")
	}
}

// floodRunner prints without end, also after it has returned, as client-go may do.
type floodRunner struct{ stopped chan struct{} }

func (f floodRunner) Run(ctx context.Context, _ Target, _ io.Reader, stdout io.Writer) error {
	go func() {
		defer close(f.stopped)
		for {
			if _, err := stdout.Write(make([]byte, 1024)); err != nil {
				return
			}
		}
	}()
	<-ctx.Done()
	return ctx.Err()
}

func TestChecks_limit_the_output(t *testing.T) {
	runner := floodRunner{stopped: make(chan struct{})}
	url := serveChecks(t, runner, true, nil, exercise{ID: "1.1", Type: "check", Asset: "main", Template: "true"})
	resp, err := http.Get(url + "x1/main")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil || len(body) != maxCheckOutput {
		t.Errorf("got %d bytes (%v), want %d", len(body), err, maxCheckOutput)
	}
	select {
	case <-runner.stopped:
	case <-time.After(2 * time.Second):
		t.Error("the runner can still write to a finished response")
	}
}

type noRunner struct{ t *testing.T }

func (n noRunner) Run(context.Context, Target, io.Reader, io.Writer) error {
	n.t.Error("nothing should run")
	return nil
}

func TestChecks_do_not_run(t *testing.T) {
	check := exercise{ID: "1.1", Type: "check", Asset: "main", Template: "true"}
	for name, c := range map[string]struct {
		ready  bool
		passed []string
		path   string
		status int
	}{
		"while the server is not ready": {false, nil, "x1/main", http.StatusServiceUnavailable},
		"when all have passed":          {true, []string{"1.1"}, "x1/main", http.StatusOK},
		"on an unknown server":          {true, nil, "x1/other", http.StatusServiceUnavailable},
		"in an unknown lab":             {true, nil, "x2/main", http.StatusNotFound},
		"with an unsafe name":           {true, nil, "x-1/main", http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			resp, err := http.Get(serveChecks(t, noRunner{t}, c.ready, c.passed, check) + c.path)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != c.status {
				t.Errorf("status %d, want %d", resp.StatusCode, c.status)
			}
		})
	}
}

type namedRunner struct {
	name string
	err  error
}

func (n namedRunner) Run(_ context.Context, _ Target, _ io.Reader, stdout io.Writer) error {
	if n.err == nil {
		_, _ = io.WriteString(stdout, n.name)
	}
	return n.err
}

func TestChecks_choose_the_way_into_the_server(t *testing.T) {
	const lab = `{
		"spec": {
			"assets": [{"name": "main"}, {"name": "machine", "type": "vm"}],
			"exercises": [
				{"id": "1.1", "type": "check", "asset": "main", "template": "true"},
				{"id": "1.2", "type": "check", "asset": "machine", "template": "true"}
			]
		},
		"status": {"assets": [{"name": "main", "ready": true}, {"name": "machine", "ready": true}]}
	}`
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, lab)
	}))
	defer api.Close()

	for name, c := range map[string]struct {
		machines Runner
		asset    string
		status   int
		body     string
	}{
		"exec into a container":           {namedRunner{name: "ssh"}, "main", http.StatusOK, "exec"},
		"ssh into a machine":              {namedRunner{name: "ssh"}, "machine", http.StatusOK, "ssh"},
		"a machine that is still booting": {namedRunner{err: errNotReady}, "machine", http.StatusOK, ""},
		"no key for machines":             {nil, "machine", http.StatusNotImplemented, "virtual machines are not enabled\n"},
	} {
		t.Run(name, func(t *testing.T) {
			checks := &Checks{
				Namespace: "ns", Labs: &LabEnvironments{host: api.URL, client: api.Client()},
				Containers: namedRunner{name: "exec"}, Machines: c.machines,
			}
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.SetPathValue("attempt", "x1")
			r.SetPathValue("asset", c.asset)
			w := httptest.NewRecorder()
			checks.ServeHTTP(w, r)
			if w.Code != c.status || w.Body.String() != c.body {
				t.Errorf("got %d %q, want %d %q", w.Code, w.Body, c.status, c.body)
			}
		})
	}
}
