package specs_test

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/specs"
)

func fourWheels(rimIn float64) map[align.Position]align.RawWheel {
	raw := map[align.Position]align.RawWheel{}
	for _, p := range align.AllPositions {
		raw[p] = align.RawWheel{Camber: align.Deg(-0.5), ToeGeometric: align.Deg(0.1), RimDiameterMM: align.Inches(rimIn)}
	}
	return raw
}

func paramOf(r specs.Report, key string) *specs.ParamReport {
	for i := range r.Params {
		if r.Params[i].Key == key {
			return &r.Params[i]
		}
	}
	return nil
}

// "To spec, equal left and right" alone does not say what is to be to spec.
func TestConditionsNameThePressure(t *testing.T) {
	for want, c := range map[string]specs.Conditions{
		"полный бак; давление в шинах по норме, одинаково слева и справа": {Load: "полный бак", TyrePressure: "по норме, одинаково слева и справа"},
		"полный бак": {Load: "полный бак"},
		"":           {},
	} {
		if got := specs.DescribeConditions(c); got != want {
			t.Errorf("%+v is described as %q, want %q", c, got, want)
		}
	}
}

// A report with nothing to compare against must not say that everything is in
// tolerance: no tolerance was looked at.
func TestReportWithoutTolerancesIsNotGood(t *testing.T) {
	res := align.Assemble(fourWheels(15), align.Geometry{}, "test")
	if got := specs.Compare(res, nil).OverallStatus; got != align.StatusNoSpec {
		t.Errorf("without a spec the verdict is %q, want %q", got, align.StatusNoSpec)
	}
	empty := &specs.Spec{ID: "x", Make: "x", Model: "x"}
	if got := specs.Compare(res, empty).OverallStatus; got != align.StatusNoSpec {
		t.Errorf("with a spec that has no figures the verdict is %q, want %q", got, align.StatusNoSpec)
	}
	graded := &specs.Spec{ID: "x", Make: "x", Model: "x", Front: specs.AxleSpec{Camber: rng(-1, 0)}}
	if got := specs.Compare(res, graded).OverallStatus; got != align.StatusGood {
		t.Errorf("with one tolerance met the verdict is %q, want %q", got, align.StatusGood)
	}
}

// Caster measured on the right wheel alone belongs in the report as much as
// caster measured on the left one.
func TestRightOnlyCasterIsReported(t *testing.T) {
	raw := fourWheels(15)
	fr := raw[align.FR]
	c, s := align.Deg(3), align.Deg(12)
	fr.Caster, fr.SAI = &c, &s
	raw[align.FR] = fr
	r := specs.Compare(align.Assemble(raw, align.Geometry{}, "test"), nil)
	for _, k := range []string{"caster_FR", "sai_FR"} {
		if paramOf(r, k) == nil {
			t.Errorf("%s measured but missing from the report", k)
		}
	}
	if paramOf(r, "caster_FL") != nil {
		t.Error("caster_FL was not measured but is in the report")
	}
}

// The report's millimetres are for the rim fitted to this car, as its header
// says and as the adjustment screen shows — not for the rim in the manual.
func TestToeMillimetresAreForThisRim(t *testing.T) {
	raw := fourWheels(16)
	fl := raw[align.FL]
	fl.ToeGeometric = 0 // a wheel at exactly zero must not lose the rim size
	raw[align.FL] = fl
	res := align.Assemble(raw, align.Geometry{}, "test")
	sp := &specs.Spec{ID: "x", Make: "x", Model: "x", RimDiameterIn: 13, FrontTotalToeMM: &specs.MMRange{Min: 1, Max: 3}}
	sp.Resolve()
	r := specs.Compare(res, sp)
	p := paramOf(r, "front_total_toe")
	if p == nil || p.MeasuredMM == nil {
		t.Fatal("no front total toe in millimetres")
	}
	if want := align.Deg(0.1).ToeMM(align.Inches(16)); math.Abs(*p.MeasuredMM-want) > 0.005 {
		t.Errorf("front total toe = %.3f mm, want %.3f mm on a 16\" rim", *p.MeasuredMM, want)
	}
	// The tolerance next to it has to be in the same millimetres.
	if p.SpecMM == nil || p.Spec == nil {
		t.Fatal("no tolerance")
	}
	if want := p.Spec.Max.ToeMM(align.Inches(16)); math.Abs(p.SpecMM.Max-want) > 0.005 {
		t.Errorf("tolerance = %.3f mm, want %.3f mm on a 16\" rim", p.SpecMM.Max, want)
	}
}

