package exec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
	"k8s.io/client-go/tools/remotecommand"
)

const (
	sshNotReady = 75 // exit status of a login that should be tried again, see labenv-operator

	sshConnectTimeout = 10 * time.Second
	sshRetryDelay     = 3 * time.Second
	sshRetryLimit     = 15 * time.Minute
	sshKeepAlive      = 15 * time.Second

	// Leaves the full-screen mode of a program that was cut off, and resets colors and the cursor.
	sshWaiting = "\x1b[?1049l\x1b[!p\r\nWaiting for the machine to accept SSH connections. Its tty console shows what it is doing.\r\n"
)

var errSetupRunning = errors.New("the setup script is still running, or this is another machine")

// SSH implements Execer with a shell in a virtual machine. While the machine boots or reboots,
// it keeps trying to connect. It also implements Runner, for checks.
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
func NewSSH(privateKey []byte, clusterDomain string, labs *LabEnvironments) (*SSH, error) {
	key, err := ssh.ParsePrivateKey(privateKey)
	if err != nil {
		return nil, err
	}
	return &SSH{
		key:  key,
		user: labs.SSHUser,
		address: func(t Target) string {
			// The name comes from the headless Service of the attempt.
			return fmt.Sprintf("%s.a-%s.%s.svc.%s.:22", t.Asset, t.AttemptID, t.Namespace, clusterDomain)
		},
		retryDelay: sshRetryDelay,
		retryLimit: sshRetryLimit,
		keepAlive:  sshKeepAlive,
	}, nil
}

// Exec runs until the user leaves the shell, ctx is cancelled, the lab is gone, or the machine
// has not been reachable for retryLimit.
func (s *SSH) Exec(ctx context.Context, target Target, stdin io.Reader, stdout io.Writer, resize <-chan remotecommand.TerminalSize) error {
	term := newSSHTerminal(resize)
	go func() { _, _ = io.Copy(term, stdin) }()
	go term.followSize(resize)

	var waitingSince time.Time
	for {
		started, err := s.runShell(ctx, target, term, stdout)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err == nil:
			return nil
		case errors.Is(err, errSSHNotOffered):
			return err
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

// runShell returns nil when the user has left the shell, and an error otherwise. started tells
// whether there was a shell at all.
func (s *SSH) runShell(ctx context.Context, target Target, term *sshTerminal, stdout io.Writer) (started bool, err error) {
	user, err := s.user(ctx, target) // every time: the lab may be gone by now
	if err != nil {
		return false, err
	}
	client, err := s.connect(ctx, target, user)
	if err != nil {
		return false, err
	}
	defer func() { _ = client.Close() }()
	session, stdin, err := startShell(client, target, term.currentSize(), stdout)
	if err != nil {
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
		return false, errSetupRunning
	case exit.Signal() != "":
		return true, err // a reboot kills the shell before it closes the connection
	default:
		return true, nil // the status of the last command, not a failure of the session
	}
}

// Run implements Runner. It always logs in as root: the student may be somebody else.
func (s *SSH) Run(ctx context.Context, target Target, stdin io.Reader, stdout io.Writer) error {
	client, err := s.connect(ctx, target, "root")
	if err != nil {
		return fmt.Errorf("%w: %w", errNotReady, err)
	}
	defer func() { _ = client.Close() }()
	session, err := client.NewSession()
	if err != nil {
		return err
	}
	// With session.Stdin instead, Run would wait for the end of stdin.
	sessionStdin, err := session.StdinPipe()
	if err != nil {
		return err
	}
	session.Stdout = stdout
	go func() { _, _ = io.Copy(sessionStdin, stdin) }()

	err = session.Run(target.Name() + " check")
	var exit *ssh.ExitError
	if errors.As(err, &exit) && exit.ExitStatus() == sshNotReady {
		return fmt.Errorf("%w: %w", errNotReady, errSetupRunning)
	}
	return err
}

// connect logs in. The connection closes when ctx is cancelled or the machine stops answering.
func (s *SSH) connect(ctx context.Context, target Target, user string) (*ssh.Client, error) {
	conn, err := (&net.Dialer{Timeout: sshConnectTimeout}).DialContext(ctx, "tcp", s.address(target))
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	client, err := s.login(conn, user)
	if err != nil {
		stop()
		_ = conn.Close()
		return nil, err
	}
	go func() {
		defer stop()
		s.dropDeadConnection(client, conn)
	}()
	return client, nil
}

func (s *SSH) login(conn net.Conn, user string) (*ssh.Client, error) {
	if err := conn.SetDeadline(time.Now().Add(sshConnectTimeout)); err != nil {
		return nil, err
	}
	sshConn, channels, requests, err := ssh.NewClientConn(conn, conn.RemoteAddr().String(), &ssh.ClientConfig{
		User: user,
		Auth: []ssh.AuthMethod{ssh.PublicKeys(s.key)},
		// The machine creates its host key itself, so there is nothing to compare it with.
		// The command names the machine, so another lab's machine does not let us in.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		return nil, err
	}
	return ssh.NewClient(sshConn, channels, requests), conn.SetDeadline(time.Time{})
}

// startShell tells the machine which one it should be. All machines accept the same key, and an
// address may already belong to a machine of another user when DNS still has the old answer.
// The machine compares the name with its own and opens the shell, see labenv-operator.
func startShell(client *ssh.Client, target Target, size remotecommand.TerminalSize, stdout io.Writer) (*ssh.Session, io.Writer, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, nil, err
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	session.Stdout = stdout
	if err := session.RequestPty("xterm-256color", int(size.Height), int(size.Width), ssh.TerminalModes{ssh.IUTF8: 1}); err != nil {
		return nil, nil, err
	}
	return session, stdin, session.Start(target.Name())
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
