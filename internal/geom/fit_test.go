package geom_test

import (
	"math"
	"testing"

	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
)

// TestAxisAngleRoundTrip covers the matrix logarithm, including the θ ≈ π case
// where the antisymmetric part vanishes and the axis has to come from the
// symmetric part instead.
func TestAxisAngleRoundTrip(t *testing.T) {
	axes := []geom.Vec3{
		{X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0},
		{X: 1, Y: 2, Z: -3}, {X: -0.3, Y: 0.9, Z: 0.1},
	}
	angles := []float64{0.001, 0.5, 1.5, 3.0, math.Pi - 1e-8, math.Pi}

	for _, ax := range axes {
		u := ax.Unit()
		for _, ang := range angles {
			r := geom.Rodrigues(u, ang)
			gotAx, gotAng := geom.AxisAngle(r)

			if d := math.Abs(gotAng - ang); d > 1e-7 {
				t.Errorf("axis %v angle %.9f: recovered angle %.9f", u, ang, gotAng)
			}
			// At exactly π the axis sign is genuinely ambiguous, so compare the
			// rotations rather than the axes.
			back := geom.Rodrigues(gotAx, gotAng)
			for i := 0; i < 3; i++ {
				for j := 0; j < 3; j++ {
					if math.Abs(back[i][j]-r[i][j]) > 1e-7 {
						t.Fatalf("axis %v angle %.6f: round trip differs at [%d][%d]", u, ang, i, j)
					}
				}
			}
		}
	}
}

// TestOrthonormalize pulls a perturbed matrix back onto SO(3). Pose solves and
// averaged rotations drift off the manifold just enough to poison angle
// extraction, and this is what catches them.
func TestOrthonormalize(t *testing.T) {
	r := geom.RotZ(0.7).Mul(geom.RotX(-0.4))
	dirty := r
	dirty[0][1] += 0.02
	dirty[2][0] -= 0.015
	dirty[1][1] += 0.01

	clean := geom.Orthonormalize(dirty)
	if d := math.Abs(clean.Det() - 1); d > 1e-12 {
		t.Errorf("determinant %.15f, want 1", clean.Det())
	}
	should := clean.T().Mul(clean)
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			want := 0.0
			if i == j {
				want = 1
			}
			if math.Abs(should[i][j]-want) > 1e-12 {
				t.Fatalf("RᵀR is not identity at [%d][%d]: %.15f", i, j, should[i][j])
			}
		}
	}
	// A reflection must be repaired into a rotation, not passed through.
	flipped := geom.Mat3{{1, 0, 0}, {0, 1, 0}, {0, 0, -1}}
	if geom.Orthonormalize(flipped).Det() < 0 {
		t.Error("Orthonormalize returned a reflection")
	}
}

// TestFitPlane recovers a known plane from noisy samples and reports honest
// diagnostics for a point cloud that has no plane at all.
func TestFitPlane(t *testing.T) {
	n := geom.V(0.2, -0.3, 1).Unit()
	origin := geom.V(10, -5, 3)
	e1 := n.Any()
	e2 := n.Cross(e1).Unit()

	var pts []geom.Vec3
	for i := 0; i < 12; i++ {
		a := float64(i) * 0.7
		pts = append(pts, origin.
			Add(e1.Scale(math.Cos(a)*100)).
			Add(e2.Scale(math.Sin(a)*80)))
	}
	fit, err := geom.FitPlane(pts)
	if err != nil {
		t.Fatal(err)
	}
	if ang := geom.Deg(fit.Normal.AngleTo(n)); ang > 1e-9 && math.Abs(ang-180) > 1e-9 {
		t.Errorf("plane normal off by %.9f°", ang)
	}
	if fit.RMS > 1e-9 {
		t.Errorf("rms %.9f on exactly planar input", fit.RMS)
	}
	if fit.Flatness > 1e-6 {
		t.Errorf("flatness %.9f on exactly planar input", fit.Flatness)
	}

	if _, err := geom.FitPlane([]geom.Vec3{{}, {X: 1}}); err == nil {
		t.Error("two points do not determine a plane")
	}
}

