package phone

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"embed"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"net"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/desktop"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/live"
	"github.com/AristarhUcolov/wheel-alignment/internal/specs"
)

//go:embed web/phone.html web/icon.png
var pageFS embed.FS

// Link serves the phone page on the local network and turns what phones send
// into live readings.
//
// It is off until switched on from the interface, and every address it serves
// carries a random key: a phone that has not scanned the code on this
// computer's screen cannot send anything. The key, the port and whether access
// was on are kept between runs, so the address in the code stays the same and
// a phone left with the page open reconnects by itself when the program starts
// again. "New key" changes the key and shuts out every phone that had the old
// one.
type Link struct {
	hub  *live.Hub
	dir  string
	now  func() time.Time
	sens http.Handler
	cam  http.Handler

	// listen opens the phones' port; tests bind the loopback interface
	// instead of every network. nets is where this computer is right now.
	listen func(network, addr string) (net.Listener, error)
	nets   func() []lanAddr
	certs  certs

	mu      sync.Mutex
	enabled bool
	token   string // the key in force while enabled, "" while off
	key     string // the key kept between runs
	wantOn  bool   // access was on when the program last stopped
	srv     *http.Server
	port    int
	devices map[string]*Device
	cals    map[string]Calibration
	saving  sync.Mutex // one phone's calibration is written at a time

	// blocked holds phones disconnected from the desktop, by id, with the name
	// they had. A disconnected phone that keeps sending is refused, so a
	// wrongly connected phone cannot come straight back; it is let in again
	// when the person allows it or switches access off and on.
	blocked map[string]string
}

// NewLink returns a switched-off link that feeds hub and keeps phone
// calibrations in dir.
func NewLink(hub *live.Hub, dir string) *Link {
	l := &Link{hub: hub, dir: dir, now: time.Now, listen: net.Listen, nets: lanAddrs, devices: map[string]*Device{}, cals: map[string]Calibration{},
		blocked: map[string]string{}}
	if dir != "" {
		l.certs.dir = filepath.Join(dir, "tls")
	}
	l.loadCals()
	l.loadState()
	return l
}

// Restore switches access back on if it was on when the program last
// stopped: the phones' page, still open on a phone, reconnects by itself.
func (l *Link) Restore() error {
	l.mu.Lock()
	on := l.wantOn
	l.mu.Unlock()
	if !on {
		return nil
	}
	return l.Enable()
}

// SetSensorHandler lets DIY sensor heads on the network use the same address
// as the phones, with the open sensor protocol.
func (l *Link) SetSensorHandler(h http.Handler) { l.sens = h }

// SetFrameHandler receives camera frames from phones used as a camera.
func (l *Link) SetFrameHandler(h http.Handler) { l.cam = h }

// Enabled reports whether phones can connect.
func (l *Link) Enabled() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.enabled
}

// Enable starts the HTTPS listener on the local network.
func (l *Link) Enable() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.enabled {
		return nil
	}
	// The port of last time first: the address in the code, and every
	// phone's saved state (which lives with the address), stay the same.
	ports := []int{}
	if l.port > 0 {
		ports = append(ports, l.port)
	}
	for port := 8701; port <= 8720; port++ {
		if port != l.port {
			ports = append(ports, port)
		}
	}
	var ln net.Listener
	var err error
	for _, port := range ports {
		ln, err = l.listen("tcp", fmt.Sprintf(":%d", port))
		if err == nil {
			l.port = port
			break
		}
	}
	if ln == nil {
		return fmt.Errorf("%s: %w", i18n.T("не удалось открыть порт для телефонов"), err)
	}
	if l.key == "" {
		l.key = newToken()
	}
	l.token = l.key
	l.srv = &http.Server{
		Handler:           l.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         &tls.Config{GetCertificate: l.certs.forConn, MinVersion: tls.VersionTLS12},
		ErrorLog:          nil,
	}
	srv := l.srv
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	l.enabled, l.wantOn = true, true
	l.saveStateLocked()
	return nil
}

// Disable stops accepting phones, and remembers that access is off. Readings
// already on the live screen stay there and grow stale.
func (l *Link) Disable() {
	l.stop(true)
}

