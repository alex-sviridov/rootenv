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

// Runner runs a command in a lab server until it ends or ctx is cancelled.
type Runner interface {
	Run(ctx context.Context, target Target, command []string, stdin io.Reader, stdout io.Writer) error
}

// Checks runs the "check" exercises of a server and answers with the IDs of those that pass, one
// per line, until the client disconnects. There is no authentication, so a NetworkPolicy must
// allow only relay-grader to connect. The scripts come from the LabEnvironment, never from the
// client.
type Checks struct {
	Namespace string
	Labs      *LabEnvironments
	Runner    Runner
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

	script := checkScript(exercises)
	stdin, stdinW := io.Pipe()
	defer func() { _ = stdinW.Close() }()
	go func() { _, _ = io.WriteString(stdinW, script) }() // stays open: the end of stdin stops the script

	// The script goes through stdin because arguments are visible to everyone in the server.
	command := []string{"/bin/sh", "-c", fmt.Sprintf(`eval "$(head -c %d)"`, len(script))}
	log.Info("checks started", "exercises", len(exercises))
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// The Runner may still write after it has returned, so it must not get the response itself.
	stdout, stdoutW := io.Pipe()
	defer func() { _ = stdout.Close() }()
	go func() { _ = stdoutW.CloseWithError(c.Runner.Run(ctx, target, command, stdin, stdoutW)) }()
	n, err := io.Copy(flushWriter{w}, io.LimitReader(stdout, maxCheckOutput))
	switch {
	case n == maxCheckOutput:
		log.Warn("checks stopped: too much output")
	case err != nil && r.Context().Err() == nil:
		log.Warn("checks failed", "err", err)
	default:
		log.Info("checks ended")
	}
}

func (e *labEnvironment) ready(asset string) bool {
	for _, a := range e.Status.Assets {
		if a.Name == asset {
			return a.Ready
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
		"watch" + paths.String() + " &\n" +
		"cat > /dev/null\n" + // until relay-exec disconnects
		"kill $!\n"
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
