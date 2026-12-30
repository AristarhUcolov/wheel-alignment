// Command wheelalign runs the open wheel-alignment stand.
//
// One program, no installer, no internet. On Windows it opens in its own window
// (the WebView2 engine built into Windows 10 and 11); elsewhere, or if that
// engine is missing, it opens the interface in the web browser. The data a
// person enters — their own tolerances, phone calibrations — lives in their
// profile directory and survives updates of the program.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/desktop"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/phone"
	"github.com/AristarhUcolov/wheel-alignment/internal/server"
	"github.com/AristarhUcolov/wheel-alignment/internal/specs"
)

func usage() string {
	return i18n.T(`Сход-развал — открытый стенд.

  wheelalign                       запустить программу
  wheelalign calibrate <каталог>   откалибровать камеру по снимкам мишени
  wheelalign check-spec <файл>     проверить данные по автомобилю перед отправкой

Ключи запуска:
  -browser  открыть в браузере, а не в отдельном окне
  -addr     адрес интерфейса (по умолчанию 127.0.0.1:8700, при занятости — любой свободный)
  -open     открывать окно или браузер (по умолчанию да; -open=false — только сервер)
  -data     каталог пользовательских данных (по умолчанию — в профиле пользователя)

Ключи калибровки:
  -cols   число внутренних углов мишени по горизонтали (по умолчанию 9)
  -rows   то же по вертикали (по умолчанию 6)
  -square размер клетки в миллиметрах, измеренный штангенциркулем (по умолчанию 24)
  -out    куда записать калибровку (по умолчанию camera.json в каталоге снимков)
`)
}

func main() {
	// Подкоманды и справка печатают сообщения до того, как известен каталог
	// данных из -data, поэтому язык для них — из каталога по умолчанию.
	pickLang(userDataDir(""))
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "calibrate":
			if err := runCalibrate(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, i18n.T("Ошибка:"), err)
				os.Exit(1)
			}
			return
		case "check-spec":
			if err := runCheckSpec(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, i18n.T("Ошибка:"), err)
				os.Exit(1)
			}
			return
		}
	}

	addr := flag.String("addr", "127.0.0.1:8700", "адрес интерфейса")
	open := flag.Bool("open", true, "открыть окно или браузер")
	browser := flag.Bool("browser", false, "открыть в браузере, а не в отдельном окне")
	dataDir := flag.String("data", "", "каталог пользовательских данных")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage()) }
	flag.Parse()

	if err := run(*addr, *open, *browser, *dataDir); err != nil {
		fatal(err)
	}
	leave(0)
}

// userDataDir is where the owner's own data lives: %APPDATA%\wheelalign on
// Windows, ~/.config/wheelalign on Linux, ~/Library/Application Support on
// macOS. Falling back to a directory next to the program keeps a copy on a USB
// stick self-contained.
func userDataDir(flagDir string) string {
	if flagDir != "" {
		return flagDir
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "wheelalign")
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "wheelalign-data")
	}
	return "wheelalign-data"
}

// pickLang switches to the person's saved language, or on first start to the
// language of the system, and returns the settings file it was read from.
func pickLang(data string) string {
	settingsPath := filepath.Join(data, "settings.json")
	lang := desktop.LoadSettings(settingsPath).Lang
	if lang == "" {
		lang = desktop.SystemLang()
	}
	i18n.Set(i18n.Lang(lang))
	return settingsPath
}