// Close stops the listener at the end of the program. Unlike Disable it
// leaves access marked as on, so the next start brings it back.
func (l *Link) Close() { l.stop(false) }

func (l *Link) stop(remember bool) {
	l.mu.Lock()
	srv := l.srv
	l.enabled, l.srv, l.token = false, nil, ""
	if remember {
		l.wantOn = false
		l.saveStateLocked()
	}
	l.mu.Unlock()
	if srv != nil {
		// A phone that has dropped off the network in the middle of a request
		// would hold this up for as long as it is allowed to.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

// NewKey replaces the key in the address. Every phone that had the old one is
// shut out and must scan the new code; phones disconnected on the desktop get
// a fresh start. Calibrations stay — they belong to the phones.
func (l *Link) NewKey() {
	l.mu.Lock()
	l.key = newToken()
	if l.enabled {
		l.token = l.key
	}
	l.blocked = map[string]string{}
	var gone []string
	for id := range l.devices {
		gone = append(gone, "phone:"+id)
	}
	l.devices = map[string]*Device{}
	l.saveStateLocked()
	l.mu.Unlock()
	for _, src := range gone {
		l.hub.Clear(src)
		l.hub.RemoveSource(src)
	}
}

// NewCar forgets what the phones learnt about the previous car's wheels —
// rim runout and caster. Their calibrations stay.
func (l *Link) NewCar() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, d := range l.devices {
		d.newCar()
	}
}

// ErrForgotten is what a disconnected phone is told.
var ErrForgotten = i18n.Err("Этот телефон отключён на компьютере. Чтобы подключить его снова, разрешите его в списке телефонов или отсканируйте новый код.")

// Forget disconnects one phone: it leaves the list, its readings leave the
// live screen, and it is refused until allowed back. Its calibration is kept —
// it belongs to the phone, not to this session. Reports whether the phone was
// known.
func (l *Link) Forget(id string) bool {
	l.mu.Lock()
	d, ok := l.devices[id]
	if ok {
		delete(l.devices, id)
		l.blocked[id] = d.Name
		l.saveStateLocked()
	}
	l.mu.Unlock()
	if ok {
		src := "phone:" + id
		l.hub.Clear(src)
		l.hub.RemoveSource(src)
	}
	return ok
}

// Allow lets a disconnected phone connect again.
func (l *Link) Allow(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.blocked[id]
	delete(l.blocked, id)
	if ok {
		l.saveStateLocked()
	}
	return ok
}

func newToken() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

// ── For the desktop interface ────────────────────────────────────────

// DeviceInfo is one phone as the desktop shows it.
type DeviceInfo struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Wheel      string   `json:"wheel,omitempty"`
	Calibrated bool     `json:"calibrated"`
	Camber     *float64 `json:"camber"`
	Prompt     string   `json:"prompt"`
	Online     bool     `json:"online"`
	AgeS       float64  `json:"age_s"`
	// Check is the outcome of the last accuracy check: "ok", "fail" or ""
	// when the phone has not been checked since it connected.
	Check string `json:"check,omitempty"`
	// Rough says the phone's browser rounds the accelerometer.
	Rough bool `json:"rough,omitempty"`
}

// Address is one way for a phone to reach this computer.
type Address struct {
	URL   string `json:"url"`
	Net   string `json:"net"` // the connection, as the system names it
	QRSVG string `json:"qr_svg"`
}

// Info is the link's state for the desktop interface.
type Info struct {
	Enabled bool `json:"enabled"`
	// Addresses are the most likely first: a computer may be on several
	// networks at once, and only the person knows which one the phone is on.
	Addresses []Address    `json:"addresses"`
	Devices   []DeviceInfo `json:"devices"`
	// Blocked lists phones disconnected from the desktop, so they can be let
	// back in.
	Blocked []DeviceInfo `json:"blocked"`
}

