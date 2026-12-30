package main

import (
	"cmp"
	"fmt"
	"log/slog"
	"os"

	"github.com/alexsviridov/linuxlab/relay/exec"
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
	console, err := exec.NewConsole()
	if err != nil {
		return err
	}
	newHandler := func(execer exec.Execer) *relaybase.Handler {
		return relaybase.NewHandler(cfg, &exec.Backend{
			Namespace:  cfg.LabsNamespace,
			Execer:     execer,
			GraderAddr: os.Getenv("RELAY_GRADER_ADDR"),
		})
	}

	handlers := map[string]*relaybase.Handler{
		"/relay/exec/{attempt}/{asset}/{$}":    newHandler(execer),
		"/relay/console/{attempt}/{asset}/{$}": newHandler(console),
	}
	if keyFile := os.Getenv("RELAY_SSH_KEY_FILE"); keyFile != "" {
		ssh, err := newSSH(keyFile)
		if err != nil {
			return fmt.Errorf("ssh: %w", err)
		}
		handlers["/relay/ssh/{attempt}/{asset}/{$}"] = newHandler(ssh)
	}

	ctx, stop := relaybase.ShutdownContext()
	defer stop()
	return relaybase.Run(ctx, cfg, handlers)
}

func newSSH(keyFile string) (*exec.SSH, error) {
	key, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, err
	}
	users, err := exec.NewSSHUsers()
	if err != nil {
		return nil, err
	}
	return exec.NewSSH(key, cmp.Or(os.Getenv("RELAY_CLUSTER_DOMAIN"), "cluster.local"), users)
}
