package live

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/specs"
	"github.com/AristarhUcolov/wheel-alignment/internal/suspension"
)

// Config is what the live screen is measuring against.
type Config struct {
	// Vehicle is the entry the person chose; Limits is the entry whose
	// tolerances apply. They differ for a catalog entry, whose limits are the
	// class guidance it names. Either may be nil.
	Vehicle *specs.Spec
	Limits  *specs.Spec

	FrontSuspension suspension.Type
	RearSuspension  suspension.Type

	// RimDiameterMM converts toe angles to millimetres for display; 0 while
	// the size of the rim is not known, and then there are no millimetres.
	RimDiameterMM float64

	TrackFrontMM float64
	TrackRearMM  float64

	// Scope is the part of the car this job is about.
	Scope Scope
}

// Scope is the part of the car a job is about. The whole car is the rule: rear
// toe sets the line the front wheels are set to. But a tie rod changed on a
// beam-axle car, or a trailer, is a job on one axle.
type Scope string

const (
	ScopeAll   Scope = ""
	ScopeFront Scope = "front"
	ScopeRear  Scope = "rear"
)

// Valid reports whether s is one of the known scopes.
func (s Scope) Valid() bool { return s == ScopeAll || s == ScopeFront || s == ScopeRear }

// Has reports whether a wheel belongs to the job.
func (s Scope) Has(p align.Position) bool {
	switch s {
	case ScopeFront:
		return p.IsFront()
	case ScopeRear:
		return !p.IsFront()
	}
	return true
}

// Input is one reading from a sensor. Any field left nil is simply not
// measured by that sensor: a phone knows camber but not toe, a string line
// knows toe but not camber.
type Input struct {
	Wheel  align.Position
	Camber *float64 // degrees, positive = top of the wheel outboard
	Toe    *float64 // degrees, positive = toe-in, relative to the geometric centreline

	// ToeFromThrust says a front wheel's toe is already relative to the
	// thrust line, the way alignment machines print it.
	ToeFromThrust bool

	// Instant marks a reading typed in by hand: exact, never smoothed.
	Instant bool
	// Keep marks a finished reading from a sensor that has moved on: it stays
	// on the wheel until something newer is measured there.
	Keep bool
	// Rough marks camber from a phone whose browser rounds the accelerometer.
	Rough  bool
	Source string
}

// SweepInput is the outcome of a caster sweep on one steered wheel.
type SweepInput struct {
	Wheel    align.Position
	Caster   float64  // degrees
	SAI      *float64 // degrees, when the sweep resolved it
	Rough    bool     // as in Input
	Source   string
	Warnings []string
}

// SourceInfo describes a connected sensor, for the status bar.
type SourceInfo struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // "sim" | "manual" | "printout" | "phone" | "sensor" | "camera" | "optical"
	Name   string `json:"name"`
	Wheel  string `json:"wheel,omitempty"`
	Detail string `json:"detail,omitempty"`

	LastSeen time.Time `json:"-"`
	AgeS     float64   `json:"age_s"`
	Online   bool      `json:"online"`
}

// ParamLive is one value on the live screen.
type ParamLive struct {
	Key string `json:"key"`

	Has    bool     `json:"has"`
	Value  float64  `json:"v"`            // degrees
	MM     *float64 `json:"mm,omitempty"` // toe only, at the configured rim diameter
	Stable bool     `json:"stable"`
	Stale  bool     `json:"stale,omitempty"`
	Source string   `json:"src,omitempty"`

	// Held marks a kept reading: the sensor that took it has moved on, and
	// the value is the one it settled at, AgeS seconds ago.
	Held bool    `json:"held,omitempty"`
	AgeS float64 `json:"age_s,omitempty"`

	// Rough marks a value that may be off by up to half a degree — a degree
	// for caster — because the phone's browser rounds its sensor.
	Rough bool `json:"rough,omitempty"`

	Status align.Status `json:"status"`
	Spec   *align.Range `json:"spec,omitempty"`
	// ToNominal is nominal minus value: how far to go, and which way, to
	// reach the middle of the band. Zero when there is no spec.
	ToNominal float64 `json:"to_nominal"`
	// Deviation is how far outside the band the value sits, 0 when inside.
	Deviation  float64 `json:"deviation"`
	Adjustable bool    `json:"adjustable"`
}

