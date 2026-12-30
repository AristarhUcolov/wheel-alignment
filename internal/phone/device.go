package phone

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/measure"
)

// Step is where a phone is in its procedures.
type Step string

const (
	StepLive       Step = "live"
	StepFlatUp     Step = "flat_up"
	StepFlatDown   Step = "flat_down"
	StepMountUp    Step = "mount_up"
	StepMountDown  Step = "mount_down"
	StepRunout1    Step = "runout_1"
	StepRunout2    Step = "runout_2"
	StepCasterZero Step = "caster_zero"
	StepCasterOut  Step = "caster_out"
	StepCasterIn   Step = "caster_in"
	StepCasterBack Step = "caster_back"

	// The accuracy check: the calibration positions again, measured but not
	// stored, to see whether the calibration still holds.
	StepCheckFlatUp    Step = "check_flat_up"
	StepCheckFlatDown  Step = "check_flat_down"
	StepCheckMountUp   Step = "check_mount_up"
	StepCheckMountDown Step = "check_mount_down"

	// The walk round the car: one phone put on every wheel in turn, each
	// reading taken by itself as soon as the phone is still.
	StepTour Step = "tour"
)

// checkLimit is how far, in degrees, a calibration may have drifted before the
// check calls for a new one: the accuracy the phone is meant to have.
const checkLimit = 0.1

// Check is the outcome of the accuracy check.
type Check struct {
	// Zero is the drift of the accelerometer's zero since the flat
	// calibration, as a camber error in degrees: the table test.
	Zero    float64 `json:"zero"`
	HasZero bool    `json:"has_zero"`
	// Mount is the camber error left in the mount correction: half the
	// difference between the phone upright and upside down on the same spot.
	Mount    float64 `json:"mount"`
	HasMount bool    `json:"has_mount"`
}

// OK reports whether everything checked is within checkLimit.
func (c Check) OK() bool {
	return c.HasZero && c.HasMount && math.Abs(c.Zero) <= checkLimit && math.Abs(c.Mount) <= checkLimit
}

// Timing and thresholds of the hold-still detector. The phone must be still
// for the step's hold time before a reading is taken, and the reading is
// averaged over that time — around a hundred raw accelerometer samples, which is
// what brings a phone's noise down to hundredths of a degree. Calibration is
// done once and everything after rests on it, so it is averaged twice as long;
// so is the start of the caster sweep, where the gyroscope's own offset is
// measured, a tenth of a degree a second of which is two degrees of steering by
// the end.
const (
	holdTime     = 1500 * time.Millisecond
	calHoldTime  = 3000 * time.Millisecond
	stillAccel   = 0.06 // m/s², standard deviation of each axis
	stillRate    = 1.5  // deg/s, mean rotation about the vertical
	settledRate  = 0.2  // deg/s, between the halves of the hold: see turning
	turnRate     = 3.0  // deg/s: a phone turning faster is being moved, or its wheel steered
	maxFlatTilt  = 1.5  // m/s² of gravity across a phone lying on a table: 9°
	minTurn      = 15.0 // degrees of steer before a caster reading is taken
	maxTurn      = 32.0
	maxRunoutDeg = 1.0

	// After the sweep the wheels are straight again when the gyroscope says so
	// — or when they are left alone for the longer time somewhere near it: by
	// then it may have drifted by a degree or two, on some phones by more, and
	// only the person can see where straight is.
	backExact = 2.0 // degrees of steer
	backNear  = 6.0

	// On the walk round the car a reading is taken without anybody pressing
	// anything, so it must not be taken from a phone in a hand. A road wheel
	// does not stand at more than tourMaxCamber, and nobody gets the phone from
	// one wheel onto the next in less than tourMinWalk.
	tourMaxCamber = 8.0
	tourMinWalk   = 4 * time.Second
)

// tourOrder is the way round the car, starting from the front left wheel.
var tourOrder = []align.Position{align.FL, align.FR, align.RR, align.RL}

// tourReading is one wheel's camber taken on the walk round the car. Lap2 says
// it is the mean of two laps half a wheel turn apart, and Runout what the rim
// was out by.
type tourReading struct {
	Wheel  align.Position
	Camber float64
	Lap2   bool
	Runout float64
}

type timed struct {
	t time.Time
	s Sample
}

