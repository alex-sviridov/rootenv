package grader

import (
	"regexp"
	"strings"
)

const (
	maxLines   = 10
	maxPartial = 16 * 1024
)

var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;]*[a-zA-Z]")

// stripANSI removes terminal escape sequences (color, cursor movement) so
// regex templates match what a human reads, not raw PTY control bytes.
func stripANSI(s string) string {
	return ansiEscape.ReplaceAllString(s, "")
}

// lineBuffer keeps the last maxLines complete lines of a terminal, without ANSI
// escapes. Its size is bounded whatever the terminal prints.
type lineBuffer struct {
	partial string
	lines   []string
}

// Add appends output and reports whether it completed at least one line.
func (b *lineBuffer) Add(chunk []byte) bool {
	lines := strings.Split(stripANSI(b.partial+string(chunk)), "\n")
	last := len(lines) - 1
	b.partial = lines[last]
	if len(b.partial) > maxPartial {
		b.partial = b.partial[len(b.partial)-maxPartial:]
	}
	b.lines = append(b.lines, lines[:last]...)
	if extra := len(b.lines) - maxLines; extra > 0 {
		b.lines = append([]string(nil), b.lines[extra:]...)
	}
	return last > 0
}

func (b *lineBuffer) String() string {
	return strings.Join(b.lines, "\n")
}