// Frame is one update of the live screen.
type Frame struct {
	Seq    uint64               `json:"seq"`
	Params map[string]ParamLive `json:"params"`

	// ThrustReferenced reports that front toe is measured from the rear axle's
	// thrust line, which needs both rear toes. Until they are known the front
	// toe is shown relative to the geometric centreline instead, and the
	// screen should say so.
	ThrustReferenced bool `json:"thrust_referenced"`

	Overall   align.Status `json:"overall"`
	OutOfSpec int          `json:"out_of_spec"`
	Measured  int          `json:"measured"`
	AllStable bool         `json:"all_stable"`
	HasLimits bool         `json:"has_limits"`

	Sources  []SourceInfo `json:"sources"`
	Warnings []string     `json:"warnings,omitempty"`
}

type sweepState struct {
	caster   float64
	sai      *float64
	rough    bool
	source   string
	warnings []string
	at       time.Time
}

// bank is one car's readings.
type bank struct {
	camber [4]channel
	toe    [4]channel
	total  [2]channel // total toe measured straight across an axle: front, rear
	sweep  [4]*sweepState
}

func (b *bank) empty() bool {
	for i := range b.camber {
		if b.camber[i].has || b.toe[i].has || b.sweep[i] != nil {
			return false
		}
	}
	return !b.total[0].has && !b.total[1].has
}

func (b *bank) clear() {
	for i := range b.camber {
		b.camber[i].clear()
		b.toe[i].clear()
		b.sweep[i] = nil
	}
	for i := range b.total {
		b.total[i].clear()
	}
}

// Hub collects readings and publishes frames.
type Hub struct {
	mu      sync.Mutex
	cfg     Config
	car     bank // the car on the stand
	demo    bank // the demonstration car
	sources map[string]*SourceInfo
	seq     uint64
	dirty   bool
	subs    map[chan []byte]struct{}
	now     func() time.Time
	onKept  func()
}

// NewHub returns an empty hub.
func NewHub() *Hub {
	return &Hub{
		sources: map[string]*SourceInfo{},
		subs:    map[chan []byte]struct{}{},
		now:     time.Now,
	}
}

// of is where a source's readings go. The demonstration has a car of its own:
// it must be possible to have a look at it in the middle of a job and find
// everything measured still there afterwards.
func (h *Hub) of(source string) *bank {
	if source == SimSource {
		return &h.demo
	}
	return &h.car
}

// shown is the car on the screen: the demonstration while there is one.
func (h *Hub) shown() *bank {
	if !h.demo.empty() {
		return &h.demo
	}
	return &h.car
}

// SetClock replaces the clock, for tests.
func (h *Hub) SetClock(now func() time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = now
}

// Configure sets the vehicle and display parameters.
func (h *Hub) Configure(c Config) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg = c
	h.dirty = true
}

// Config returns the current configuration.
func (h *Hub) Config() Config {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg
}

// Plausibility limits for incoming readings. Anything outside these is a
// sensor fault or a unit mix-up, and letting it through would put a wheel on
// screen lying on its side.
const (
	maxAbsCamber = 15.0
	maxAbsToe    = 10.0
	maxAbsCaster = 20.0
)

// ErrImplausible is returned for readings no road wheel can produce.
var ErrImplausible = i18n.Err("неправдоподобное показание")