// Device is one phone and its progress through the procedures.
type Device struct {
	ID       string
	Name     string
	Wheel    align.Position
	HasWheel bool
	Cal      Calibration

	Step     Step
	Prompt   string
	Err      string
	Progress float64
	LastSeen time.Time

	// coarse says the browser rounds the accelerometer. What the phone measures
	// is then off by up to half a degree, and is marked so wherever it goes.
	coarse bool

	// run is the page the batches come from — one opening of it — and seq the
	// number of the last one taken: see fresh.
	run string
	seq int
	// page and asked are the same for whole requests: see overtaken.
	page  string
	asked int

	win []timed

	camber   float64
	camberOK bool
	stable   bool

	// live holds recent per-batch camber readings for the value sent to the
	// screen: all of them while the phone is still, the last few while it is
	// moving. See liveCamber.
	live []float64

	runout    float64
	hasRunout bool

	// Procedure scratch.
	hold    Sample
	holdC   float64
	moved   bool
	yaw     float64
	gbias   [3]float64 // gyroscope zero offset, deg/s, measured with the wheel still
	hasBias bool
	outSign float64
	c0      float64
	cOut    float64
	tOut    float64
	hasGyro bool

	// check is the last accuracy check; checkC is its upright reading.
	check  *Check
	checkC float64

	// refused is why the last command could not be carried out, and refusedAt
	// when: it stays on the phone long enough to be read.
	refused   string
	refusedAt time.Time

	// Warn is a remark the phone shows without stopping: a caster that came
	// out negative, for one.
	Warn string

	Caster *float64
	SAI    *float64
	// sweepDone is set when a caster sweep has produced a result to publish.
	sweepDone *measure.SweepSolution
	sweepWarn []string

	// kept: this wheel's reading has been put down for good, and what the
	// phone sends while it is being carried away is not a measurement of it.
	kept bool

	// The walk round the car: the wheels to visit, those done on this lap, the
	// first lap's readings (the second lap's are averaged with them), and the
	// readings ready to be published. tourEnd says a lap has just been
	// finished, tourTime when the last wheel was read, tourNote what it gave:
	// told anew each time, in the language of the moment.
	tour     []align.Position
	tourDone map[align.Position]bool
	tourLap  int
	tourTime time.Time
	tourEnd  bool
	tourSolo bool // the second lap had wheels with no first reading to average
	lap1     map[align.Position]float64
	tourOut  []tourReading
	tourNote func() string

	// runouts is what the second lap found each rim to be out by, for the
	// wheels standing as they stood on that lap.
	runouts map[align.Position]float64
}

func newDevice(id string, cal Calibration) *Device {
	d := &Device{ID: id, Cal: cal, Step: StepLive}
	d.setPrompt()
	return d
}

// Start begins a procedure. It returns an error the phone can display when the
// procedure cannot start yet.
func (d *Device) Start(cmd string) error {
	d.Err, d.Warn = "", ""
	d.win = d.win[:0]
	d.Progress = 0
	d.moved = false
	d.tourEnd = false
	switch cmd {
	case "tour", "tour_again":
		if !d.Cal.Ready() {
			return i18n.Err("сначала откалибруйте телефон")
		}
		lap := 1
		if cmd == "tour_again" && len(d.lap1) > 0 {
			lap = 2
		}
		d.startLap(lap)
	case "resume":
		// From here on the wheel is being worked on: what it read on the
		// first lap is no longer half of anything.
		delete(d.lap1, d.Wheel)
		d.Step, d.kept = StepLive, false
		d.live = d.live[:0]
	case "flat":
		d.Step = StepFlatUp
	case "check":
		if !d.Cal.Ready() {
			return i18n.Err("сначала откалибруйте телефон")
		}
		d.check = &Check{}
		d.Step = StepCheckFlatUp
	case "mount":
		if !d.Cal.Flat {
			d.Step = StepFlatUp // the mount offset is measured on top of the flat one
		} else {
			d.Step = StepMountUp
		}
	case "runout":
		if !d.Cal.Ready() {
			return i18n.Err("сначала откалибруйте телефон")
		}
		d.Step, d.kept = StepRunout1, false
	case "caster":
		if !d.Cal.Ready() {
			return i18n.Err("сначала откалибруйте телефон")
		}
		if !d.HasWheel || !d.Wheel.IsFront() {
			return i18n.Err("кастер меряется на передних колёсах — выберите переднее колесо")
		}
		if !d.hasGyro {
			return i18n.Err("в этом телефоне нет гироскопа — кастер меряйте угломером по шкале поворотных кругов")
		}
		d.Step = StepCasterZero
		d.hasBias = false
		// Versions before 2.5 did not measure the sensor's error along the
		// screen, and caster depends on it.
		if d.Cal.GainXY == 0 {
			d.Warn = i18n.T("Калибровка крепления сделана прежней версией программы. Повторите её, и кастер станет точнее: «Подготовка телефона», шаг 2.")
		}
	case "cancel":
		d.Step = StepLive
	case "reset_runout":
		d.hasRunout, d.runout = false, 0
		delete(d.runouts, d.Wheel)
		d.Step = StepLive
	default:
		return errors.New(i18n.F("неизвестная команда %q", cmd))
	}
	d.setPrompt()
	return nil
}

// SetWheel assigns the phone to a wheel. Runout compensation belongs to a
// wheel, so it is dropped.
func (d *Device) SetWheel(p align.Position) {
	d.moveTo(p)
	d.kept, d.tourEnd, d.tourNote = false, false, nil
	if d.Step != StepFlatUp && d.Step != StepFlatDown {
		d.Step = StepLive
	}
	d.setPrompt()
}

