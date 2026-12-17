//go:build !windows

package progress

import (
	"io"
	"os"

	"golang.org/x/term"
)

// enableANSIConsole reports whether ANSI cursor control can be used on out.
// Non-file writers (tests, pipes) are assumed to accept the bytes as written.
func enableANSIConsole(out io.Writer) bool {
	f, ok := out.(*os.File)
	if !ok {
		return true
	}
	return term.IsTerminal(int(f.Fd()))
}
