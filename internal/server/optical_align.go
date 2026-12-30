package server

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/live"
	"github.com/AristarhUcolov/wheel-alignment/internal/measure"
	"github.com/AristarhUcolov/wheel-alignment/internal/specs"
	"github.com/AristarhUcolov/wheel-alignment/internal/vision"
)

// WheelOpticalInfo is the per-wheel diagnostic the operator needs to judge a
// full optical measurement — not the angles, which are in the report, but
// whether the photographs themselves were good enough to believe.
type WheelOpticalInfo struct {
	Position       string               `json:"position"`
	PositionRU     string               `json:"position_ru"`
	Used           int                  `json:"used"`
	Total          int                  `json:"total"`
	RunoutDeg      float64              `json:"runout_deg"`
	SweepDeg       float64              `json:"sweep_deg"`
	AxisResidualMM float64              `json:"axis_residual_mm"`
	Reference      int                  `json:"reference"`
	Frames         []vision.FrameResult `json:"frames"`
	Warnings       []string             `json:"warnings,omitempty"`
}

// OpticalAlignResponse carries the same result and report the string-line path
// produces, plus the optical diagnostics. Being the same shape is the point:
// the interface renders it with exactly the code that renders a manual
// measurement, because how the angles were obtained was never allowed to reach
// the reporting layer.
type OpticalAlignResponse struct {
	Result  align.Result       `json:"result"`
	Report  specs.Report       `json:"report"`
	Optical []WheelOpticalInfo `json:"optical"`
}

