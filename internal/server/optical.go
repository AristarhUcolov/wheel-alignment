package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"sort"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/vision"
)

// Measuring from photographs: the camera's own calibration, one wheel's camber,
// and, in optical_align.go, the whole car or one axle. The live camera is in
// optical_live.go.
//
// Camber needs nothing but the wheel and the vertical, so one target and a level
// camera are enough. Toe is a relation between wheels: for that every photograph
// has a second board in it, lying on the floor.

const maxUpload = 64 << 20 // 64 MiB of photographs per request

// targetFromForm reads the checkerboard description from form fields, with the
// A4 9×6 / 30 mm default the docs recommend.
func targetFromForm(f *multipart.Form) (vision.Target, error) {
	return targetFromPrefix(f, "")
}

// targetFromPrefix reads a board description from fields named
// "<prefix>cols" and so on, so one request can describe several boards. A
// description with a gap in it is an error: filled in quietly, it would be a
// measurement against a board nobody has.
func targetFromPrefix(f *multipart.Form, prefix string) (vision.Target, error) {
	if !hasPrefixFields(f, prefix) {
		return vision.DefaultTarget(), nil
	}
	t := vision.Target{Name: prefix, Cols: formInt(f, prefix+"cols"), Rows: formInt(f, prefix+"rows"),
		SquareMM: formFloat(f, prefix+"square_mm")}
	return t, t.Validate()
}

// hasPrefixFields reports whether a board was described under this prefix.
func hasPrefixFields(f *multipart.Form, prefix string) bool {
	return formValue(f, prefix+"cols") != "" || formValue(f, prefix+"rows") != "" || formValue(f, prefix+"square_mm") != ""
}

// photo is an uploaded photograph: what it says about itself, or why it cannot
// be read. It is unpacked when its turn comes.
type photo struct {
	vision.PhotoHeader
	file *multipart.FileHeader
	err  error
}

// openPhotos looks into a series of photographs, in the order of their names:
// "photograph 3" then means the same to the program and to the person, whatever
// order the browser sent them in.
func openPhotos(files []*multipart.FileHeader) []photo {
	sort.Slice(files, func(i, j int) bool { return files[i].Filename < files[j].Filename })
	out := make([]photo, len(files))
	for i, fh := range files {
		out[i].file = fh
		f, err := fh.Open()
		if err != nil {
			out[i].err = err
			continue
		}
		out[i].PhotoHeader, out[i].err = vision.ReadPhotoHeader(f)
		f.Close()
	}
	return out
}

func pictures(photos []photo) vision.Pictures {
	pics := vision.Pictures{Load: func(i int) (*vision.Gray, error) {
		if err := photos[i].err; err != nil {
			return nil, err
		}
		f, err := photos[i].file.Open()
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return vision.DecodeImage(f)
	}}
	for _, p := range photos {
		pics.Names = append(pics.Names, p.file.Filename)
	}
	return pics
}

// fits reports a photograph the camera's calibration is not about. Another zoom
// step, another lens of the same phone, a messenger that shrinks pictures: each
// changes what a pixel means, and nothing in the angles would show it.
func fits(cam vision.Camera, photos []photo) error {
	for _, p := range photos {
		if p.err == nil && (p.W != cam.Width || p.H != cam.Height) {
			return errors.New(i18n.F("%s: размер снимка %d×%d, а камера откалибрована для %d×%d. Снимайте той же камерой с тем же увеличением и переносите снимки файлами: мессенджеры их уменьшают.",
				p.file.Filename, p.W, p.H, cam.Width, cam.Height))
		}
	}
	return nil
}

// downIn is which way is down in photographs taken by a camera that stood still.
func downIn(photos []photo) (geom.Vec3, error) {
	var first *photo
	for i := range photos {
		p := &photos[i]
		switch {
		case p.err != nil:
		case first == nil:
			first = p
		case p.Down != first.Down:
			return p.Down, errors.New(i18n.F("Между снимками %s и %s телефон повернули, а для развала камера должна стоять неподвижно и по уровню. Переснимите серию с опоры.",
				first.file.Filename, p.file.Filename))
		}
	}
	if first == nil {
		return geom.V(0, 1, 0), nil
	}
	return first.Down, nil
}

// calibrate runs Zhang's method on uploaded board photographs and returns a
// camera the operator can save and reuse.
func (s *Server) calibrate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(maxUpload); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("%s: %w", i18n.T("не удалось прочитать загруженные снимки"), err))
		return
	}
	target, err := targetFromForm(r.MultipartForm)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	files := r.MultipartForm.File["images"]
	if len(files) < 3 {
		writeErr(w, http.StatusBadRequest, errors.New(
			i18n.T("нужно минимум 3 снимка мишени, а лучше 10–20 — под разными углами и по всему кадру")))
		return
	}
	res, err := vision.CalibrateFromImages(target, pictures(openPhotos(files)), vision.CalibrateOptions{})
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	// The program remembers the camera, so that nobody has to look for a file
	// before every measurement — but not one it would not trust itself.
	grade := calibrationGrade(res)
	if grade != "bad" {
		s.optLive.rememberCamera(res.Camera)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"camera":            res.Camera,
		"rms_px":            res.RMSPx,
		"per_view_rms_px":   res.PerViewRMSPx,
		"coverage_fraction": res.CoverageFraction,
		"tilt_spread_deg":   res.TiltSpreadDeg,
		"views_used":        len(res.PerViewRMSPx),
		"quality":           grade,
		"warnings":          res.Warnings,
	})
}

func calibrationGrade(res vision.CalibrationResult) string {
	switch {
	case res.RMSPx < 0.3 && res.TiltSpreadDeg >= 25 && res.CoverageFraction >= 0.5:
		return "good"
	case res.RMSPx < 1.0:
		return "ok"
	default:
		return "bad"
	}
}

