package exec

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"
	"k8s.io/client-go/tools/remotecommand"
)

type ptyRequest struct {
	Term                          string
	Cols, Rows, WidthPx, HeightPx uint32
	Modes                         string
}

// login is one shell on the fake machine, after its terminal has been set up.
type login struct {
	t       *testing.T
	user    string
	command string
	pty     ptyRequest
	conn    *ssh.ServerConn
	channel ssh.Channel
	resizes chan [2]uint32
}

func (l *login) exit(status uint32) {
	_, _ = l.channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
	_ = l.channel.Close()
}

// waitForInput reads until it has seen want.
func (l *login) waitForInput(want string) {
	var got []byte
	buf := make([]byte, 100)
	for !bytes.Contains(got, []byte(want)) {
		n, err := l.channel.Read(buf)
		if err != nil {
			l.t.Errorf("input: got %q, want %q", got, want)
			return
		}
		got = append(got, buf[:n]...)
	}
}

func newKey(t *testing.T) (ssh.Signer, []byte) {
	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private) // the format of Helm's genPrivateKey
	if err != nil {
		t.Fatal(err)
	}
	encoded := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	signer, err := ssh.ParsePrivateKey(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return signer, encoded
}

// fakeMachine runs one of logins for each connection, in this order, and refuses more.
func fakeMachine(t *testing.T, logins ...func(*login)) *SSH {
	key, _ := newKey(t)
	hostKey, _ := newKey(t)
	config := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, offered ssh.PublicKey) (*ssh.Permissions, error) {
		if !bytes.Equal(offered.Marshal(), key.PublicKey().Marshal()) {
			return nil, io.EOF
		}
		return nil, nil
	}}
	config.AddHostKey(hostKey)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		defer func() { _ = listener.Close() }()
		for _, run := range logins {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			serveLogin(t, conn, config, run)
		}
	}()
	return &SSH{
		key:        key,
		user:       func(context.Context, Target) (string, error) { return "student", nil },
		address:    func(Target) string { return listener.Addr().String() },
		retryDelay: time.Millisecond,
		retryLimit: 5 * time.Second,
		keepAlive:  5 * time.Second,
	}
}

func serveLogin(t *testing.T, conn net.Conn, config *ssh.ServerConfig, run func(*login)) {
	defer func() { _ = conn.Close() }()
	serverConn, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		t.Errorf("handshake: %v", err)
		return
	}
	go ssh.DiscardRequests(requests)
	channel, requests, err := (<-channels).Accept()
	if err != nil {
		t.Errorf("accept: %v", err)
		return
	}
	l := &login{t: t, user: serverConn.User(), conn: serverConn, channel: channel, resizes: make(chan [2]uint32, 10)}
	shell := make(chan struct{})
	go func() {
		for r := range requests {
			switch r.Type {
			case "pty-req":
				_ = ssh.Unmarshal(r.Payload, &l.pty)
			case "exec":
				var request struct{ Command string }
				_ = ssh.Unmarshal(r.Payload, &request)
				l.command = request.Command
				close(shell)
			case "window-change":
				var size struct{ Cols, Rows, WidthPx, HeightPx uint32 }
				_ = ssh.Unmarshal(r.Payload, &size)
				l.resizes <- [2]uint32{size.Cols, size.Rows}
			}
			if r.WantReply {
				_ = r.Reply(true, nil)
			}
		}
	}()
	<-shell
	run(l)
}

// runSSH runs Exec with an open stdin and the first size 120x40, and returns the output.
func runSSH(t *testing.T, s *SSH, stdin io.Reader, resize chan remotecommand.TerminalSize) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resize <- remotecommand.TerminalSize{Width: 120, Height: 40}
	var stdout bytes.Buffer
	err := s.Exec(ctx, Target{Namespace: "ns", AttemptID: "x1", Asset: "server-0"}, stdin, &stdout, resize)
	return stdout.String(), err
}

