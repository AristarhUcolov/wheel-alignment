//go:build windows

package main

import (
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"

	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
)

var (
	errNoEngine = i18n.Err("движок WebView2 недоступен")
	errEngine   = i18n.Err("движок WebView2 не запустился")
	errSilent   = i18n.Err("движок WebView2 не ответил")
)

// engineState tells the page why there is no window.
func engineState(err error) string {
	if err == errNoEngine {
		return "missing"
	}
	return "failed"
}

// runWindow shows the interface in a native window and blocks until the window
// is closed. WebView2 ships with Windows 11 and every updated Windows 10, so on
// the machines this is for it is simply there; when it is not, the caller falls
// back to the browser.
//
// Now and then the window is gone and the main thread is not back: see watch.
// Then stuck is called from another goroutine with what would have been
// returned, and this function does not return any more.
func runWindow(url, data string, stuck func(error)) error {
	// Asked first: the library opens its window before it looks for the
	// engine, and an empty window would flash by.
	if v, err := webviewloader.GetInstalledVersion(); err == nil && v == "" {
		noWindow.Store(true)
		return errNoEngine
	}
	wt := &watch{title: i18n.T("Сход-развал — запускается…"), data: data}
	defer wt.back()
	go wt.follow(stuck)
	w, err := wt.open(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  profile(data),
		WindowOptions: webview2.WindowOptions{
			Title:  wt.title,
			Width:  1440,
			Height: 900,
			IconId: 1, // из rsrc_windows_amd64.syso
			Center: true,
		},
	})
	if w == nil {
		return err
	}
	defer w.Destroy()
	hwnd.Store(uintptr(w.Window()))
	defer hwnd.Store(0)
	w.SetTitle(i18n.T("Сход-развал — открытый стенд"))
	w.SetSize(1024, 640, webview2.HintMin)
	maximize(w.Window())
	w.Navigate(url)
	w.Run()
	return nil
}

// The engine's folders in the data directory.
const (
	profileDir     = "webview"
	profileSpare   = "webview-spare-" // the beginning of the name
	profileRefused = "webview-refused"
)

// profile is the folder for the engine's own things: its cache, the permission
// the camera prompt remembers. It is in the data directory, not next to the
// program — which may be in Program Files or on a read-only stick.
//
// A folder can cost the program its window. One engine has it at a time, and
// that of a copy shut a moment ago keeps it for some seconds more and lets
// nobody in; it may be closed to us; it may be damaged. So another is used when
// the usual one is not to be had at once, and after a start that came to nothing
// the usual one is made anew.
func profile(data string) string {
	dir, refused := filepath.Join(data, profileDir), filepath.Join(data, profileRefused)
	go drop(spares(data))
	if ready(dir) {
		if _, err := os.Stat(refused); err != nil {
			return dir
		}
		if os.RemoveAll(dir) == nil && os.Remove(refused) == nil {
			return dir
		}
	}
	spare, err := os.MkdirTemp(data, profileSpare)
	if err != nil {
		return dir
	}
	log.Printf("папка движка занята или недоступна, на этот раз другая: %s", spare)
	return spare
}

// ready reports whether files can be made in the folder and no engine is at
// work there.
func ready(dir string) bool {
	if !writable(dir) {
		return false
	}
	// The engine keeps this file open for as long as it runs. After a power cut
	// it may be there with nobody behind it.
	f, err := os.OpenFile(filepath.Join(dir, "EBWebView", "lockfile"), os.O_RDWR, 0)
	if err == nil {
		_ = f.Close()
	}
	return err == nil || errors.Is(err, os.ErrNotExist)
}

// spares lists the other folders of earlier times.
func spares(data string) (dirs []string) {
	list, _ := os.ReadDir(data)
	for _, e := range list {
		if e.IsDir() && strings.HasPrefix(e.Name(), profileSpare) {
			dirs = append(dirs, filepath.Join(data, e.Name()))
		}
	}
	return dirs
}

// drop removes folders. What is still in use in them stays till the next time.
func drop(dirs []string) {
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
}

// writable reports whether files can be made in the folder, which is made first
// if need be. Without that the engine shows a message about it and waits for an
// answer, in front of an empty window.
func writable(dir string) bool {
	if os.MkdirAll(dir, 0o755) != nil {
		return false
	}
	f, err := os.CreateTemp(dir, "check-")
	if err != nil {
		return false
	}
	_ = f.Close()
	return os.Remove(f.Name()) == nil
}

// Variables for the tests.
var (
	// engineTimeout is how long the engine may keep the person before an empty
	// window. A cold start on an old laptop takes ten seconds and more; an
	// engine silent for this long has hung.
	engineTimeout = 45 * time.Second
	// shutTimeout is how long the library may take to give the main thread
	// back once the window is gone; a quarter of it if the engine was still
	// starting, for then there is little hope.
	shutTimeout = 2 * time.Second
	// engineExe is the engine's program, as Windows lists it.
	engineExe = "msedgewebview2.exe"
)