// Info describes the link for the desktop interface.
func (l *Link) Info() Info {
	// Asked every time: the Wi-Fi may have been joined after the program was
	// started, or changed for a phone's hotspot. Not under the lock — the
	// system may take its time, and the phones are waiting.
	nets := l.nets()
	l.mu.Lock()
	defer l.mu.Unlock()
	inf := Info{Enabled: l.enabled, Addresses: []Address{}, Devices: []DeviceInfo{}, Blocked: []DeviceInfo{}}
	if l.enabled {
		for _, n := range nets {
			a := Address{URL: fmt.Sprintf("https://%s:%d/p/%s", n.IP, l.port, l.token), Net: n.Net}
			a.QRSVG, _ = qrSVG(a.URL)
			inf.Addresses = append(inf.Addresses, a)
		}
	}
	now := l.now()
	for _, d := range l.devices {
		di := DeviceInfo{
			ID: d.ID, Name: d.Name, Calibrated: d.Cal.Ready(), Prompt: d.Prompt,
			Online: now.Sub(d.LastSeen) < 3*time.Second, AgeS: now.Sub(d.LastSeen).Seconds(), Rough: d.coarse,
		}
		if d.HasWheel {
			di.Wheel = d.Wheel.String()
		}
		if d.camberOK {
			c := round2(d.camber)
			di.Camber = &c
		}
		// A check passed by a rounded sensor says nothing of its accuracy.
		if d.check != nil && d.check.HasMount && !d.coarse {
			di.Check = "fail"
			if d.check.OK() {
				di.Check = "ok"
			}
		}
		inf.Devices = append(inf.Devices, di)
	}
	sort.Slice(inf.Devices, func(i, j int) bool { return inf.Devices[i].ID < inf.Devices[j].ID })
	for id, name := range l.blocked {
		inf.Blocked = append(inf.Blocked, DeviceInfo{ID: id, Name: name})
	}
	sort.Slice(inf.Blocked, func(i, j int) bool { return inf.Blocked[i].ID < inf.Blocked[j].ID })
	return inf
}

// refusedFor is how long a phone shows why a command was refused. It asks for
// the state ten times a second, and an answer given once would only flash.
const refusedFor = 5 * time.Second

// ── For the phone ────────────────────────────────────────────────────

// PhoneState is everything the phone page shows.
type PhoneState struct {
	Wheel     string       `json:"wheel,omitempty"`
	WheelName string       `json:"wheel_name,omitempty"`
	Front     bool         `json:"front"`
	Step      Step         `json:"step"`
	Prompt    string       `json:"prompt"`
	Error     string       `json:"error,omitempty"`
	Progress  float64      `json:"progress"`
	Flat      bool         `json:"flat"`
	Mounted   bool         `json:"mounted"`
	Camber    *float64     `json:"camber"`
	Stable    bool         `json:"stable"`
	Status    align.Status `json:"status,omitempty"`
	Spec      *align.Range `json:"spec,omitempty"`
	Steer     *float64     `json:"steer,omitempty"`
	Caster    *float64     `json:"caster,omitempty"`
	Runout    *float64     `json:"runout,omitempty"`
	Gyro      bool         `json:"gyro"`
	Rough     bool         `json:"rough,omitempty"` // the browser rounds the accelerometer

	// During the caster sweep: which way to turn the steering wheel now
	// ("left" or "right"), and the window the wheel's steer angle must reach,
	// degrees. Steer is then the angle reached in that direction.
	SteerDir string  `json:"steer_dir,omitempty"`
	SteerLo  float64 `json:"steer_lo,omitempty"`
	SteerHi  float64 `json:"steer_hi,omitempty"`

	// Check is the last accuracy check, while it runs and after.
	Check   *Check `json:"check,omitempty"`
	CheckOK bool   `json:"check_ok,omitempty"`
	// Warn is a remark that does not stop anything.
	Warn string `json:"warn,omitempty"`
	// Kept says this wheel's camber has been put down: the phone may be taken
	// off, and its readings are not listened to until it resumes. Tour is the
	// walk round the car, while it runs and after; Wheels is what the program
	// has for every wheel by now.
	Kept   bool         `json:"kept,omitempty"`
	Tour   *TourState   `json:"tour,omitempty"`
	Wheels []WheelState `json:"wheels,omitempty"`

	// Lang tells the page which language the program speaks, for its own
	// buttons; the prompts above already come translated.
	Lang string `json:"lang"`
}

