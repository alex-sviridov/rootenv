package exec

import (
	"io"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"k8s.io/client-go/tools/remotecommand"
)

const sshSizeTimeout = time.Second

// sshTerminal connects the browser's input and window size to the current SSH session. Input
// is dropped while there is none: the browser must never wait, and nobody wants to run what they
// typed at a machine that was still booting.
type sshTerminal struct {
	mu      sync.Mutex
	size    remotecommand.TerminalSize
	session *ssh.Session
	stdin   io.Writer
}

// newSSHTerminal waits a moment for the browser's first message, its window size.
func newSSHTerminal(resize <-chan remotecommand.TerminalSize) *sshTerminal {
	t := &sshTerminal{size: remotecommand.TerminalSize{Width: 80, Height: 24}}
	select {
	case size, ok := <-resize:
		if ok {
			t.size = size
		}
	case <-time.After(sshSizeTimeout):
	}
	return t
}

func (t *sshTerminal) followSize(resize <-chan remotecommand.TerminalSize) {
	for size := range resize {
		t.mu.Lock()
		t.size = size
		t.sendSize()
		t.mu.Unlock()
	}
}

// sendSize needs the lock, so that the machine gets the sizes in the right order.
func (t *sshTerminal) sendSize() {
	if t.session != nil {
		_ = t.session.WindowChange(int(t.size.Height), int(t.size.Width))
	}
}

func (t *sshTerminal) currentSize() remotecommand.TerminalSize {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.size
}

func (t *sshTerminal) attach(session *ssh.Session, stdin io.Writer) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.session, t.stdin = session, stdin
	t.sendSize() // it may have changed since the terminal was requested
}

func (t *sshTerminal) detach() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.session, t.stdin = nil, nil
}

func (t *sshTerminal) Write(input []byte) (int, error) {
	t.mu.Lock()
	stdin := t.stdin
	t.mu.Unlock()
	if stdin != nil {
		_, _ = stdin.Write(input) // fails only when the session is over
	}
	return len(input), nil
}
