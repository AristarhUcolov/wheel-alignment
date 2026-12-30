package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/server"
	"github.com/AristarhUcolov/wheel-alignment/internal/specs"
)

// copyOn is the program at work on a data directory, as another copy meets it.
func copyOn(t *testing.T, data string) *httptest.Server {
	t.Helper()
	db, err := specs.Load()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	srv.SetDataDir(data)
	srv.SetVersion("9.9.9")
	hs := httptest.NewServer(server.Guard(srv))
	t.Cleanup(hs.Close)
	return hs
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// TestSecondCopyFindsTheFirst: wherever the first copy answers — the usual port
// or another one it had to take — a second start on the same data finds it, and
// a start on other data does not take it for its own.
func TestSecondCopyFindsTheFirst(t *testing.T) {
	data := t.TempDir()
	first := copyOn(t, data)
	addr := strings.TrimPrefix(first.URL, "http://")

	r, ok := findRunning(data, addr, false)
	if !ok || r.version != "9.9.9" || r.url != "http://"+addr+"/" {
		t.Fatalf("the copy on the usual port: %+v, %v", r, ok)
	}
	if window, opening, err := r.show(); err != nil || window || opening {
		t.Errorf("a copy without a window: %v, %v, %v", window, opening, err)
	}
	if _, ok := findRunning(t.TempDir(), addr, false); ok {
		t.Error("a program on other data taken for this one")
	}

	// The usual port was somebody else's when it started.
	release := claim(data, first.URL+"/")
	if r, ok := findRunning(data, freeAddr(t), true); !ok || r.url != first.URL+"/" {
		t.Errorf("the copy on another port: %+v, %v", r, ok)
	}
	release()
	if _, err := os.Stat(filepath.Join(data, instanceFile)); !os.IsNotExist(err) {
		t.Errorf("the note is still there after the program has ended: %v", err)
	}
}

// TestLeftoversDoNotStopTheStart: after a crash the note points at nobody, and
// a stranger may sit on the port. The program starts all the same.
func TestLeftoversDoNotStopTheStart(t *testing.T) {
	data := t.TempDir()
	claim(data, "http://"+freeAddr(t)+"/")
	stranger := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"app": "something else", "data_dir": data})
	}))
	defer stranger.Close()
	if r, ok := findRunning(data, strings.TrimPrefix(stranger.URL, "http://"), false); ok {
		t.Errorf("taken for this program: %+v", r)
	}

	// Somebody who accepts and never says a word.
	defer func(d time.Duration) { answerTimeout = d }(answerTimeout)
	answerTimeout = 300 * time.Millisecond
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t0 := time.Now()
	if _, ok := findRunning(data, ln.Addr().String(), false); ok {
		t.Error("silence taken for an answer")
	}
	if d := time.Since(t0); d > 5*time.Second {
		t.Errorf("waited %v for a program that does not answer", d)
	}

	// A note that is not an address on this computer is not followed.
	if err := os.WriteFile(filepath.Join(data, instanceFile), []byte(`{"url":"http://example.com/","pid":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if in, ok := readInstance(filepath.Join(data, instanceFile)); ok {
		t.Errorf("followed to %s", in.URL)
	}
}

// TestSecondCopyWaitsForASlowStart: the first copy holds the port from its first
// moment, and answers once it has loaded. A second click in between waits.
func TestSecondCopyWaitsForASlowStart(t *testing.T) {
	data := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"app": server.AppName, "version": "1", "data_dir": data})
	})}
	defer hs.Close()
	go func() {
		time.Sleep(700 * time.Millisecond) // the vehicle database, the phones
		_ = hs.Serve(ln)
	}()
	if _, ok := findRunning(data, ln.Addr().String(), false); !ok {
		t.Error("did not wait for the first copy to load")
	}
}

// TestSecondCopyWaitsForTheWindow: the first copy's window may still be opening.
// The second click brings it to the front when it is there; and if the person
// has shut it in the meantime, white and empty, the second copy opens its own.
func TestSecondCopyWaitsForTheWindow(t *testing.T) {
	defer func(f func(string) error) { openPage = f }(openPage)
	opened := ""
	openPage = func(u string) error { opened = u; return nil }

	for _, c := range []struct {
		name string
		last string // what the copy answers after two "opening"; nothing: it has closed
		want error
		page bool
	}{
		{"it opened", `{"window":true,"opening":false}`, nil, false},
		{"it was shut", "", errGone, false},
		{"there is no engine", `{"window":false,"opening":false}`, nil, true},
	} {
		asked := 0
		opened = ""
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked++
			switch {
			case asked <= 2:
				_, _ = w.Write([]byte(`{"window":false,"opening":true}`))
			case c.last != "":
				_, _ = w.Write([]byte(c.last))
			default:
				panic(http.ErrAbortHandler)
			}
		}))
		err := running{url: first.URL + "/", version: programVersion()}.handOver(true)
		first.Close()
		if !errors.Is(err, c.want) || asked != 3 {
			t.Errorf("%s: %v after %d questions, want %v after 3", c.name, err, asked, c.want)
		}
		if (opened != "") != c.page {
			t.Errorf("%s: opened in the browser: %q", c.name, opened)
		}
	}
}

// TestUpdateWhileTheOldVersionRuns: the new version is started with the old one
// still open. The person is told to close it, and nothing of the old version is
// opened in place of the new — unless its window can be shown. Closed by the time
// they have read this, it leaves the place to the new one.
func TestUpdateWhileTheOldVersionRuns(t *testing.T) {
	defer func(f func(string) error, g func(string)) { openPage, tell = f, g }(openPage, tell)
	opened, told := "", ""
	openPage = func(u string) error { opened = u; return nil }

	for _, c := range []struct {
		name, version string
		show          bool // it can bring its window to the front
		close         bool // the person closes it while reading
		want          error
	}{
		{"before 2.5", "2.4.0", false, false, nil},
		{"before 2.5, closed at once", "2.4.0", false, true, errGone},
		{"a later one", "99.0.0", true, false, nil},
	} {
		opened, told = "", ""
		old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !c.show {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(`{"window":true,"opening":false}`))
		}))
		tell = func(s string) {
			told = s
			if c.close {
				old.Close()
			}
		}
		err := running{url: old.URL + "/", version: c.version}.handOver(true)
		old.Close()
		if !errors.Is(err, c.want) || opened != "" || !strings.Contains(told, c.version) {
			t.Errorf("%s: %v, opened %q, told %q", c.name, err, opened, told)
		}
	}
}

// TestSameName: an update is usually a second file beside the first, or a file
// with the version in its name; another program is none of these.
func TestSameName(t *testing.T) {
	dir := t.TempDir()
	in := func(name string) string { return filepath.Join(dir, name) }
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"wheelalign.exe", "wheelalign.exe", true},
		{"wheelalign.exe", "WheelAlign (1).exe", true},
		{"wheelalign-linux-amd64 (deleted)", "wheelalign-linux-amd64", true},
		{"развал.exe", "Развал.exe", true},
		{"развал.exe", "wheelalign.exe", false},
		{"wheelalign.exe", "svchost.exe", false},
	} {
		if got := sameName(in(c.a), in(c.b)); got != c.want {
			t.Errorf("%s and %s: %v", c.a, c.b, got)
		}
	}
}

// TestLetItClose: the copy that is closing takes its note away last, and until
// then the new one waits. A note with nobody behind it holds nobody up.
func TestLetItClose(t *testing.T) {
	if os.Getenv("WHEELALIGN_TEST_LINGER") != "" {
		time.Sleep(time.Minute) // this is the closing copy, see below
		return
	}
	if runtime.GOOS == "darwin" {
		t.Skip("there is no way to tell who is behind the note")
	}
	data := t.TempDir()
	note := func(pid int) {
		b, _ := json.Marshal(instance{URL: "http://127.0.0.1:8700/", PID: pid})
		if err := os.WriteFile(filepath.Join(data, instanceFile), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	waited := func() time.Duration {
		start := time.Now()
		letItClose(data)
		return time.Since(start)
	}
	if d := waited(); d > time.Second {
		t.Errorf("with no note waited %v", d)
	}

	first := exec.Command(os.Args[0], "-test.run=^TestLetItClose$")
	first.Env = append(os.Environ(), "WHEELALIGN_TEST_LINGER=1")
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	note(first.Process.Pid)
	time.AfterFunc(700*time.Millisecond, func() { _ = os.Remove(filepath.Join(data, instanceFile)) })
	if d := waited(); d < 600*time.Millisecond || d > closeTimeout/2 {
		t.Errorf("waited %v for a copy that took its note away after 0.7 s", d)
	}

	// It fell over, and the note is still there.
	note(first.Process.Pid)
	_ = first.Process.Kill()
	_ = first.Wait()
	if d := waited(); d > closeTimeout/2 {
		t.Errorf("waited %v for a copy that is no more", d)
	}
	// After a restart of the computer the number belongs to another program.
	if ppid := os.Getppid(); !sameProgram(ppid) {
		note(ppid)
		if d := waited(); d > closeTimeout/2 {
			t.Errorf("waited %v for a stranger", d)
		}
	}
}
