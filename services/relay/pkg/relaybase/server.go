package relaybase

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/alexsviridov/linuxlab/relay/pkg/pbclient"
)

const maxConnsPerUser = 16

// Config is read from the environment and is the same for every relay.
type Config struct {
	Port           string        // RELAY_LISTEN_PORT, default 8080
	PocketBaseURL  string        // RELAY_POCKETBASE_URL, required
	LabsNamespace  string        // RELAY_LABS_NAMESPACE, required
	OnlyAttempt    string        // RELAY_ATTEMPT_ID, optional
	AllowedOrigins []string      // RELAY_ALLOWED_ORIGINS, optional, comma-separated
	DrainTimeout   time.Duration // RELAY_DRAIN_TIMEOUT, default 30s
}

func LoadConfig() (Config, error) {
	cfg := Config{
		Port:          port(),
		PocketBaseURL: os.Getenv("RELAY_POCKETBASE_URL"),
		LabsNamespace: os.Getenv("RELAY_LABS_NAMESPACE"),
		OnlyAttempt:   os.Getenv("RELAY_ATTEMPT_ID"),
		DrainTimeout:  30 * time.Second,
	}
	if cfg.PocketBaseURL == "" {
		return Config{}, errors.New("RELAY_POCKETBASE_URL is required")
	}
	if cfg.LabsNamespace == "" {
		return Config{}, errors.New("RELAY_LABS_NAMESPACE is required")
	}
	for origin := range strings.SplitSeq(os.Getenv("RELAY_ALLOWED_ORIGINS"), ",") {
		if origin = strings.TrimSpace(origin); origin != "" {
			cfg.AllowedOrigins = append(cfg.AllowedOrigins, origin)
		}
	}
	if raw := os.Getenv("RELAY_DRAIN_TIMEOUT"); raw != "" {
		timeout, err := time.ParseDuration(raw)
		if err != nil || timeout < 0 {
			return Config{}, fmt.Errorf("invalid RELAY_DRAIN_TIMEOUT %q", raw)
		}
		cfg.DrainTimeout = timeout
	}
	return cfg, nil
}

func port() string {
	if p := os.Getenv("RELAY_LISTEN_PORT"); p != "" {
		return p
	}
	return "8080"
}

// SetupLogging writes JSON logs to stdout. LOG_LEVEL=debug enables debug output.
func SetupLogging() {
	level := slog.LevelInfo
	if os.Getenv("LOG_LEVEL") == "debug" {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})))
}

// Healthcheck implements the --healthcheck flag used by the image's HEALTHCHECK.
func Healthcheck() {
	if len(os.Args) != 2 || os.Args[1] != "--healthcheck" {
		return
	}
	resp, err := http.Get("http://localhost:" + port() + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		os.Exit(1)
	}
	os.Exit(0)
}

func NewHandler(cfg Config, backend Backend) *Handler {
	return &Handler{
		Backend:        backend,
		Authorizer:     pbclient.New(cfg.PocketBaseURL),
		Limiter:        NewConnLimiter(maxConnsPerUser),
		OnlyAttempt:    cfg.OnlyAttempt,
		AllowedOrigins: cfg.AllowedOrigins,
	}
}

// ShutdownContext is cancelled on SIGTERM or SIGINT.
func ShutdownContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
}

// Run serves every handler on its route until ctx is cancelled. It then stops accepting
// connections and waits up to cfg.DrainTimeout for open sessions to finish.
func Run(ctx context.Context, cfg Config, handlers map[string]*Handler) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	for route, handler := range handlers {
		mux.Handle(route, handler)
	}
	srv := &http.Server{Addr: ":" + cfg.Port, Handler: mux, ReadHeaderTimeout: 10 * time.Second}

	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("relay started", "port", cfg.Port)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	slog.Info("draining sessions", "timeout", cfg.DrainTimeout.String())
	drainCtx, cancel := context.WithTimeout(context.Background(), cfg.DrainTimeout)
	defer cancel()

	// Shutdown does not wait for WebSockets, so they are tracked by the handlers.
	_ = srv.Shutdown(drainCtx)
	drained := make(chan struct{})
	go func() {
		for _, handler := range handlers {
			handler.active.Wait()
		}
		close(drained)
	}()
	select {
	case <-drained:
		slog.Info("all sessions finished")
	case <-drainCtx.Done():
		slog.Warn("drain timeout, closing remaining sessions")
	}
	return nil
}
