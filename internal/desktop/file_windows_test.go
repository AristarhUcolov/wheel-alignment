package desktop

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// hold opens a file and lets nobody touch it for a moment, as an antivirus does.
func hold(t *testing.T, path string) (released chan struct{}) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".moved"); err == nil {
		t.Fatal("the file is not held at all")
	}
	released = make(chan struct{})
	time.AfterFunc(100*time.Millisecond, func() { _ = windows.CloseHandle(h); close(released) })
	return released
}

// TestFileUnderAnotherProgramsEyes: somebody else has the file open. Reading it
// and writing it wait.
func TestFileUnderAnotherProgramsEyes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kept.json")
	if err := WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	released := hold(t, path)
	if b, err := ReadFile(path); err != nil || string(b) != "old" {
		t.Errorf("reading gave up: %q, %v", b, err)
	}
	<-released

	released = hold(t, path)
	if err := WriteFile(path, []byte("new"), 0o644); err != nil {
		t.Errorf("writing gave up: %v", err)
	}
	<-released
	if b, err := os.ReadFile(path); err != nil || string(b) != "new" {
		t.Errorf("%q, %v", b, err)
	}
}

// TestNoFileIsNoReasonToWait: the first start finds no files at all.
func TestNoFileIsNoReasonToWait(t *testing.T) {
	start := time.Now()
	if _, err := ReadFile(filepath.Join(t.TempDir(), "nothing.json")); !os.IsNotExist(err) {
		t.Errorf("got %v", err)
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Errorf("waited %v", d)
	}
}
