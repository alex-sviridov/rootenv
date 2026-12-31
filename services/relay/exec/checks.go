package exec

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/alexsviridov/linuxlab/relay/pkg/relaybase"
)

//go:embed checks.sh
var checkFunctions string

// maxCheckOutput is plenty for the IDs. The student is root in the server and may print anything.
const maxCheckOutput = 4 * 1024

// Runner runs a script from stdin with /bin/sh in a lab server until it ends or ctx is cancelled.
type Runner interface {
	Run(ctx context.Context, target Target, stdin io.Reader, stdout io.Writer) error
}

// errNotReady tells that a server does not accept scripts yet.
var errNotReady = errors.New("the server is not ready")

// Checks runs the "check" exercises of a server and answers with the IDs of those that pass, one
// per line, until the client disconnects. There is no authentication, so a NetworkPolicy must
// allow only relay-grader to connect. The scripts come from the LabEnvironment, never from the
// client.
type Checks struct {
	Namespace  string
	Labs       *LabEnvironments
	Containers Runner
	Machines   Runner // nil without an SSH key
}

func (c *Checks) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target := Target{Namespace: c.Namespace, AttemptID: r.PathValue("attempt"), Asset: r.PathValue("asset")}
	log := slog.With("attempt_id", target.AttemptID, "asset", target.Asset)
	if !relaybase.ValidAttemptID(target.AttemptID) {
		http.Error(w, "invalid attempt", http.StatusBadRequest)
		return
	}
	env, err := c.Labs.get(r.Context(), target.Namespace, target.AttemptID)
	if errors.Is(err, errNoLab) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err != nil {
		log.Error("failed to read the lab", "err", err)
		http.Error(w, "cannot read the lab", http.StatusBadGateway)
		return
	}
	// Before that, setup may still be running.
	if !env.ready(target.Asset) {
		http.Error(w, "the server is not ready", http.StatusServiceUnavailable)
		return
	}
	exercises := env.openChecks(target.Asset)
	if len(exercises) == 0 {
		return
	}
	runner := c.runner(env, target.Asset)
	if runner == nil {
		log.Error("checks of a virtual machine need an SSH key")
		http.Error(w, "virtual machines are not enabled", http.StatusNotImplemented)
		return
	}

	// The script goes through stdin because arguments are visible to everyone in the server.
	stdin, stdinW := io.Pipe()
	defer func() { _ = stdinW.Close() }()
	go func() { _, _ = io.WriteString(stdinW, checkScript(exercises)) }() // stays open: the end of stdin stops the script

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// The Runner may still write after it has returned, so it must not get the response itself.
	stdout, stdoutW := io.Pipe()
	defer func() { _ = stdout.Close() }()
	go func() { _ = stdoutW.CloseWithError(runner.Run(ctx, target, stdin, stdoutW)) }()
	n, err := io.Copy(flushWriter{w}, io.LimitReader(stdout, maxCheckOutput))
	switch {
	case n == maxCheckOutput:
		log.Warn("checks stopped: too much output")
	case errors.Is(err, errNotReady):
		log.Debug("checks have to wait", "err", err) // relay-grader tries again every two seconds
	case err != nil && r.Context().Err() == nil:
		log.Warn("checks failed", "err", err)
	default:
		log.Info("checks ended")
	}
}

// runner returns nil if there is no way into the server.
func (c *Checks) runner(env *labEnvironment, asset string) Runner {
	if env.isMachine(asset) {
		return c.Machines
	}
	return c.Containers
}

func (e *labEnvironment) ready(asset string) bool {
	for _, a := range e.Status.Assets {
		if a.Name == asset {
			return a.Ready
		}
	}
	return false
}

func (e *labEnvironment) isMachine(asset string) bool {
	for _, a := range e.Spec.Assets {
		if a.Name == asset {
			return a.Type == "vm"
		}
	}
	return false
}

// openChecks returns the "check" exercises of a server that have not passed yet.
func (e *labEnvironment) openChecks(asset string) []exercise {
	var open []exercise
	for _, ex := range e.Spec.Exercises {
		if ex.Type == "check" && ex.Asset == asset && !slices.Contains(e.Status.PassedExercises, ex.ID) {
			open = append(open, ex)
		}
	}
	return open
}

func checkScript(exercises []exercise) string {
	var checks, paths strings.Builder
	for i, ex := range exercises {
		fmt.Fprintf(&checks, "check %d %s %s %s\n", i, shellQuote(ex.ID), shellQuote(ex.Path), shellQuote(ex.Template))
		if ex.Path != "" {
			paths.WriteString(" " + shellQuote(ex.Path))
		}
	}
	return checkFunctions +
		"checks() {\n" + checks.String() + "}\n" +
		// The shell reads the braces as a whole, so cat cannot take the rest of the script. It
		// waits until relay-exec disconnects.
		"{\nwatch" + paths.String() + " &\ncat > /dev/null\nkill $!\n}\n"
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// flushWriter sends every write at once instead of collecting a large response.
type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if err != nil {
		return n, err
	}
	return n, http.NewResponseController(f.w).Flush()
}