// Push records a sensor reading.
func (h *Hub) Push(in Input) error {
	if in.Wheel < align.FL || in.Wheel > align.RR {
		return fmt.Errorf("live: unknown wheel %d", in.Wheel)
	}
	if in.Camber != nil && !(math.Abs(*in.Camber) <= maxAbsCamber) {
		return fmt.Errorf("%w: %s", ErrImplausible, i18n.F("развал %.2f°", *in.Camber))
	}
	if in.Toe != nil && !(math.Abs(*in.Toe) <= maxAbsToe) {
		return fmt.Errorf("%w: %s", ErrImplausible, i18n.F("схождение %.2f°", *in.Toe))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.now()
	put := func(c *channel, v *float64) {
		switch {
		case v == nil:
		case in.Keep:
			c.keep(*v, t, in.Source)
		default:
			c.push(*v, t, in.Instant, in.Source)
		}
	}
	b := h.of(in.Source)
	put(&b.camber[in.Wheel], in.Camber)
	if in.Camber != nil {
		b.camber[in.Wheel].rough = in.Rough
	}
	if in.Toe != nil {
		put(&b.toe[in.Wheel], in.Toe)
		b.toe[in.Wheel].byThrust = in.ToeFromThrust && in.Wheel.IsFront()
	}
	if s, ok := h.sources[in.Source]; ok {
		s.LastSeen = t
	}
	h.dirty = true
	if in.Keep {
		h.keptLocked(in.Source)
	}
	return nil
}

// axleIndex is an axle's place in Hub.total.
func axleIndex(front bool) int {
	if front {
		return 0
	}
	return 1
}

// PushTotalToe records an axle's total toe taken straight across the car, with
// a tape or a toe bar. It is shown while the axle's wheels are not measured one
// by one: two individual toes say everything the total does and more.
func (h *Hub) PushTotalToe(front bool, deg float64, source string) error {
	return h.pushTotalToe(front, deg, true, source)
}

// StreamTotalToe is PushTotalToe for a sensor that goes on measuring: a camera
// that sees both wheels of an axle but not the rest of the car.
func (h *Hub) StreamTotalToe(front bool, deg float64, source string) error {
	return h.pushTotalToe(front, deg, false, source)
}

func (h *Hub) pushTotalToe(front bool, deg float64, instant bool, source string) error {
	if !(math.Abs(deg) <= 2*maxAbsToe) {
		return fmt.Errorf("%w: %s", ErrImplausible, i18n.F("схождение %.2f°", deg))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.of(source)
	b.dropToe(front, source)
	b.total[axleIndex(front)].push(deg, h.now(), instant, source)
	h.dirty = true
	return nil
}

// dropToe forgets what other instruments said of an axle's two wheels: the axle
// has been measured anew, and the toe it has is the one it was last found with.
// The source's own readings stay — which of them counts is its business.
func (b *bank) dropToe(front bool, source string) {
	for _, p := range align.AllPositions {
		if c := &b.toe[p]; p.IsFront() == front && c.has && c.source != source {
			c.clear()
		}
	}
}

// ClearTotalToe drops an axle's total toe if the named source put it there.
func (h *Hub) ClearTotalToe(front bool, source string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := &h.of(source).total[axleIndex(front)]; c.has && c.source == source {
		c.clear()
		h.dirty = true
	}
}

// ErrNotSettled is returned by Hold for a reading still in motion.
var ErrNotSettled = i18n.Err("Показания ещё не успокоились — подождите пару секунд, не трогая телефон.")

// Hold keeps the reading a source has settled at on a wheel, so that the sensor
// can be taken to the next one: from here on nothing the source sends while it
// is being carried counts for this wheel, until it starts a new measurement
// there. It returns the camber kept.
func (h *Hub) Hold(source string, wheel align.Position) (float64, error) {
	if wheel < align.FL || wheel > align.RR {
		return 0, fmt.Errorf("live: unknown wheel %d", wheel)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.of(source)
	c := &b.camber[wheel]
	if c.source != source || !c.hold(h.now()) {
		return 0, ErrNotSettled
	}
	if t := &b.toe[wheel]; t.source == source {
		t.hold(h.now())
	}
	h.keptLocked(source)
	return c.settled, nil
}

// OnRecord reports whether a source has a finished camber reading of a wheel.
func (h *Hub) OnRecord(source string, wheel align.Position) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	x := h.of(source).camber[wheel].read(h.now())
	return x.held && x.src == source
}

// Has reports whether what the screen shows of a wheel comes from a source:
// any one of the quantities asked about.
func (h *Hub) Has(source string, wheel align.Position, what What) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.of(source)
	c, t, s := &b.camber[wheel], &b.toe[wheel], b.sweep[wheel]
	return what&WhatCamber != 0 && c.has && c.source == source ||
		what&WhatToe != 0 && t.has && t.source == source ||
		what&WhatCaster != 0 && s != nil && s.source == source
}

// HasTotalToe is Has for an axle's total toe.
func (h *Hub) HasTotalToe(source string, front bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := &h.of(source).total[axleIndex(front)]
	return c.has && c.source == source
}

// TakenAt is when what is known of a wheel of the car on the stand was
// measured, by whatever source; the zero time when nothing was. Total toe taken
// across the axle counts as the toe of both its wheels.
func (h *Hub) TakenAt(wheel align.Position, what What) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	b, now := &h.car, h.now()
	var last time.Time
	later := func(at time.Time) {
		if at.After(last) {
			last = at
		}
	}
	if what&WhatCamber != 0 {
		later(b.camber[wheel].read(now).at)
	}
	if what&WhatToe != 0 {
		later(b.toe[wheel].read(now).at)
		later(b.total[axleIndex(wheel.IsFront())].read(now).at)
	}
	if s := b.sweep[wheel]; what&WhatCaster != 0 && s != nil {
		later(s.at)
	}
	return last
}