// moveTo puts the phone on another wheel without touching the procedure.
func (d *Device) moveTo(p align.Position) {
	if d.HasWheel && d.Wheel == p {
		return
	}
	d.Wheel, d.HasWheel = p, true
	d.runout, d.hasRunout = d.runouts[p]
	d.live = d.live[:0]
	d.Caster, d.SAI = nil, nil
}

// planTour sets which wheels the walk round the car visits: those the job is
// about, from the front left one round.
func (d *Device) planTour(wanted func(align.Position) bool) {
	d.tour = d.tour[:0]
	for _, p := range tourOrder {
		if wanted == nil || wanted(p) {
			d.tour = append(d.tour, p)
		}
	}
}

func (d *Device) startLap(lap int) {
	if len(d.tour) == 0 {
		d.planTour(nil)
	}
	d.tourLap, d.tourDone, d.tourNote, d.tourSolo = lap, map[align.Position]bool{}, nil, false
	d.tourTime = time.Time{}
	if lap == 1 {
		d.lap1, d.runouts = map[align.Position]float64{}, map[align.Position]float64{}
	}
	d.kept = false
	d.moveTo(d.tour[0])
	d.Step = StepTour
	d.restart()
}

// tourTo sends the walk to a wheel of the person's choice: to take a reading
// again that went wrong, or to go round in another order. It works during a
// lap and right after it.
func (d *Device) tourTo(p align.Position) {
	if d.Step != StepTour && !d.tourEnd || !slices.Contains(d.tour, p) {
		return
	}
	delete(d.tourDone, p)
	d.Err, d.Warn, d.tourNote = "", "", nil
	d.tourTime = time.Time{} // the phone may be on this wheel already
	d.kept, d.tourEnd = false, false
	d.moveTo(p)
	d.Step = StepTour
	d.restart()
	d.setPrompt()
}

// nextOnTour is the wheel to go to from the one just read: the next one round
// the car that this lap has not been to yet.
func (d *Device) nextOnTour() (align.Position, bool) {
	at := slices.Index(d.tour, d.Wheel)
	for i := 1; i <= len(d.tour); i++ {
		if p := d.tour[(at+i)%len(d.tour)]; !d.tourDone[p] {
			return p, true
		}
	}
	return 0, false
}

// tourRead takes one wheel's reading on the walk round the car, and sends the
// phone on to the next wheel. After the last one the phone goes back to live
// readings, but quietly: it is still on the last wheel, and what is on record
// for it — perhaps the mean of two laps — is better than a running value.
func (d *Device) tourRead(c float64) {
	p := d.Wheel
	r := tourReading{Wheel: p, Camber: c}
	if first, ok := d.lap1[p]; d.tourLap == 2 && ok {
		r.Camber, r.Runout, r.Lap2 = (first+c)/2, (first-c)/2, true
		d.runouts[p] = r.Runout
		d.runout, d.hasRunout = r.Runout, true // for the reading that goes on from here
	} else if d.tourLap == 1 {
		d.lap1[p] = c
	} else {
		d.tourSolo = true
	}
	d.tourOut = append(d.tourOut, r)
	d.tourDone[p] = true
	d.tourTime = d.LastSeen
	d.tourNote = func() string {
		return i18n.F("Записано: %s, развал %s.", p.Label(), align.Deg(r.Camber).FormatDegMin())
	}
	d.Warn = ""
	if math.Abs(r.Runout) > maxRunoutDeg {
		d.Warn = i18n.F("%s: биение диска %.1f° — диск погнут или на нём грязь; замеры этого колеса ненадёжны.", p.Label(), math.Abs(r.Runout))
	}
	next, more := d.nextOnTour()
	if !more {
		d.Step, d.kept, d.tourEnd = StepLive, true, true
		d.restart()
		return
	}
	d.moveTo(next)
	d.restart()
}

// newCar forgets what belongs to the previous car's wheel: rim runout and
// caster. A procedure under way for it is abandoned; a calibration is not.
func (d *Device) newCar() {
	d.hasRunout, d.runout = false, 0
	d.Caster, d.SAI, d.sweepDone = nil, nil, nil
	d.live = d.live[:0]
	d.kept, d.tourEnd, d.tourNote = false, false, nil
	d.tour, d.tourDone, d.tourLap, d.tourOut, d.lap1, d.runouts = nil, nil, 0, nil, nil, nil
	switch d.Step {
	case StepRunout1, StepRunout2, StepCasterZero, StepCasterOut, StepCasterIn, StepCasterBack, StepTour:
		d.Step = StepLive
		d.restart()
	}
	d.setPrompt()
}

// fresh reports whether a batch is a new one. A page sends again what did not
// get through, so the same batch may come twice; and what is missing between two
// of them is rotation nobody will ever know of.
func (d *Device) fresh(run string, s Sample) bool {
	if s.I <= 0 {
		return true
	}
	missed := s.Lost
	if run != d.run {
		missed = missed || d.run != "" // the page has been opened anew
		d.run, d.seq = run, s.I-1
	}
	if s.I <= d.seq {
		return false
	}
	missed = missed || s.I > d.seq+1
	d.seq = s.I
	if missed {
		d.lostTurn()
	}
	return true
}

