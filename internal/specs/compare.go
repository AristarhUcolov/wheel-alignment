package specs

import (
	"math"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
)

// ParamReport is one measured value judged against its specification.
type ParamReport struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Axle  string `json:"axle"` // "front" | "rear" | "vehicle"

	Measured   align.Angle `json:"measured"`
	MeasuredMM *float64    `json:"measured_mm,omitempty"`

	Spec   *align.Range `json:"spec,omitempty"`
	SpecMM *MMRange     `json:"spec_mm,omitempty"`

	Status    align.Status `json:"status"`
	Deviation align.Angle  `json:"deviation"` // 0 when in spec

	Adjustable bool   `json:"adjustable"`
	Method     string `json:"method,omitempty"`
	Advice     string `json:"advice,omitempty"`
}

// Report is a complete comparison of a measurement against a specification.
type Report struct {
	SpecID    string `json:"spec_id,omitempty"`
	SpecTitle string `json:"spec_title,omitempty"`
	// SourceKind and Disclaimer travel with every report so that no display
	// path can show the numbers without showing how far to trust them.
	SourceKind    string        `json:"source_kind,omitempty"`
	SourceLabel   string        `json:"source_label,omitempty"`
	SourceRef     string        `json:"source_reference,omitempty"`
	Disclaimer    string        `json:"disclaimer,omitempty"`
	HasSpec       bool          `json:"has_spec"`
	ConditionsRU  string        `json:"conditions_ru,omitempty"`
	Params        []ParamReport `json:"params"`
	Steps         []Step        `json:"steps"`
	OverallStatus align.Status  `json:"overall_status"`
	OutOfSpec     int           `json:"out_of_spec"`
}

