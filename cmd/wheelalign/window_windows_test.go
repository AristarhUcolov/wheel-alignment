package main

import (
	"bytes"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// TestFatalTrap: the window library ends the program with log.Fatal when the
// engine refuses to start. Under the trap the line is written, and the program
// goes on; ordinary lines pass as they are.
func TestFatalTrap(t *testing.T) {
	var out bytes.Buffer
	prev := log.Writer()
	log.SetOutput(fatalTrap{&out})
	defer log.SetOutput(prev)

	log.Print("an ordinary line")
	stopped := func() (r any) {
		defer func() { r = recover() }()
		log.Fatalf("Creating environment failed with %08x", 0x80070005)
		return nil
	}()
	if s, _ := stopped.(string); !strings.Contains(s, "80070005") {
		t.Errorf("caught %v", stopped)
	}
	log.Print("and one more") // the log is not left locked
	for _, want := range []string{"an ordinary line", "80070005", "and one more"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in the log:\n%s", want, out.String())
		}
	}
}

// TestOwnWindow: a window with another title, or another program's, is not this
// program's to close.
func TestOwnWindow(t *testing.T) {
	if h := ownWindow("no window has such a title"); h != 0 {
		t.Errorf("found window %x", h)
	}
}

// TestEngineIsFound: on a computer that has the engine the check made before
// the window says so — or nobody would ever see the window again.
func TestEngineIsFound(t *testing.T) {
	v, err := webviewloader.GetInstalledVersion()
	if err != nil {
		t.Fatal(err)
	}
	if v == "" {
		t.Skip("there is no WebView2 on this computer")
	}
	t.Log("WebView2", v)
}

// aWindow makes a window like the library's, which nobody sees, on a thread of
// its own that answers no messages — a main thread the library does not give
// back. The function returned destroys the window.
func aWindow(t *testing.T, title string) (shut func()) {
	t.Helper()
	type classEx struct {
		size, style                        uint32
		proc                               uintptr
		clsExtra, wndExtra                 int32
		instance, icon, cursor, background windows.Handle
		menu, name                         *uint16
		iconSm                             windows.Handle
	}
	class, _ := windows.UTF16PtrFromString("webview")
	name, _ := windows.UTF16PtrFromString(title)
	order, done := make(chan bool), make(chan uintptr)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		c := classEx{proc: user32.NewProc("DefWindowProcW").Addr(), name: class}
		c.size = uint32(unsafe.Sizeof(c))
		_, _, _ = user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&c))) // a second time it is there already
		h, _, _ := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(name)), 0, 0, 0, 100, 100, 0, 0, 0, 0)
		done <- h
		<-order
		ok, _, _ := procDestroyWindow.Call(h)
		done <- ok
	}()
	if <-done == 0 {
		t.Fatal("no window was made")
	}
	return func() {
		order <- true
		if <-done == 0 {
			t.Error("the window was not destroyed")
		}
	}
}

// TestWindowGoneThreadStuck: the main thread is the library's while there is a
// window. When it does not come back, the program learns that the window is gone
// all the same, and why.
func TestWindowGoneThreadStuck(t *testing.T) {
	defer func(e, s time.Duration) { engineTimeout, shutTimeout = e, s }(engineTimeout, shutTimeout)
	defer noWindow.Store(false)
	out := log.Writer()
	defer log.SetOutput(out)
	log.SetOutput(io.Discard)
	engineTimeout, shutTimeout = time.Minute, 1600*time.Millisecond
	data := t.TempDir()
	refused := func() bool {
		_, err := os.Stat(filepath.Join(data, profileRefused))
		return err == nil
	}

	const title = "a window of the tests"
	start := func(name string) (told chan error, wt *watch, ended chan struct{}) {
		told, wt, ended = make(chan error, 1), &watch{title: name, data: data}, make(chan struct{})
		go func() {
			wt.follow(func(err error) { told <- err })
			close(ended)
		}()
		return told, wt, ended
	}
	expect := func(what string, told chan error, want error) {
		t.Helper()
		select {
		case err := <-told:
			if err != want {
				t.Errorf("%s: told %v, want %v", what, err, want)
			}
		case <-time.After(20 * time.Second):
			t.Errorf("%s: told nothing", what)
		}
	}
	silent := func(what string, told chan error) {
		t.Helper()
		select {
		case err := <-told:
			t.Errorf("%s: told %v", what, err)
		case <-time.After(1200 * time.Millisecond):
		}
	}

	shut := aWindow(t, title)
	told, _, _ := start(title)
	silent("the window is open", told)
	shut()
	expect("shut by the person", told, nil)

	shut = aWindow(t, title)
	told, wt, ended := start(title)
	time.Sleep(300 * time.Millisecond)
	shut()
	wt.back()
	silent("the thread is back", told)
	<-ended
	if refused() {
		t.Error("the folder is blamed for a window the person has shut")
	}

	engineTimeout = 300 * time.Millisecond
	shut = aWindow(t, title)
	told, _, _ = start(title)
	expect("the engine is silent, the window stays", told, errSilent)
	shut()
	if !noWindow.Load() {
		t.Error("a second copy would go on waiting for the window")
	}
	if !refused() {
		t.Error("the next start would try the same folder again")
	}
	told, _, _ = start("no window has such a title")
	expect("the engine is silent, and no window at all", told, errSilent)
}

