// Package server exposes the alignment engine over HTTP and serves the web
// interface.
//
// The whole program is one binary with the interface embedded in it: no
// installer, no runtime, no internet connection. That matters for the people
// this is for — it has to run on whatever elderly laptop is in the garage, and
// it has to keep running when the project's website eventually goes away.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/live"
	"github.com/AristarhUcolov/wheel-alignment/internal/measure"
	"github.com/AristarhUcolov/wheel-alignment/internal/phone"
	"github.com/AristarhUcolov/wheel-alignment/internal/simulate"
	"github.com/AristarhUcolov/wheel-alignment/internal/specs"
)

//go:embed web
var webFS embed.FS

func init() {
	// On Windows the mime package takes types from the registry, and on some
	// machines .js is registered as text/plain — which makes the browser
	// refuse to run the interface's module scripts. Set them explicitly.
	for ext, typ := range map[string]string{
		".js":   "text/javascript; charset=utf-8",
		".css":  "text/css; charset=utf-8",
		".svg":  "image/svg+xml",
		".html": "text/html; charset=utf-8",
		".json": "application/json",
	} {
		_ = mime.AddExtensionType(ext, typ)
	}
}

// Server wires the engine to HTTP.
type Server struct {
	db  *specs.DB
	mux *http.ServeMux

	hub   *live.Hub
	sim   *live.Simulator
	sess  *session
	phone *phone.Link

	optLive *liveOptical

	settingsPath string
	ui           uiPrefs
	version      string
	dataPath     string
	show         func() (open, opening bool)
	browser      atomic.Pointer[browserMode]

	ctx  context.Context // ends when the server is closed
	stop context.CancelFunc
}

// New builds the server and its routes, and starts the live hub. Call Close
// when done.
func New(db *specs.DB) (*Server, error) {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		return nil, err
	}
	hub := live.NewHub()
	s := &Server{
		db: db, mux: http.NewServeMux(),
		hub: hub, sim: live.NewSimulator(hub),
		sess:    &session{},
		optLive: newLiveOptical(),
	}
	s.ctx, s.stop = context.WithCancel(context.Background())
	go hub.Run(s.ctx)
	s.sess.mu.Lock()
	s.sess.blank()
	s.applySessionLocked()
	s.sess.mu.Unlock()
	// A finished reading goes into the job file at once: the phone that took
	// it is on its way to the next wheel and will not send it again.
	hub.OnKept(func() {
		s.sess.mu.Lock()
		defer s.sess.mu.Unlock()
		s.saveJobLocked()
	})

	s.mux.Handle("GET /", noCache(http.FileServerFS(sub)))
	s.mux.HandleFunc("GET /api/health", s.health)
	s.mux.HandleFunc("GET /api/specs/search", s.searchSpecs)
	s.mux.HandleFunc("GET /api/specs/makes", s.makes)
	s.mux.HandleFunc("GET /api/specs/{id}", s.getSpec)
	s.mux.HandleFunc("POST /api/specs/check", s.checkSpec)
	s.mux.HandleFunc("POST /api/specs/save", s.saveSpec)
	s.mux.HandleFunc("DELETE /api/specs/{id}", s.deleteSpec)
	s.mux.HandleFunc("GET /api/suspensions", s.suspensions)
	s.mux.HandleFunc("POST /api/measure/manual", s.measureManual)
	s.mux.HandleFunc("POST /api/optical/calibrate", s.calibrate)
	s.mux.HandleFunc("POST /api/optical/camber", s.opticalCamber)
	s.mux.HandleFunc("POST /api/optical/align", s.opticalAlign)
	s.mux.HandleFunc("POST /api/optical/frame", s.opticalFrame)
	s.mux.HandleFunc("GET /api/optical/live", s.liveOpticalState)
	s.mux.HandleFunc("POST /api/optical/live", s.setLiveOptical)
	s.mux.HandleFunc("GET /api/targets/pdf", s.targetsPDF)
	s.mux.HandleFunc("GET /api/targets/plan", s.targetsPlan)
	s.mux.HandleFunc("GET /api/demo", s.demo)

	s.mux.HandleFunc("GET /api/session", s.getSession)
	s.mux.HandleFunc("POST /api/session", s.setSession)
	s.mux.HandleFunc("GET /api/live/stream", s.liveStream)
	s.mux.HandleFunc("GET /api/live/frame", s.liveFrame)
	s.mux.HandleFunc("POST /api/live/manual", s.liveManual)
	s.mux.HandleFunc("POST /api/live/axle", s.liveAxle)
	s.mux.HandleFunc("POST /api/live/printout", s.livePrintout)
	s.mux.HandleFunc("POST /api/live/sample", s.liveSample)
	s.mux.HandleFunc("POST /api/live/clear", s.liveClear)
	s.mux.HandleFunc("POST /api/live/snapshot", s.liveSnapshot)
	s.mux.HandleFunc("POST /api/job", s.setJob)
	s.mux.HandleFunc("POST /api/job/new", s.newJob)
	s.mux.HandleFunc("GET /api/jobs", s.listJobs)
	s.mux.HandleFunc("POST /api/jobs/open", s.openJob)
	s.mux.HandleFunc("DELETE /api/jobs/{id}", s.deleteJob)
	s.mux.HandleFunc("POST /api/show", s.showWindow)
	s.mux.HandleFunc("POST /api/quit", s.quitProgram)
	s.mux.HandleFunc("POST /api/sim", s.simControl)
	s.mux.HandleFunc("GET /api/report", s.report)
	s.mux.HandleFunc("GET /api/phone", s.phoneInfo)
	s.mux.HandleFunc("POST /api/phone", s.phoneSet)
	s.mux.HandleFunc("POST /api/open", s.openURL)
	s.mux.HandleFunc("GET /api/lang", s.getLang)
	s.mux.HandleFunc("POST /api/lang", s.setLang)
	s.mux.HandleFunc("GET /api/settings", s.getSettings)
	s.mux.HandleFunc("POST /api/settings", s.setSettings)
	s.mux.HandleFunc("GET /api/about", s.about)
	s.mux.HandleFunc("POST /api/data-folder", s.showData)
	return s, nil
}