// One damaged file among the owner's entries must not keep the program from
// starting, nor take the good entries with it.
func TestDamagedOwnFileIsSkipped(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a-broken.json"), []byte(`{"specs": [`), 0o644); err != nil {
		t.Fatal(err)
	}
	own := specs.Spec{ID: "my-car", Make: "Own", Model: "Car", YearFrom: 2000,
		Front:  specs.AxleSpec{Camber: rng(-1, 0)},
		Source: specs.Source{Kind: specs.SourceUnverified, Reference: "test"}}
	good, err := specs.LoadWithUser(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = good
	first, err := specs.LoadWithUser(dir)
	if err != nil {
		t.Fatalf("a damaged own file stops the program: %v", err)
	}
	if len(first.LoadErrors) == 0 {
		t.Error("the damaged file is not reported")
	}
	if err := first.Save(own); err != nil {
		t.Fatal(err)
	}
	again, err := specs.LoadWithUser(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Get("my-car"); !ok {
		t.Error("the good own entry was lost with the damaged one")
	}
}

// Deleting an own entry that replaced a built-in one brings the built-in back
// at once, not after a restart.
func TestDeletingOwnEntryUncoversBuiltin(t *testing.T) {
	db, err := specs.LoadWithUser(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var built specs.Spec
	for _, s := range db.All() {
		if s.Source.Kind == specs.SourceCatalog {
			built = s
			break
		}
	}
	own := built
	own.GuidanceID = ""
	own.Front.Camber = rng(-1, 0)
	own.Source = specs.Source{Kind: specs.SourceUnverified, Reference: "test"}
	if err := db.Save(own); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(own.ID); err != nil {
		t.Fatal(err)
	}
	back, ok := db.Get(built.ID)
	if !ok {
		t.Fatalf("%s vanished with the own entry that replaced it", built.ID)
	}
	if back.Source.Kind != built.Source.Kind || db.IsLocal(built.ID) {
		t.Errorf("after deleting the own entry %s is still not the built-in one", built.ID)
	}
}

// TestDeletingKeepsTheRestOfTheFile: a file from a friend holds several cars.
// Taking one out leaves the others and whatever else is written there; a file
// that has been spoiled by hand since the start is reported and left alone.
func TestDeletingKeepsTheRestOfTheFile(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "friend.json")
	car := func(id string) string {
		return `{"id": "` + id + `", "make": "Ока", "model": "` + id + `", "year_from": 1988, "source": {"kind": "community", "reference": "тетрадь"}, "front": {}}`
	}
	body := `{"about": "из гаража", "specs": [` + car("own-a") + `, ` + car("own-b") + `]}`
	if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := specs.LoadWithUser(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(db.LoadErrors) > 0 {
		t.Fatalf("the test file was refused: %v", db.LoadErrors)
	}
	if err := db.Delete("own-a"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); strings.Contains(s, "own-a") || !strings.Contains(s, "own-b") || !strings.Contains(s, "из гаража") {
		t.Errorf("after taking one car out the file reads:\n%s", s)
	}

	// Spoiled by hand while the program was running.
	spoiled := strings.TrimSuffix(strings.TrimSpace(string(b)), "}")
	if err := os.WriteFile(name, []byte(spoiled), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete("own-b"); err == nil {
		t.Error("deleting from a file that cannot be read reported success")
	}
	if b, err := os.ReadFile(name); err != nil || string(b) != spoiled {
		t.Errorf("the spoiled file was changed: %v", err)
	}
	if _, ok := db.Get("own-b"); !ok {
		t.Error("the entry is gone from the program though it is still in the file")
	}
}