// TestProfile: the engine gets its usual folder whenever that can be had, and
// another one when it cannot: one it cannot have costs the program its window.
func TestProfile(t *testing.T) {
	out := log.Writer()
	defer log.SetOutput(out)
	log.SetOutput(io.Discard)

	put := func(path string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	names := func(dir string) string {
		t.Helper()
		list, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range list {
			got = append(got, e.Name())
		}
		return strings.Join(got, " ")
	}
	isSpare := func(data, dir string) bool {
		i, err := os.Stat(dir)
		return err == nil && i.IsDir() && filepath.Dir(dir) == data && strings.HasPrefix(filepath.Base(dir), profileSpare)
	}

	data := t.TempDir()
	usual := filepath.Join(data, profileDir)
	if got := profile(data); got != usual {
		t.Errorf("the first start: %s", got)
	}
	if left := names(usual); left != "" {
		t.Errorf("the check has left %s", left)
	}

	// The engine of a copy that has just ended is still there.
	lock := put(filepath.Join(usual, "EBWebView", "lockfile"))
	name, _ := windows.UTF16PtrFromString(lock)
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.CREATE_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	if err != nil {
		t.Fatal(err)
	}
	spare := profile(data)
	if !isSpare(data, spare) {
		t.Errorf("while the engine is there: %s", spare)
	}
	_ = windows.CloseHandle(h)
	if got := profile(data); got != usual {
		t.Errorf("when it has left: %s", got)
	}

	// After a power cut the file is there, and nobody behind it.
	put(lock)
	if got := profile(data); got != usual {
		t.Errorf("after a power cut: %s", got)
	}

	// Last time the engine would not start.
	put(filepath.Join(data, profileRefused))
	if got := profile(data); got != usual {
		t.Errorf("after a refusal: %s", got)
	}
	if left := names(data); strings.Contains(left, profileRefused) || strings.Contains(left, profileDir+" ") || left == profileDir {
		t.Errorf("after a refusal the folder is not made anew: %s", left)
	}

	// Something else in the folder's place is not ours to remove.
	data = t.TempDir()
	put(filepath.Join(data, profileDir))
	put(filepath.Join(data, profileRefused))
	if got := profile(data); !isSpare(data, got) {
		t.Errorf("a file in the folder's place: %s", got)
	}
	if _, err := os.Stat(filepath.Join(data, profileDir)); err != nil {
		t.Error("the file is gone")
	}

	// Folders of earlier times are cleared away, and nothing else is.
	data = t.TempDir()
	for _, p := range []string{"webview/EBWebView/x", "webview-spare-1/EBWebView/x", "webview-spare-22/x", "webview-app/x", "jobs/x", "webview-spare-notes.txt"} {
		put(filepath.Join(data, p))
	}
	drop(spares(data))
	if left := names(data); left != "jobs webview webview-app webview-spare-notes.txt" {
		t.Errorf("left: %s", left)
	}
}

// TestEndEngine: the engine goes together with the program that has started it,
// and nothing else that the program has started does.
func TestEndEngine(t *testing.T) {
	if os.Getenv("WHEELALIGN_TEST_SLEEP") != "" {
		time.Sleep(time.Minute) // this is the test itself, started as a program below
		return
	}
	defer func(s string) { engineExe = s }(engineExe)
	engineExe = "engine-of-the-tests.exe"

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	start := func(name string) (kill func(), ended chan struct{}) {
		t.Helper()
		exe := filepath.Join(dir, name)
		if err := os.WriteFile(exe, program, 0o755); err != nil {
			t.Fatal(err)
		}
		c := exec.Command(exe, "-test.run=^TestEndEngine$")
		c.Env = append(os.Environ(), "WHEELALIGN_TEST_SLEEP=1")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		ended = make(chan struct{})
		go func() { _ = c.Wait(); close(ended) }()
		return func() { _ = c.Process.Kill(); <-ended }, ended
	}
	killOther, other := start("something-else.exe")
	defer killOther()
	killEngine, engine := start(engineExe)
	defer killEngine()

	endEngine()
	select {
	case <-engine:
	case <-time.After(10 * time.Second):
		t.Error("the engine is still there")
	}
	select {
	case <-other:
		t.Error("another program was ended as well")
	case <-time.After(300 * time.Millisecond):
	}
}
