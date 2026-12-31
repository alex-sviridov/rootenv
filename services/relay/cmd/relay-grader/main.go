package main

import (
	"log/slog"
	"net"
	"os"

	"github.com/alexsviridov/linuxlab/relay/grader"
	"github.com/alexsviridov/linuxlab/relay/pkg/finishedlabs"
	"github.com/alexsviridov/linuxlab/relay/pkg/relaybase"
)

func main() {
	relaybase.Healthcheck()
	relaybase.SetupLogging()
	if err := run(); err != nil {
		slog.Error("relay-grader failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := relaybase.LoadConfig()
	if err != nil {
		return err
	}
	store, err := grader.NewKubeStore(cfg.LabsNamespace)
	if err != nil {
		return err
	}
	watcher, err := finishedlabs.New(cfg.LabsNamespace)
	if err != nil {
		return err
	}
	ctx, stop := relaybase.ShutdownContext()
	defer stop()

	var checker grader.Checker
	relayChecker := grader.RelayChecker{BaseURL: os.Getenv("RELAY_CHECKS_URL")}
	if relayChecker.BaseURL != "" {
		checker = relayChecker
	}
	backend := grader.NewBackend(store, checker)
	backend.Finished = watcher.Finished
	finalChecks := grader.NewFinalChecks(store, relayChecker)
	go watcher.Run(ctx, func(attemptID string) {
		go backend.Freeze(attemptID)
		go finalChecks.Run(ctx, attemptID)
	})

	internalPort := os.Getenv("RELAY_GRADER_INTERNAL_PORT")
	if internalPort == "" {
		internalPort = "8081"
	}
	ln, err := net.Listen("tcp", ":"+internalPort)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	go backend.ServeTerminals(ln)

	return relaybase.Run(ctx, cfg, map[string]*relaybase.Handler{
		"/relay/grade/{attempt}/{$}": relaybase.NewHandler(cfg, backend),
	})
}