// overtaken reports whether a request comes later than one the page sent after
// it. A page does not wait long for an answer and asks again; the first request,
// stuck somewhere on the way, may still arrive when the connection is back. It
// says nothing the later one did not say, and what it says of the wheel or of a
// procedure is no longer so.
func (d *Device) overtaken(page string, n int) bool {
	if page == "" || n <= 0 {
		return false
	}
	if page == d.page && n <= d.asked {
		return true
	}
	d.page, d.asked = page, n
	return false
}

// lostTurn gives up a caster sweep that the gyroscope was not followed through:
// the angle steered is unknown, and with it the caster would come out wrong with
// nothing to show for it.
func (d *Device) lostTurn() {
	switch d.Step {
	case StepCasterOut, StepCasterIn:
		d.Err = i18n.T("Связь с телефоном прервалась, пока поворачивали руль: угол поворота потерян. Начните замер кастера заново.")
	case StepCasterBack:
	default:
		return
	}
	d.Step = StepLive
	d.restart()
}

// Feed processes one batch received at time t. It returns true when the
// calibration changed and should be saved.
func (d *Device) Feed(s Sample, t time.Time) (calChanged bool) {
	d.LastSeen = t
	if s.HasGyro {
		d.hasGyro = true
	}
	if s.N == 0 {
		return false
	}
	// Steering angle integrates continuously through the caster steps.
	if d.Step == StepCasterOut || d.Step == StepCasterIn || d.Step == StepCasterBack {
		d.yaw += d.steerRate(s) * s.DT
	}

	d.win = append(d.win, timed{t, s})
	cut := 0
	for cut < len(d.win) && t.Sub(d.win[cut].t) > calHoldTime {
		cut++
	}
	d.win = d.win[cut:]
	// What was felt while the phone was turning is no part of the reading that
	// follows. Left in the window, the end of every turn would pull the caster
	// the same way, however many sweeps were averaged.
	if d.rotating(s) {
		d.win = d.win[:0]
	}
	need := d.holdFor()
	win := d.latest(need)
	still, span := d.still(win)
	d.stable = still && span >= need*9/10
	if !still {
		d.moved = true
		if d.Step == StepTour {
			d.Err = "" // it was about where the phone lay, and it is moving on
		}
	}
	d.Progress = 0
	if m, rest := d.atRest(need); d.inPlace(m) {
		d.Progress = math.Min(1, float64(rest)/float64(need*9/10))
	}

	d.camber, d.camberOK = 0, false
	if d.Cal.Ready() {
		if c, ok := d.Cal.Camber(s); ok {
			if d.hasRunout {
				c += d.runout
			}
			d.camber, d.camberOK = d.liveCamber(c, still), true
		} else {
			d.live = d.live[:0]
		}
	}

	if d.stable {
		calChanged = d.onStill(d.reading(win))
	}
	d.setPrompt()
	return calChanged
}

// Averaging of the value sent to the screen. A single 100 ms batch from a
// phone carries a few hundredths of a degree of noise — about the size of the
// thing being adjusted. While the phone is still, the reading is averaged over
// everything since it came to rest, up to liveStill; that is what makes a phone
// good to a few hundredths. The moment it moves, only the last liveMoving
// batches count, so the needle follows a spanner without lag.
const (
	liveStill  = 30 // batches, 3 s
	liveMoving = 3
)

// What it takes the average of are the batches since the phone came to rest,
// and the first of them may still have some of the movement in it: middle keeps
// that out.
func (d *Device) liveCamber(c float64, still bool) float64 {
	if !still {
		if len(d.live) > liveMoving {
			d.live = append(d.live[:0], d.live[len(d.live)-liveMoving+1:]...)
		}
	}
	d.live = append(d.live, c)
	if len(d.live) > liveStill {
		d.live = append(d.live[:0], d.live[len(d.live)-liveStill:]...)
	}
	if still {
		return middle(slices.Clone(d.live))
	}
	sum := 0.0
	for _, v := range d.live {
		sum += v
	}
	return sum / float64(len(d.live))
}

// middle is the mean of the middle half of the values: the largest quarter and
// the smallest are set aside. For steady noise it is as good as the plain mean;
// but one batch out of fifteen with the end of a movement in it — which is not
// enough to call the phone moving — shifts a plain mean by a tenth of a degree
// of camber, and this one not at all. It sorts v.
func middle(v []float64) float64 {
	slices.Sort(v)
	k := (len(v) + 1) / 4
	sum := 0.0
	for _, x := range v[k : len(v)-k] {
		sum += x
	}
	return sum / float64(len(v)-2*k)
}

// holdFor is how long the current step needs the phone still.
func (d *Device) holdFor() time.Duration {
	switch d.Step {
	case StepFlatUp, StepFlatDown, StepMountUp, StepMountDown,
		StepCheckFlatUp, StepCheckFlatDown, StepCheckMountUp, StepCheckMountDown, StepTour, StepCasterZero:
		return calHoldTime
	case StepCasterBack:
		if math.Abs(d.yaw) >= backExact {
			return calHoldTime
		}
	}
	return holdTime
}

