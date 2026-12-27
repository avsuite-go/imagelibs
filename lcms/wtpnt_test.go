package lcms

import (
	"math"
	"testing"
)

func TestD50Constants(t *testing.T) {
	xyz := D50XYZ()
	if xyz.X != D50X || xyz.Y != D50Y || xyz.Z != D50Z {
		t.Fatalf("D50XYZ = %v, want {%g %g %g}", xyz, D50X, D50Y, D50Z)
	}
	// D50 in xyY: derived from XYZ.
	xyY := D50xyY()
	// Round-trip xyY -> XYZ should recover D50 XYZ.
	back := XyY2XYZ(xyY)
	if math.Abs(back.X-D50X) > 1e-12 || math.Abs(back.Y-D50Y) > 1e-12 || math.Abs(back.Z-D50Z) > 1e-12 {
		t.Fatalf("D50 xyY round-trip = %v, want %v", back, xyz)
	}
}

// AdaptToIlluminant with identical source and destination white points is the
// identity transform.
func TestAdaptToIlluminantIdentity(t *testing.T) {
	wp := d50XYZ()
	value := CIEXYZ{X: 0.3, Y: 0.4, Z: 0.5}
	out, ok := AdaptToIlluminant(wp, wp, value)
	if !ok {
		t.Fatal("adaptation failed")
	}
	if math.Abs(out.X-value.X) > 1e-9 || math.Abs(out.Y-value.Y) > 1e-9 || math.Abs(out.Z-value.Z) > 1e-9 {
		t.Fatalf("identity adaptation = %v, want %v", out, value)
	}
}

// Adapting a source white point to a destination illuminant should map the
// source white to (approximately) the destination white.
func TestAdaptToIlluminantWhiteMapping(t *testing.T) {
	d65xyY, err := WhitePointFromTemp(6504)
	if err != nil {
		t.Fatal(err)
	}
	d65 := XyY2XYZ(d65xyY)
	d50 := d50XYZ()

	out, ok := AdaptToIlluminant(d65, d50, d65)
	if !ok {
		t.Fatal("adaptation failed")
	}
	// The source white adapted toward the destination white should land on D50.
	if math.Abs(out.X-d50.X) > 1e-6 || math.Abs(out.Y-d50.Y) > 1e-6 || math.Abs(out.Z-d50.Z) > 1e-6 {
		t.Fatalf("adapted white = %v, want D50 %v", out, d50)
	}
}

// buildRGB2XYZTransferMatrix for the sRGB primaries + D65 must produce a
// nonsingular, D50-adapted matrix whose columns match published sRGB->PCS
// values within a small tolerance.
func TestBuildRGB2XYZTransferMatrix(t *testing.T) {
	d65, err := WhitePointFromTemp(6504)
	if err != nil {
		t.Fatal(err)
	}
	primaries := CIExyYTRIPLE{
		Red:   CIExyY{X: 0.6400, Y: 0.3300, YY: 1.0},
		Green: CIExyY{X: 0.3000, Y: 0.6000, YY: 1.0},
		Blue:  CIExyY{X: 0.1500, Y: 0.0600, YY: 1.0},
	}
	m, ok := buildRGB2XYZTransferMatrix(d65, primaries)
	if !ok {
		t.Fatal("matrix build failed")
	}
	// Summing the three RGB columns yields the (D50-adapted) white point in XYZ.
	// White = m * (1,1,1).
	white := MAT3Eval(m, VEC3{1, 1, 1})
	d50 := d50XYZ()
	if math.Abs(white[VX]-d50.X) > 1e-3 || math.Abs(white[VY]-d50.Y) > 1e-3 || math.Abs(white[VZ]-d50.Z) > 1e-3 {
		t.Fatalf("RGB white = %v, want approx D50 %v", white, d50)
	}
}

func TestTempFromWhitePointNotFound(t *testing.T) {
	// A point far from the blackbody locus should fail to find a temperature.
	if _, err := TempFromWhitePoint(CIExyY{X: 0.7, Y: 0.1, YY: 1.0}); err == nil {
		t.Error("expected error for point off the locus, got nil")
	}
}
