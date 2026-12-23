//go:build windows

package cli

import (
	"io"

	"golang.org/x/sys/windows"
)

func init() { enableVT = enableWindowsVT }

// enableWindowsVT turns on ENABLE_VIRTUAL_TERMINAL_PROCESSING for the console
// behind w. A console that refuses it cannot interpret colour escapes, so the
// caller prints plain text.
func enableWindowsVT(w io.Writer) bool {
	f, ok := w.(interface{ Fd() uintptr })
	if !ok {
		return false
	}
	h := windows.Handle(f.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return false
	}
	if mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0 {
		return true
	}
	return windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