// steerRate is the steering rate, deg/s, from the gyroscope.
//
// A wheel on turntables with the brake held turns about its steering axis and
// nothing else, so the steering rate is the whole length of the rotation-rate
// vector, once the gyroscope's own offset is removed. Projecting onto the
// vertical instead would be wrong by the cosine of the steering axis's tilt —
// 2.4% for a typical 12° — and caster would carry the same error. The vertical
// component is used only for the sign.
func (d *Device) steerRate(s Sample) float64 {
	wx, wy, wz := s.GX-d.gbias[0], s.GY-d.gbias[1], s.GZ-d.gbias[2]
	mag := math.Sqrt(wx*wx + wy*wy + wz*wz)
	x, y, z := d.Cal.up(s)
	if wx*x+wy*y+wz*z < 0 {
		mag = -mag
	}
	return mag
}

// rotating reports whether the phone was being turned during a batch. Until
// the gyroscope's own offset is known, a few degrees a second may be just that.
func (d *Device) rotating(s Sample) bool {
	if !s.HasGyro {
		return false
	}
	if d.hasBias {
		return math.Abs(d.steerRate(s)) > turnRate
	}
	return math.Sqrt(s.GX*s.GX+s.GY*s.GY+s.GZ*s.GZ) > 5*stillRate
}

// latest is the part of the window that covers the last `need`.
func (d *Device) latest(need time.Duration) []timed {
	first := 0
	if len(d.win) > 0 {
		last := d.win[len(d.win)-1].t
		for first < len(d.win) && last.Sub(d.win[first].t) > need {
			first++
		}
	}
	return d.win[first:]
}

// turning reports whether the wheel is still coming to rest: the gyroscope
// shows something else in the second half of the hold than in the first. Its
// own offset is the same in both. The tail of a turn is not, and taken for the
// offset it would be steering that never happened, for the whole of the sweep.
func (d *Device) turning() bool {
	win := d.latest(d.holdFor())
	if !d.hasGyro || len(win) < 2 {
		return false
	}
	a, b := d.reading(win[:len(win)/2]), d.reading(win[len(win)/2:])
	x, y, z := a.GX-b.GX, a.GY-b.GY, a.GZ-b.GZ
	return math.Sqrt(x*x+y*y+z*z) > settledRate
}

// atRest is how long the phone has now been still, up to need, and the reading
// over that time. Whether the whole of need was still is another question: for
// three seconds after the phone is pressed on, it was not.
func (d *Device) atRest(need time.Duration) (m Sample, span time.Duration) {
	from := len(d.win)
	for i := len(d.win) - 1; i >= 0 && span < need; i-- {
		still, t := d.still(d.win[i:])
		if !still {
			break
		}
		from, span = i, t
	}
	return d.reading(d.win[from:]), span
}

// still reports whether the phone was still throughout a stretch of the window,
// and the time it covers.
func (d *Device) still(win []timed) (bool, time.Duration) {
	n := float64(len(win))
	if n == 0 {
		return false, 0
	}
	var m, v Sample
	for i := range win {
		s := &win[i].s
		m.AX, m.AY, m.AZ = m.AX+s.AX/n, m.AY+s.AY/n, m.AZ+s.AZ/n
		m.GX, m.GY, m.GZ = m.GX+s.GX/n, m.GY+s.GY/n, m.GZ+s.GZ/n
	}
	for i := range win {
		x, y, z := win[i].s.AX-m.AX, win[i].s.AY-m.AY, win[i].s.AZ-m.AZ
		v.AX, v.AY, v.AZ = v.AX+x*x/n, v.AY+y*y/n, v.AZ+z*z/n
	}
	still := math.Sqrt(v.AX) < stillAccel && math.Sqrt(v.AY) < stillAccel && math.Sqrt(v.AZ) < stillAccel
	if d.hasGyro {
		// With the offset known, "still" means turning slower than
		// stillRate; before it is known, a gyroscope's offset of a degree
		// or two a second must not count as movement.
		lim, rate := 5*stillRate, math.Sqrt(m.GX*m.GX+m.GY*m.GY+m.GZ*m.GZ)
		if d.hasBias {
			lim, rate = stillRate, math.Abs(d.steerRate(m))
		}
		if rate > lim {
			still = false
		}
	}
	span := win[len(win)-1].t.Sub(win[0].t)
	// The first batch covers time of its own, about as much as passes between
	// any two. Ten times a second that hardly matters; on slow Wi-Fi, with a
	// batch a second, the window would otherwise stay just short of full and
	// the step would never end.
	if n := len(win); n >= 3 {
		span += span / time.Duration(n-1)
	}
	return still, span
}

// reading is what the phone shows over a stretch of the window, axis by axis:
// see middle.
func (d *Device) reading(win []timed) Sample {
	m := Sample{HasGyro: d.hasGyro}
	if len(win) == 0 {
		return m
	}
	vals := make([]float64, len(win))
	for _, axis := range []func(*Sample) *float64{
		func(s *Sample) *float64 { return &s.AX },
		func(s *Sample) *float64 { return &s.AY },
		func(s *Sample) *float64 { return &s.AZ },
		func(s *Sample) *float64 { return &s.GX },
		func(s *Sample) *float64 { return &s.GY },
		func(s *Sample) *float64 { return &s.GZ },
	} {
		for i := range win {
			vals[i] = *axis(&win[i].s)
		}
		*axis(&m) = middle(vals)
	}
	return m
}

