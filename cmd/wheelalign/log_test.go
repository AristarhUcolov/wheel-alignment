package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLogSurvivesARestart: a program that has crashed is started again before
// anybody thinks of its log, and the new start must not wipe out the trace.
func TestLogSurvivesARestart(t *testing.T) {
	if dir := os.Getenv("WHEELALIGN_TEST_CRASH"); dir != "" {
		setupLog(dir)
		log.Print("the last line before")
		go func() { panic("something went wrong") }()
		time.Sleep(time.Minute)
		return
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLogSurvivesARestart$")
	cmd.Env = append(os.Environ(), "WHEELALIGN_TEST_CRASH="+dir)
	if err := cmd.Run(); err == nil {
		t.Fatal("the program was to crash")
	}
	f, err := openLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("a new start\n"); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	old := read("wheelalign.prev.log")
	for _, want := range []string{"the last line before", "panic: something went wrong", "log_test.go"} {
		if !strings.Contains(old, want) {
			t.Errorf("the log of the crash has no %q:\n%s", want, old)
		}
	}
	if now := read("wheelalign.log"); now != "a new start\n" {
		t.Errorf("the new log: %q", now)
	}
}
