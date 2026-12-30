package grader

import (
	"bytes"
	"fmt"
	"testing"
)

func TestLineBuffer_joins_partial_lines(t *testing.T) {
	var b lineBuffer
	if b.Add([]byte("hello wor")) || b.String() != "" {
		t.Error("an incomplete line must not be reported")
	}
	if !b.Add([]byte("ld\nsecond\nthird")) {
		t.Error("completed lines were not reported")
	}
	if got, want := b.String(), "hello world\nsecond"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLineBuffer_keeps_last_lines(t *testing.T) {
	var b lineBuffer
	for i := range 15 {
		b.Add(fmt.Appendf(nil, "%d\n", i))
	}
	if got, want := b.String(), "5\n6\n7\n8\n9\n10\n11\n12\n13\n14"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLineBuffer_strips_ansi(t *testing.T) {
	var b lineBuffer
	b.Add([]byte("\x1b[32mchown bob\x1b"))
	b.Add([]byte("[0m file\n")) // escape split between chunks
	if got, want := b.String(), "chown bob file"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLineBuffer_strips_the_prompt_of_a_virtual_machine(t *testing.T) {
	var b lineBuffer
	b.Add([]byte("\x1b]0;root@server-0:~\x07\x1b[?2004h[root@server-0 ~]# exportfs -v\n\x1b[?2004l/srv/nfs\n"))
	if got, want := b.String(), "[root@server-0 ~]# exportfs -v\n/srv/nfs"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLineBuffer_bounds_endless_line(t *testing.T) {
	var b lineBuffer
	for range 100 {
		b.Add(bytes.Repeat([]byte("x"), 32*1024))
	}
	if len(b.partial) > maxPartial {
		t.Errorf("partial line grew to %d bytes", len(b.partial))
	}
	b.Add([]byte("END\n"))
	if got := b.String(); got[len(got)-3:] != "END" {
		t.Error("the end of a long line was lost")
	}
}