// restart forgets the window, so the next reading is taken only after a fresh
// period of stillness — the phone has to be moved to the next position first.
func (d *Device) restart() {
	d.win = d.win[:0]
	d.moved = false
	d.stable = false
	d.Progress = 0
}

// notUpright says what is wrong with how the phone is held — once somebody has
// picked it up. Until then it lies where the previous step left it, on the
// table, and there is nothing to complain about.
func (d *Device) notUpright() {
	if d.moved {
		d.Err = ErrNotUpright.Error()
	}
}

// inPlace reports whether the phone is held the way the current step waits
// for. Only then does the progress bar fill: a full bar and nothing happening
// looks like a fault, when all the program wants is the phone turned over.
func (d *Device) inPlace(m Sample) bool {
	turned := math.Abs(d.yaw) >= minTurn && math.Abs(d.yaw) <= maxTurn
	switch d.Step {
	case StepFlatUp, StepCheckFlatUp:
		return math.Hypot(m.AX, m.AY) <= maxFlatTilt
	case StepFlatDown, StepCheckFlatDown:
		return (m.AZ > 0) != (d.hold.AZ > 0)
	case StepMountUp, StepCheckMountUp:
		return d.Cal.stands(m) == 1
	case StepMountDown, StepCheckMountDown:
		return d.Cal.stands(m) == -1
	case StepRunout2:
		return d.moved
	case StepTour:
		return (d.tourTime.IsZero() || d.moved) && d.Cal.stands(m) == 1
	case StepCasterOut:
		return turned
	case StepCasterIn:
		return turned && math.Copysign(1, d.yaw) != d.outSign
	case StepCasterBack:
		return math.Abs(d.yaw) < backNear
	}
	return true
}