func TestSSH_opens_a_terminal(t *testing.T) {
	resize := make(chan remotecommand.TerminalSize, 1)
	s := fakeMachine(t, func(l *login) {
		if l.user != "student" {
			t.Errorf("user: got %q", l.user)
		}
		if l.command != "a-x1-server-0" {
			t.Errorf("name of the machine: got %q", l.command)
		}
		if l.pty.Term != "xterm-256color" || l.pty.Cols != 120 || l.pty.Rows != 40 {
			t.Errorf("terminal: got %+v", l.pty)
		}
		_, _ = io.WriteString(l.channel, "$ ")
		l.waitForInput("exit\r")
		resize <- remotecommand.TerminalSize{Width: 200, Height: 50}
		for size := range l.resizes {
			if size == [2]uint32{200, 50} {
				break
			}
		}
		l.exit(1) // the last command failed, the session did not
	})
	stdin, typed := io.Pipe()
	go func() {
		// Input is dropped until the shell is there, so type like an impatient user.
		for {
			if _, err := io.WriteString(typed, "exit\r"); err != nil {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	defer func() { _ = stdin.Close() }()

	output, err := runSSH(t, s, stdin, resize)
	if err != nil {
		t.Errorf("leaving the shell is not an error, got %v", err)
	}
	if output != "$ " {
		t.Errorf("output: got %q", output)
	}
}

func TestSSH_connects_again(t *testing.T) {
	bye := func(l *login) {
		_, _ = io.WriteString(l.channel, "welcome")
		l.exit(0)
	}
	for name, first := range map[string]func(*login){
		"when the setup script is still running": func(l *login) { l.exit(sshNotReady) },
		"when the connection is lost":            func(l *login) { _ = l.conn.Close() },
		"when a reboot kills the shell": func(l *login) {
			_, _ = l.channel.SendRequest("exit-signal", false, ssh.Marshal(struct {
				Signal     string
				CoreDumped bool
				Error      string
				Lang       string
			}{Signal: "HUP"}))
			_ = l.channel.Close()
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := fakeMachine(t, first, bye)
			stdin, _ := io.Pipe()
			output, err := runSSH(t, s, stdin, make(chan remotecommand.TerminalSize, 1))
			if err != nil {
				t.Errorf("got %v", err)
			}
			if output != sshWaiting+"welcome" {
				t.Errorf("output: got %q", output)
			}
		})
	}
}

func TestSSH_waits_only_as_long_as_there_is_a_lab(t *testing.T) {
	answers := []error{nil, errors.New("the API server is restarting"), errSSHNotOffered}
	s := fakeMachine(t, func(l *login) { _ = l.conn.Close() })
	s.user = func(context.Context, Target) (string, error) {
		err := answers[0]
		answers = answers[1:]
		return "student", err
	}
	stdin, _ := io.Pipe()
	if _, err := runSSH(t, s, stdin, make(chan remotecommand.TerminalSize, 1)); err != errSSHNotOffered {
		t.Errorf("got %v", err)
	}
	if len(answers) != 0 {
		t.Errorf("%d checks of the lab are missing", len(answers))
	}
}

func TestSSH_drops_a_machine_that_stops_answering(t *testing.T) {
	hang := make(chan struct{})
	defer close(hang)
	s := fakeMachine(t, func(*login) { <-hang })
	// The fake machine answers keepalives, so take away its answers.
	real := s.address(Target{})
	frozen := freezingProxy(t, real)
	s.address = func(Target) string { return frozen }
	s.keepAlive = 100 * time.Millisecond
	s.retryLimit = 0

	stdin, _ := io.Pipe()
	_, err := runSSH(t, s, stdin, make(chan remotecommand.TerminalSize, 1))
	if err == nil || !strings.Contains(err.Error(), "cannot be reached") {
		t.Errorf("got %v", err)
	}
}

// freezingProxy forwards to address and stops after 200 ms without closing anything.
func freezingProxy(t *testing.T, address string) string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		client, err := listener.Accept()
		if err != nil {
			return
		}
		_ = listener.Close()
		server, err := net.Dial("tcp", address)
		if err != nil {
			return
		}
		t.Cleanup(func() { _, _ = client.Close(), server.Close() })
		go func() { _, _ = io.Copy(server, client) }()
		_ = server.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		_, _ = io.Copy(client, server)
	}()
	return listener.Addr().String()
}