func run(addr string, open, forceBrowser bool, dataFlag string) error {
	data := userDataDir(dataFlag)
	if abs, err := filepath.Abs(data); err == nil {
		data = abs
	}
	if err := os.MkdirAll(data, 0o755); err != nil {
		return fmt.Errorf(i18n.T("не удалось создать каталог данных %s: %w"), data, err)
	}
	// The language first, so that every message from here on is in it.
	settingsPath := pickLang(data)

	// The port before anything else: from here on a second copy started by an
	// impatient click finds this one, and waits for it to answer. The log is
	// this copy's only once it is certain that there is no other.
	ln, lnErr := net.Listen("tcp", addr)
	if r, ok := findRunning(data, addr, lnErr == nil); ok {
		if lnErr == nil {
			ln.Close()
			lnErr = net.ErrClosed
		}
		if err := r.handOver(open); !errors.Is(err, errGone) {
			return err
		}
	}
	letItClose(data)
	if lnErr != nil {
		ln, lnErr = net.Listen("tcp", addr) // its place may be free by now
	}
	setupLog(data)
	if lnErr != nil {
		// Something else holds the port: any free one will do, the window is
		// told where to look.
		var err error
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return fmt.Errorf(i18n.T("не удалось открыть порт для интерфейса: %w"), err)
		}
	}
	url := "http://" + ln.Addr().String() + "/"
	release := claim(data, url)
	done := func() {
		dropEngine() // the next copy, which may be waiting already, needs its folder
		release()
	}
	defer done()

	db, err := specs.LoadWithUser(filepath.Join(data, "vehicles"))
	if err != nil {
		return fmt.Errorf(i18n.T("не удалось загрузить базу автомобилей: %w"), err)
	}
	if msg := server.LoadErrorSummary(db); msg != "" {
		log.Println(msg)
	}

	srv, err := server.New(db)
	if err != nil {
		return err
	}
	defer srv.Close()
	srv.SetSettingsFile(settingsPath)
	srv.SetDataDir(data)
	srv.SetVersion(programVersion())

	// The phone link: a separate HTTPS listener on the local network, off
	// until the person switches it on from the interface.
	link := phone.NewLink(srv.Hub(), data)
	srv.SetPhone(link)
	defer link.Close()
	stop := make(chan os.Signal, 1)
	quit := func() {
		select {
		case stop <- os.Interrupt:
		default: // it is stopping already
		}
	}
	inWindow := open && !forceBrowser
	switch {
	case inWindow:
		srv.SetShow(showWindow)
	case open:
		srv.SetBrowser(quit, "")
	}
	// Access that was on last time comes back on: a phone still showing the
	// page reconnects without scanning the code again.
	if err := link.Restore(); err != nil {
		log.Printf("доступ для телефонов не включился: %v", err)
	}

	fmt.Print("\n  ", i18n.T("Сход-развал — открытый стенд"), "\n")
	fmt.Print("  ", i18n.F("Автомобилей в базе: %d", db.Count()), "\n")
	fmt.Print("  ", i18n.F("Интерфейс: %s", url), "\n")
	fmt.Print("  ", i18n.F("Данные пользователя: %s", data), "\n\n")
	log.Printf("старт: %s, данные %s", url, data)

	hs := &http.Server{Handler: server.Guard(srv), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() {
		if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()
	shutdown := func() {
		// The job is saved before the port is let go: the person may be
		// starting the program again already. A request being answered is let
		// finish, for the last number typed may be in it; a calculation from
		// photographs, which takes a minute, is not waited for.
		srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var phones sync.WaitGroup
		phones.Go(link.Close)
		_ = hs.Shutdown(ctx)
		phones.Wait()
	}

	// inBrowser is the program without a window of its own, until it is told to
	// end.
	inBrowser := func() error {
		if open {
			go func() {
				time.Sleep(300 * time.Millisecond)
				_ = desktop.Open(url)
			}()
		}
		fmt.Print("  ", i18n.T("Остановить: Ctrl+C"), "\n\n")

		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		select {
		case err := <-errc:
			return err
		case <-stop:
			fmt.Println("\n  " + i18n.T("Останавливаюсь…"))
			shutdown()
			return nil
		}
	}
	if !inWindow {
		return inBrowser()
	}

	// The window owns the main thread until it is closed; closing it ends the
	// program.
	after := func(werr error) error {
		if werr == nil {
			shutdown()
			return nil
		}
		log.Printf("окно недоступно (%v), открываю браузер", werr)
		srv.SetBrowser(quit, engineState(werr)) // the page says what is wrong
		return inBrowser()
	}
	return after(runWindow(url, data, func(werr error) {
		// The main thread is not coming back, and with it what this function
		// has put off to its end.
		err := after(werr)
		link.Close()
		srv.Close()
		done()
		if err != nil {
			fatal(err)
		}
		leave(0)
	}))
}

// setupLog writes the log to the data directory as well: a program started
// from a shortcut has no console, and "it did not start" needs a trace. So does
// a crash: what Go has to say about it goes to the console too.
func setupLog(data string) {
	f, err := openLog(data)
	if err != nil {
		return
	}
	log.SetOutput(io.MultiWriter(f, os.Stderr))
	log.SetFlags(log.LstdFlags)
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
}

// openLog begins a new log and keeps the one of last time beside it: after a
// crash people start the program again first and report it afterwards. A copy
// that still has the old log open keeps it, and this one writes below.
func openLog(data string) (*os.File, error) {
	path := filepath.Join(data, "wheelalign.log")
	_ = os.Rename(path, filepath.Join(data, "wheelalign.prev.log"))
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
}

func fatal(err error) {
	log.Println("ошибка:", err)
	fmt.Fprintln(os.Stderr, i18n.T("Ошибка:"), err)
	notify(i18n.F("Ошибка: %s", err.Error()))
	leave(1)
}
