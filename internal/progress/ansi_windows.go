//go:build windows

package progress

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// enableANSIConsole enables Windows virtual terminal processing on out. It
// returns false when ANSI cursor control cannot be used (legacy conhost or a
// handle that is not a console), so the caller can fall back to plain output.
func enableANSIConsole(out io.Writer) bool {
	f, ok := out.(*os.File)
	if !ok {
		return true
	}
	h := windows.Handle(f.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return false
	}
	if mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0 {
		return true
	}
	if err := windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
		return false
	}
	return true
}
