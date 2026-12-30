package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/vision"
)

// runCalibrate measures a camera from a folder of photographs of the
// calibration board.
//
// The interface does the same. This is for whoever has the photographs in a
// folder already, or no screen to click on: a server, a script.
func runCalibrate(args []string) error {
	fs := flag.NewFlagSet("calibrate", flag.ContinueOnError)
	// 9×6 with 24 mm squares is the rear left wheel's board, one of those the
	// program prints. The size of the square does not enter into the camera.
	cols := fs.Int("cols", 9, "")
	rows := fs.Int("rows", 6, "")
	square := fs.Float64("square", 24, "")
	out := fs.String("out", "", "")
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage()) }
	switch err := fs.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		return nil
	case err != nil:
		return err
	}
	if fs.NArg() != 1 {
		return errors.New(i18n.T("укажите каталог со снимками мишени: wheelalign calibrate <каталог>"))
	}
	dir := fs.Arg(0)

	target := vision.Target{Cols: *cols, Rows: *rows, SquareMM: *square}
	if err := target.Validate(); err != nil {
		return err
	}

	paths, err := imageFiles(dir)
	if err != nil {
		return err
	}
	if len(paths) < 3 {
		return errors.New(i18n.F("в каталоге %s снимков мишени: %d — нужно минимум 3, а лучше 10–20", dir, len(paths)))
	}

	fmt.Print("\n  ", i18n.T("Калибровка камеры"), "\n")
	fmt.Print("  ", i18n.F("Мишень: %dx%d внутренних углов, клетка %.1f мм", *cols, *rows, *square), "\n")
	fmt.Print("  ", i18n.F("Снимков: %d", len(paths)), "\n\n")

	pics := vision.Pictures{Load: func(i int) (*vision.Gray, error) { return vision.LoadImage(paths[i]) }}
	for _, p := range paths {
		pics.Names = append(pics.Names, filepath.Base(p))
	}
	res, err := vision.CalibrateFromImages(target, pics, vision.CalibrateOptions{})
	if err != nil {
		return err
	}

	fmt.Print("  ", i18n.F("Ошибка обратного проецирования: %.3f пикс", res.RMSPx), "\n")
	fmt.Printf("  fx %.1f   fy %.1f   cx %.1f   cy %.1f\n",
		res.Camera.Fx, res.Camera.Fy, res.Camera.Cx, res.Camera.Cy)
	fmt.Print("  ", i18n.F("дисторсия: k1 %.4f  k2 %.4f  p1 %.5f  p2 %.5f  k3 %.4f",
		res.Camera.K1, res.Camera.K2, res.Camera.P1, res.Camera.P2, res.Camera.K3), "\n")
	fmt.Print("  ", i18n.F("покрытие кадра %.0f%%, разброс наклона мишени %.0f°",
		res.CoverageFraction*100, res.TiltSpreadDeg), "\n\n")

	if len(res.Warnings) > 0 {
		fmt.Print("  ", i18n.T("На что обратить внимание:"), "\n")
		for _, w := range res.Warnings {
			fmt.Printf("   ! %s\n", wrap(w, 74, "     "))
		}
		fmt.Println()
	}

	dest := *out
	if dest == "" {
		dest = filepath.Join(dir, "camera.json")
	}
	if err := res.Camera.Save(dest); err != nil {
		return err
	}
	fmt.Print("  ", i18n.F("Калибровка записана: %s", dest), "\n")
	fmt.Print("  ", wrap(i18n.T("Выберите этот файл в программе: «Замер → Камера и мишени → Полный замер». Дальше она помнит камеру сама."), 74, "  "), "\n\n")

	// A calibration good enough to publish a number from is worth saying so
	// about; a poor one deserves to be called poor even though it "worked".
	verdict := i18n.T("Качество: плохое. Пользоваться такой калибровкой не стоит.")
	switch {
	case res.RMSPx < 0.3 && res.TiltSpreadDeg >= 25 && res.CoverageFraction >= 0.5:
		verdict = i18n.T("Качество: хорошее. Можно измерять.")
	case res.RMSPx < 1.0:
		verdict = i18n.T("Качество: приемлемое, но см. замечания выше — лучше переснять серию.")
	}
	fmt.Print("  ", verdict, "\n")
	return nil
}

func imageFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("не удалось прочитать каталог: %w"), err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".png", ".jpg", ".jpeg":
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

// wrap breaks a long warning across lines so it stays readable in a terminal.
func wrap(s string, width int, indent string) string {
	words := strings.Fields(s)
	if len(words) == 0 {
		return s
	}
	var b strings.Builder
	line := 0
	for i, w := range words {
		runes := len([]rune(w))
		if i > 0 && line+1+runes > width {
			b.WriteString("\n" + indent)
			line = 0
		} else if i > 0 {
			b.WriteString(" ")
			line++
		}
		b.WriteString(w)
		line += runes
	}
	return b.String()
}
