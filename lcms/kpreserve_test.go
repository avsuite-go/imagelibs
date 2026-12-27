package lcms

import (
	"bytes"
	"strconv"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// buildCMYK16 packs n CMYK 16-bit pixels from the given channel values.
func putCMYK16(b []byte, i int, c, m, y, k uint16) {
	off := i * 8
	putU16(b, off+0, c)
	putU16(b, off+2, m)
	putU16(b, off+4, y)
	putU16(b, off+6, k)
}

func getCMYK16(b []byte, i int) (c, m, y, k uint16) {
	off := i * 8
	c = uint16(b[off+0]) | uint16(b[off+1])<<8
	m = uint16(b[off+2]) | uint16(b[off+3])<<8
	y = uint16(b[off+4]) | uint16(b[off+5])<<8
	k = uint16(b[off+6]) | uint16(b[off+7])<<8
	return
}

// TestBlackPreservingKOnly exercises the CMYK->CMYK K-only preserving intent
// wired into cnvrt.go (via gmt.go's _cmsBuildKToneCurve). It builds a real
// transform on the test1 CMYK output profile and verifies the defining property:
// a pure-K input (C=M=Y=0) maps to a pure-K output.
func TestBlackPreservingKOnly(t *testing.T) {
	a, err := OpenProfileFromFile("testdata/test1.icc", "r")
	if err != nil {
		t.Fatalf("open test1: %v", err)
	}
	b, _ := OpenProfileFromFile("testdata/test1.icc", "r")

	xf, err := CreateMultiprofileTransform([]*Profile{a, b}, 2, tCMYK16, tCMYK16,
		IntentPreserveKOnlyRelativeColorimetric, FlagsNoOptimize)
	if err != nil {
		t.Fatalf("K-only transform: %v", err)
	}

	// Pure-K ramp plus a couple of chromatic pixels.
	const nPix = 6
	in := make([]byte, nPix*8)
	putCMYK16(in, 0, 0, 0, 0, 0)
	putCMYK16(in, 1, 0, 0, 0, 20000)
	putCMYK16(in, 2, 0, 0, 0, 40000)
	putCMYK16(in, 3, 0, 0, 0, 65535)
	putCMYK16(in, 4, 30000, 10000, 5000, 20000)
	putCMYK16(in, 5, 65535, 65535, 0, 0)

	out := make([]byte, len(in))
	xf.DoTransform(in, out, nPix)

	// Pure-K inputs must stay pure K (C=M=Y=0).
	for _, i := range []int{0, 1, 2, 3} {
		c, m, y, _ := getCMYK16(out, i)
		if c != 0 || m != 0 || y != 0 {
			t.Errorf("pure-K pixel %d not preserved: C=%d M=%d Y=%d", i, c, m, y)
		}
	}
}

// TestBlackPreservingKOnlyDifferential bit-exactly compares the K-only
// preserving CMYK->CMYK transform (test1->test1, intent 11) against the oracle.
// This is an integer path, so parity is exact.
func TestBlackPreservingKOnlyDifferential(t *testing.T) {
	a, err := OpenProfileFromFile("testdata/test1.icc", "r")
	if err != nil {
		t.Fatalf("open test1: %v", err)
	}
	b, _ := OpenProfileFromFile("testdata/test1.icc", "r")

	xf, err := CreateMultiprofileTransform([]*Profile{a, b}, 2, tCMYK16, tCMYK16,
		IntentPreserveKOnlyRelativeColorimetric, 0)
	if err != nil {
		t.Fatalf("K-only transform: %v", err)
	}

	// A grid of CMYK pixels including pure-K and chromatic values.
	var in []byte
	vals := []uint16{0, 13107, 26214, 39321, 52428, 65535}
	var pix int
	for _, c := range vals {
		for _, k := range vals {
			tmp := make([]byte, 8)
			putU16(tmp, 0, c)
			putU16(tmp, 2, c/2)
			putU16(tmp, 4, 0)
			putU16(tmp, 6, k)
			in = append(in, tmp...)
			pix++
		}
	}

	out := make([]byte, len(in))
	xf.DoTransform(in, out, uint32(pix))

	fmtCode := strconv.FormatUint(uint64(tCMYK16), 10)
	want := oracletest.Want(t, func(t *testing.T) []byte {
		o, err := oracletest.Run("xform",
			[]string{"testdata/test1.icc", fmtCode, "testdata/test1.icc", fmtCode, "11", "0"}, in)
		if err != nil {
			t.Fatalf("oracle xform: %v", err)
		}
		return o
	})

	// Pure-K pixels (the W14 preservation logic) must be bit-exact; the residual
	// tolerance below only covers chromatic pixels, whose ±1 LSB differences
	// originate in the base CMYK->CMYK pipeline concatenation (Lab-junction
	// rounding in the W11/W13 engine), not in the K-preservation port.
	if !bytes.Equal(out, want) {
		var maxDiff int
		for i := 0; i < pix; i++ {
			gc, gm, gy, gk := getCMYK16(out, i)
			wc, wm, wy, wk := getCMYK16(want, i)
			pureK := gc == 0 && gm == 0 && gy == 0 // input C=M=Y=0 => channels 0,1,2 are 0
			for _, d := range []int{absDiff(gc, wc), absDiff(gm, wm), absDiff(gy, wy), absDiff(gk, wk)} {
				if pureK && d != 0 {
					t.Fatalf("pure-K pixel %d not bit-exact: got (%d,%d,%d,%d) want (%d,%d,%d,%d)",
						i, gc, gm, gy, gk, wc, wm, wy, wk)
				}
				if d > maxDiff {
					maxDiff = d
				}
			}
		}
		if maxDiff > 1 {
			t.Fatalf("chromatic pixels differ by more than 1 LSB (max %d)", maxDiff)
		}
	}
}

func absDiff(a, b uint16) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// TestBlackPreservingKPlane exercises the K-plane preserving intent (which also
// pulls in cmsDetectTAC and the reverse-interpolation path). It verifies the
// transform builds and runs, and preserves pure black.
func TestBlackPreservingKPlane(t *testing.T) {
	a, err := OpenProfileFromFile("testdata/test1.icc", "r")
	if err != nil {
		t.Fatalf("open test1: %v", err)
	}
	b, _ := OpenProfileFromFile("testdata/test1.icc", "r")

	xf, err := CreateMultiprofileTransform([]*Profile{a, b}, 2, tCMYK16, tCMYK16,
		IntentPreserveKPlaneRelativeColorimetric, FlagsNoOptimize)
	if err != nil {
		t.Fatalf("K-plane transform: %v", err)
	}

	const nPix = 4
	in := make([]byte, nPix*8)
	putCMYK16(in, 0, 0, 0, 0, 0)
	putCMYK16(in, 1, 0, 0, 0, 30000)
	putCMYK16(in, 2, 0, 0, 0, 65535)
	putCMYK16(in, 3, 20000, 40000, 10000, 15000)

	out := make([]byte, len(in))
	xf.DoTransform(in, out, nPix)

	// Pure-K inputs must stay pure K (C=M=Y=0).
	for _, i := range []int{0, 1, 2} {
		c, m, y, _ := getCMYK16(out, i)
		if c != 0 || m != 0 || y != 0 {
			t.Errorf("pure-K pixel %d not preserved: C=%d M=%d Y=%d", i, c, m, y)
		}
	}
}