// watch looks after the window from another thread. The main one is the
// library's for as long as there is a window, and it does not always come back:
// shut a window whose engine is still starting, and Windows holds the thread
// until the engine is ready, for a minute or for good. Nothing would be on the
// screen, and a new copy would go on waiting for this one. So then the program
// goes on without that thread.
type watch struct {
	title   string      // of the window while the engine starts
	data    string      // the data directory
	settled atomic.Bool // the engine has answered, or its time is up
	failed  atomic.Bool // the engine has refused
	over    atomic.Bool // the main thread is back, or is given up
}

// back says that the main thread has come back from the library. If it is given
// up already, the program is being ended without it, and here it stops.
func (wt *watch) back() {
	if wt.over.Swap(true) {
		select {}
	}
}

// refused notes that there will be no window, and that the engine is to have a
// new folder next time: see profile.
func (wt *watch) refused() {
	wt.failed.Store(true)
	noWindow.Store(true)
	_ = os.WriteFile(filepath.Join(wt.data, profileRefused), nil, 0o644)
}

// follow calls stuck if the window is no more and the main thread is not back,
// with nil if the person has shut the window and the reason if it was no use.
func (wt *watch) follow(stuck func(error)) {
	var (
		h     uintptr   // the window, once there is one
		due   time.Time // when the main thread ought to have been back
		late  bool
		start = time.Now()
		tick  = time.NewTicker(50 * time.Millisecond)
		open  bool
	)
	defer tick.Stop()
	for range tick.C {
		if wt.over.Load() {
			return
		}
		if h == 0 {
			if h = hwnd.Load(); h == 0 {
				h = ownWindow(wt.title)
			}
		}
		if !late && time.Since(start) > engineTimeout && wt.settled.CompareAndSwap(false, true) {
			late = true
			if h != 0 {
				const wmClose = 0x10
				_, _, _ = procPostMessage.Call(h, wmClose, 0, 0)
			}
		}
		if !open && !late && h != 0 && wt.settled.Load() {
			open = true
			tick.Reset(500 * time.Millisecond) // from here on there is no hurry
		}
		switch {
		case !late && (h == 0 || exists(h)):
			due = time.Time{}
		case due.IsZero():
			due = time.Now().Add(shutTimeout)
			if !open {
				due = time.Now().Add(shutTimeout / 4)
			}
		case time.Now().After(due):
			if wt.over.Swap(true) {
				return // back after all
			}
			if !open {
				engineLeft.Store(true)
			}
			var why error
			switch {
			case late:
				why = errSilent
				wt.refused()
			case wt.failed.Load():
				why = errEngine
			}
			log.Printf("окна больше нет, а библиотека не отвечает (движок не ответил вовремя: %v)", late)
			stuck(why)
			return
		}
	}
}

// open makes the window and waits for the engine to fill it. A refusal of the
// engine — a profile it cannot write, an update broken off half way — the
// library takes by ending the whole program, by falling over or by waiting for
// ever, and its empty window stays on the screen; here it is no window and
// nothing worse. Neither a window nor an error says that the person shut the
// window while the engine was still starting.
func (wt *watch) open(o webview2.WebViewOptions) (w webview2.WebView, err error) {
	out := log.Writer()
	log.SetOutput(fatalTrap{out})
	defer func() {
		late := !wt.settled.CompareAndSwap(false, true)
		log.SetOutput(out)
		r := recover()
		if r == nil && w != nil && !late {
			return
		}
		engineLeft.Store(true)
		left := ownWindow(wt.title)
		w = nil
		switch {
		case late:
			err = errSilent
		case left != 0:
			err = errEngine
		default:
			return
		}
		wt.refused()
		log.Printf("окно не открылось: %v, движок не ответил вовремя: %v", r, late)
		if left != 0 {
			_, _, _ = procDestroyWindow.Call(left)
		}
	}()
	return webview2.NewWithOptions(o), nil
}

// engineLeft says that the program has started an engine and has no use for it:
// the person shut the window before it was ready, it refused, or it hung.
var engineLeft atomic.Bool

// dropEngine ends such an engine. Left to itself it keeps its folder for a few
// seconds after the program is gone, and one that has hung keeps it for good.
// It comes last of all, when everything is saved: the library may bring the
// program down over it. An engine that has worked leaves by itself, for it may
// still be printing the report.
func dropEngine() {
	if engineLeft.Load() {
		endEngine()
	}
}

// endEngine ends the engine this program has started, if it is still there. It
// does not wait for the end, which may come only after this program's own: the
// engine's window is inside this program's.
func endEngine() {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	since := startTime(windows.CurrentProcess())
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if int(e.ParentProcessID) != os.Getpid() || !strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), engineExe) {
			continue
		}
		h, herr := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID)
		if herr != nil {
			continue
		}
		// An older one was started by somebody who had this number before.
		if startTime(h) >= since {
			_ = windows.TerminateProcess(h, 1)
		}
		_ = windows.CloseHandle(h)
	}
}

