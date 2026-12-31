package exec

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	osexec "os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	utilexec "k8s.io/client-go/util/exec"
)

// shellRunner runs the script on this machine and keeps stdin open, as SSH does.
type shellRunner struct{}

func (shellRunner) Run(ctx context.Context, _ Target, stdin io.Reader, stdout io.Writer) error {
	cmd := osexec.CommandContext(ctx, "/bin/sh")
	cmd.Stdout = stdout
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_, _ = io.Copy(in, stdin)
	err = cmd.Wait()
	var exit *osexec.ExitError
	if errors.As(err, &exit) {
		return utilexec.CodeExitError{Err: err, Code: exit.ExitCode()}
	}
	return err
}

type hangingRunner struct{}

func (hangingRunner) Run(ctx context.Context, _ Target, _ io.Reader, _ io.Writer) error {
	<-ctx.Done()
	return ctx.Err()
}

const finalLab = `{
	"spec": {
		"finished": FINISHED,
		"assets": [{"name": "main"}, {"name": "machine", "type": "vm"}, {"name": "booting"}, {"name": "dead"}],
		"finalCheck": [
			{"id": "1", "scripts": [
				{"asset": "main", "script": "[ \"it's\" = \"it's\" ]\ntrue"},
				{"asset": "main", "script": "echo passed; exit 3"},
				{"asset": "main", "script": "cat"}
			]},
			{"id": "2", "scripts": [
				{"asset": "machine", "script": "true"},
				{"asset": "booting", "script": "true"},
				{"asset": "dead", "script": "true"},
				{"asset": "unknown", "script": "true"}
			]}
		]
	},
	"status": {"assets": [
		{"name": "main", "ready": true, "phase": "Running"}, {"name": "machine", "ready": true, "phase": "Running"},
		{"name": "booting", "phase": "Pending"}, {"name": "dead", "phase": "Failed"}
	]}
}`

func runFinal(t *testing.T, finished string, containers, machines Runner, path string) (int, string) {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/namespaces/ns/labenvironments/x1") {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, strings.Replace(finalLab, "FINISHED", finished, 1))
	}))
	defer api.Close()
	mux := http.NewServeMux()
	mux.Handle("POST /final/{attempt}/{check}/{script}", &FinalScripts{
		Checks: Checks{
			Namespace: "ns", Labs: &LabEnvironments{host: api.URL, client: api.Client()},
			Containers: containers, Machines: machines,
		},
		timeout: 3 * time.Second,
	})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/final/"+path, nil))
	return w.Code, strings.TrimSpace(w.Body.String())
}

func TestFinalScripts_run(t *testing.T) {
	if _, err := osexec.LookPath("timeout"); err != nil {
		t.Skip("needs timeout of Linux")
	}
	for path, want := range map[string]string{
		"x1/1/0": `{"passed":true}`,
		"x1/1/1": `{"passed":false}`,
		"x1/1/2": `{"passed":true}`, // cat gets no input and does not wait for any
	} {
		if status, body := runFinal(t, "true", shellRunner{}, nil, path); status != http.StatusOK || body != want {
			t.Errorf("%s: %d %s, want %s", path, status, body, want)
		}
	}
}

func TestFinalScripts_do_not_run(t *testing.T) {
	for path, want := range map[string]int{
		"x2/1/0":  http.StatusNotFound,
		"x-1/1/0": http.StatusBadRequest,
		"x1/9/0":  http.StatusNotFound,
		"x1/1/3":  http.StatusNotFound,
		"x1/1/-1": http.StatusNotFound,
		"x1/1/a":  http.StatusNotFound,
		"x1/2/0":  http.StatusNotImplemented, // no SSH key
		"x1/2/1":  http.StatusServiceUnavailable,
		"x1/2/2":  http.StatusGone,
		"x1/2/3":  http.StatusServiceUnavailable,
	} {
		if status, body := runFinal(t, "true", noRunner{t}, nil, path); status != want {
			t.Errorf("%s: %d %s, want %d", path, status, body, want)
		}
	}
	if status, _ := runFinal(t, "false", noRunner{t}, nil, "x1/1/0"); status != http.StatusConflict {
		t.Errorf("before finishing: status %d", status)
	}
}

func TestFinalScripts_tell_a_failure_from_a_lost_connection(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		status int
		body   string
	}{
		"failed in a container": {utilexec.CodeExitError{Err: errors.New("exit"), Code: 1}, http.StatusOK, `{"passed":false}`},
		"failed in a machine":   {&ssh.ExitError{}, http.StatusOK, `{"passed":false}`},
		"no exit status":        {&ssh.ExitMissingError{}, http.StatusServiceUnavailable, "the server cannot be reached"},
		"connection lost":       {io.ErrUnexpectedEOF, http.StatusServiceUnavailable, "the server cannot be reached"},
		"still booting":         {errNotReady, http.StatusServiceUnavailable, "the server cannot be reached"},
	} {
		if status, body := runFinal(t, "true", nil, namedRunner{err: c.err}, "x1/2/0"); status != c.status || body != c.body {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
}

func TestFinalScripts_give_up(t *testing.T) {
	if status, _ := runFinal(t, "true", hangingRunner{}, nil, "x1/1/0"); status != http.StatusGatewayTimeout {
		t.Errorf("status %d", status)
	}
}
