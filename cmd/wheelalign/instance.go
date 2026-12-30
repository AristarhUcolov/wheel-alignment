package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/desktop"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/server"
)

// One data directory, one running program.
//
// On an old laptop the window takes a few seconds to appear, and people click
// the icon again. A second copy on the same data would open the same job, and
// each would save over what the other has just written; the phones, too, know
// only one address. So a second start finds the first and brings it to the
// front. A copy given another directory with -data is a program of its own.

// instanceFile says where the running program answers, for the times when that
// is not the usual address.
const instanceFile = "instance.json"

type instance struct {
	URL string `json:"url"`
	PID int    `json:"pid"`
}

// claim writes down where this program answers and returns the function that
// takes the note away again.
func claim(data, url string) (release func()) {
	path := filepath.Join(data, instanceFile)
	me := instance{URL: url, PID: os.Getpid()}
	if b, err := json.Marshal(me); err == nil {
		_ = os.WriteFile(path, b, 0o644)
	}
	return func() {
		if in, ok := readInstance(path); ok && in == me {
			_ = os.Remove(path)
		}
	}
}

// closeTimeout is how long a copy that is closing may take to put everything
// away.
const closeTimeout = 10 * time.Second

// letItClose waits for a copy on the same data whose window is shut but which
// is still saving the job and letting the phones go; its note goes last. A copy
// started in the middle of that would find the phones' port taken and move to
// the next one, and every phone would have to scan the code again. After a
// crash or a power cut there is a note with nobody behind it, and no waiting.
func letItClose(data string) {
	path := filepath.Join(data, instanceFile)
	for start := time.Now(); time.Since(start) < closeTimeout; time.Sleep(100 * time.Millisecond) {
		if in, ok := readInstance(path); !ok || in.PID == os.Getpid() || !sameProgram(in.PID) {
			return
		}
	}
}

// sameName reports whether two files are this program, going by their names: a
// browser saves the new version beside the old one as «wheelalign (1).exe».
func sameName(a, b string) bool {
	const ours = "wheelalign"
	a, b = strings.ToLower(filepath.Base(a)), strings.ToLower(filepath.Base(b))
	return a == b || strings.HasPrefix(a, ours) && strings.HasPrefix(b, ours)
}

func readInstance(path string) (in instance, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &in) != nil || !strings.HasPrefix(in.URL, "http://127.0.0.1:") {
		return instance{}, false
	}
	return in, true
}

// running is a copy of the program already at work.
type running struct {
	url     string
	version string
}

// A live listener on this computer is reached at once, even when the program
// behind it is still loading; the answer may take that long.
const dialTimeout = 700 * time.Millisecond

// Variables for the tests.
var (
	answerTimeout = 8 * time.Second
	openTimeout   = time.Minute // how long to wait for the first copy's window
	openPage      = desktop.Open
	tell          = notify
)

// errGone: the first copy has closed, and there is no window to wait for.
var errGone = errors.New("the running copy has closed")

func client() *http.Client {
	return &http.Client{
		Timeout: answerTimeout,
		Transport: &http.Transport{
			Proxy:             nil,
			DialContext:       (&net.Dialer{Timeout: dialTimeout}).DialContext,
			DisableKeepAlives: true,
		},
	}
}

// findRunning looks for a copy of the program at work on the same data. addr is
// the usual address; held says that this program has just got hold of it, so
// that nobody else can be answering there.
func findRunning(data, addr string, held bool) (running, bool) {
	usual := "http://" + addr + "/"
	var urls []string
	if in, ok := readInstance(filepath.Join(data, instanceFile)); ok && !(held && in.URL == usual) {
		urls = append(urls, in.URL)
	}
	if !held && (len(urls) == 0 || urls[0] != usual) {
		urls = append(urls, usual)
	}
	for _, u := range urls {
		if r, ok := ask(u, data); ok {
			return r, true
		}
	}
	return running{}, false
}

// ask finds out whether it is this program that answers at an address, and
// whether it works on the same data.
func ask(url, data string) (running, bool) {
	resp, err := client().Get(url + "api/about")
	if err != nil {
		return running{}, false
	}
	defer resp.Body.Close()
	// Versions before 2.5 did not name themselves; the data directory is
	// theirs to know, and nobody else's.
	var about struct {
		App     string `json:"app"`
		Version string `json:"version"`
		DataDir string `json:"data_dir"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&about) != nil {
		return running{}, false
	}
	if about.App != "" && about.App != server.AppName || !sameDir(about.DataDir, data) {
		return running{}, false
	}
	return running{url: url, version: about.Version}, true
}

func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

// handOver lets the running copy take the person's click: its window comes to
// the front, or its page opens in the browser. A window still on its way is
// waited for: shut by an impatient hand while it was white and empty, it will
// never come, and then errGone says that this copy is to open its own.
func (r running) handOver(open bool) error {
	if !open {
		return errors.New(i18n.F("программа уже работает с этим каталогом данных: %s", r.url))
	}
	fmt.Print("\n  ", i18n.F("Программа уже запущена: %s", r.url), "\n")
	mine := programVersion()
	if r.version != mine {
		// Without a word the person would be looking at the old version and
		// wondering what has become of the update.
		msg := i18n.F("Сейчас открыта другая версия программы — %s. Чтобы перейти на версию %s, закройте её окно и запустите программу ещё раз.", r.version, mine)
		fmt.Println("  " + msg)
		tell(msg)
	}
	for start := time.Now(); ; time.Sleep(300 * time.Millisecond) {
		window, opening, err := r.show()
		switch {
		case window:
			return nil
		case errors.Is(err, errGone):
			return err
		case err != nil && r.version != mine:
			// Versions before 2.5 have a window and cannot bring it to the
			// front. The person has been told to close it; a page of the old
			// version in the browser would only be taken for the new one.
			return nil
		case !opening:
			return openPage(r.url)
		case time.Since(start) > openTimeout:
			return nil // whatever holds it up, a second window would not help
		}
	}
}

// show asks the running copy to bring its window to the front, and learns
// whether the window is open or still opening; neither means there is none.
func (r running) show() (window, opening bool, err error) {
	allowForeground()
	ctx, cancel := context.WithTimeout(context.Background(), answerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url+"api/show", nil)
	if err != nil {
		return false, false, err
	}
	resp, err := client().Do(req)
	if err != nil {
		return false, false, errGone
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, false, errors.New(resp.Status) // a version before 2.5
	}
	var a struct {
		Window  bool `json:"window"`
		Opening bool `json:"opening"`
	}
	err = json.NewDecoder(resp.Body).Decode(&a)
	return a.Window, a.Opening, err
}