// Close stops the simulator and the live hub, ends the live streams, and writes
// down the readings the sensors have on the car at that moment.
func (s *Server) Close() {
	s.sim.Stop()
	s.sess.mu.Lock()
	s.saveJobLocked()
	s.sess.mu.Unlock()
	s.stop()
}

// SetShow tells the server how to bring the program's window to the front; f
// reports whether it is open, and if not, whether it is about to be.
func (s *Server) SetShow(f func() (open, opening bool)) { s.show = f }

// showWindow is asked by a second copy of the program, started while this one
// runs: two of them on one job file would each undo what the other saves. The
// answer says whether there is a window, or it is still being opened, or the
// browser has to be.
func (s *Server) showWindow(w http.ResponseWriter, r *http.Request) {
	open, opening := false, false
	if s.show != nil {
		open, opening = s.show()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"window": open, "opening": opening})
}

// browserMode is the program without a window of its own: its interface is a
// page in the person's browser.
type browserMode struct {
	quit   func()
	engine string
}

// SetBrowser tells the server that there is no window, how to end the program
// then, and what is wrong with the engine a window needs: "missing", "failed"
// or, when the browser was the person's own choice, nothing. Closing the
// browser's tab leaves the program at work, phones and all, and one started
// from an icon has no console to press Ctrl+C in.
func (s *Server) SetBrowser(quit func(), engine string) {
	s.browser.Store(&browserMode{quit: quit, engine: engine})
}

// quitProgram ends the program from its page in the browser. A window of its
// own is closed the usual way.
func (s *Server) quitProgram(w http.ResponseWriter, r *http.Request) {
	m := s.browser.Load()
	if m == nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	go m.quit()
}

// Hub exposes the live hub, so other input paths (the phone link) can feed it.
func (s *Server) Hub() *live.Hub { return s.hub }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// Guard protects the interface from other web pages. Use it around the server
// wherever it is exposed to a browser.
//
// The interface listens on 127.0.0.1 only, but any website open in the same
// person's browser can still send requests there: a hidden form could switch
// on the phone link or write a vehicle file into their profile. Two checks
// close that:
//
//   - Host must name this computer. A site whose domain is made to resolve to
//     127.0.0.1 (DNS rebinding) arrives with its own name in Host.
//   - A request that changes something and carries an Origin must come from
//     this interface's own origin. Browsers always attach Origin to such
//     cross-site requests; curl and sensor scripts send none and keep working.
func Guard(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !localHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
				http.Error(w, "cross-origin request refused", http.StatusForbidden)
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

func localHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

// noCache stops the embedded window from holding on to an old copy of the
// interface after the program is updated: the files are small and local.
func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"specs":       s.db.Count(),
		"load_errors": s.db.LoadErrors,
	})
}

