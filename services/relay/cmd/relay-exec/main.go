package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/alexsviridov/linuxlab/relay/exec"
	"github.com/alexsviridov/linuxlab/relay/pkg/finishedlabs"
	"github.com/alexsviridov/linuxlab/relay/pkg/relaybase"
)

func main() {
	relaybase.Healthcheck()
	relaybase.SetupLogging()
	if err := run(); err != nil {
		slog.Error("relay-exec failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := relaybase.LoadConfig()
	if err != nil {
		return err
	}
	execer, err := exec.NewKubeExecer()
	if err != nil {
		return err
	}
	labs, err := exec.NewLabEnvironments()
	if err != nil {
		return err
	}
	console, err := exec.NewConsole()
	if err != nil {
		return err
	}
	watcher, err := finishedlabs.New(cfg.LabsNamespace)
	if err != nil {
		return err
	}
	sessions := exec.NewSessions(watcher.Finished)
	// Not stopped on SIGTERM: terminals may stay open long after it.
	go watcher.Run(context.Background(), sessions.Close)
	newHandler := func(execer exec.Execer) *relaybase.Handler {
		return relaybase.NewHandler(cfg, &exec.Backend{
			Namespace:  cfg.LabsNamespace,
			Execer:     execer,
			GraderAddr: os.Getenv("RELAY_GRADER_ADDR"),
			Sessions:   sessions,
		})
	}

	checks := &exec.Checks{Namespace: cfg.LabsNamespace, Labs: labs, Containers: execer}
	handlers := map[string]*relaybase.Handler{
		"/relay/exec/{attempt}/{asset}/{$}":    newHandler(execer),
		"/relay/console/{attempt}/{asset}/{$}": newHandler(console),
	}
	if keyFile := os.Getenv("RELAY_SSH_KEY_FILE"); keyFile != "" {
		ssh, err := newSSH(keyFile, labs)
		if err != nil {
			return fmt.Errorf("ssh: %w", err)
		}
		handlers["/relay/ssh/{attempt}/{asset}/{$}"] = newHandler(ssh)
		checks.Machines = ssh
	}

	ctx, stop := relaybase.ShutdownContext()
	defer stop()
	if err := serveChecks(ctx, checks); err != nil {
		return err
	}
	return relaybase.Run(ctx, cfg, handlers)
}

// serveChecks does not wait for running checks on shutdown: relay-grader connects to another pod.
func serveChecks(ctx context.Context, checks *exec.Checks) error {
	ln, err := net.Listen("tcp", ":"+cmp.Or(os.Getenv("RELAY_CHECKS_PORT"), "8081"))
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /checks/{attempt}/{asset}", checks)
	mux.Handle("POST /final/{attempt}/{check}/{script}", &exec.FinalScripts{Checks: *checks})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("checks stopped", "err", err)
		}
	}()
	context.AfterFunc(ctx, func() { _ = srv.Close() })
	return nil
}

func newSSH(keyFile string, labs *exec.LabEnvironments) (*exec.SSH, error) {
	key, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, err
	}
	return exec.NewSSH(key, cmp.Or(os.Getenv("RELAY_CLUSTER_DOMAIN"), "cluster.local"), labs)
}