// TourState is how far the walk round the car has got. It stays after the lap
// so that the second one can be offered.
type TourState struct {
	Lap     int    `json:"lap"`
	At      int    `json:"at"` // wheels done on this lap
	Of      int    `json:"of"`
	Running bool   `json:"running,omitempty"`
	Ended   bool   `json:"ended,omitempty"`  // the lap has just been finished
	Second  bool   `json:"second,omitempty"` // there is a first lap for a second one to be averaged with
	Note    string `json:"note,omitempty"`   // the last wheel's reading, in words
}

// WheelState is one wheel's camber as the desktop has it.
type WheelState struct {
	Wheel  string       `json:"wheel"`
	Camber *float64     `json:"camber,omitempty"`
	Held   bool         `json:"held,omitempty"`
	Done   bool         `json:"done,omitempty"` // read on this lap of the walk
	Rough  bool         `json:"rough,omitempty"`
	Status align.Status `json:"status,omitempty"`
	InJob  bool         `json:"in_job"`
}

type phoneRequest struct {
	Device string `json:"d"`
	Name   string `json:"name"`
	Cmd    string `json:"cmd"`
	Wheel  string `json:"wheel"`
	// Run names one opening of the page: its batches are numbered from one, and
	// so are its requests, by N.
	Run string `json:"run"`
	N   int    `json:"n"`
	// Coarse is whether the browser rounds the accelerometer, once the page
	// can tell.
	Coarse  *bool    `json:"coarse"`
	Samples []Sample `json:"samples"`
}

// Handler serves the phone side. It is exported for tests; in use it runs
// behind the HTTPS listener started by Enable.
func (l *Link) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /p/{token}", l.page)
	mux.HandleFunc("GET /p/{token}/icon.png", l.icon)
	mux.HandleFunc("POST /p/{token}/data", l.data)
	mux.HandleFunc("POST /p/{token}/frame", func(w http.ResponseWriter, r *http.Request) {
		if !l.authorised(r) || l.cam == nil {
			http.NotFound(w, r)
			return
		}
		l.mu.Lock()
		_, blocked := l.blocked[sanitizeID(r.URL.Query().Get("d"))]
		l.mu.Unlock()
		if blocked {
			http.Error(w, ErrForgotten.Error(), http.StatusGone)
			return
		}
		l.cam.ServeHTTP(w, r)
	})
	mux.HandleFunc("POST /p/{token}/sample", func(w http.ResponseWriter, r *http.Request) {
		if !l.authorised(r) || l.sens == nil {
			http.NotFound(w, r)
			return
		}
		l.sens.ServeHTTP(w, r)
	})
	return mux
}

func (l *Link) authorised(r *http.Request) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.token != "" && r.PathValue("token") == l.token
}

// SetToken fixes the key, for tests that use Handler without Enable.
func (l *Link) SetToken(t string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.token = t
}

