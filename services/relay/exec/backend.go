package exec

import (
	"context"
	"encoding/binary"
	"errors"
	"io"

	"github.com/alexsviridov/linuxlab/relay/pkg/relaybase"
	"github.com/coder/websocket"
	"k8s.io/client-go/tools/remotecommand"
)

// Target is the lab server that a terminal belongs to. The attempt ID comes from an authorized
// session, which is what keeps users in their own lab.
type Target struct {
	Namespace string
	AttemptID string
	Asset     string
}

// Name must match the names labenv-operator gives to lab pods and virtual machines.
func (t Target) Name() string {
	return "a-" + t.AttemptID + "-" + t.Asset
}

// Execer connects a terminal to a lab server until either side closes it: KubeExecer to a
// shell in a pod, Console to the serial console of a virtual machine, SSH to a shell in one.
type Execer interface {
	Exec(ctx context.Context, target Target, stdin io.Reader, stdout io.Writer, resize <-chan remotecommand.TerminalSize) error
}

// Backend implements relaybase.Backend: it connects the browser to an Execer.
type Backend struct {
	Namespace  string
	Execer     Execer
	GraderAddr string // empty disables forwarding output to relay-grader
	Sessions   *Sessions
}

// Serve proxies WebSocket ↔ Execer for the session's asset.
func (b *Backend) Serve(ctx context.Context, conn *websocket.Conn, s relaybase.Session) error {
	if s.Finished {
		return relaybase.ErrFinished
	}
	// Only the Execer gets this context. Cancelling a read or a write of conn drops the
	// connection, and the browser would not learn why the session ended.
	execCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if b.Sessions != nil {
		var end func()
		execCtx, end = b.Sessions.start(execCtx, s.AttemptID)
		defer end()
	}

	forwarder := NewForwarder(b.GraderAddr, s.AttemptID, s.Asset)
	defer forwarder.Close()

	stdinR, stdinW := io.Pipe()
	defer func() { _ = stdinR.Close() }() // unblocks the reader below if exec ends first
	stdoutR, stdoutW := io.Pipe()
	resizeCh := make(chan remotecommand.TerminalSize, 1)

	execDone := make(chan error, 1)
	go func() {
		target := Target{Namespace: b.Namespace, AttemptID: s.AttemptID, Asset: s.Asset}
		err := b.Execer.Exec(execCtx, target, stdinR, stdoutW, resizeCh)
		execDone <- err
		_ = stdoutW.Close()
	}()

	// stdout → WebSocket
	stdoutDone := make(chan struct{})
	go func() {
		defer close(stdoutDone)
		defer func() { _ = stdoutR.Close() }() // unblocks the Execer if the browser is gone
		buf := make([]byte, 32*1024)
		for {
			n, err := stdoutR.Read(buf)
			if n > 0 {
				if werr := conn.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
					return
				}
				forwarder.Send(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	// WebSocket → stdin (with resize handling)
	go func() {
		defer cancel() // WS disconnect cancels the exec context
		defer func() { _ = stdinW.Close() }()
		defer close(resizeCh)
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			// resize frame: \x01 + cols (uint16 LE) + rows (uint16 LE)
			if len(data) == 5 && data[0] == 0x01 {
				cols := binary.LittleEndian.Uint16(data[1:3])
				rows := binary.LittleEndian.Uint16(data[3:5])
				select {
				case <-resizeCh: // an older size that nobody has read yet
				default:
				}
				resizeCh <- remotecommand.TerminalSize{Width: cols, Height: rows}
				continue
			}
			if _, err := stdinW.Write(data); err != nil {
				return
			}
		}
	}()

	err := <-execDone
	<-stdoutDone
	if errors.Is(context.Cause(execCtx), relaybase.ErrFinished) {
		return relaybase.ErrFinished
	}
	return err
}
