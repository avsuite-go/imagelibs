package lcms

import (
	"math"
	"testing"
)

// FuzzGDBSectors feeds arbitrary Lab triples into the gamut boundary descriptor.
// The sector (theta/phi) quantization must stay within [0,SECTORS) for any input
// — including NaN, +-Inf and huge magnitudes — so add/check/compute never panic
// or index out of range.
func FuzzGDBSectors(f *testing.F) {
	f.Add(uint64(0), uint64(0), uint64(0))
	f.Add(math.Float64bits(50), math.Float64bits(0), math.Float64bits(0))
	f.Add(math.Float64bits(math.Inf(1)), math.Float64bits(math.NaN()), math.Float64bits(-1e300))

	f.Fuzz(func(t *testing.T, lb, ab, bb uint64) {
		lab := CIELab{
			L: math.Float64frombits(lb),
			A: math.Float64frombits(ab),
			B: math.Float64frombits(bb),
		}
		h := GBDAlloc()
		l := lab
		_ = h.GDBAddPoint(&l)
		_ = h.GDBCheckPoint(&l)
		_ = h.GDBCompute(0)
		_ = h.GDBCheckPoint(&l)
	})
}

// TestGBDFullLab ports the first part of CheckGBD: fill the whole Lab gamut as
// valid, compute the boundary, and verify a coarse interior grid is in gamut.
func TestGBDFullLab(t *testing.T) {
	h := GBDAlloc()
	if h == nil {
		t.Fatal("GBDAlloc returned nil")
	}

	// Fill all Lab gamut as valid.
	for L := 0; L <= 100; L += 10 {
		for a := -128; a <= 128; a += 5 {
			for b := -128; b <= 128; b += 5 {
				lab := CIELab{L: float64(L), A: float64(a), B: float64(b)}
				if !h.GDBAddPoint(&lab) {
					t.Fatalf("GDBAddPoint failed at L=%d a=%d b=%d", L, a, b)
				}
			}
		}
	}

	if !h.GDBCompute(0) {
		t.Fatal("GDBCompute failed")
	}

	// All coarse-grid points should be inside gamut.
	for L := 10; L <= 90; L += 25 {
		for a := -120; a <= 120; a += 25 {
			for b := -120; b <= 120; b += 25 {
				lab := CIELab{L: float64(L), A: float64(a), B: float64(b)}
				if !h.GDBCheckPoint(&lab) {
					t.Fatalf("point L=%d a=%d b=%d unexpectedly out of gamut", L, a, b)
				}
			}
		}
	}
	h.GBDFree()
}

// TestGBDsRGB ports the sRGB part of CheckGBD: sample the sRGB gamut through a
// real sRGB->Lab transform, compute the boundary, then verify interior sRGB
// colors are reported in gamut.
func TestGBDsRGB(t *testing.T) {
	hsRGB, err := OpenProfileFromFile("testdata/virtual/sRGB.icc", "r")
	if err != nil {
		t.Skipf("sRGB profile unavailable: %v", err)
	}
	ctx := defaultContext
	hLab, err := ctx.CreateLab4Profile(nil)
	if err != nil || hLab == nil {
		t.Fatal("CreateLab4Profile returned nil")
	}

	xform, err := ctx.CreateTransform(hsRGB, tRGB8, hLab, fmtLabDBL,
		IntentRelativeColorimetric, FlagsNoCache)
	if err != nil {
		t.Fatalf("create sRGB->Lab transform: %v", err)
	}

	rgb2lab := func(r, g, b int) CIELab {
		in := []byte{byte(r), byte(g), byte(b)}
		out := make([]byte, 24)
		xform.DoTransform(in, out, 1)
		return bytesToLab(out)
	}

	h := GBDAlloc()
	for r := 0; r < 256; r += 5 {
		for g := 0; g < 256; g += 5 {
			for b := 0; b < 256; b += 5 {
				lab := rgb2lab(r, g, b)
				if !h.GDBAddPoint(&lab) {
					t.Fatalf("GDBAddPoint failed at rgb=%d,%d,%d", r, g, b)
				}
			}
		}
	}

	if !h.GDBCompute(0) {
		t.Fatal("GDBCompute failed")
	}

	for r := 10; r < 200; r += 10 {
		for g := 10; g < 200; g += 10 {
			for b := 10; b < 200; b += 10 {
				lab := rgb2lab(r, g, b)
				if !h.GDBCheckPoint(&lab) {
					t.Fatalf("sRGB point rgb=%d,%d,%d (Lab %v) unexpectedly out of gamut", r, g, b, lab)
				}
			}
		}
	}

	xform.DeleteTransform()
	h.GBDFree()
}

// TestGBDChromaRing ports the LCh chroma-ring part of CheckGBD: a full hue ring
// must add and compute without error.
func TestGBDChromaRing(t *testing.T) {
	h := GBDAlloc()
	for hue := 0; hue < 360; hue++ {
		lab := LCh2Lab(CIELCh{L: 70, C: 60, H: float64(hue)})
		if !h.GDBAddPoint(&lab) {
			t.Fatalf("GDBAddPoint failed at hue=%d", hue)
		}
	}
	if !h.GDBCompute(0) {
		t.Fatal("GDBCompute failed")
	}
	h.GBDFree()
}

// TestGBDNoPanic feeds extreme / malformed Lab values: the sector indexing must
// stay in bounds and never panic (the never-panic rule).
func TestGBDNoPanic(t *testing.T) {
	h := GBDAlloc()
	bad := []CIELab{
		{L: 1e300, A: -1e300, B: 1e300},
		{L: -1e300, A: 1e300, B: -1e300},
		{L: 0, A: 0, B: 0},
		{L: 50, A: 0, B: 0},
		{L: 200, A: 500, B: -500},
		{L: -200, A: -500, B: 500},
	}
	for _, lab := range bad {
		l := lab
		// Must not panic; return value is unimportant here.
		_ = h.GDBAddPoint(&l)
		_ = h.GDBCheckPoint(&l)
	}
	h.GBDFree()
}

func BenchmarkGDBCheckPoint(b *testing.B) {
	h := GBDAlloc()
	for L := 0; L <= 100; L += 10 {
		for a := -128; a <= 128; a += 10 {
			for bb := -128; bb <= 128; bb += 10 {
				lab := CIELab{L: float64(L), A: float64(a), B: float64(bb)}
				h.GDBAddPoint(&lab)
			}
		}
	}
	h.GDBCompute(0)
	lab := CIELab{L: 50, A: 20, B: -30}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.GDBCheckPoint(&lab)
	}
}
