package main

import (
	"log/slog"
	"net"
	"os"

	"github.com/alexsviridov/linuxlab/relay/grader"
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
	backend := grader.NewBackend(store)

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

	ctx, stop := relaybase.ShutdownContext()
	defer stop()
	return relaybase.Run(ctx, cfg, map[string]*relaybase.Handler{
		"/relay/grade/{attempt}/{$}": relaybase.NewHandler(cfg, backend),
	})
}