// Kept is one wheel's finished readings from sensors — the phone that went
// round the car, the camera that turned to another wheel, a caster sweep. They
// do not stream back by themselves after a restart, so the job file has them.
type Kept struct {
	Wheel  string   `json:"wheel,omitempty"`
	Camber *float64 `json:"camber,omitempty"`
	Toe    *float64 `json:"toe,omitempty"`
	Caster *float64 `json:"caster,omitempty"`
	SAI    *float64 `json:"sai,omitempty"`
	// Axle and TotalToe, instead of a wheel: the two toes of an axle in sum.
	Axle     Scope    `json:"axle,omitempty"`
	TotalToe *float64 `json:"total_toe,omitempty"`
	// RoughCamber and RoughCaster: see ParamLive.Rough.
	RoughCamber bool      `json:"rough_camber,omitempty"`
	RoughCaster bool      `json:"rough_caster,omitempty"`
	Source      string    `json:"source,omitempty"`
	At          time.Time `json:"at"`
}

// Kept lists the finished sensor readings, leaving out the named sources —
// what was typed in is kept elsewhere. A sensor still on its wheel counts too,
// once its reading stands still. The demonstration is not kept at all.
func (h *Hub) Kept(except ...string) []Kept {
	h.mu.Lock()
	defer h.mu.Unlock()
	now, b := h.now(), &h.car
	done := func(c *channel) (shown, bool) {
		x := c.read(now)
		return x, x.has && !c.instant && (x.held || x.stable)
	}
	skip := map[string]bool{"": true}
	for _, s := range except {
		skip[s] = true
	}
	var out []Kept
	for _, p := range align.AllPositions {
		k := Kept{Wheel: p.String()}
		note := func(src string, at time.Time) {
			if at.After(k.At) {
				k.Source, k.At = src, at
			}
		}
		if x, ok := done(&b.camber[p]); ok && !skip[x.src] {
			v := round4(x.v)
			k.Camber, k.RoughCamber = &v, x.rough
			note(x.src, x.at)
		}
		if x, ok := done(&b.toe[p]); ok && !skip[x.src] {
			v := round4(x.v)
			k.Toe = &v
			note(x.src, x.at)
		}
		if s := b.sweep[p]; s != nil && !skip[s.source] {
			v := round4(s.caster)
			k.Caster, k.RoughCaster = &v, s.rough
			if s.sai != nil {
				a := round4(*s.sai)
				k.SAI = &a
			}
			note(s.source, s.at)
		}
		if k.Camber != nil || k.Toe != nil || k.Caster != nil {
			out = append(out, k)
		}
	}
	for _, a := range []Scope{ScopeFront, ScopeRear} {
		if x, ok := done(&b.total[axleIndex(a == ScopeFront)]); ok && !skip[x.src] {
			v := round4(x.v)
			out = append(out, Kept{Axle: a, TotalToe: &v, Source: x.src, At: x.at})
		}
	}
	return out
}

