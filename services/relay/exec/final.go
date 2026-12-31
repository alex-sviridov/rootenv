package exec

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/alexsviridov/linuxlab/relay/pkg/relaybase"
)

const (
	finalScriptTimeout = 30 // seconds
	// The student may have replaced the command timeout. This also covers the login.
	finalRunTimeout = 45 * time.Second
)

// FinalScripts runs one script of the final check and answers {"passed": bool}. Every other status
// than 200 means that there is no result: 410 that there will be none, 503 and 504 that it is worth
// trying again. There is no authentication, so a NetworkPolicy must allow only relay-grader to
// connect. The script comes from the LabEnvironment, and runs only after the lab is finished.
type FinalScripts struct {
	Checks
	timeout time.Duration // finalRunTimeout by default
}

func (f *FinalScripts) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	attemptID, checkID := r.PathValue("attempt"), r.PathValue("check")
	log := slog.With("attempt_id", attemptID, "check", checkID, "script", r.PathValue("script"))
	if !relaybase.ValidAttemptID(attemptID) {
		http.Error(w, "invalid attempt", http.StatusBadRequest)
		return
	}
	env, err := f.Labs.get(r.Context(), f.Namespace, attemptID)
	if errors.Is(err, errNoLab) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err != nil {
		log.Error("failed to read the lab", "err", err)
		http.Error(w, "cannot read the lab", http.StatusBadGateway)
		return
	}
	if !env.Spec.Finished {
		http.Error(w, "the lab is not finished", http.StatusConflict)
		return
	}
	script, ok := env.finalScript(checkID, r.PathValue("script"))
	if !ok {
		http.Error(w, "no such script", http.StatusNotFound)
		return
	}
	if env.stopped(script.Asset) {
		http.Error(w, "the server has stopped", http.StatusGone)
		return
	}
	if !env.ready(script.Asset) {
		http.Error(w, "the server is not ready", http.StatusServiceUnavailable)
		return
	}
	runner := f.runner(env, script.Asset)
	if runner == nil {
		log.Error("checks of a virtual machine need an SSH key")
		http.Error(w, "virtual machines are not enabled", http.StatusNotImplemented)
		return
	}

	timeout := f.timeout
	if timeout == 0 {
		timeout = finalRunTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	target := Target{Namespace: f.Namespace, AttemptID: attemptID, Asset: script.Asset}
	// The output is not used: the student may be root in the server and print anything.
	err = runner.Run(ctx, target, strings.NewReader(finalScriptInput(script.Script)), io.Discard)
	passed, ok := scriptResult(err)
	switch {
	case ok:
		log.Info("final script ended", "passed", passed)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"passed": passed})
	case r.Context().Err() != nil:
		log.Info("relay-grader has gone, final script stopped")
	case ctx.Err() != nil:
		log.Warn("final script timed out", "err", err)
		http.Error(w, "the server does not answer in time", http.StatusGatewayTimeout)
	default:
		log.Warn("final script did not run", "err", err)
		http.Error(w, "the server cannot be reached", http.StatusServiceUnavailable)
	}
}

// finalScriptInput is read by sh from stdin, so that the script is not visible in the arguments of
// a process. Without exit, sh would wait for more: over SSH stdin stays open.
func finalScriptInput(script string) string {
	return "CHECK=" + shellQuote(script) + " timeout -k 1 " + strconv.Itoa(finalScriptTimeout) +
		` sh -c 'eval "$CHECK"' < /dev/null > /dev/null 2>&1; exit $?` + "\n"
}

// scriptResult tells whether a script has succeeded. ok is false when its exit status is unknown,
// for example because the connection was lost.
func scriptResult(err error) (passed, ok bool) {
	if err == nil {
		return true, true
	}
	var signaled interface{ Signal() string }
	if errors.Is(err, errNotReady) || (errors.As(err, &signaled) && signaled.Signal() != "") {
		return false, false // a reboot kills the script before the connection closes
	}
	var exit interface{ ExitStatus() int } // of SSH and of Kubernetes
	return false, errors.As(err, &exit)
}

func (e *labEnvironment) finalScript(checkID, index string) (finalScript, bool) {
	i, err := strconv.Atoi(index)
	if err != nil || i < 0 {
		return finalScript{}, false
	}
	for _, check := range e.Spec.FinalCheck {
		if check.ID == checkID && i < len(check.Scripts) {
			return check.Scripts[i], true
		}
	}
	return finalScript{}, false
}

// stopped tells that a server has ended. It is not started again.
func (e *labEnvironment) stopped(asset string) bool {
	for _, a := range e.Status.Assets {
		if a.Name == asset {
			return a.Phase == "Failed" || a.Phase == "Succeeded"
		}
	}
	return false
}
