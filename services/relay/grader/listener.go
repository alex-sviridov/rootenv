package grader

import (
	"bufio"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"time"

	"github.com/alexsviridov/linuxlab/relay/pkg/relaybase"
)

const headerTimeout = 10 * time.Second

// ServeTerminals grades terminal output sent by relay-exec, one connection per
// terminal: a JSON header line, then raw output. There is no authentication, so
// a NetworkPolicy must allow only relay-exec to connect. Returns when ln closes.
func (b *Backend) ServeTerminals(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			slog.Error("failed to accept a terminal connection", "err", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go b.serveTerminal(conn)
	}
}

func (b *Backend) serveTerminal(conn net.Conn) {
	defer func() { _ = conn.Close() }()

	reader := bufio.NewReaderSize(conn, 32*1024)
	_ = conn.SetReadDeadline(time.Now().Add(headerTimeout))
	line, err := reader.ReadSlice('\n')
	if err != nil {
		slog.Warn("terminal connection without a header", "err", err)
		return
	}
	var header struct {
		Attempt string `json:"attempt"`
		Asset   string `json:"asset"`
	}
	if err := json.Unmarshal(line, &header); err != nil || !relaybase.ValidAttemptID(header.Attempt) || header.Asset == "" {
		slog.Warn("terminal connection with an invalid header", "err", err)
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	a, err := b.acquire(header.Attempt)
	if err != nil {
		slog.Error("failed to load tasks", "attempt_id", header.Attempt, "err", err)
		return
	}
	defer b.release(a)

	var output lineBuffer
	chunk := make([]byte, 32*1024)
	for {
		n, err := reader.Read(chunk)
		if output.Add(chunk[:n]) {
			a.grade(header.Asset, output.String())
		}
		if err != nil {
			return
		}
	}
}
