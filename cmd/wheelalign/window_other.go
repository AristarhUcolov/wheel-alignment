//go:build !windows

package main

import (
	"fmt"
	"os"

	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
)

var errNoWindow = i18n.Err("отдельное окно есть только в сборке для Windows")

// runWindow has no native implementation outside Windows yet; the caller opens
// the browser instead, which works everywhere.
func runWindow(url, data string, stuck func(error)) error { return errNoWindow }

// engineState: no engine is missing here, there is no window to begin with.
func engineState(error) string { return "" }

// showWindow: there is no window to bring to the front, see runWindow.
func showWindow() (open, opening bool) { return false, false }

// sameProgram reports whether a process is alive and runs this program. macOS
// has no /proc to ask, and there nobody is waited for.
func sameProgram(pid int) bool {
	theirs, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return false
	}
	exe, err := os.Executable()
	return err == nil && sameName(theirs, exe)
}

func allowForeground() {}

func dropEngine() {}

func leave(code int) { os.Exit(code) }

func notify(msg string) {}