func (l *Link) page(w http.ResponseWriter, r *http.Request) {
	if !l.authorised(r) {
		http.Error(w, i18n.T("Ссылка устарела: отсканируйте код на экране компьютера заново."), http.StatusNotFound)
		return
	}
	b, _ := pageFS.ReadFile("web/phone.html")
	// Страница переводит свои надписи сама, но язык должна знать до первого
	// ответа, иначе на миг покажется русский текст.
	b = bytes.Replace(b, []byte(`<html lang="ru">`), []byte(`<html lang="`+string(i18n.Current())+`">`), 1)
	b = bytes.ReplaceAll(b, []byte(`href="icon.png"`), []byte(`href="/p/`+r.PathValue("token")+`/icon.png"`))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

// icon is what the page looks like on the phone's home screen.
func (l *Link) icon(w http.ResponseWriter, r *http.Request) {
	if !l.authorised(r) {
		http.NotFound(w, r)
		return
	}
	b, _ := pageFS.ReadFile("web/icon.png")
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(b)
}

func (l *Link) data(w http.ResponseWriter, r *http.Request) {
	if !l.authorised(r) {
		http.Error(w, i18n.T("ключ устарел"), http.StatusNotFound)
		return
	}
	var req phoneRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id := sanitizeID(req.Device)
	if id == "" {
		http.Error(w, i18n.T("нет идентификатора телефона"), http.StatusBadRequest)
		return
	}
	st, err := l.handle(id, req)
	if errors.Is(err, ErrForgotten) {
		// 410: the page stops sending instead of retrying ten times a second.
		http.Error(w, err.Error(), http.StatusGone)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err != nil {
		st.Error = err.Error()
	}
	_ = json.NewEncoder(w).Encode(st)
}

// handle applies one request from a phone and returns what it should show.
func (l *Link) handle(id string, req phoneRequest) (PhoneState, error) {
	l.mu.Lock()
	if _, no := l.blocked[id]; no {
		l.mu.Unlock()
		return PhoneState{Lang: string(i18n.Current())}, ErrForgotten
	}
	d, ok := l.devices[id]
	if !ok {
		d = newDevice(id, l.cals[id])
		l.devices[id] = d
	}
	if d.overtaken(req.Run, req.N) {
		req.Cmd, req.Wheel, req.Coarse, req.Samples = "", "", nil, nil
	}
	if n := strings.TrimSpace(req.Name); n != "" {
		d.Name = truncate(n, 40)
	} else if d.Name == "" {
		d.Name = i18n.F("Телефон %s", strings.ToUpper(id[:min(4, len(id))]))
	}

	if req.Coarse != nil {
		d.coarse = *req.Coarse
	}

	var cmdErr error
	// The page sends its wheel with every request, so that a phone whose
	// computer was restarted carries on where it was. Only a change of wheel
	// resets what belongs to the wheel. On the walk round the car it is the
	// program that says which wheel is next, unless the person points at one.
	for _, p := range align.AllPositions {
		if !strings.EqualFold(req.Wheel, p.String()) {
			continue
		}
		if req.Cmd == "tour_to" {
			d.tourTo(p)
		} else if d.Step != StepTour && (!d.HasWheel || d.Wheel != p) {
			d.SetWheel(p)
			// A wheel already on record is shown, not measured over: a phone
			// in a hand must not wipe a finished reading at a touch.
			d.kept = l.onRecord(id, p)
			d.setPrompt()
		}
	}
	if req.Cmd != "" {
		d.refused = ""
	}
	keep := false
	switch req.Cmd {
	case "", "tour_to":
	case "keep":
		keep = true
	case "tour":
		d.planTour(l.hub.Config().Scope.Has)
		cmdErr = d.Start(req.Cmd)
	default:
		walking := d.Step == StepTour
		cmdErr = d.Start(req.Cmd)
		if req.Cmd == "cancel" && walking {
			d.kept = d.HasWheel && l.onRecord(id, d.Wheel)
			d.setPrompt()
		}
	}

	now := l.now()
	calChanged := false
	var pushCamber []float64
	// The last batch was finished just now, the ones before it earlier, by as
	// much as each of them covers: over a slow network several come at once.
	at := now
	usable := func(s Sample) bool { return s.DT > 0 && s.DT <= 2 }
	for _, s := range req.Samples {
		if usable(s) {
			at = at.Add(-seconds(s.DT))
		}
	}
	for _, s := range req.Samples {
		if !usable(s) {
			continue
		}
		at = at.Add(seconds(s.DT))
		if !d.fresh(req.Run, s) {
			continue
		}
		t := at
		if t.Before(d.LastSeen) {
			t = d.LastSeen
		}
		if d.Feed(s, t) {
			calChanged = true
		}
		if d.Step == StepLive && d.camberOK && d.HasWheel && !d.kept {
			pushCamber = append(pushCamber, d.camber)
		}
	}
	if len(req.Samples) == 0 {
		d.LastSeen = now
	}
	if cmdErr != nil {
		d.refused, d.refusedAt = cmdErr.Error(), now
	}
	sweep := d.sweepDone
	d.sweepDone = nil
	tour := d.tourOut
	d.tourOut = nil
	if calChanged {
		l.cals[id] = d.Cal
	}
	st := l.stateLocked(d)
	wheel, hasWheel, name, rough := d.Wheel, d.HasWheel, d.Name, d.coarse
	sai, done := d.SAI, maps.Clone(d.tourDone)
	l.mu.Unlock()

	if calChanged {
		l.saveCals()
	}
	src := "phone:" + id
	taken := true // the hub took the latest reading
	if hasWheel {
		detail := i18n.N("развал")
		if wheel.IsFront() {
			detail = i18n.N("развал, кастер")
		}
		l.hub.Touch(live.SourceInfo{ID: src, Kind: "phone", Name: name, Wheel: wheel.String(), Detail: detail})
		for _, c := range pushCamber {
			c := c
			taken = l.hub.Push(live.Input{Wheel: wheel, Camber: &c, Source: src, Rough: rough}) == nil
		}
		if sweep != nil {
			var sv *float64
			if sai != nil {
				v := *sai
				sv = &v
			}
			_ = l.hub.PushSweep(live.SweepInput{Wheel: wheel, Caster: sweep.Caster.Deg(), SAI: sv, Source: src, Warnings: sweep.Warnings, Rough: rough})
		}
		for _, r := range tour {
			c := r.Camber
			_ = l.hub.Push(live.Input{Wheel: r.Wheel, Camber: &c, Keep: true, Source: src, Rough: rough})
		}
		if keep {
			_, err := l.hub.Hold(src, wheel)
			l.mu.Lock()
			if err != nil {
				cmdErr = err
				d.refused, d.refusedAt = err.Error(), now
			} else {
				d.kept = true
				d.setPrompt()
				st.Kept, st.Prompt = true, d.Prompt
			}
			l.mu.Unlock()
		}
	}
	// What the desktop makes of this wheel's camber: the phone shows the same
	// number in the same colour. Its own figure is a fraction of a second ahead
	// of the smoothed one, and at the edge of a tolerance a minute's difference
	// would put a good number on the phone in red.
	frame, scope := l.hub.CarFrame(), l.hub.Config().Scope
	for _, p := range align.AllPositions {
		ws := WheelState{Wheel: p.String(), InJob: scope.Has(p), Done: done[p]}
		if x, ok := frame.Params[specs.KeyCamber+p.String()]; ok && x.Has {
			v := round4(x.Value)
			ws.Camber, ws.Held, ws.Status, ws.Rough = &v, x.Held, x.Status, x.Rough
			if hasWheel && p == wheel {
				st.Status, st.Spec = x.Status, x.Spec
				if st.Camber != nil && taken && x.Source == src {
					st.Camber = &v
				}
			}
		}
		st.Wheels = append(st.Wheels, ws)
	}
	return st, cmdErr
}

// onRecord reports whether this phone has a finished camber reading of a wheel
// on the live screen.
func (l *Link) onRecord(id string, p align.Position) bool {
	return l.hub.OnRecord("phone:"+id, p)
}

func (l *Link) stateLocked(d *Device) PhoneState {
	st := PhoneState{
		Step: d.Step, Prompt: d.Prompt, Error: d.Err, Progress: round2(d.Progress),
		Flat: d.Cal.Flat, Mounted: d.Cal.Mounted, Stable: d.stable, Gyro: d.hasGyro, Rough: d.coarse,
		Lang: string(i18n.Current()),
	}
	if d.HasWheel {
		st.Wheel, st.WheelName, st.Front = d.Wheel.String(), d.Wheel.Label(), d.Wheel.IsFront()
	}
	st.Kept = d.kept
	if d.tourLap > 0 {
		running := d.Step == StepTour
		st.Tour = &TourState{
			Lap: d.tourLap, At: len(d.tourDone), Of: len(d.tour), Running: running, Ended: d.tourEnd,
			Second: d.tourLap == 1 && !running && len(d.tourDone) == len(d.tour) && len(d.lap1) > 0,
		}
		if d.tourNote != nil {
			st.Tour.Note = d.tourNote()
		}
	}
	if d.camberOK {
		c := round4(d.camber)
		st.Camber = &c
	}
	// The steering wheel turns the left front wheel out to the left and the
	// right one out to the right.
	out, in := "left", "right"
	if !d.left() {
		out, in = "right", "left"
	}
	switch d.Step {
	case StepCasterOut:
		y := round2(math.Abs(d.yaw))
		st.Steer, st.SteerDir, st.SteerLo, st.SteerHi = &y, out, minTurn, maxTurn
	case StepCasterIn:
		y := round2(d.yaw * -d.outSign)
		st.Steer, st.SteerDir, st.SteerLo, st.SteerHi = &y, in, minTurn, maxTurn
	case StepCasterBack:
		y := round2(math.Abs(d.yaw))
		st.Steer, st.SteerDir, st.SteerLo, st.SteerHi = &y, out, 0, backExact
	}
	st.Warn = d.Warn
	if st.Error == "" && d.refused != "" && l.now().Sub(d.refusedAt) < refusedFor {
		st.Error = d.refused
	}
	if d.check != nil {
		c := *d.check
		st.Check, st.CheckOK = &c, c.OK()
	}
	if d.Caster != nil {
		c := round4(*d.Caster)
		st.Caster = &c
	}
	if d.hasRunout {
		r := round2(d.runout)
		st.Runout = &r
	}
	return st
}

// ── Kept between runs ────────────────────────────────────────────────

// savedState is phone-link.json: whether access was on, the key and port of
// the address, and the phones disconnected on the desktop.
type savedState struct {
	On      bool              `json:"on"`
	Key     string            `json:"key,omitempty"`
	Port    int               `json:"port,omitempty"`
	Blocked map[string]string `json:"blocked,omitempty"`
}

func (l *Link) statePath() string { return filepath.Join(l.dir, "phone-link.json") }

func (l *Link) loadState() {
	if l.dir == "" {
		return
	}
	b, err := desktop.ReadFile(l.statePath())
	if err != nil {
		return
	}
	var st savedState
	if json.Unmarshal(b, &st) != nil {
		return
	}
	if k := sanitizeID(st.Key); len(k) >= 8 {
		l.key = k
	}
	if st.Port >= 1024 && st.Port <= 65535 {
		l.port = st.Port
	}
	for id, name := range st.Blocked {
		if id = sanitizeID(id); id != "" {
			l.blocked[id] = truncate(name, 40)
		}
	}
	l.wantOn = st.On
}

func (l *Link) saveStateLocked() {
	if l.dir == "" {
		return
	}
	b, err := json.MarshalIndent(savedState{On: l.wantOn, Key: l.key, Port: l.port, Blocked: l.blocked}, "", "  ")
	if err != nil {
		return
	}
	_ = desktop.WriteFile(l.statePath(), b, 0o600)
}

// ── Calibration storage ──────────────────────────────────────────────

func (l *Link) calPath() string { return filepath.Join(l.dir, "phones.json") }

func (l *Link) loadCals() {
	b, err := desktop.ReadFile(l.calPath())
	if err != nil {
		return
	}
	var m map[string]Calibration
	if json.Unmarshal(b, &m) == nil && m != nil {
		l.cals = m
	}
}

func (l *Link) saveCals() {
	l.saving.Lock()
	defer l.saving.Unlock()
	l.mu.Lock()
	b, err := json.MarshalIndent(l.cals, "", "  ")
	l.mu.Unlock()
	if err != nil || l.dir == "" {
		return
	}
	if err := desktop.WriteFile(l.calPath(), b, 0o644); err != nil {
		log.Printf("калибровка телефона не сохранена: %v", err)
	}
}

// ErrDisabled is returned when the link is used while switched off.
var ErrDisabled = i18n.Err("доступ для телефонов выключен")

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
		if b.Len() >= 24 {
			break
		}
	}
	return b.String()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// round4 is for angles: the big screen has them to as many digits, and the two
// must not show different minutes.
func round4(v float64) float64 { return math.Round(v*1e4) / 1e4 }

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

func round2(v float64) float64 {
	if v < 0 {
		return -float64(int64(-v*100+0.5)) / 100
	}
	return float64(int64(v*100+0.5)) / 100
}