func TestSSH_stops_with_its_context(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := fakeMachine(t, func(l *login) {
		cancel()
		_ = l.conn.Wait()
	})
	stdin, _ := io.Pipe()
	resize := make(chan remotecommand.TerminalSize)
	close(resize)
	if err := s.Exec(ctx, Target{}, stdin, io.Discard, resize); err != context.Canceled {
		t.Errorf("got %v", err)
	}
}

func TestSSH_reads_input_while_it_waits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := &sshTerminal{}
		stdin, typed := io.Pipe()
		go func() { _, _ = io.Copy(term, stdin) }()
		if _, err := io.WriteString(typed, "typed during boot"); err != nil {
			t.Error(err)
		}
		_ = typed.Close()
	})
}

func TestSSH_runs_a_script(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan struct{})
	s := fakeMachine(t, func(l *login) {
		defer close(ended)
		if l.user != "root" || l.command != "a-x1-server-0 check" || l.pty.Term != "" {
			t.Errorf("got %q as %q with terminal %q", l.command, l.user, l.pty.Term)
		}
		l.waitForInput("the script")
		_, _ = io.WriteString(l.channel, "1.1\n")
		_ = l.conn.Wait()
	})
	stdin, script := io.Pipe()
	defer func() { _ = script.Close() }()
	go func() { _, _ = io.WriteString(script, "the script") }()
	stdout, stdoutW := io.Pipe()
	result := make(chan error)
	go func() { result <- s.Run(ctx, Target{AttemptID: "x1", Asset: "server-0"}, stdin, stdoutW) }()

	line := make([]byte, 4)
	if _, err := io.ReadFull(stdout, line); err != nil || string(line) != "1.1\n" {
		t.Errorf("output: got %q (%v)", line, err)
	}
	cancel()
	if err := <-result; err == nil {
		t.Error("a script that was cut off is an error")
	}
	<-ended
}

func TestSSH_tells_that_a_machine_is_not_ready(t *testing.T) {
	s := fakeMachine(t, func(l *login) { l.exit(sshNotReady) })
	for _, state := range []string{"setup is running", "no sshd"} {
		stdin, _ := io.Pipe()
		err := s.Run(context.Background(), Target{AttemptID: "x1", Asset: "server-0"}, stdin, io.Discard)
		if !errors.Is(err, errNotReady) {
			t.Errorf("%s: got %v", state, err)
		}
	}
}

func TestNewSSH(t *testing.T) {
	_, encoded := newKey(t)
	s, err := NewSSH(encoded, "cluster.test", &LabEnvironments{})
	if err != nil {
		t.Fatal(err)
	}
	want := "server-0.a-x1.rootenv-labs.svc.cluster.test.:22"
	if got := s.address(Target{Namespace: "rootenv-labs", AttemptID: "x1", Asset: "server-0"}); got != want {
		t.Errorf("address: got %q, want %q", got, want)
	}
	if _, err := NewSSH([]byte("no key"), "cluster.test", &LabEnvironments{}); err == nil {
		t.Error("expected an error for a broken key")
	}
}

func TestSSHUser(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/lab.rootenv.io/v1alpha1/namespaces/ns/labenvironments/x1" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"spec": {"assets": [
			{"name": "server-0", "user": "student", "protocols": ["ssh", "console"]},
			{"name": "server-1", "protocols": ["ssh"]},
			{"name": "server-2", "protocols": ["console"]}]}}`)
	}))
	defer srv.Close()
	labs := &LabEnvironments{host: srv.URL, client: srv.Client()}

	for _, c := range []struct{ attempt, asset, want string }{
		{"x1", "server-0", "student"},
		{"x1", "server-1", "root"},
		{"x1", "server-2", ""}, // the lab does not offer SSH
		{"x1", "server-3", ""},
		{"x2", "server-0", ""},
	} {
		got, err := labs.SSHUser(context.Background(), Target{Namespace: "ns", AttemptID: c.attempt, Asset: c.asset})
		if got != c.want || (c.want == "") != errors.Is(err, errSSHNotOffered) {
			t.Errorf("%s/%s: got %q, %v", c.attempt, c.asset, got, err)
		}
	}
}
