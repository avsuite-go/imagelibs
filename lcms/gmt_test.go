package lcms

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// TestDetectTAC differentially checks cmsDetectTAC against the oracle for the
// CMYK output profiles in testdata. cmsDetectTAC uses a perceptual round-trip
// over a coarse grid, so a small tolerance is allowed (the C testbed itself
// permits +-5 in CheckOneTAC).
func TestDetectTAC(t *testing.T) {
	profiles := []string{"testdata/test1.icc", "testdata/test2.icc"}
	for _, path := range profiles {
		p, err := OpenProfileFromFile(path, "r")
		if err != nil {
			t.Fatalf("open %s: %v", path, err)
		}
		got := p.DetectTAC()

		want := oracletest.Want(t, func(t *testing.T) []byte {
			out, err := oracletest.Run("detect-tac", []string{path}, nil)
			if err != nil {
				t.Fatalf("oracle detect-tac: %v", err)
			}
			return out
		})
		wantVal, perr := strconv.ParseFloat(strings.TrimSpace(string(want)), 64)
		if perr != nil {
			t.Fatalf("parse %q: %v", want, perr)
		}

		if math.Abs(got-wantVal) > 1e-3 {
			t.Errorf("%s: DetectTAC = %.6g, oracle = %.6g", path, got, wantVal)
		}
	}
}

func sanitize(p string) string {
	p = strings.TrimSuffix(p, ".icc")
	p = strings.ReplaceAll(p, "/", "_")
	return p
}

// TestGamutCheckSameSpace mirrors CheckGamutCheck's "same space, nothing out of
// gamut" subtest: when the proof space equals the working space, every color is
// in gamut, so the gamut-check transform must produce exactly the same output as
// the plain transform (the out-of-gamut alarm is never applied).
func TestGamutCheckSameSpace(t *testing.T) {
	inP, err := OpenProfileFromFile("testdata/virtual/sRGB.icc", "r")
	if err != nil {
		t.Fatalf("open sRGB: %v", err)
	}
	outP, _ := OpenProfileFromFile("testdata/virtual/sRGB.icc", "r")
	proof, _ := OpenProfileFromFile("testdata/virtual/sRGB.icc", "r")

	// Fancy alarm codes so an accidental out-of-gamut flag would be obvious.
	defaultContext.SetAlarmCodes([maxChannels]uint16{0xDEAD, 0xBABE, 0xFACE})

	plain, err := CreateTransform(inP, tRGB16, outP, tRGB16, IntentRelativeColorimetric, FlagsNoOptimize)
	if err != nil {
		t.Fatalf("plain transform: %v", err)
	}

	gc, err := CreateProofingTransform(inP, tRGB16, outP, tRGB16, proof,
		IntentRelativeColorimetric, IntentRelativeColorimetric, FlagsGamutCheck|FlagsNoOptimize)
	if err != nil {
		t.Fatalf("gamut-check transform: %v", err)
	}
	if gc.GetTransformGamutCheckPipeline() == nil {
		t.Fatal("gamut-check pipeline is nil")
	}

	// A ramp of RGB16 pixels.
	const nPix = 64
	in := make([]byte, nPix*3*2)
	for i := 0; i < nPix; i++ {
		v := uint16(i * 65535 / (nPix - 1))
		for c := 0; c < 3; c++ {
			putU16(in, (i*3+c)*2, v)
		}
	}

	outPlain := make([]byte, len(in))
	outGC := make([]byte, len(in))
	plain.DoTransform(in, outPlain, nPix)
	gc.DoTransform(in, outGC, nPix)

	for i := range outPlain {
		if outPlain[i] != outGC[i] {
			t.Fatalf("gamut-check output differs from plain at byte %d: %d vs %d (all in gamut expected)",
				i, outGC[i], outPlain[i])
		}
	}
}

func putU16(b []byte, off int, v uint16) {
	b[off] = byte(v)
	b[off+1] = byte(v >> 8)
}

