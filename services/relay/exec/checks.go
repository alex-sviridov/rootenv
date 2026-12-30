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
var watchFunction string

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
	defer func() { _ = stdin.Close() }()
	go func() { _, _ = io.WriteString(stdinW, script) }() // stays open: the end of stdin stops the script

	// The script goes through stdin because arguments are visible to everyone in the server.
	command := []string{"/bin/sh", "-c", fmt.Sprintf(`eval "$(head -c %d)"`, len(script))}
	log.Info("checks started", "exercises", len(exercises))
	err = c.Runner.Run(r.Context(), target, command, stdin, flushWriter{w})
	if err != nil && r.Context().Err() == nil {
		log.Warn("checks failed", "err", err)
		return
	}
	log.Info("checks ended")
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
	var b strings.Builder
	b.WriteString(watchFunction)
	b.WriteString("pids=\n")
	for _, ex := range exercises {
		fmt.Fprintf(&b, "watch %s %s %s &\npids=\"$pids $!\"\n", shellQuote(ex.ID), shellQuote(ex.Path), shellQuote(ex.Template))
	}
	b.WriteString("cat > /dev/null\nkill $pids 2> /dev/null\n")
	return b.String()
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