// RestoreKept puts finished readings back after a restart, as old as they are.
func (h *Hub) RestoreKept(list []Kept) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ok := func(v *float64, lim float64) bool { return v != nil && math.Abs(*v) <= lim }
	for _, k := range list {
		if front := k.Axle == ScopeFront; (front || k.Axle == ScopeRear) && ok(k.TotalToe, 2*maxAbsToe) {
			h.car.dropToe(front, k.Source)
			h.car.total[axleIndex(front)].keep(*k.TotalToe, k.At, k.Source)
		}
		for _, p := range align.AllPositions {
			if !strings.EqualFold(k.Wheel, p.String()) {
				continue
			}
			if ok(k.Camber, maxAbsCamber) {
				h.car.camber[p].keep(*k.Camber, k.At, k.Source)
				h.car.camber[p].rough = k.RoughCamber
			}
			if ok(k.Toe, maxAbsToe) {
				h.car.toe[p].keep(*k.Toe, k.At, k.Source)
			}
			if ok(k.Caster, maxAbsCaster) && p.IsFront() {
				h.car.sweep[p] = &sweepState{caster: *k.Caster, sai: k.SAI, rough: k.RoughCaster, source: k.Source, at: k.At}
			}
		}
	}
	h.dirty = true
}

// OnKept sets a function called after a sensor reading has been finished, for
// the job file to be written. It runs on its own goroutine.
func (h *Hub) OnKept(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onKept = f
}

func (h *Hub) keptLocked(source string) {
	h.dirty = true
	if h.onKept != nil && source != SimSource {
		go h.onKept()
	}
}

// PushSweep records a caster measurement on a steered wheel.
func (h *Hub) PushSweep(in SweepInput) error {
	if !in.Wheel.IsFront() {
		return i18n.Err("кастер меряется только на управляемых (передних) колёсах")
	}
	if !(math.Abs(in.Caster) <= maxAbsCaster) {
		return fmt.Errorf("%w: %s", ErrImplausible, i18n.F("кастер %.2f°", in.Caster))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.of(in.Source).sweep[in.Wheel] = &sweepState{
		caster: in.Caster, sai: in.SAI, rough: in.Rough, source: in.Source, warnings: in.Warnings, at: h.now(),
	}
	h.keptLocked(in.Source)
	return nil
}

// Touch registers a source or refreshes its heartbeat.
func (h *Hub) Touch(s SourceInfo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s.LastSeen = h.now()
	h.sources[s.ID] = &s
	h.dirty = true
}

// RemoveSource forgets a source. Its readings stay on screen, marked stale in
// due course, so a phone dropping off Wi-Fi does not blank the display.
func (h *Hub) RemoveSource(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.sources, id)
	h.dirty = true
}

// Clear drops readings. With a source id it drops only that source's readings
// (a simulator being switched off); with "" it drops everything (a new car).
func (h *Hub) Clear(source string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dirty = true
	if source == "" {
		h.car.clear()
		h.demo.clear()
		return
	}
	b := h.of(source)
	for i := range b.camber {
		if b.camber[i].source == source {
			b.camber[i].clear()
		}
		if b.toe[i].source == source {
			b.toe[i].clear()
		}
		if s := b.sweep[i]; s != nil && s.source == source {
			b.sweep[i] = nil
		}
	}
	for i := range b.total {
		if b.total[i].source == source {
			b.total[i].clear()
		}
	}
}

// What selects the quantities ClearWheel drops.
type What uint8

const (
	WhatCamber What = 1 << iota
	WhatToe
	WhatCaster
)