// opticalCamber recovers one wheel's camber from photographs of it being turned.
func (s *Server) opticalCamber(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(maxUpload); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("%s: %w", i18n.T("не удалось прочитать загруженные снимки"), err))
		return
	}
	form := r.MultipartForm

	cam, err := s.photoCamera(form)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	pos, err := positionFromForm(form)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	target, err := s.wheelBoard(form, pos, "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	files := form.File["images"]
	if len(files) < 3 {
		writeErr(w, http.StatusBadRequest, errors.New(
			i18n.T("нужно минимум 3 снимка колеса, провёрнутого между кадрами")))
		return
	}
	photos := openPhotos(files)
	down, err := downIn(photos)
	if err == nil {
		err = fits(cam, photos)
	}
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}

	res, err := vision.WheelSpinAxis(cam, target, pictures(photos), vision.DetectOptions{})
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":  err.Error(),
			"frames": res.Frames,
			"used":   res.Used,
		})
		return
	}

	// Gravity, in the camera frame. Default: a levelled camera, where down in
	// the world is down in the picture — the way it is looked at, not the way
	// it is stored.
	gravity, levelAssumed := down, true
	if g, ok := gravityFromForm(form); ok {
		gravity, levelAssumed = g, false
	}

	camber := vision.CamberFromSpinAxis(res.Axis, gravity)
	if math.Abs(camber) > maxCamberDeg {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":  i18n.F("Получился развал %.0f° — так колесо стоять не может. Проверьте, что камера стояла сбоку от колеса ровно по уровню и что на снимках та мишень, которая выбрана.", camber),
			"frames": res.Frames,
			"used":   res.Used,
		})
		return
	}

	warnings := append([]string(nil), res.Warnings...)
	if levelAssumed {
		warnings = append(warnings, i18n.T("Развал посчитан так, будто камера стояла ровно по уровню: её наклон целиком входит в ответ. Нет уровня — сделайте полный замер: там отсчёт идёт от мишени на полу."))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"position":         pos.String(),
		"position_ru":      pos.Label(),
		"camber_deg":       round4(camber),
		"camber_degmin":    align.Deg(camber).FormatDegMin(),
		"runout_deg":       round4(res.RunoutDeg),
		"sweep_deg":        round4(res.SweepDeg),
		"axis_residual_mm": round4(res.AxisResidualMM),
		"frames":           res.Frames,
		"used":             res.Used,
		"level_assumed":    levelAssumed,
		"warnings":         warnings,
	})
}

// errNoCamera is a request that brings no calibration of its own.
var errNoCamera = i18n.Err("Сначала откалибруйте камеру — вкладка «Калибровка камеры» — или выберите файл camera.json от прошлой калибровки.")

// photoCamera is the camera the photographs were taken with: the file sent along
// with them, which the program then remembers, or the one it remembers.
func (s *Server) photoCamera(f *multipart.Form) (vision.Camera, error) {
	cam, err := cameraFromForm(f)
	if err == nil && firstFile(f, "camera") != nil {
		s.optLive.rememberCamera(cam)
	}
	if errors.Is(err, errNoCamera) {
		if c, ok := s.optLive.camera(); ok {
			return c, nil
		}
	}
	return cam, err
}

// wheelBoard is the board on a wheel: described in the request, for this wheel
// or for all of them, or else the one the program prints for it.
func (s *Server) wheelBoard(f *multipart.Form, p align.Position, common string) (vision.Target, error) {
	for _, prefix := range []string{"wheel_" + p.String() + "_", common} {
		if hasPrefixFields(f, prefix) {
			return targetFromPrefix(f, prefix)
		}
	}
	wheels, _ := s.optLive.boards()
	return wheels[p], nil
}

func cameraFromForm(f *multipart.Form) (vision.Camera, error) {
	// The camera may arrive as an uploaded camera.json or pasted into a field.
	if fh := firstFile(f, "camera"); fh != nil {
		file, err := fh.Open()
		if err != nil {
			return vision.Camera{}, err
		}
		defer file.Close()
		var c vision.Camera
		if err := json.NewDecoder(file).Decode(&c); err != nil {
			return vision.Camera{}, fmt.Errorf("%s: %w", i18n.T("файл калибровки повреждён"), err)
		}
		return c, c.Validate()
	}
	if v := formValue(f, "camera_json"); v != "" {
		var c vision.Camera
		if err := json.Unmarshal([]byte(v), &c); err != nil {
			return vision.Camera{}, fmt.Errorf("%s: %w", i18n.T("калибровка камеры не разобрана"), err)
		}
		return c, c.Validate()
	}
	return vision.Camera{}, errNoCamera
}

func positionFromForm(f *multipart.Form) (align.Position, error) {
	switch formValue(f, "position") {
	case "FL":
		return align.FL, nil
	case "FR":
		return align.FR, nil
	case "RL":
		return align.RL, nil
	case "RR":
		return align.RR, nil
	default:
		return align.FL, errors.New(i18n.T("не указано, какое это колесо (FL/FR/RL/RR)"))
	}
}

func gravityFromForm(f *multipart.Form) (geom.Vec3, bool) {
	x, okX := formFloatOK(f, "gravity_x")
	y, okY := formFloatOK(f, "gravity_y")
	z, okZ := formFloatOK(f, "gravity_z")
	if !okX && !okY && !okZ {
		return geom.Vec3{}, false
	}
	g := geom.V(x, y, z)
	if g.Len() < 0.5 {
		return geom.Vec3{}, false
	}
	return g, true
}

func round4(v float64) float64 {
	return float64(int64(v*1e4+0.5*sign(v))) / 1e4
}
func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}