// opticalAlign performs a complete optical alignment: every wheel's frames
// registered against a floor reference board, the reference boards linked to one
// another, and the whole assembled into a normal alignment report. A job on one
// axle, or a trailer, needs the two wheels of that axle and nothing else.
func (s *Server) opticalAlign(w http.ResponseWriter, r *http.Request) {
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

	// Reference boards, described as ref0_*, ref1_*, … or else those the
	// program prints.
	var refs []vision.Target
	for i := 0; ; i++ {
		prefix := fmt.Sprintf("ref%d_", i)
		if !hasPrefixFields(form, prefix) {
			break
		}
		t, err := targetFromPrefix(form, prefix)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("%s: %w", i18n.F("напольная мишень %d", i+1), err))
			return
		}
		refs = append(refs, t)
	}
	if len(refs) == 0 {
		_, refs = s.optLive.boards()
	}

	s.sess.mu.Lock()
	scope, turn, rimIn := s.sess.scope, s.sess.turn, s.sess.rimIn
	s.sess.mu.Unlock()
	var wheels []align.Position
	refOf := map[align.Position]int{}
	for _, p := range align.AllPositions {
		if !scope.Has(p) {
			continue
		}
		wheels = append(wheels, p)
		if i := formInt(form, "ref_"+p.String()); i > 0 && i < len(refs) {
			refOf[p] = i
		}
	}

	// Link the reference boards, when there is more than one. One axle seen
	// with one board has nothing to link, however many are described.
	root0, link := 0, len(refs) > 1
	if a := refOf[wheels[0]]; scope != live.ScopeAll && a == refOf[wheels[1]] {
		root0, link = a, false
	}
	toRoot := map[int]geom.Pose{root0: geom.IdentityPose()}
	var linkWarnings []string
	if link {
		linkFiles := form.File["images_link"]
		if len(linkFiles) == 0 {
			writeErr(w, http.StatusBadRequest, errors.New(
				i18n.T("напольных мишеней несколько, но нет связующих снимков — нужен хотя бы один кадр, "+
					"где видно сразу две мишени")))
			return
		}
		linkPhotos := openPhotos(linkFiles)
		if err := fits(cam, linkPhotos); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, err)
			return
		}

		link, err := vision.LinkReferences(cam, refs, pictures(linkPhotos), vision.DetectOptions{})
		if err != nil {
			writeErr(w, http.StatusUnprocessableEntity, err)
			return
		}
		for k, v := range link.ToRoot {
			toRoot[k] = v
		}
		linkWarnings = link.Warnings
	}

	// Register each wheel against its reference board and bring it to the root.
	inRoot := map[align.Position]vision.RegisteredWheel{}
	infos := make([]WheelOpticalInfo, 0, 4)

	for _, p := range wheels {
		files := form.File["images_"+p.String()]
		if len(files) < 3 {
			writeErr(w, http.StatusBadRequest, errors.New(i18n.F(
				"%s: нужно минимум 3 снимка с проворотом колеса между ними, загружено %d",
				p.Label(), len(files))))
			return
		}
		photos := openPhotos(files)
		if err := fits(cam, photos); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, fmt.Errorf("%s: %w", p.Label(), err))
			return
		}
		board, err := s.wheelBoard(form, p, "wheel_")
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("%s — %s: %w", i18n.T("мишень на колесе"), p.Label(), err))
			return
		}

		refIdx := refOf[p]
		reg, err := vision.RegisterWheel(cam, board, refs[refIdx], pictures(photos), vision.DetectOptions{})
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error":    fmt.Sprintf("%s: %v", p.Label(), err),
				"position": p.String(),
				"frames":   reg.Frames,
				"used":     reg.Used,
			})
			return
		}

		root, ok := toRoot[refIdx]
		if !ok {
			writeErr(w, http.StatusUnprocessableEntity, errors.New(i18n.F(
				"%s: напольная мишень %d не связана с остальными", p.Label(), refIdx+1)))
			return
		}
		inRoot[p] = reg.InFrameOf(root)

		infos = append(infos, WheelOpticalInfo{
			Position: p.String(), PositionRU: p.Label(),
			Used: reg.Used, Total: len(files),
			RunoutDeg: round4(reg.RunoutDeg), SweepDeg: round4(reg.SweepDeg),
			AxisResidualMM: round4(reg.AxisResidualMM),
			Reference:      refIdx, Frames: reg.Frames, Warnings: reg.Warnings,
		})
	}

	// For the millimetres of toe in the answer; the angles do not need it.
	rimMM := align.Inches(formFloat(form, "rim_diameter_in"))
	if rimMM <= 0 {
		rimMM = align.Inches(rimIn)
	}
	var spec *specs.Spec
	if id := formValue(form, "spec_id"); id != "" {
		if sp, ok := s.db.Get(id); ok {
			if rimMM <= 0 {
				rimMM = sp.RimDiameterMM()
			}
			// A catalog entry has no figures of its own; compare against
			// the class guidance it names, as the live screen does.
			if lim, ok := s.db.Limits(sp); ok {
				spec = &lim
			}
		}
	}
	sess := measure.OpticalSession{Wheels: inRoot, RimDiameterMM: rimMM}
	var res align.Result
	if scope == live.ScopeAll {
		res, err = sess.Result()
	} else {
		res, err = sess.Axle(scope == live.ScopeFront)
	}
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	res.Warnings = append(linkWarnings, res.Warnings...)
	res.Warnings = append(res.Warnings, cam.Warnings()...)

	// The measurement also goes to the live screen, so that adjusting can
	// start from it and the before/after report can be taken from it. The
	// photographs took minutes to work out: another car may be on the stand by
	// now, and they are not of that one.
	s.sess.mu.Lock()
	same := s.sess.turn == turn
	if same {
		s.pushResult(res, opticalSource, opticalName)
		s.sess.optical, s.sess.opticalAt = &res, time.Now()
		s.saveJobLocked()
	}
	s.sess.mu.Unlock()
	if !same {
		writeErr(w, http.StatusConflict, errors.New(i18n.T("Пока шёл расчёт, на стенд поставили другую машину. Этот замер — не её, и на экран он не передан.")))
		return
	}

	writeJSON(w, http.StatusOK, OpticalAlignResponse{
		Result:  res,
		Report:  specs.Compare(res, spec),
		Optical: infos,
	})
}