// Step is one instruction in the adjustment procedure.
type Step struct {
	Order  int    `json:"order"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Why    string `json:"why,omitempty"`
}

// Compare judges a measurement against a specification. Passing a nil spec
// produces a report with the measured values and no verdicts, which is what a
// person with an unlisted car gets — still useful, since cross values, thrust
// angle and included angle diagnose plenty on their own.
func Compare(res align.Result, spec *Spec) Report {
	return compare(res, spec, func(w [2]align.Position, a align.AxleResult) float64 { return rimOf(res, w, a) })
}

// CompareAt is Compare with the millimetres of toe at the given rim: the one
// known to be on the car now, which may have been put right since the
// measurement. 0 stands for a rim nobody has given the size of, and then there
// are no millimetres.
func CompareAt(res align.Result, spec *Spec, rimMM float64) Report {
	return compare(res, spec, func([2]align.Position, align.AxleResult) float64 { return rimMM })
}

func compare(res align.Result, spec *Spec, rimFor func([2]align.Position, align.AxleResult) float64) Report {
	r := Report{HasSpec: spec != nil}
	if spec != nil {
		r.SpecID = spec.ID
		r.SpecTitle = spec.Title()
		r.SourceKind = string(spec.Source.Kind)
		r.SourceLabel = spec.Source.Kind.Label()
		r.SourceRef = spec.Source.Reference
		r.Disclaimer = spec.Disclaimer()
		r.ConditionsRU = DescribeConditions(spec.Conditions)
	}

	// rimMM is given for toe only: it turns the angle into the millimetres of
	// this car's own rim. The tolerance beside it is converted at the same
	// diameter — the manual's millimetres are for the manual's rim, and two
	// numbers in different millimetres cannot be compared by eye.
	add := func(key string, v align.Angle, rimMM float64) {
		ps := Lookup(spec, key)
		p := ParamReport{
			Key: key, Label: ps.Label, Axle: ps.Axle, Measured: v, Spec: ps.Spec,
			Status: align.StatusNoSpec, Adjustable: ps.Adjustable, Method: ps.Method,
		}
		if rimMM > 0 {
			mm := v.ToeMM(rimMM)
			p.MeasuredMM = &mm
			if p.Spec != nil {
				p.SpecMM = &MMRange{Min: p.Spec.Min.ToeMM(rimMM), Max: p.Spec.Max.ToeMM(rimMM)}
			}
		}
		if p.Spec != nil {
			p.Status = p.Spec.Grade(v)
			p.Deviation = p.Spec.Deviation(v)
		}
		if p.Status == align.StatusBad {
			r.OutOfSpec++
			p.Advice = adviceFor(p)
		}
		r.Params = append(r.Params, p)
	}

	// Only what was measured is reported: an angle nobody took is not zero.
	for _, axle := range []struct {
		wheels                         [2]align.Position
		sum                            align.AxleResult
		totalToe, crossCam, crossCastr string
	}{
		{[2]align.Position{align.FL, align.FR}, res.Front, KeyFrontTotalToe, KeyFrontCrossCamber, KeyFrontCrossCaster},
		{[2]align.Position{align.RL, align.RR}, res.Rear, KeyRearTotalToe, KeyRearCrossCamber, ""},
	} {
		each := func(f func(p align.Position, w align.WheelResult)) {
			for _, p := range axle.wheels {
				if w, ok := res.Wheels[p.String()]; ok {
					f(p, w)
				}
			}
		}
		each(func(p align.Position, w align.WheelResult) {
			if !w.NoCamber {
				add(KeyCamber+p.String(), w.Camber, 0)
			}
		})
		if !axle.sum.NoCrossCamber {
			add(axle.crossCam, axle.sum.CrossCamber, 0)
		}
		each(func(p align.Position, w align.WheelResult) {
			if w.Caster != nil {
				add(KeyCaster+p.String(), *w.Caster, 0)
			}
		})
		if axle.sum.CrossCaster != nil && axle.crossCastr != "" {
			add(axle.crossCastr, *axle.sum.CrossCaster, 0)
		}
		each(func(p align.Position, w align.WheelResult) {
			if w.SAI != nil {
				add(KeySAI+p.String(), *w.SAI, 0)
			}
		})
		rim := rimFor(axle.wheels, axle.sum)
		each(func(p align.Position, w align.WheelResult) {
			if !w.NoToe {
				add(KeyToe+p.String(), w.ToeThrust, rim)
			}
		})
		if !axle.sum.NoTotalToe {
			add(axle.totalToe, axle.sum.TotalToe, rim)
		}
	}
	if !res.NoThrust {
		add(KeyThrustAngle, res.ThrustAngle, 0)
	}

	// "In tolerance" needs a tolerance: with nothing to compare against there
	// is no verdict, however good the figures look.
	r.OverallStatus = align.StatusNoSpec
	for _, p := range r.Params {
		switch p.Status {
		case align.StatusBad:
			r.OverallStatus = align.StatusBad
		case align.StatusMarginal:
			if r.OverallStatus != align.StatusBad {
				r.OverallStatus = align.StatusMarginal
			}
		case align.StatusGood:
			if r.OverallStatus == align.StatusNoSpec {
				r.OverallStatus = align.StatusGood
			}
		}
	}
	r.Steps = buildProcedure(r, spec)
	return r
}

// buildProcedure orders the work. The order is not arbitrary and it is the part
// most home attempts get wrong: caster and camber both move toe when they
// change, so toe must be set last, and the rear axle defines the thrust line
// that front toe is referenced to, so the rear must be right before the front
// is touched at all.
func buildProcedure(r Report, spec *Spec) []Step {
	bad := map[string]ParamReport{}
	for _, p := range r.Params {
		if p.Status == align.StatusBad {
			bad[p.Key] = p
		}
	}
	if r.OverallStatus == align.StatusNoSpec {
		return []Step{{Order: 1, Title: i18n.T("Сравнивать не с чем"),
			Detail: i18n.T("Допусков для измеренных углов нет, поэтому программа не говорит, в норме ли они. " +
				"Выберите автомобиль или ориентир по классу на шаге «Автомобиль» либо внесите допуски из руководства.")}}
	}
	if len(bad) == 0 {
		return []Step{{Order: 1, Title: i18n.T("Регулировка не требуется"),
			Detail: i18n.T("Все измеренные углы в пределах допуска. Если автомобиль всё равно уводит — " +
				"проверьте давление в шинах, износ шин слева/справа, люфты в подвеске и рулевом, " +
				"а также тормозные механизмы.")}}
	}

	var steps []Step
	n := 0
	step := func(title, detail, why string) {
		n++
		steps = append(steps, Step{Order: n, Title: title, Detail: detail, Why: why})
	}

	step(i18n.T("Подготовка"),
		i18n.T("Проверьте и выровняйте давление в шинах, устраните люфты в шаровых опорах, рулевых наконечниках, "+
			"сайлентблоках и ступичных подшипниках. Загрузите автомобиль так, как требует спецификация. "+
			"Прокатите машину 3–5 метров вперёд и дайте подвеске сесть."),
		i18n.T("Изношенная подвеска даёт разные углы в статике и в движении — регулировать её бесполезно, "+
			"результат «уедет» на первой же кочке."))

	if hasAny(bad, "camber_RL", "camber_RR", "toe_RL", "toe_RR", "rear_total_toe", "thrust_angle") {
		step(i18n.T("Задняя ось: сначала развал, затем схождение"),
			i18n.T("Приведите в допуск развал задних колёс, затем схождение каждого колеса по отдельности. "+
				"Добивайтесь того, чтобы угол тяги был близок к нулю."),
			i18n.T("Угол тяги задаётся задней осью. Пока он не нулевой, переднее схождение приходится «кривить» "+
				"под него, и руль не встанет ровно."))
	}
	if hasAny(bad, "caster_FL", "caster_FR", "front_cross_caster") {
		step(i18n.T("Передняя ось: кастер"),
			i18n.T("Отрегулируйте продольный наклон оси поворота. Разница между левым и правым бортом важнее, "+
				"чем абсолютное значение: именно она заставляет машину тянуть в сторону."),
			i18n.T("Изменение кастера меняет и развал, и схождение, поэтому он идёт первым."))
	}
	if hasAny(bad, "camber_FL", "camber_FR", "front_cross_camber") {
		step(i18n.T("Передняя ось: развал"),
			i18n.T("Выставьте развал передних колёс, добиваясь минимальной разницы между бортами."),
			i18n.T("Развал меняет схождение, поэтому схождение регулируется после него, а не до."))
	}
	if hasAny(bad, "toe_FL", "toe_FR", "front_total_toe") {
		step(i18n.T("Передняя ось: схождение — в последнюю очередь"),
			i18n.T("Зафиксируйте руль строго в положении «прямо» (по спицам и по метке), затем выставьте схождение "+
				"КАЖДОГО колеса по отдельности, а не только суммарное. Обе тяги крутите на одинаковую величину "+
				"в противоположные стороны, чтобы руль остался ровным."),
			i18n.T("Суммарное схождение можно получить бесконечным числом способов, и только один из них оставляет "+
				"руль ровным. Именно поэтому «сделали схождение, а руль кривой» — самая частая жалоба."))
	}
	step(i18n.T("Проверка"),
		i18n.T("Прокатите автомобиль вперёд-назад, дайте подвеске сесть и перемерьте всё заново. "+
			"Затяните контргайки рулевых тяг и повторите замер: затяжка часто сдвигает схождение."),
		i18n.T("Регулировка без контрольного замера — это не регулировка, а надежда."))

	// Stability control and driver assistance take "straight ahead" from the
	// steering angle and the thrust line, and both have just changed. The
	// makers' own procedures ask for a reset or a calibration on such cars.
	if (spec == nil || spec.YearTo == 0 || spec.YearTo >= 2000) &&
		hasAny(bad, "toe_FL", "toe_FR", "front_total_toe", "toe_RL", "toe_RR", "rear_total_toe", "thrust_angle") {
		step(i18n.T("Электроника"),
			i18n.T("Если на машине есть ESP (стабилизация), после регулировки схождения обычно нужно обнулить датчик угла "+
				"поворота руля; если есть камера или радар помощи водителю — проверьте по руководству, не требует ли завод "+
				"их калибровки после сход-развала."),
			i18n.T("Эти системы считают «прямо» от руля и линии тяги, а они только что изменились. "+
				"Признак — горит лампа ESP или машина подруливает сама."))
	}

	if spec == nil || !spec.Verified() {
		step(i18n.T("Перед выездом"),
			i18n.T("Сверьте полученные значения с руководством по ремонту вашего автомобиля. "+
				"Данные в программе для этой модели не подтверждены заводским документом."),
			"")
	}
	return steps
}

func hasAny(m map[string]ParamReport, keys ...string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

func adviceFor(p ParamReport) string {
	if p.Spec == nil {
		return ""
	}
	dev := p.Deviation
	dir := i18n.T("уменьшить")
	if dev < 0 {
		dir = i18n.T("увеличить")
	}
	s := i18n.F("Нужно %s на %s (до диапазона %s … %s).",
		dir, dev.FormatMagnitude(),
		p.Spec.Min.FormatDegMin(), p.Spec.Max.FormatDegMin())
	switch {
	case p.Method != "":
		s += " " + i18n.F("Регулировка: %s", p.Method)
	case !p.Adjustable:
		s += " " + i18n.T("Штатной регулировки этого угла нет — потребуется ремонт, замена деформированной детали "+
			"или установка регулировочного комплекта.")
	}
	return s
}

// DescribeConditions renders the measurement conditions as one line of text.
func DescribeConditions(c Conditions) string {
	var parts []string
	if c.TyrePressure != "" {
		// "To spec, equal left and right" by itself does not say what.
		c.TyrePressure = i18n.F("давление в шинах %s", c.TyrePressure)
	}
	for _, v := range []string{c.Load, c.TyrePressure, c.FuelState, c.RideHeightNote, c.SettleProcedure, c.AdditionalChecks} {
		if v != "" {
			parts = append(parts, v)
		}
	}
	if c.RideHeightMM > 0 {
		parts = append(parts, i18n.F("контрольная высота кузова %.0f мм", c.RideHeightMM))
	}
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += "; "
		}
		out += p
	}
	return out
}

func axleOf(s *Spec, front bool) *AxleSpec {
	if s == nil {
		return nil
	}
	if front {
		return &s.Front
	}
	return &s.Rear
}

func rangeOf(a *AxleSpec, f func(*AxleSpec) *align.Range) *align.Range {
	if a == nil {
		return nil
	}
	return f(a)
}

func adjOf(a *AxleSpec, f func(*AxleSpec) bool) bool {
	if a == nil {
		return false
	}
	return f(a)
}

func methodOf(a *AxleSpec, f func(*AxleSpec) string) string {
	if a == nil {
		return ""
	}
	return f(a)
}

func crossRange(a *AxleSpec, camber bool) *align.Range {
	if a == nil {
		return nil
	}
	var lim *align.Angle
	if camber {
		lim = a.MaxCrossCamber
	} else {
		lim = a.MaxCrossCaster
	}
	if lim == nil {
		return nil
	}
	r := align.RangeMinMax(-*lim, *lim)
	return &r
}

func toeMMOf(s *Spec, front bool) *MMRange {
	if front {
		return s.FrontTotalToeMM
	}
	return s.RearTotalToeMM
}

// rimOf is the rim an axle's millimetres are for: the one the wheels were
// measured with, or 0 when it is not known. A measurement kept by an earlier
// version does not carry it, and neither does a toe taken across the axle, but
// their own millimetres tell it.
func rimOf(res align.Result, wheels [2]align.Position, axle align.AxleResult) float64 {
	for _, p := range wheels {
		w, ok := res.Wheels[p.String()]
		if !ok {
			continue
		}
		if w.RimDiameterMM > 0 {
			return w.RimDiameterMM
		}
		if w.ToeThrust != 0 && w.ToeMM != 0 {
			return w.ToeMM / math.Tan(w.ToeThrust.Rad())
		}
	}
	if axle.TotalToe != 0 && axle.TotalToeMM != 0 {
		return axle.TotalToeMM / math.Tan(axle.TotalToe.Rad())
	}
	return 0
}