func (d *Device) onStill(m Sample) (calChanged bool) {
	switch d.Step {
	case StepFlatUp:
		if math.Hypot(m.AX, m.AY) > maxFlatTilt {
			d.Err = ErrNotFlat.Error()
			return false
		}
		d.hold, d.Err = m, ""
		d.Step = StepFlatDown
		d.restart()

	case StepFlatDown:
		// Still screen up: the person has not turned it over yet.
		if (m.AZ > 0) == (d.hold.AZ > 0) {
			return false
		}
		sign, bias, gain, err := SolveFlat(d.hold, m)
		if err != nil {
			d.Err = err.Error()
			d.Step = StepFlatUp
			d.restart()
			return false
		}
		d.Cal.Sign, d.Cal.BiasZ, d.Cal.GainZ, d.Cal.Flat, d.Err = sign, bias, gain, true, ""
		d.Cal.At = d.LastSeen
		d.Step = StepMountUp
		if d.Cal.Mounted {
			d.Step = StepLive
		}
		d.restart()
		return true

	case StepMountUp:
		if d.Cal.stands(m) != 1 {
			d.notUpright()
			return false
		}
		d.hold, d.Err = m, ""
		d.Step = StepMountDown
		d.restart()

	case StepMountDown:
		if d.Cal.stands(m) != -1 {
			return false // not turned over yet
		}
		cal, _, err := d.Cal.SolveMount(d.hold, m)
		if err != nil {
			d.Err = err.Error()
			d.Step = StepMountUp
			d.restart()
			return false
		}
		d.Cal, d.Err = cal, ""
		d.Cal.At = d.LastSeen
		d.Step = StepLive
		d.restart()
		return true

	case StepRunout1:
		c, ok := d.Cal.Camber(m)
		if !ok {
			d.Err = ErrNotUpright.Error()
			return false
		}
		d.holdC, d.Err = c, ""
		d.Step = StepRunout2
		d.restart()

	case StepRunout2:
		// The car must have been rolled and the phone put back: require that
		// it moved in between, or a phone left on the rim would "measure" zero
		// runout.
		if !d.moved {
			return false
		}
		c, ok := d.Cal.Camber(m)
		if !ok {
			d.Err = ErrNotUpright.Error()
			return false
		}
		d.runout, d.hasRunout = (d.holdC-c)/2, true
		d.Err = ""
		if math.Abs(d.runout) > maxRunoutDeg {
			d.Err = i18n.F("биение диска %.1f° — диск погнут или на нём грязь; замеры этого колеса ненадёжны", math.Abs(d.runout))
		}
		d.Step = StepLive
		d.restart()

	case StepTour:
		// The phone has to have been taken off the previous wheel, and there
		// has to have been time to carry it to this one: a phone at rest on a
		// box by the way is still too.
		if !d.tourTime.IsZero() && (!d.moved || d.LastSeen.Sub(d.tourTime) < tourMinWalk) {
			return false
		}
		c, _ := d.Cal.Camber(m)
		if d.Cal.stands(m) != 1 || math.Abs(c) > tourMaxCamber {
			d.Err = ErrNotUpright.Error()
			return false
		}
		d.Err = ""
		d.tourRead(c)

	case StepCasterZero:
		c, ok := d.Cal.Camber(m)
		if !ok {
			d.Err = ErrNotUpright.Error()
			return false
		}
		if d.turning() {
			return false
		}
		d.c0, d.yaw, d.Err = c, 0, ""
		d.gbias, d.hasBias = [3]float64{m.GX, m.GY, m.GZ}, true
		d.Step = StepCasterOut
		d.restart()

	case StepCasterOut:
		if math.Abs(d.yaw) < minTurn || math.Abs(d.yaw) > maxTurn {
			return false
		}
		c, ok := d.Cal.Camber(m)
		if !ok {
			return false
		}
		d.cOut, d.tOut, d.outSign = c, math.Abs(d.yaw), math.Copysign(1, d.yaw)
		d.Step = StepCasterIn
		d.restart()

	case StepCasterIn:
		if math.Copysign(1, d.yaw) == d.outSign || math.Abs(d.yaw) < minTurn || math.Abs(d.yaw) > maxTurn {
			return false
		}
		c, ok := d.Cal.Camber(m)
		if !ok {
			return false
		}
		sol, err := measure.SweepReading{
			CamberOut: align.Deg(d.cOut), CamberIn: align.Deg(c),
			CamberStraight: align.Deg(d.c0), HasStraight: true,
			SweepOut: align.Deg(d.tOut), SweepIn: align.Deg(math.Abs(d.yaw)),
		}.Solve(d.Wheel)
		if err != nil {
			d.Err = i18n.F("не удалось посчитать кастер: %s", err.Error())
			d.Step = StepLive
			d.restart()
			return false
		}
		cs := sol.Caster.Deg()
		d.Caster = &cs
		// A caster well below zero almost always means the wheel was steered
		// the wrong way first: out and in swapped give the same number with
		// the other sign. Rare cars really have it, so it is a remark, not a
		// refusal.
		if cs < -0.5 {
			if d.left() {
				d.Warn = i18n.T("Кастер получился отрицательным. Чаще всего это значит, что руль сначала повернули не в ту сторону. Повторите замер: для левого колеса сначала руль ВЛЕВО, потом ВПРАВО.")
			} else {
				d.Warn = i18n.T("Кастер получился отрицательным. Чаще всего это значит, что руль сначала повернули не в ту сторону. Повторите замер: для правого колеса сначала руль ВПРАВО, потом ВЛЕВО.")
			}
			sol.Warnings = append(sol.Warnings, d.Warn)
		}
		if sol.SAI != nil {
			v := sol.SAI.Deg()
			d.SAI = &v
		}
		d.sweepDone = &sol
		d.Step = StepCasterBack
		d.restart()

	case StepCasterBack:
		if math.Abs(d.yaw) < backNear {
			d.Step = StepLive
			d.restart()
		}

	// The check repeats the calibration positions but keeps the
	// calibration: it measures how far the stored one is from what the
	// phone shows now.
	case StepCheckFlatUp:
		if math.Hypot(m.AX, m.AY) > maxFlatTilt {
			d.Err = ErrNotFlat.Error()
			return false
		}
		d.hold, d.Err = m, ""
		d.Step = StepCheckFlatDown
		d.restart()

	case StepCheckFlatDown:
		if (m.AZ > 0) == (d.hold.AZ > 0) {
			return false // not turned over yet
		}
		sign, bias, _, err := SolveFlat(d.hold, m)
		if err != nil {
			d.Err = err.Error()
			d.Step = StepCheckFlatUp
			d.restart()
			return false
		}
		zero := deg(math.Asin(math.Max(-1, math.Min(1, (bias-d.Cal.BiasZ)/G))))
		if sign != d.Cal.Sign {
			zero = 90 // the phone reports gravity the other way round now: recalibrate
		}
		d.check.Zero, d.check.HasZero = zero, true
		d.Err = ""
		d.Step = StepCheckMountUp
		d.restart()

	case StepCheckMountUp:
		if d.Cal.stands(m) != 1 {
			d.notUpright()
			return false
		}
		c, _ := d.Cal.Camber(m)
		d.checkC, d.Err = c, ""
		d.Step = StepCheckMountDown
		d.restart()

	case StepCheckMountDown:
		if d.Cal.stands(m) != -1 {
			return false // not turned over yet
		}
		c, _ := d.Cal.Camber(m)
		d.check.Mount, d.check.HasMount = (d.checkC-c)/2, true
		d.Err = ""
		d.Step = StepLive
		d.restart()
	}
	return calChanged
}

// left reports a phone on a left wheel; a phone with no wheel yet counts as
// left, which only ever matters for the wording of a prompt.
func (d *Device) left() bool { return !d.HasWheel || d.Wheel.SideSign() > 0 }

