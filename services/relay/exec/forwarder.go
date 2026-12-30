package exec

import (
	"encoding/json"
	"log/slog"
	"net"
	"time"
)

const (
	forwarderQueue      = 256 // a serial console sends almost every character on its own
	forwarderTimeout    = 5 * time.Second
	forwarderRetryDelay = 5 * time.Second
)

// Forwarder copies one terminal's output to relay-grader: a JSON header line
// naming the attempt and asset, then the raw bytes. It is best effort: output is
// dropped when relay-grader is slow or down, so the terminal is never affected.
type Forwarder struct {
	addr     string
	header   []byte
	queue    chan []byte
	dropping bool
}

// NewForwarder starts forwarding to addr. An empty addr disables forwarding.
func NewForwarder(addr, attemptID, asset string) *Forwarder {
	header, _ := json.Marshal(map[string]string{"attempt": attemptID, "asset": asset})
	f := &Forwarder{addr: addr, header: append(header, '\n'), queue: make(chan []byte, forwarderQueue)}
	if addr != "" {
		go f.run()
	}
	return f
}

// Send queues a copy of data and never blocks. It must not be called after Close.
func (f *Forwarder) Send(data []byte) {
	if f.addr == "" {
		return
	}
	select {
	case f.queue <- append([]byte(nil), data...):
		f.dropping = false
	default:
		if !f.dropping {
			slog.Warn("relay-grader is slow, dropping output", "addr", f.addr)
		}
		f.dropping = true
	}
}

// Close ends forwarding once the queued output is delivered. It does not wait.
func (f *Forwarder) Close() { close(f.queue) }

func (f *Forwarder) run() {
	var conn net.Conn
	var retryAt time.Time
	for data := range f.queue {
		if conn == nil {
			if time.Now().Before(retryAt) {
				continue
			}
			var err error
			if conn, err = f.connect(); err != nil {
				slog.Warn("relay-grader is unreachable, dropping output", "addr", f.addr, "err", err)
				retryAt = time.Now().Add(forwarderRetryDelay)
				continue
			}
		}
		if err := write(conn, data); err != nil {
			slog.Warn("connection to relay-grader lost", "addr", f.addr, "err", err)
			_ = conn.Close()
			conn = nil
		}
	}
	if conn != nil {
		_ = conn.Close()
	}
}

func (f *Forwarder) connect() (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", f.addr, forwarderTimeout)
	if err != nil {
		return nil, err
	}
	if err := write(conn, f.header); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func write(conn net.Conn, data []byte) error {
	if err := conn.SetWriteDeadline(time.Now().Add(forwarderTimeout)); err != nil {
		return err
	}
	_, err := conn.Write(data)
	return err
}