// specSummary is the light form used in search results.
type specSummary struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Make        string `json:"make"`
	Model       string `json:"model"`
	SourceKind  string `json:"source_kind"`
	SourceLabel string `json:"source_label"`
	Verified    bool   `json:"verified"`
	Disclaimer  string `json:"disclaimer,omitempty"`
	Notes       string `json:"notes,omitempty"`
	Class       string `json:"class,omitempty"`
	ClassName   string `json:"class_name,omitempty"`
	FrontSusp   string `json:"front_suspension,omitempty"`
	RearSusp    string `json:"rear_suspension,omitempty"`
	Local       bool   `json:"local,omitempty"`
	HasFigures  bool   `json:"has_figures"`
}

func (s *Server) summarise(sp specs.Spec) specSummary {
	out := specSummary{
		ID: sp.ID, Title: sp.Title(), Make: sp.Make, Model: sp.Model,
		SourceKind: string(sp.Source.Kind), SourceLabel: sp.Source.Kind.Label(),
		Verified: sp.Verified(), Disclaimer: sp.Disclaimer(), Notes: sp.Notes,
		Class: string(sp.Class), FrontSusp: string(sp.FrontSuspension), RearSusp: string(sp.RearSuspension),
		Local: s.db.IsLocal(sp.ID), HasFigures: sp.HasFigures(),
	}
	if sp.Class != "" {
		out.ClassName = sp.Class.Label()
	}
	return out
}

func (s *Server) searchSpecs(w http.ResponseWriter, r *http.Request) {
	// ids=a,b,c: exactly these entries, in this order — the recent vehicles.
	if ids := r.URL.Query().Get("ids"); ids != "" {
		out := []specSummary{}
		for i, id := range strings.Split(ids, ",") {
			if i >= 20 {
				break
			}
			if sp, ok := s.db.Get(strings.TrimSpace(id)); ok {
				out = append(out, s.summarise(sp))
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"results": out, "guidance": []specSummary{}})
		return
	}
	q := specs.Query{
		Text:            r.URL.Query().Get("q"),
		Make:            r.URL.Query().Get("make"),
		Class:           specs.Class(r.URL.Query().Get("class")),
		IncludeGuidance: r.URL.Query().Get("guidance") == "1",
	}
	if y := r.URL.Query().Get("year"); y != "" {
		q.Year, _ = strconv.Atoi(y)
	}

	matches := s.db.Search(q)
	out := make([]specSummary, 0, len(matches))
	for i, m := range matches {
		if i >= 50 {
			break
		}
		out = append(out, s.summarise(m.Spec))
	}

	// Always offer the class-based fallbacks alongside, clearly separated, so
	// that "my car isn't here" is never a dead end.
	guidance := make([]specSummary, 0, 4)
	if !q.IncludeGuidance {
		for _, m := range s.db.Search(specs.Query{IncludeGuidance: true}) {
			if m.Spec.Source.Kind == specs.SourceClassGuidance {
				guidance = append(guidance, s.summarise(m.Spec))
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out, "guidance": guidance})
}

func (s *Server) getSpec(w http.ResponseWriter, r *http.Request) {
	sp, ok := s.db.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, errors.New(i18n.T("автомобиль не найден в базе")))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"spec":       sp,
		"title":      sp.Title(),
		"verified":   sp.Verified(),
		"disclaimer": sp.Disclaimer(),
		"source":     sp.Source.Kind.Label(),
	})
}

// ---------------------------------------------------------------------------
// Manual measurement
// ---------------------------------------------------------------------------

// SweepInput is one wheel's caster sweep, in degrees.
type SweepInput struct {
	CamberOut    float64 `json:"camber_out"`
	CamberIn     float64 `json:"camber_in"`
	HalfSweepDeg float64 `json:"half_sweep_deg"`
}

// WheelInput is one corner as measured by hand.
type WheelInput struct {
	// Camber gauge readings in degrees, positive = top of the wheel outboard.
	Camber0   float64 `json:"camber_0"`
	Camber180 float64 `json:"camber_180"`
	Has180    bool    `json:"has_180"`
	Invert    bool    `json:"invert_gauge"`

	// String-line readings in millimetres.
	ToeFrontMM   float64 `json:"toe_front_mm"`
	ToeRearMM    float64 `json:"toe_rear_mm"`
	ToeSpanMM    float64 `json:"toe_span_mm"`
	StringInside bool    `json:"string_inside"`

	Sweep *SweepInput `json:"sweep,omitempty"`
}

// BoxInput is the string-line setup, for the squareness check.
type BoxInput struct {
	LeftFrontMM  float64 `json:"left_front_mm"`
	LeftRearMM   float64 `json:"left_rear_mm"`
	RightFrontMM float64 `json:"right_front_mm"`
	RightRearMM  float64 `json:"right_rear_mm"`
}

