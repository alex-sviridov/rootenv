package main

import (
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
	backend := &exec.Backend{
		Namespace:  cfg.LabsNamespace,
		Execer:     execer,
		GraderAddr: os.Getenv("RELAY_GRADER_ADDR"),
	}

	ctx, stop := relaybase.ShutdownContext()
	defer stop()
	return relaybase.Run(ctx, cfg, "/relay/exec/{attempt}/{asset}/{$}", relaybase.NewHandler(cfg, backend))
}
