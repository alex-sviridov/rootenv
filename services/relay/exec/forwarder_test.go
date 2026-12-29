package exec_test

import (
	"io"
	"net"
	"testing"
	"time"

	relayexec "github.com/alexsviridov/linuxlab/relay/exec"
)

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

// receive returns everything sent over the next connection until it closes.
func receive(t *testing.T, ln net.Listener) string {
	t.Helper()
	_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second))
	conn, err := ln.Accept()
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	data, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(data)
}

func TestForwarder_sends_header_then_raw_output(t *testing.T) {
	ln := listen(t)
	f := relayexec.NewForwarder(ln.Addr().String(), "attempt1", "main")
	f.Send([]byte("one\n"))
	f.Send([]byte{0xff, 0x00, '\n'}) // not valid UTF-8, must arrive unchanged
	f.Close()

	want := "{\"asset\":\"main\",\"attempt\":\"attempt1\"}\none\n\xff\x00\n"
	if got := receive(t, ln); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestForwarder_Send_copies_data(t *testing.T) {
	ln := listen(t)
	f := relayexec.NewForwarder(ln.Addr().String(), "attempt1", "main")
	buf := []byte("aaa\n")
	f.Send(buf)
	copy(buf, "bbb\n")
	f.Close()

	want := "{\"asset\":\"main\",\"attempt\":\"attempt1\"}\naaa\n"
	if got := receive(t, ln); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestForwarder_never_blocks(t *testing.T) {
	silent := listen(t) // accepts connections in the kernel, never reads
	for name, addr := range map[string]string{
		"disabled":    "",
		"unreachable": "127.0.0.1:1",
		"not reading": silent.Addr().String(),
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan struct{})
			go func() {
				f := relayexec.NewForwarder(addr, "attempt1", "main")
				for range 1000 {
					f.Send(make([]byte, 32*1024))
				}
				f.Close()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("Send or Close blocked")
			}
		})
	}
}
