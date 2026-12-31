// Package relaybase holds what relay-exec and relay-grader share: access
// checks, connection handling, configuration and graceful shutdown.
package relaybase

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/alexsviridov/linuxlab/relay/pkg/pbclient"
	"github.com/coder/websocket"
)

const (
	authCookie          = "pb_auth"
	defaultPingInterval = 30 * time.Second
)

// Both values become part of Kubernetes object names and API paths. Attempt
// IDs must not contain hyphens: in "a-<attempt>-<asset>" the first hyphen after
// the ID is what separates one attempt's pods from another's.
var (
	attemptIDPattern = regexp.MustCompile(`^[a-z0-9]{1,40}$`)
	assetPattern     = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
)

// ValidAttemptID reports whether id is safe to use in names and paths.
func ValidAttemptID(id string) bool { return attemptIDPattern.MatchString(id) }

// StatusFinished is the close code that tells the browser that the user has finished the lab.
const StatusFinished websocket.StatusCode = 4001

// ErrFinished ends a session with StatusFinished.
var ErrFinished = errors.New("the lab is finished")

// Session identifies an authorized connection.
type Session struct {
	UserID    string
	AttemptID string
	Asset     string // empty for routes without an {asset} segment
	Finished  bool   // the user had finished the lab before connecting
}

// Backend does the relay-specific work for an authorized connection. Serve must
// keep reading from conn, otherwise pings are not answered.
type Backend interface {
	Serve(ctx context.Context, conn *websocket.Conn, s Session) error
}

// Authorizer returns the user behind the token if they own the attempt.
type Authorizer interface {
	Authorize(ctx context.Context, token, attemptID string) (pbclient.Access, error)
}

// Handler authorizes a request before upgrading it to a WebSocket, then hands
// the connection to Backend.
type Handler struct {
	Backend        Backend
	Authorizer     Authorizer
	Limiter        *ConnLimiter
	OnlyAttempt    string        // if set, all other attempts are refused
	AllowedOrigins []string      // extra origins; the request's own host is always allowed
	PingInterval   time.Duration // defaults to 30s

	active sync.WaitGroup
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.active.Add(1)
	defer h.active.Done()

	s := Session{AttemptID: r.PathValue("attempt"), Asset: r.PathValue("asset")}
	if !ValidAttemptID(s.AttemptID) || (s.Asset != "" && !assetPattern.MatchString(s.Asset)) {
		http.Error(w, "invalid attempt or asset", http.StatusBadRequest)
		return
	}
	log := slog.With("attempt_id", s.AttemptID, "asset", s.Asset)

	if h.OnlyAttempt != "" && s.AttemptID != h.OnlyAttempt {
		log.Warn("attempt is not served by this relay")
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	access, status := h.authorize(r, s.AttemptID, log)
	if status != http.StatusOK {
		http.Error(w, http.StatusText(status), status)
		return
	}
	s.UserID, s.Finished = access.UserID, access.Finished
	log = log.With("user_id", s.UserID)

	if !h.Limiter.Acquire(s.UserID) {
		log.Warn("connection limit exceeded")
		http.Error(w, "too many connections", http.StatusTooManyRequests)
		return
	}
	defer h.Limiter.Release(s.UserID)

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: h.AllowedOrigins})
	if err != nil {
		log.Warn("ws accept failed", "err", err)
		return
	}
	defer func() { _ = conn.CloseNow() }()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go h.keepAlive(ctx, cancel, conn)

	log.Info("ws connected")
	err = h.Backend.Serve(ctx, conn, s)
	log.Info("ws disconnected")

	if errors.Is(err, ErrFinished) {
		_ = conn.Close(StatusFinished, err.Error())
		return
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Error("session failed", "err", err)
		_ = conn.Close(websocket.StatusInternalError, "session failed")
		return
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
}

// authorize returns the user's access, or the HTTP status to refuse the request with.
func (h *Handler) authorize(r *http.Request, attemptID string, log *slog.Logger) (pbclient.Access, int) {
	cookie, err := r.Cookie(authCookie)
	if err != nil {
		return pbclient.Access{}, http.StatusUnauthorized
	}
	access, err := h.Authorizer.Authorize(r.Context(), cookie.Value, attemptID)
	switch {
	case err == nil:
		return access, http.StatusOK
	case errors.Is(err, pbclient.ErrUnauthorized):
		log.Warn("access denied", "err", err)
		return access, http.StatusUnauthorized
	case errors.Is(err, pbclient.ErrForbidden):
		log.Warn("access denied", "err", err)
		return access, http.StatusForbidden
	default:
		log.Error("access check failed", "err", err)
		return access, http.StatusBadGateway
	}
}

// keepAlive stops proxies from closing an idle terminal and ends the session
// when the client is gone.
func (h *Handler) keepAlive(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn) {
	interval := h.PingInterval
	if interval == 0 {
		interval = defaultPingInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pingCtx, stop := context.WithTimeout(ctx, interval)
			err := conn.Ping(pingCtx)
			stop()
			if err != nil {
				cancel()
				return
			}
		}
	}
}