// TestFitRotationAxis is the runout-compensation primitive: given poses of a
// body pinned to a fixed axis, recover that axis as a line in space.
//
// The body frame here is deliberately NOT aligned with the world frame, and
// the body's origin is deliberately nowhere near the axis — exactly the
// situation of a checkerboard clamped to a wheel rim at whatever angle the
// clamp happened to sit. An earlier version of both this test and the fit
// assumed the two frames coincided; the fit's direction came out perfect and
// its position came out hundreds of millimetres wrong, and the test agreed with
// it because it had been built on the same assumption. Constructing the poses
// from the physical statement instead — "this body point stays at this world
// point" — is what makes the test independent of the code.
func TestFitRotationAxis(t *testing.T) {
	dir := geom.V(-0.08, 0.05, 1).Unit() // a steering axis: some caster and SAI
	pivot := geom.V(120, -340, 55)       // the fixed point, in world coordinates

	// The body's own frame is rotated arbitrarily, and the fixed point sits at
	// an arbitrary place within it.
	bodyFrame := geom.RotZ(0.9).Mul(geom.RotX(-1.2)).Mul(geom.RotY(0.4))
	fixedInBody := geom.V(-37, 210, 64)

	var poses []geom.Pose
	for _, ang := range []float64{-0.35, -0.18, 0, 0.2, 0.4} {
		r := geom.Rodrigues(dir, ang).Mul(bodyFrame)
		// Whatever the rotation, the body point `fixedInBody` must land on the
		// world point `pivot`.
		poses = append(poses, geom.Pose{R: r, T: pivot.Sub(r.MulVec(fixedInBody))})
	}

	fit, err := geom.FitRotationAxis(poses)
	if err != nil {
		t.Fatal(err)
	}
	if ang := geom.Deg(fit.Direction.AngleTo(dir)); ang > 1e-6 {
		t.Errorf("axis direction off by %.9f°", ang)
	}
	// Only the line is determined, so compare lines: the offset from the true
	// pivot must lie along the axis.
	for name, p := range map[string]geom.Vec3{"Point": fit.Point, "Center": fit.Center} {
		off := p.Sub(pivot)
		perp := off.Sub(dir.Scale(off.Dot(dir)))
		if perp.Len() > 1e-6 {
			t.Errorf("%s misses the true axis by %.9f mm", name, perp.Len())
		}
	}
	// What is NOT recoverable is where along the axis the point sits: every
	// point on the line is equally stationary, so the fit is free to return any
	// of them. Asserting that Center equals the pivot we happened to build the
	// test from would be asserting something the physics does not determine.
	slide := fit.Center.Sub(pivot).Dot(dir)
	t.Logf("восстановленная точка смещена вдоль оси на %.1f мм — это ожидаемо и ненаблюдаемо", slide)

	if fit.Residual > 1e-6 {
		t.Errorf("residual %.9f on exact input", fit.Residual)
	}
	if geom.Deg(fit.Sweep) < 40 {
		t.Errorf("reported sweep %.2f°, expected about 43°", geom.Deg(fit.Sweep))
	}

	// A body that never moved constrains nothing and must be refused rather
	// than answered with noise.
	still := []geom.Pose{geom.IdentityPose(), geom.IdentityPose(), geom.IdentityPose()}
	if _, err := geom.FitRotationAxis(still); err == nil {
		t.Error("a stationary body has no axis of rotation")
	}
}

// TestFitConeAxis is the optical caster measurement in miniature: a direction
// swept about a fixed axis traces a cone, and the cone's axis is recoverable
// from the directions alone — no knowledge of how far it was swept.
func TestFitConeAxis(t *testing.T) {
	axis := geom.V(-0.07, 0.22, 1).Unit()
	spin := geom.V(0.01, 1, -0.02).Unit()

	var dirs []geom.Vec3
	for _, ang := range []float64{-0.35, -0.1, 0.15, 0.38} {
		dirs = append(dirs, geom.Rodrigues(axis, ang).MulVec(spin))
	}
	got, err := geom.FitConeAxis(dirs, geom.V(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	if ang := geom.Deg(got.AngleTo(axis)); ang > 1e-6 {
		t.Errorf("cone axis off by %.9f°", ang)
	}
	if got.Z < 0 {
		t.Error("the hint should have fixed the sign upward")
	}

	// Barely any sweep: the plane through the tips is arbitrary, so refuse.
	tiny := []geom.Vec3{
		geom.Rodrigues(axis, -0.001).MulVec(spin),
		spin,
		geom.Rodrigues(axis, 0.001).MulVec(spin),
	}
	if _, err := geom.FitConeAxis(tiny, geom.V(0, 0, 1)); err == nil {
		t.Error("a 0.1° sweep should be refused, not answered")
	}
}

// TestAveragePoses: errors that point every way cancel out, and a pose averaged
// with itself is that pose — also when it is a turn of nearly half a circle,
// where averaging angles instead of rotations would go wrong.
func TestAveragePoses(t *testing.T) {
	for _, turn := range []float64{0.3, math.Pi - 0.001} {
		truth := geom.Pose{R: geom.Rodrigues(geom.V(1, 2, -3).Unit(), turn), T: geom.V(3600, -20, 5)}
		var ps []geom.Pose
		for _, ax := range []geom.Vec3{geom.V(1, 0, 0), geom.V(0, 1, 0), geom.V(0, 0, 1)} {
			for _, sign := range []float64{-1, 1} {
				ps = append(ps, geom.Pose{
					R: geom.Rodrigues(ax, sign*geom.Rad(0.5)).Mul(truth.R),
					T: truth.T.Add(ax.Scale(sign * 7)),
				})
			}
		}
		for name, got := range map[string]geom.Pose{"six": geom.AveragePoses(ps), "one": geom.AveragePoses([]geom.Pose{truth})} {
			if _, ang := geom.AxisAngle(got.R.Mul(truth.R.T())); geom.Deg(ang) > 1e-4 {
				t.Errorf("turn %.3f, %s: the average is %.5f° off", turn, name, geom.Deg(ang))
			}
			if d := got.T.Sub(truth.T).Len(); d > 1e-9 {
				t.Errorf("turn %.3f, %s: the average is %.6f mm off", turn, name, d)
			}
		}
	}
}