// startTime is when a process was started, or zero if Windows does not say.
func startTime(p windows.Handle) int64 {
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(p, &created, &exited, &kernel, &user) != nil {
		return 0
	}
	return created.Nanoseconds()
}

// fatalTrap is the log while the window is being opened: it turns log.Fatal,
// after the line is written, into a panic, which can be dealt with.
type fatalTrap struct{ io.Writer }

func (t fatalTrap) Write(p []byte) (int, error) {
	n, err := t.Writer.Write(p)
	var pc [16]uintptr
	frames := runtime.CallersFrames(pc[:runtime.Callers(2, pc[:])])
	for {
		f, more := frames.Next()
		if strings.HasPrefix(f.Function, "log.Fatal") {
			panic(strings.TrimSpace(string(p)))
		}
		if !more {
			return n, err
		}
	}
}

// ownWindow finds this program's window by its title, for the time when the
// library has opened it and not yet given it out. Zero means there is none.
func ownWindow(title string) uintptr {
	name, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return 0
	}
	return findWindow(name, func(h uintptr) bool {
		var pid uint32
		_, _ = windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
		return int(pid) == os.Getpid()
	})
}

// exists reports whether a window of this program is still there: to be seen or
// at least among the windows on the desktop. One that is being closed is
// neither, however long that takes. Both are asked, for the program ends by the
// answer: a window that does not respond for a while Windows hides behind a
// picture of it, and other programs may take one into a window of their own.
func exists(h uintptr) bool {
	seen, _, _ := procIsWindowVisible.Call(h)
	return seen != 0 || findWindow(nil, func(other uintptr) bool { return other == h }) != 0
}

// findWindow goes through the library's windows, of this program and of others
// built with it; with a title, only through those that have it.
func findWindow(title *uint16, is func(h uintptr) bool) uintptr {
	class, _ := windows.UTF16PtrFromString("webview") // the library's name for its windows
	for h := uintptr(0); ; {
		h, _, _ = procFindWindowEx.Call(0, h, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)))
		if h == 0 || is(h) {
			return h
		}
	}
}

// hwnd is the program's window while it is open; noWindow says that there will
// not be one.
var (
	hwnd     atomic.Uintptr
	noWindow atomic.Bool
)

var (
	user32                 = windows.NewLazySystemDLL("user32.dll")
	procShowWindow         = user32.NewProc("ShowWindow")
	procShowWindowAsync    = user32.NewProc("ShowWindowAsync")
	procIsIconic           = user32.NewProc("IsIconic")
	procIsWindowVisible    = user32.NewProc("IsWindowVisible")
	procSetForeground      = user32.NewProc("SetForegroundWindow")
	procAllowSetForeground = user32.NewProc("AllowSetForegroundWindow")
	procFindWindowEx       = user32.NewProc("FindWindowExW")
	procDestroyWindow      = user32.NewProc("DestroyWindow")
	procPostMessage        = user32.NewProc("PostMessageW")
)

// showWindow brings the program's window to the front, for a second copy that
// was started while this one runs. It reports whether the window is open, and
// if not, whether it is about to be: the engine takes a while to start on an
// old computer.
func showWindow() (open, opening bool) {
	h := hwnd.Load()
	if h == 0 || !exists(h) {
		return false, !noWindow.Load() // or the program is about to end
	}
	const swRestore = 9
	if min, _, _ := procIsIconic.Call(h); min != 0 {
		_, _, _ = procShowWindowAsync.Call(h, swRestore)
	}
	_, _, _ = procSetForeground.Call(h)
	return true, false
}

// sameProgram reports whether a process is alive and runs this program, going by
// the name of its file: after a restart of Windows the number may be somebody
// else's.
func sameProgram(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if ev, _ := windows.WaitForSingleObject(h, 0); ev == windows.WAIT_OBJECT_0 {
		return false // it has ended, and somebody still holds on to it
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return false
	}
	exe, err := os.Executable()
	return err == nil && sameName(windows.UTF16ToString(buf[:n]), exe)
}

// allowForeground passes on the right to come to the front, which Windows gives
// to the program the person has just started.
func allowForeground() {
	const anyProcess = ^uintptr(0) // ASFW_ANY
	_, _, _ = procAllowSetForeground.Call(anyProcess)
}

// leave ends the program without waiting for its threads: one of them may be
// stuck in closing the window.
func leave(code int) {
	_ = windows.TerminateProcess(windows.CurrentProcess(), uint32(code))
	os.Exit(code)
}

// maximize opens the window full screen: the adjustment screen is meant to be
// read from under a car, and every pixel of digit height counts.
func maximize(hwnd unsafe.Pointer) {
	const swMaximize = 3
	_, _, _ = procShowWindow.Call(uintptr(hwnd), swMaximize)
}

// notify shows a message box: a program started from a shortcut has no
// console to print to.
func notify(msg string) {
	t, _ := syscall.UTF16PtrFromString(msg)
	c, _ := syscall.UTF16PtrFromString(i18n.T("Сход-развал"))
	_, _ = windows.MessageBox(0, t, c, windows.MB_OK|windows.MB_ICONINFORMATION)
}
