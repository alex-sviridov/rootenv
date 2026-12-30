package relaybase

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

func setRequired(t *testing.T) {
	t.Setenv("RELAY_POCKETBASE_URL", "http://backend")
	t.Setenv("RELAY_LABS_NAMESPACE", "rootenv-labs")
}

func TestLoadConfig_defaults(t *testing.T) {
	setRequired(t)
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "8080" || cfg.DrainTimeout != 30*time.Second || cfg.OnlyAttempt != "" || cfg.AllowedOrigins != nil {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadConfig_invalid(t *testing.T) {
	for name, value := range map[string]string{
		"RELAY_POCKETBASE_URL": "",
		"RELAY_LABS_NAMESPACE": "",
		"RELAY_DRAIN_TIMEOUT":  "soon",
	} {
		t.Run(name, func(t *testing.T) {
			setRequired(t)
			t.Setenv(name, value)
			if _, err := LoadConfig(); err == nil {
				t.Errorf("%s=%q was accepted", name, value)
			}
		})
	}
}

// startRelay runs a relay on a free port and returns its URL, a function that
// begins shutdown, and a channel closed when Run returns.
func startRelay(t *testing.T, drain time.Duration) (string, context.CancelFunc, chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()

	h := &Handler{Backend: newEchoBackend(), Authorizer: fakeAuth{}, Limiter: NewConnLimiter(10)}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := Run(ctx, Config{Port: port, DrainTimeout: drain}, map[string]*Handler{"/relay/exec/{attempt}/{asset}/{$}": h}); err != nil {
			t.Errorf("Run: %v", err)
		}
	}()

	url := "http://127.0.0.1:" + port
	for range 100 {
		if resp, err := http.Get(url + "/healthz"); err == nil {
			_ = resp.Body.Close()
			return url, cancel, stopped
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("relay did not start")
	return "", nil, nil
}

func TestRun_drains_open_sessions(t *testing.T) {
	url, shutdown, stopped := startRelay(t, 10*time.Second)
	conn, _ := dial(t, url+"/relay/exec/attempt1/main/", "good", nil)
	conn.CloseRead(context.Background())

	shutdown()
	time.Sleep(200 * time.Millisecond)
	if _, err := http.Get(url + "/healthz"); err == nil {
		t.Error("new connections are accepted while draining")
	}
	pingCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := conn.Ping(pingCtx); err != nil {
		t.Errorf("open session was dropped while draining: %v", err)
	}

	_ = conn.CloseNow()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("relay did not stop after its last session closed")
	}
}

func TestRun_stops_at_drain_timeout(t *testing.T) {
	url, shutdown, stopped := startRelay(t, 200*time.Millisecond)
	dial(t, url+"/relay/exec/attempt1/main/", "good", nil)
	shutdown()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("relay ignored the drain timeout")
	}
}