// ManualRequest is a complete four-corner manual measurement.
type ManualRequest struct {
	SpecID        string                `json:"spec_id"`
	RimDiameterIn float64               `json:"rim_diameter_in"`
	TrackFrontMM  float64               `json:"track_front_mm"`
	TrackRearMM   float64               `json:"track_rear_mm"`
	Box           *BoxInput             `json:"box,omitempty"`
	Wheels        map[string]WheelInput `json:"wheels"`
}

// MeasureResponse pairs the raw angles with the verdict against the spec.
type MeasureResponse struct {
	Result align.Result `json:"result"`
	Report specs.Report `json:"report"`
}

func (s *Server) measureManual(w http.ResponseWriter, r *http.Request) {
	var req ManualRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("%s: %w", i18n.T("не удалось прочитать данные замера"), err))
		return
	}

	var spec *specs.Spec
	if req.SpecID != "" {
		if sp, ok := s.db.Get(req.SpecID); ok {
			spec = &sp
			if req.RimDiameterIn <= 0 {
				req.RimDiameterIn = sp.RimDiameterIn
			}
			if req.TrackFrontMM <= 0 {
				req.TrackFrontMM = 0 // unknown; the box check will say so
			}
		}
	}
	rimMM := align.Inches(req.RimDiameterIn)
	if rimMM <= 0 {
		writeErr(w, http.StatusBadRequest, errNoRim)
		return
	}

	sess := measure.ManualSession{
		Wheels:       map[align.Position]measure.ManualWheel{},
		TrackFrontMM: req.TrackFrontMM,
		TrackRearMM:  req.TrackRearMM,
	}
	if req.Box != nil {
		sess.Box = &measure.StringBox{
			LeftFrontMM: req.Box.LeftFrontMM, LeftRearMM: req.Box.LeftRearMM,
			RightFrontMM: req.Box.RightFrontMM, RightRearMM: req.Box.RightRearMM,
			TrackFrontMM: req.TrackFrontMM, TrackRearMM: req.TrackRearMM,
		}
	}

	for _, p := range align.AllPositions {
		in, ok := req.Wheels[p.String()]
		if !ok {
			writeErr(w, http.StatusBadRequest, errors.New(i18n.F("нет данных по колесу %s", p.Label())))
			return
		}
		side := measure.LineOutside
		if in.StringInside {
			side = measure.LineInside
		}
		span := in.ToeSpanMM
		if span <= 0 {
			span = rimMM // readings taken on the rim edges
		}
		mw := measure.ManualWheel{
			Camber: measure.Inclinometer{
				At0Deg: in.Camber0, At180Deg: in.Camber180, Has180: in.Has180, Invert: in.Invert,
			},
			Toe: measure.StringToe{
				FrontMM: in.ToeFrontMM, RearMM: in.ToeRearMM, SpanMM: span, Side: side,
			},
			RimDiameterMM: rimMM,
		}
		if in.Sweep != nil && p.IsFront() {
			half := in.Sweep.HalfSweepDeg
			if half == 0 {
				half = 20
			}
			mw.Sweep = &measure.SweepReading{
				CamberOut: align.Deg(in.Sweep.CamberOut),
				CamberIn:  align.Deg(in.Sweep.CamberIn),
				HalfSweep: align.Deg(half),
			}
		}
		sess.Wheels[p] = mw
	}

	res, err := sess.Result()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, MeasureResponse{Result: res, Report: specs.Compare(res, spec)})
}

// demo runs the forward model through the whole pipeline so the interface can
// be explored — and understood — without a car on the floor.
func (s *Server) demo(w http.ResponseWriter, r *http.Request) {
	res, err := align.Compute(simulate.Nominal().WheelSet(), align.FrameOptions{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	id := r.URL.Query().Get("spec")
	if id == "" {
		id = "guidance-fwd-mcpherson"
	}
	var spec *specs.Spec
	if sp, ok := s.db.Get(id); ok {
		spec = &sp
	}
	writeJSON(w, http.StatusOK, MeasureResponse{Result: res, Report: specs.Compare(res, spec)})
}

// LoadErrorSummary renders any database problems for display at startup.
func LoadErrorSummary(db *specs.DB) string {
	if len(db.LoadErrors) == 0 {
		return ""
	}
	return i18n.T("Проблемы в базе данных автомобилей:") + "\n  - " + strings.Join(db.LoadErrors, "\n  - ")
}