// ClearWheel drops one wheel's readings of the given kinds — but only those
// the named source put there. Emptying a typed-in field must take that number
// off the screen, and must not wipe the phone measuring the same wheel.
func (h *Hub) ClearWheel(source string, wheel align.Position, what What) {
	if wheel < align.FL || wheel > align.RR {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.of(source)
	if c := &b.camber[wheel]; what&WhatCamber != 0 && c.has && c.source == source {
		c.clear()
		h.dirty = true
	}
	if c := &b.toe[wheel]; what&WhatToe != 0 && c.has && c.source == source {
		c.clear()
		h.dirty = true
	}
	if s := b.sweep[wheel]; what&WhatCaster != 0 && s != nil && s.source == source {
		b.sweep[wheel] = nil
		h.dirty = true
	}
}

// NewCar drops every reading and forgets the one-shot sources — typed-in and
// photographed readings belong to the car that has just left. Streaming
// sensors stay listed: a phone still clamped to a rim simply carries on.
func (h *Hub) NewCar(oneShot ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.car.clear()
	h.demo.clear()
	for _, id := range oneShot {
		delete(h.sources, id)
	}
	h.dirty = true
}

// Frame builds the current frame of the screen.
func (h *Hub) Frame() Frame {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.frameLocked(h.shown())
}

// CarFrame is the frame of the car on the stand even while the demonstration
// is on the screen: what a sensor on a real wheel should be told.
func (h *Hub) CarFrame() Frame {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.frameLocked(&h.car)
}

func (h *Hub) frameLocked(b *bank) Frame {
	now := h.now()
	h.seq++
	f := Frame{Seq: h.seq, Params: map[string]ParamLive{}, HasLimits: h.cfg.Limits != nil}

	type val = shown
	both := func(a, b val) bool { return a.has && b.has }

	var cam, toeGeo [4]val
	for _, p := range align.AllPositions {
		cam[p] = b.camber[p].read(now)
		toeGeo[p] = b.toe[p].read(now)
	}

	// The thrust line bisects the rear wheels' rolling directions; front toe is
	// referenced to it once it is known — exactly as align.Assemble does.
	var thrust val
	if both(toeGeo[align.RL], toeGeo[align.RR]) {
		thrust = val{
			has:    true,
			v:      (toeGeo[align.RL].v - toeGeo[align.RR].v) / 2,
			stable: toeGeo[align.RL].stable && toeGeo[align.RR].stable,
			stale:  toeGeo[align.RL].stale || toeGeo[align.RR].stale,
		}
		f.ThrustReferenced = true
	}
	var toe [4]val
	for _, p := range align.AllPositions {
		toe[p] = toeGeo[p]
		if p.IsFront() && toe[p].has && thrust.has && !toe[p].byThrust {
			toe[p].v -= p.SideSign() * thrust.v
			toe[p].stable = toe[p].stable && thrust.stable
		}
	}

	rim := h.cfg.RimDiameterMM
	add := func(key string, x val, isToe bool) {
		p := ParamLive{Key: key, Has: x.has, Stable: x.stable, Stale: x.stale, Source: x.src, Held: x.held, Rough: x.rough}
		if x.held && !x.at.IsZero() {
			p.AgeS = math.Round(now.Sub(x.at).Seconds())
		}
		ps := specs.Lookup(h.cfg.Limits, key)
		p.Spec, p.Adjustable = ps.Spec, ps.Adjustable
		p.Status = align.StatusNoSpec
		if x.has {
			p.Value = round4(x.v)
			if isToe && rim > 0 {
				mm := round4(align.Deg(x.v).ToeMM(rim))
				p.MM = &mm
			}
			if p.Spec != nil {
				a := align.Deg(x.v)
				p.Status = p.Spec.Grade(a)
				p.Deviation = round4(p.Spec.Deviation(a).Deg())
				p.ToNominal = round4(p.Spec.Nominal.Deg() - x.v)
			}
		}
		f.Params[key] = p
	}

	for _, p := range align.AllPositions {
		w := p.String()
		add(specs.KeyCamber+w, cam[p], false)
		add(specs.KeyToe+w, toe[p], true)
		if p.IsFront() {
			var cs, sai val
			if s := b.sweep[p]; s != nil {
				cs = val{has: true, v: s.caster, stable: true, rough: s.rough, src: s.source}
				if s.sai != nil {
					sai = val{has: true, v: *s.sai, stable: true, rough: s.rough, src: s.source}
				}
			}
			add(specs.KeyCaster+w, cs, false)
			add(specs.KeySAI+w, sai, false)
		}
	}

	sum := func(a, b val, sign float64) val {
		if !both(a, b) {
			return val{}
		}
		return val{has: true, v: a.v + sign*b.v, stable: a.stable && b.stable, stale: a.stale || b.stale, rough: a.rough || b.rough}
	}
	total := func(l, r align.Position) val {
		if x := sum(toe[l], toe[r], 1); x.has {
			return x
		}
		return b.total[axleIndex(l.IsFront())].read(now)
	}
	add(specs.KeyFrontTotalToe, total(align.FL, align.FR), true)
	add(specs.KeyRearTotalToe, total(align.RL, align.RR), true)
	add(specs.KeyFrontCrossCamber, sum(cam[align.FL], cam[align.FR], -1), false)
	add(specs.KeyRearCrossCamber, sum(cam[align.RL], cam[align.RR], -1), false)
	var cfl, cfr val
	if s := b.sweep[align.FL]; s != nil {
		cfl = val{has: true, v: s.caster, stable: true, rough: s.rough}
	}
	if s := b.sweep[align.FR]; s != nil {
		cfr = val{has: true, v: s.caster, stable: true, rough: s.rough}
	}
	add(specs.KeyFrontCrossCaster, sum(cfl, cfr, -1), false)
	add(specs.KeyThrustAngle, thrust, false)

	// Overall verdict over what has actually been measured.
	f.AllStable = true
	graded := 0
	f.Overall = align.StatusNoSpec
	for _, p := range f.Params {
		if !p.Has {
			continue
		}
		f.Measured++
		if !p.Stable {
			f.AllStable = false
		}
		switch p.Status {
		case align.StatusBad:
			f.OutOfSpec++
		case align.StatusNoSpec:
			continue
		}
		graded++
	}
	switch {
	case f.OutOfSpec > 0:
		f.Overall = align.StatusBad
	case graded > 0:
		f.Overall = align.StatusGood
		for _, p := range f.Params {
			if p.Has && p.Status == align.StatusMarginal {
				f.Overall = align.StatusMarginal
				break
			}
		}
	}
	if f.Measured == 0 {
		f.AllStable = false
	}

	for _, s := range h.sources {
		c := *s
		// Names are kept untranslated and translated here, so that they
		// follow the language when it is switched.
		c.Name, c.Detail = i18n.T(c.Name), i18n.T(c.Detail)
		c.AgeS = round4(now.Sub(s.LastSeen).Seconds())
		// Typed-in and photographed readings are one-shot: they do not go
		// stale by falling silent, so their source never shows as offline.
		c.Online = now.Sub(s.LastSeen) <= staleAfter || s.Kind == "manual" || s.Kind == "optical" || s.Kind == "printout"
		f.Sources = append(f.Sources, c)
	}
	sort.Slice(f.Sources, func(i, j int) bool { return f.Sources[i].ID < f.Sources[j].ID })

	for _, p := range align.AllPositions {
		if s := b.sweep[p]; s != nil {
			f.Warnings = append(f.Warnings, s.warnings...)
		}
	}
	return f
}

// ErrNothingMeasured is returned by Result when there is nothing to report.
var ErrNothingMeasured = i18n.Err("нет ни одного замера: измерьте хотя бы одно колесо")

// Result assembles an alignment result from the current readings, for the
// printed report. Whatever has been measured goes in — a job on the front axle
// alone, camber without toe — and what has not is left out of the report rather
// than shown as zero.
func (h *Hub) Result() (align.Result, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now, b := h.now(), h.shown()

	// Toe printed by another machine is relative to the thrust line already;
	// the report starts from the centreline, so it is taken back there.
	var thrust float64
	if l, r := b.toe[align.RL].read(now), b.toe[align.RR].read(now); l.has && r.has {
		thrust = (l.v - r.v) / 2
	}

	raw := make(map[align.Position]align.RawWheel, 4)
	var unsettled, rough []string
	for _, p := range align.AllPositions {
		c, t, s := b.camber[p].read(now), b.toe[p].read(now), b.sweep[p]
		if !c.has && !t.has && s == nil {
			continue
		}
		if c.has && c.rough || s != nil && s.rough {
			rough = append(rough, p.Label())
		}
		if c.has && !c.stable || t.has && !t.stable {
			unsettled = append(unsettled, p.Label())
		}
		if t.byThrust {
			t.v += p.SideSign() * thrust
		}
		r := align.RawWheel{
			Camber:        align.Deg(c.v),
			ToeGeometric:  align.Deg(t.v),
			NoCamber:      !c.has,
			NoToe:         !t.has,
			RimDiameterMM: h.cfg.RimDiameterMM,
			Quality:       align.Quality{Frames: len(b.camber[p].window)},
		}
		if s != nil {
			cs := align.Deg(s.caster)
			r.Caster = &cs
			if s.sai != nil {
				sai := align.Deg(*s.sai)
				r.SAI = &sai
			}
		}
		raw[p] = r
	}
	g := align.Geometry{
		Known:        h.cfg.TrackFrontMM > 0 && h.cfg.TrackRearMM > 0,
		TrackFrontMM: h.cfg.TrackFrontMM,
		TrackRearMM:  h.cfg.TrackRearMM,

		RimDiameterMM: h.cfg.RimDiameterMM,
	}
	for i, dst := range []**align.Angle{&g.FrontTotalToe, &g.RearTotalToe} {
		if x := b.total[i].read(now); x.has {
			a := align.Deg(x.v)
			*dst = &a
		}
	}
	if len(raw) == 0 && g.FrontTotalToe == nil && g.RearTotalToe == nil {
		return align.Result{}, ErrNothingMeasured
	}
	res := align.Assemble(raw, g, "live")
	if len(unsettled) > 0 {
		res.Warnings = append([]string{i18n.F(
			"Показания не успокоились на колёсах: %s. Снимок сделан, но перемерьте, когда стрелки встанут.", strings.Join(unsettled, ", "))},
			res.Warnings...)
	}
	if len(rough) > 0 {
		res.Warnings = append([]string{i18n.F(
			"Развал и кастер измерены грубо, это колёса: %s. Браузер телефона округляет датчик наклона: ошибка развала — до 0,5°, кастера — до 1°. Точные показания даёт та же страница, открытая в Firefox (Android) или Safari (iPhone).", strings.Join(rough, ", "))},
			res.Warnings...)
	}
	for _, p := range align.AllPositions {
		if s := b.sweep[p]; s != nil {
			res.Warnings = append(res.Warnings, s.warnings...)
		}
	}
	return res, nil
}

// Subscribe returns a channel of encoded frames and a function to stop.
// Frames are dropped for a subscriber that falls behind: the next one
// supersedes it anyway.
func (h *Hub) Subscribe() (<-chan []byte, func()) {
	ch := make(chan []byte, 2)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.dirty = true
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
	}
}

// Run publishes frames to subscribers until ctx ends: promptly after any
// change, and at least once a second so that ages and staleness keep ticking.
func (h *Hub) Run(ctx context.Context) {
	tick := time.NewTicker(80 * time.Millisecond)
	defer tick.Stop()
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		h.mu.Lock()
		now := h.now()
		if len(h.subs) == 0 || (!h.dirty && now.Sub(last) < time.Second) {
			h.mu.Unlock()
			continue
		}
		h.dirty = false
		last = now
		b, err := json.Marshal(h.frameLocked(h.shown()))
		if err == nil {
			for ch := range h.subs {
				select {
				case ch <- b:
				default:
				}
			}
		}
		h.mu.Unlock()
	}
}

func round4(v float64) float64 { return math.Round(v*1e4) / 1e4 }
