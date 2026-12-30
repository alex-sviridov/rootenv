package exec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"k8s.io/client-go/tools/remotecommand"
)

const (
	sshNotReady = 75 // exit status of a login before setup is done, see labenv-operator

	sshConnectTimeout = 10 * time.Second
	sshRetryDelay     = 3 * time.Second
	sshRetryLimit     = 15 * time.Minute
	sshKeepAlive      = 15 * time.Second
	sshSizeTimeout    = time.Second

	// Leaves the full-screen mode of a program that was cut off, and resets colors and the cursor.
	sshWaiting = "\x1b[?1049l\x1b[!p\r\nWaiting for the machine to accept SSH connections. Its tty console shows what it is doing.\r\n"
)

// SSH implements Execer with a shell in a virtual machine. While the machine boots or reboots,
// it keeps trying to connect.
type SSH struct {
	key        ssh.Signer
	user       func(context.Context, Target) (string, error)
	address    func(Target) string
	retryDelay time.Duration
	retryLimit time.Duration
	keepAlive  time.Duration
}

// NewSSH creates an SSH that logs in with a private key in PEM format. clusterDomain is the
// DNS domain of the cluster.
func NewSSH(privateKey []byte, clusterDomain string, users *SSHUsers) (*SSH, error) {
	key, err := ssh.ParsePrivateKey(privateKey)
	if err != nil {
		return nil, err
	}
	return &SSH{
		key:  key,
		user: users.User,
		address: func(t Target) string {
			// The name comes from the headless Service of the attempt.
			return fmt.Sprintf("%s.a-%s.%s.svc.%s.:22", t.Asset, t.AttemptID, t.Namespace, clusterDomain)
		},
		retryDelay: sshRetryDelay,
		retryLimit: sshRetryLimit,
		keepAlive:  sshKeepAlive,
	}, nil
}

// Exec runs until the user leaves the shell, ctx is cancelled, or the machine has not been
// reachable for retryLimit.
func (s *SSH) Exec(ctx context.Context, target Target, stdin io.Reader, stdout, _ io.Writer, resize <-chan remotecommand.TerminalSize) error {
	user, err := s.user(ctx, target)
	if err != nil {
		return err
	}
	config := &ssh.ClientConfig{
		User: user,
		Auth: []ssh.AuthMethod{ssh.PublicKeys(s.key)},
		// The machine creates its host key itself, so there is nothing to compare it with. The
		// network policy decides who can answer at this address, and the private key is never
		// sent.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}

	term := newSSHTerminal(resize)
	go func() { _, _ = io.Copy(term, stdin) }()
	go term.followSize(resize)

	var waitingSince time.Time
	for {
		started, err := s.runShell(ctx, s.address(target), config, term, stdout)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			return nil
		}
		if started || waitingSince.IsZero() {
			slog.Info("waiting for ssh", "attempt_id", target.AttemptID, "asset", target.Asset, "err", err)
			waitingSince = time.Now()
			if _, err := io.WriteString(stdout, sshWaiting); err != nil {
				return err
			}
		}
		if time.Since(waitingSince) > s.retryLimit {
			return fmt.Errorf("the machine cannot be reached over ssh: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.retryDelay):
		}
	}
}

// runShell returns nil when the user has left the shell, and an error when it makes sense to
// connect again. started tells whether there was a shell at all.
func (s *SSH) runShell(ctx context.Context, address string, config *ssh.ClientConfig, term *sshTerminal, stdout io.Writer) (started bool, err error) {
	conn, err := (&net.Dialer{Timeout: sshConnectTimeout}).DialContext(ctx, "tcp", address)
	if err != nil {
		return false, err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	// From the shell on, dropDeadConnection takes over.
	if err := conn.SetDeadline(time.Now().Add(sshConnectTimeout)); err != nil {
		return false, err
	}
	sshConn, channels, requests, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		return false, err
	}
	client := ssh.NewClient(sshConn, channels, requests)
	session, err := client.NewSession()
	if err != nil {
		return false, err
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		return false, err
	}
	session.Stdout = stdout
	size := term.currentSize()
	if err := session.RequestPty("xterm-256color", int(size.Height), int(size.Width), ssh.TerminalModes{ssh.IUTF8: 1}); err != nil {
		return false, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return false, err
	}
	go s.dropDeadConnection(client, conn)
	if err := session.Shell(); err != nil {
		return false, err
	}
	term.attach(session, stdin)
	defer term.detach()

	err = session.Wait()
	var exit *ssh.ExitError
	if !errors.As(err, &exit) {
		return true, err // nil, or the connection is lost
	}
	switch {
	case exit.ExitStatus() == sshNotReady:
		return false, errors.New("the setup script is still running")
	case exit.Signal() != "":
		return true, err // a reboot kills the shell before it closes the connection
	default:
		return true, nil // the status of the last command, not a failure of the session
	}
}

// dropDeadConnection closes conn when the machine stops answering, for example after a crash.
// It returns when the connection is closed.
func (s *SSH) dropDeadConnection(client *ssh.Client, conn net.Conn) {
	for {
		time.Sleep(s.keepAlive)
		timeout := time.AfterFunc(s.keepAlive, func() { _ = conn.Close() })
		_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
		timeout.Stop()
		if err != nil {
			return
		}
	}
}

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
		session := t.session
		t.mu.Unlock()
		if session != nil {
			_ = session.WindowChange(int(size.Height), int(size.Width))
		}
	}
}

func (t *sshTerminal) currentSize() remotecommand.TerminalSize {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.size
}

func (t *sshTerminal) attach(session *ssh.Session, stdin io.Writer) {
	t.mu.Lock()
	t.session, t.stdin = session, stdin
	size := t.size
	t.mu.Unlock()
	_ = session.WindowChange(int(size.Height), int(size.Width)) // it may have changed meanwhile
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