// TestDesaturateLab checks the CIELab clamping against the reference logic on a
// few representative points.
func TestDesaturateLab(t *testing.T) {
	const amax, amin, bmax, bmin = 100.0, -100.0, 100.0, -100.0

	// L < 0 => everything zeroed, returns false.
	lab := CIELab{L: -5, A: 30, B: 40}
	if DesaturateLab(&lab, amax, amin, bmax, bmin) {
		t.Error("expected false for L<0")
	}
	if lab.L != 0 || lab.A != 0 || lab.B != 0 {
		t.Errorf("L<0 not zeroed: %v", lab)
	}

	// In-range point untouched.
	lab = CIELab{L: 50, A: 20, B: -30}
	if !DesaturateLab(&lab, amax, amin, bmax, bmin) {
		t.Error("expected true for in-range")
	}
	if lab.A != 20 || lab.B != -30 {
		t.Errorf("in-range modified: %v", lab)
	}

	// L>100 clamped to 100.
	lab = CIELab{L: 130, A: 10, B: 10}
	DesaturateLab(&lab, amax, amin, bmax, bmin)
	if lab.L != 100 {
		t.Errorf("L not clamped to 100: %v", lab)
	}

	// a exactly 0, b out of range => clamp b to bmax.
	lab = CIELab{L: 50, A: 0, B: 200}
	if !DesaturateLab(&lab, amax, amin, bmax, bmin) {
		t.Error("expected true for a==0 clamp")
	}
	if lab.B != bmax {
		t.Errorf("a==0 b not clamped to bmax: %v", lab)
	}

	// Out-of-range in hue zone 0..45: clip by amax, b = amax*slope.
	lab = CIELab{L: 50, A: 200, B: 50}
	DesaturateLab(&lab, amax, amin, bmax, bmin)
	if math.Abs(lab.A-amax) > 1e-9 {
		t.Errorf("hue<45 a not clipped to amax: %v", lab)
	}
}

// TestDetectRGBProfileGamma differentially checks cmsDetectRGBProfileGamma.
// sRGB has a piecewise TRC, so the reference returns -1 at a tight threshold and
// ~2.2 at a loose one; a CMYK profile returns -1 (not RGB). The C library
// gives the expected values.
func TestDetectRGBProfileGamma(t *testing.T) {
	cases := []struct {
		path      string
		threshold float64
	}{
		{"testdata/virtual/sRGB.icc", 0.01},
		{"testdata/virtual/sRGB.icc", 1.0},
		{"testdata/test1.icc", 0.01},
	}

	for _, c := range cases {
		p, err := OpenProfileFromFile(c.path, "r")
		if err != nil {
			t.Fatalf("open %s: %v", c.path, err)
		}
		got := p.DetectRGBProfileGamma(c.threshold)

		want := oracletest.Want(t, func(t *testing.T) []byte {
			out, err := oracletest.Run("detect-rgb-gamma",
				[]string{c.path, strconv.FormatFloat(c.threshold, 'g', -1, 64)}, nil)
			if err != nil {
				t.Fatalf("oracle detect-rgb-gamma: %v", err)
			}
			return out
		})
		wantVal, perr := strconv.ParseFloat(strings.TrimSpace(string(want)), 64)
		if perr != nil {
			t.Fatalf("parse %q: %v", want, perr)
		}

		if math.Abs(got-wantVal) > 1e-6 {
			t.Errorf("%s @%.3g: DetectRGBProfileGamma = %.10g, oracle = %.10g",
				c.path, c.threshold, got, wantVal)
		}
	}
}

func BenchmarkGamutCheck(b *testing.B) {
	inP, err := OpenProfileFromFile("testdata/virtual/sRGB.icc", "r")
	if err != nil {
		b.Skipf("sRGB unavailable: %v", err)
	}
	outP, _ := OpenProfileFromFile("testdata/virtual/sRGB.icc", "r")
	proof, _ := OpenProfileFromFile("testdata/virtual/sRGB.icc", "r")

	gc, err := CreateProofingTransform(inP, tRGB16, outP, tRGB16, proof,
		IntentRelativeColorimetric, IntentRelativeColorimetric, FlagsGamutCheck|FlagsNoOptimize)
	if err != nil {
		b.Fatalf("gamut-check transform: %v", err)
	}

	const nPix = 256
	in := make([]byte, nPix*3*2)
	for i := 0; i < nPix; i++ {
		v := uint16(i * 65535 / (nPix - 1))
		for c := 0; c < 3; c++ {
			putU16(in, (i*3+c)*2, v)
		}
	}
	out := make([]byte, len(in))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		gc.DoTransform(in, out, nPix)
	}
}