func (d *Device) setPrompt() {
	switch d.Step {
	case StepFlatUp:
		d.Prompt = i18n.T("Калибровка телефона, шаг 1 из 2. Положите телефон на ровный стол ЭКРАНОМ ВВЕРХ и не трогайте.")
	case StepFlatDown:
		d.Prompt = i18n.T("Шаг 2 из 2. Переверните телефон ЭКРАНОМ ВНИЗ на то же место и не трогайте.")
	case StepMountUp:
		d.Prompt = i18n.T("Калибровка крепления, шаг 1 из 2. Прижмите телефон к планке на ободе экраном наружу, вертикально, и держите неподвижно.")
	case StepMountDown:
		d.Prompt = i18n.T("Шаг 2 из 2. Переверните телефон вверх ногами и прижмите к тому же месту планки.")
	case StepRunout1:
		d.Prompt = i18n.T("Биение диска, шаг 1 из 2. Отметьте мелом место на шине сверху. Прижмите телефон к планке и держите.")
	case StepRunout2:
		d.Prompt = i18n.T("Шаг 2 из 2. Прокатите машину на пол-оборота колеса (метка внизу), приложите планку и телефон к тому же месту обода.")
	case StepCasterZero:
		d.Prompt = i18n.T("Кастер. Колёса прямо на поворотных кругах, педаль тормоза зафиксирована упором (колесо не должно проворачиваться), телефон на планке. Не трогайте руль — измеряю.")
	// «Наружу» и «внутрь» понятны не каждому, а руль влево и вправо —
	// каждому: наружу левое колесо поворачивает руль влево, правое — вправо.
	case StepCasterOut:
		if d.left() {
			d.Prompt = i18n.F("Поверните руль ВЛЕВО: колесо должно повернуться наружу, от машины, примерно на 20°. Остановитесь. Сейчас: %.1f°", math.Abs(d.yaw))
		} else {
			d.Prompt = i18n.F("Поверните руль ВПРАВО: колесо должно повернуться наружу, от машины, примерно на 20°. Остановитесь. Сейчас: %.1f°", math.Abs(d.yaw))
		}
	case StepCasterIn:
		if d.left() {
			d.Prompt = i18n.F("Теперь поверните руль ВПРАВО: колесо должно повернуться внутрь, к машине, примерно на 20°. Остановитесь. Сейчас: %.1f°", d.yaw*-d.outSign)
		} else {
			d.Prompt = i18n.F("Теперь поверните руль ВЛЕВО: колесо должно повернуться внутрь, к машине, примерно на 20°. Остановитесь. Сейчас: %.1f°", d.yaw*-d.outSign)
		}
	case StepCasterBack:
		d.Prompt = i18n.T("Кастер измерен. Верните колёса прямо.")
	case StepTour:
		d.Prompt = i18n.F("%s: прижмите телефон к планке на ободе, вертикально, экраном наружу, и не двигайте — запишу сам.", d.Wheel.Label())
	case StepCheckFlatUp:
		d.Prompt = i18n.T("Проверка, шаг 1 из 4. Положите телефон на ровный стол ЭКРАНОМ ВВЕРХ и не трогайте.")
	case StepCheckFlatDown:
		d.Prompt = i18n.T("Шаг 2 из 4. Переверните телефон ЭКРАНОМ ВНИЗ на то же место и не трогайте.")
	case StepCheckMountUp:
		d.Prompt = i18n.T("Шаг 3 из 4. Прижмите телефон к планке на ободе экраном наружу, вертикально, как при замере.")
	case StepCheckMountDown:
		d.Prompt = i18n.T("Шаг 4 из 4. Переверните телефон вверх ногами и прижмите к тому же месту планки.")
	default:
		switch {
		case !d.HasWheel:
			d.Prompt = i18n.T("Выберите колесо, на котором стоит телефон.")
		case !d.Cal.Flat:
			d.Prompt = i18n.T("Нужна калибровка телефона (один раз, около минуты): на телефоне — «Подготовка телефона», шаг 1.")
		case !d.Cal.Mounted:
			d.Prompt = i18n.T("Нужна калибровка крепления (один раз для телефона и планки): на телефоне — «Подготовка телефона», шаг 2.")
		case d.kept && d.tourEnd && d.tourLap == 1:
			d.Prompt = i18n.T("Развал записан на всех колёсах. Чтобы убрать биение дисков, прокатите машину на пол-оборота колеса и пройдите второй круг.")
		case d.kept && d.tourEnd && d.tourSolo:
			d.Prompt = i18n.T("Готово: развал записан на всех колёсах.")
		case d.kept && d.tourEnd:
			d.Prompt = i18n.T("Готово: развал записан на всех колёсах, биение дисков убрано.")
		case d.kept:
			d.Prompt = i18n.T("Записано. Телефон можно снять и перенести на другое колесо.")
		case !d.camberOK:
			d.Prompt = i18n.T("Держите телефон вертикально, экраном наружу, прижатым к планке.")
		case !d.stable:
			d.Prompt = i18n.T("Показания меняются…")
		default:
			d.Prompt = i18n.T("Показания стабильны.")
		}
	}
}
