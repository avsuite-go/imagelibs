package lcms

import (
	"bytes"
	"math"
	"math/rand"
	"strconv"
	"sync"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// ---------------------------------------------------------------------------
// TYPE_* format codes (raw encodings, identical to the oracle protocol).
// ---------------------------------------------------------------------------

var (
	tRGB8   = colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(1)
	tRGB16  = colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(2)
	tRGBFlt = floatSH(1) | colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(4)
	tRGBA8  = colorspaceSH(PTRGB) | channelsSH(3) | extraSH(1) | bytesSH(1)
	tRGBA16 = colorspaceSH(PTRGB) | channelsSH(3) | extraSH(1) | bytesSH(2)
	tGray8  = colorspaceSH(PTGray) | channelsSH(1) | bytesSH(1)
	tGray16 = colorspaceSH(PTGray) | channelsSH(1) | bytesSH(2)
	tCMYK8  = colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(1)
	tCMYK16 = colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(2)
	tLab16  = colorspaceSH(PTLab) | channelsSH(3) | bytesSH(2)
	tLabFlt = floatSH(1) | colorspaceSH(PTLab) | channelsSH(3) | bytesSH(4)
	tXYZ16  = colorspaceSH(PTXYZ) | channelsSH(3) | bytesSH(2)
)

const (
	pSRGB   = "testdata/virtual/sRGB.icc"
	pLab4   = "testdata/virtual/Lab4.icc"
	pXYZ    = "testdata/virtual/XYZ.icc"
	pGray22 = "testdata/virtual/Gray22.icc"
	pCMYK   = "testdata/test1.icc"
)

// bytesPerPixel mirrors the oracle harness bytes_per_pixel.
func bytesPerPixel(fmt uint32) int {
	return int(trueBytesSize(fmt)) * int(tChannels(fmt)+tExtra(fmt))
}

// oracleXform runs the oracle "xform" command and returns its output bytes.
func oracleXform(t *testing.T, inProf string, inFmt uint32, outProf string, outFmt uint32,
	intent, flags uint32, in []byte) []byte {
	t.Helper()
	out, err := oracletest.Run("xform", []string{
		inProf, strconv.FormatUint(uint64(inFmt), 10),
		outProf, strconv.FormatUint(uint64(outFmt), 10),
		strconv.FormatUint(uint64(intent), 10),
		strconv.FormatUint(uint64(flags), 10),
	}, in)
	if err != nil {
		t.Fatalf("oracle xform: %v", err)
	}
	return out
}

// goXform opens the two profiles and runs a Go transform over in.
func goXform(t *testing.T, inProf string, inFmt uint32, outProf string, outFmt uint32,
	intent, flags uint32, in []byte) []byte {
	t.Helper()
	inP, err := OpenProfileFromFile(inProf, "r")
	if err != nil {
		t.Fatalf("open %s: %v", inProf, err)
	}
	outP, err := OpenProfileFromFile(outProf, "r")
	if err != nil {
		t.Fatalf("open %s: %v", outProf, err)
	}
	xf, err := CreateTransform(inP, inFmt, outP, outFmt, intent, flags)
	if err != nil {
		t.Fatalf("create transform: %v", err)
	}
	nPix := len(in) / bytesPerPixel(inFmt)
	out := make([]byte, nPix*bytesPerPixel(outFmt))
	xf.DoTransform(in, out, uint32(nPix))
	return out
}

// randomPixels builds a deterministic pseudo-random input buffer of nPix pixels.
func randomPixels(seed int64, fmt uint32, nPix int) []byte {
	r := rand.New(rand.NewSource(seed))
	b := make([]byte, nPix*bytesPerPixel(fmt))
	for i := range b {
		b[i] = byte(r.Intn(256))
	}
	return b
}

// cornerPixels builds an 8-bit corner set (all 0/255 combinations per channel)
// followed by a few mid values, for the given number of channels+extra.
func cornerPixels(fmt uint32) []byte {
	nCh := int(tChannels(fmt) + tExtra(fmt))
	bpp := bytesPerPixel(fmt)
	sz := int(trueBytesSize(fmt))
	var out []byte
	writeSample := func(dst []byte, v byte) {
		switch sz {
		case 1:
			dst[0] = v
		case 2:
			dst[0] = v
			dst[1] = v
		default:
			for k := 0; k < sz; k++ {
				dst[k] = v
			}
		}
	}
	// 2^nCh corners (capped to keep it small for large channel counts).
	corners := 1 << nCh
	if corners > 256 {
		corners = 256
	}
	for c := 0; c < corners; c++ {
		px := make([]byte, bpp)
		for ch := 0; ch < nCh; ch++ {
			v := byte(0)
			if c&(1<<ch) != 0 {
				v = 255
			}
			writeSample(px[ch*sz:], v)
		}
		out = append(out, px...)
	}
	// A few graded mids.
	for _, v := range []byte{1, 64, 100, 128, 200, 254} {
		px := make([]byte, bpp)
		for ch := 0; ch < nCh; ch++ {
			writeSample(px[ch*sz:], v)
		}
		out = append(out, px...)
	}
	return out
}

// ---------------------------------------------------------------------------
// Bit-exact end-to-end differentials (integer paths). The oracle is run with
// cmsFLAGS_NOOPTIMIZE so both sides evaluate the identical UNOPTIMIZED linked
// pipeline; optimized-vs-oracle parity is W13's milestone (M3).
// ---------------------------------------------------------------------------

func TestTransformDifferentialBitExact(t *testing.T) {
	oracletest.Skip(t)

	cases := []struct {
		name              string
		inProf            string
		inFmt8, inFmt16   uint32
		outProf           string
		outFmt8, outFmt16 uint32
	}{
		{"sRGB->sRGB", pSRGB, tRGB8, tRGB16, pSRGB, tRGB8, tRGB16},
		{"sRGB->Lab4", pSRGB, tRGB8, tRGB16, pLab4, tLab16, tLab16},
		{"sRGB->XYZ", pSRGB, tRGB8, tRGB16, pXYZ, tXYZ16, tXYZ16},
		{"Gray22->sRGB", pGray22, tGray8, tGray16, pSRGB, tRGB8, tRGB16},
		{"CMYK(test1)->sRGB", pCMYK, tCMYK8, tCMYK16, pSRGB, tRGB8, tRGB16},
	}

	flags := FlagsNoOptimize

	for _, tc := range cases {
		for intent := uint32(0); intent <= 3; intent++ {
			// 8-bit.
			t.Run(tc.name+"/8bit/intent"+strconv.Itoa(int(intent)), func(t *testing.T) {
				in := cornerPixels(tc.inFmt8)
				in = append(in, randomPixels(int64(intent)+1, tc.inFmt8, 4000)...)
				want := oracleXform(t, tc.inProf, tc.inFmt8, tc.outProf, tc.outFmt8, intent, flags, in)
				got := goXform(t, tc.inProf, tc.inFmt8, tc.outProf, tc.outFmt8, intent, flags, in)
				if !bytes.Equal(got, want) {
					t.Fatalf("%s 8bit intent %d: %s", tc.name, intent, xfFirstDiff(got, want))
				}
			})
			// 16-bit.
			t.Run(tc.name+"/16bit/intent"+strconv.Itoa(int(intent)), func(t *testing.T) {
				in := randomPixels(int64(intent)+100, tc.inFmt16, 4000)
				want := oracleXform(t, tc.inProf, tc.inFmt16, tc.outProf, tc.outFmt16, intent, flags, in)
				got := goXform(t, tc.inProf, tc.inFmt16, tc.outProf, tc.outFmt16, intent, flags, in)
				if !bytes.Equal(got, want) {
					t.Fatalf("%s 16bit intent %d: %s", tc.name, intent, xfFirstDiff(got, want))
				}
			})
		}
	}
}

// xfFirstDiff returns a short description of the first differing byte.
func xfFirstDiff(a, b []byte) string {
	if len(a) != len(b) {
		return "length mismatch " + strconv.Itoa(len(a)) + " vs " + strconv.Itoa(len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			return "byte " + strconv.Itoa(i) + ": go=" + strconv.Itoa(int(a[i])) + " orc=" + strconv.Itoa(int(b[i]))
		}
	}
	return "equal"
}

// ---------------------------------------------------------------------------
// Float paths (compared within tolerance; document the exactness achieved).
// ---------------------------------------------------------------------------

func TestTransformFloatTolerance(t *testing.T) {
	oracletest.Skip(t)

	flags := FlagsNoOptimize
	cases := []struct {
		name    string
		inProf  string
		inFmt   uint32
		outProf string
		outFmt  uint32
	}{
		{"sRGB->sRGB flt", pSRGB, tRGBFlt, pSRGB, tRGBFlt},
		{"sRGB->Lab flt", pSRGB, tRGBFlt, pLab4, tLabFlt},
		{"CMYK->sRGB flt", pCMYK, floatSH(1) | colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(4), pSRGB, tRGBFlt},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Build float input in [0,1] (percent-scaled for ink, but 0..1 is a
			// valid subrange the formatters accept).
			nPix := 2000
			r := rand.New(rand.NewSource(7))
			nInCh := int(tChannels(tc.inFmt) + tExtra(tc.inFmt))
			in := make([]byte, nPix*4*nInCh)
			for i := 0; i < nPix*nInCh; i++ {
				v := float32(r.Float64())
				putF32(in[i*4:], v)
			}
			want := oracleXform(t, tc.inProf, tc.inFmt, tc.outProf, tc.outFmt, 0, flags, in)
			got := goXform(t, tc.inProf, tc.inFmt, tc.outProf, tc.outFmt, 0, flags, in)
			if len(got) != len(want) {
				t.Fatalf("length mismatch")
			}
			var maxAbs float64
			exact := true
			for i := 0; i+4 <= len(got); i += 4 {
				g := getF32(got[i:])
				w := getF32(want[i:])
				if g != w {
					exact = false
				}
				d := math.Abs(float64(g) - float64(w))
				if d > maxAbs {
					maxAbs = d
				}
			}
			if maxAbs > 1e-5 {
				t.Fatalf("%s: max abs diff %g exceeds 1e-5", tc.name, maxAbs)
			}
			t.Logf("%s: max abs diff %g (bit-exact=%v)", tc.name, maxAbs, exact)
		})
	}
}

func putF32(b []byte, v float32) {
	u := math.Float32bits(v)
	b[0] = byte(u)
	b[1] = byte(u >> 8)
	b[2] = byte(u >> 16)
	b[3] = byte(u >> 24)
}

func getF32(b []byte) float32 {
	u := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
	return math.Float32frombits(u)
}

// ---------------------------------------------------------------------------
// Cache correctness: the cached path equals the no-cache path; repeated
// identical pixels transform identically.
// ---------------------------------------------------------------------------

func TestCacheEqualsNoCache(t *testing.T) {
	inP, err := OpenProfileFromFile(pSRGB, "r")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	outP, _ := OpenProfileFromFile(pLab4, "r")

	in := randomPixels(42, tRGB8, 5000)
	// Force many repeats so the cache path is heavily exercised.
	for i := 0; i < len(in); i += 3 {
		if i%9 == 0 {
			in[i], in[i+1], in[i+2] = 10, 20, 30
		}
	}

	xfCache, err := CreateTransform(inP, tRGB8, outP, tLab16, 0, FlagsNoOptimize)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	xfNoCache, err := CreateTransform(inP, tRGB8, outP, tLab16, 0, FlagsNoOptimize|FlagsNoCache)
	if err != nil {
		t.Fatalf("create nocache: %v", err)
	}

	nPix := len(in) / 3
	outCache := make([]byte, nPix*6)
	outNoCache := make([]byte, nPix*6)
	xfCache.DoTransform(in, outCache, uint32(nPix))
	xfNoCache.DoTransform(in, outNoCache, uint32(nPix))

	if !bytes.Equal(outCache, outNoCache) {
		t.Fatalf("cache path differs from no-cache: %s", xfFirstDiff(outCache, outNoCache))
	}

	// Repeated identical pixels must be identical.
	rep := bytes.Repeat([]byte{77, 88, 99}, 100)
	outRep := make([]byte, 100*6)
	xfCache.DoTransform(rep, outRep, 100)
	first := outRep[:6]
	for i := 6; i < len(outRep); i += 6 {
		if !bytes.Equal(outRep[i:i+6], first) {
			t.Fatalf("repeated pixels produced different output at %d", i)
		}
	}
}

// ---------------------------------------------------------------------------
// Null transform: only the formatters run (identity in channel space).
// ---------------------------------------------------------------------------

func TestNullTransform(t *testing.T) {
	oracletest.Skip(t)

	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pSRGB, "r")
	xf, err := CreateTransform(inP, tRGB8, outP, tRGB8, 0, FlagsNullTransform)
	if err != nil {
		t.Fatalf("create null: %v", err)
	}
	in := randomPixels(9, tRGB8, 500)
	out := make([]byte, len(in))
	xf.DoTransform(in, out, uint32(len(in)/3))

	want := oracleXform(t, pSRGB, tRGB8, pSRGB, tRGB8, 0, FlagsNullTransform, in)
	if !bytes.Equal(out, want) {
		t.Fatalf("null transform mismatch: %s", xfFirstDiff(out, want))
	}
}

// ---------------------------------------------------------------------------
// Concurrency: many goroutines share one *Transform. Run under -race.
// ---------------------------------------------------------------------------

func TestConcurrentDoTransform(t *testing.T) {
	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pLab4, "r")
	xf, err := CreateTransform(inP, tRGB8, outP, tLab16, 0, FlagsNoOptimize)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	in := randomPixels(5, tRGB8, 3000)
	nPix := len(in) / 3
	// Reference output from a single-threaded run.
	ref := make([]byte, nPix*6)
	xf.DoTransform(in, ref, uint32(nPix))

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out := make([]byte, nPix*6)
			for k := 0; k < 20; k++ {
				xf.DoTransform(in, out, uint32(nPix))
				if !bytes.Equal(out, ref) {
					t.Errorf("concurrent output diverged")
					return
				}
			}
		}()
	}
	wg.Wait()
}

// ---------------------------------------------------------------------------
// Alpha (extra channel) copy across depths, bit-exact vs the oracle.
// ---------------------------------------------------------------------------

func TestCopyAlpha(t *testing.T) {
	oracletest.Skip(t)

	flags := FlagsNoOptimize | FlagsCopyAlpha
	cases := []struct {
		name   string
		inFmt  uint32
		outFmt uint32
	}{
		{"RGBA8->RGBA8", tRGBA8, tRGBA8},
		{"RGBA16->RGBA16", tRGBA16, tRGBA16},
		{"RGBA8->RGBA16", tRGBA8, tRGBA16},
		{"RGBA16->RGBA8", tRGBA16, tRGBA8},
		// Two extra channels exercise the general (nExtra>1) copy loop.
		{"RGB+2x8->RGB+2x8",
			colorspaceSH(PTRGB) | channelsSH(3) | extraSH(2) | bytesSH(1),
			colorspaceSH(PTRGB) | channelsSH(3) | extraSH(2) | bytesSH(1)},
		{"RGB+2x8->RGB+2x16",
			colorspaceSH(PTRGB) | channelsSH(3) | extraSH(2) | bytesSH(1),
			colorspaceSH(PTRGB) | channelsSH(3) | extraSH(2) | bytesSH(2)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := randomPixels(3, tc.inFmt, 2000)
			want := oracleXform(t, pSRGB, tc.inFmt, pSRGB, tc.outFmt, 0, flags, in)
			got := goXform(t, pSRGB, tc.inFmt, pSRGB, tc.outFmt, 0, flags, in)
			if !bytes.Equal(got, want) {
				t.Fatalf("%s: %s", tc.name, xfFirstDiff(got, want))
			}
		})
	}
}

// Mismatched alpha channels must be rejected at creation, matching C.
func TestCopyAlphaMismatchRejected(t *testing.T) {
	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pSRGB, "r")
	// RGBA8 in, RGB8 out: T_EXTRA differs.
	_, err := CreateTransform(inP, tRGBA8, outP, tRGB8, 0, FlagsCopyAlpha)
	if err == nil {
		t.Fatalf("expected mismatched-alpha rejection")
	}
}

// ---------------------------------------------------------------------------
// ChangeBuffersFormat.
// ---------------------------------------------------------------------------

func TestChangeBuffersFormat(t *testing.T) {
	oracletest.Skip(t)

	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pSRGB, "r")

	// Create as 16-bit (change-formatter allowed), then switch to 8-bit.
	xf, err := CreateTransform(inP, tRGB16, outP, tRGB16, 0, FlagsNoOptimize)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := xf.ChangeBuffersFormat(tRGB8, tRGB8); err != nil {
		t.Fatalf("change format: %v", err)
	}
	if xf.GetTransformInputFormat() != tRGB8 || xf.GetTransformOutputFormat() != tRGB8 {
		t.Fatalf("formats not updated")
	}

	in := randomPixels(11, tRGB8, 500)
	out := make([]byte, len(in))
	xf.DoTransform(in, out, uint32(len(in)/3))
	want := oracleXform(t, pSRGB, tRGB8, pSRGB, tRGB8, 0, FlagsNoOptimize, in)
	if !bytes.Equal(out, want) {
		t.Fatalf("post-change transform mismatch: %s", xfFirstDiff(out, want))
	}

	// A float transform must refuse the change (no CAN_CHANGE... for 1-byte,
	// but float sets it; use an 8-bit transform to hit the refusal path).
	xf8, _ := CreateTransform(inP, tRGB8, outP, tRGB8, 0, FlagsNoOptimize)
	if err := xf8.ChangeBuffersFormat(tRGB16, tRGB16); err == nil {
		t.Fatalf("expected refusal for 8-bit-created transform")
	}
}

// ---------------------------------------------------------------------------
// Zero-allocation steady state.
// ---------------------------------------------------------------------------

func TestDoTransformZeroAllocs(t *testing.T) {
	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pLab4, "r")
	xf, err := CreateTransform(inP, tRGB8, outP, tLab16, 0, FlagsNoOptimize)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	in := randomPixels(1, tRGB8, 256)
	out := make([]byte, 256*6)
	xf.DoTransform(in, out, 256) // warm the pool

	allocs := testing.AllocsPerRun(50, func() {
		xf.DoTransform(in, out, 256)
	})
	if allocs != 0 {
		t.Fatalf("DoTransform allocated %v times per run, want 0", allocs)
	}
}

// ---------------------------------------------------------------------------
// Benchmarks.
// ---------------------------------------------------------------------------

func BenchmarkTransformRGB8(b *testing.B) {
	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pSRGB, "r")
	xf, err := CreateTransform(inP, tRGB8, outP, tRGB8, 0, FlagsNoOptimize)
	if err != nil {
		b.Fatalf("create: %v", err)
	}
	const nPix = 4096
	in := randomPixels(2, tRGB8, nPix)
	out := make([]byte, nPix*3)
	b.SetBytes(int64(nPix * 3))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		xf.DoTransform(in, out, nPix)
	}
}

func BenchmarkTransformCMYK16(b *testing.B) {
	inP, _ := OpenProfileFromFile(pCMYK, "r")
	outP, _ := OpenProfileFromFile(pSRGB, "r")
	xf, err := CreateTransform(inP, tCMYK16, outP, tRGB16, 0, FlagsNoOptimize)
	if err != nil {
		b.Fatalf("create: %v", err)
	}
	const nPix = 4096
	in := randomPixels(2, tCMYK16, nPix)
	out := make([]byte, nPix*6)
	b.SetBytes(int64(nPix * 8))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		xf.DoTransform(in, out, nPix)
	}
}

// ---------------------------------------------------------------------------
// Multiprofile: a 2-profile multiprofile transform equals the simple transform;
// a 3-profile chain builds and runs without panicking.
// ---------------------------------------------------------------------------

func TestMultiprofileTransform(t *testing.T) {
	sRGB, _ := OpenProfileFromFile(pSRGB, "r")
	lab, _ := OpenProfileFromFile(pLab4, "r")

	in := randomPixels(6, tRGB8, 500)
	nPix := len(in) / 3

	// 2-profile multiprofile must equal the plain 2-profile transform.
	xfSimple, err := CreateTransform(sRGB, tRGB8, sRGB, tRGB8, 0, FlagsNoOptimize)
	if err != nil {
		t.Fatalf("simple: %v", err)
	}
	xfMulti, err := CreateMultiprofileTransform([]*Profile{sRGB, sRGB}, 2, tRGB8, tRGB8, 0, FlagsNoOptimize)
	if err != nil {
		t.Fatalf("multi2: %v", err)
	}
	a := make([]byte, len(in))
	b := make([]byte, len(in))
	xfSimple.DoTransform(in, a, uint32(nPix))
	xfMulti.DoTransform(in, b, uint32(nPix))
	if !bytes.Equal(a, b) {
		t.Fatalf("2-profile multiprofile != simple: %s", xfFirstDiff(a, b))
	}

	// 3-profile chain sRGB -> Lab4 -> sRGB builds and runs.
	xf3, err := CreateMultiprofileTransform([]*Profile{sRGB, lab, sRGB}, 3, tRGB8, tRGB8, 0, FlagsNoOptimize)
	if err != nil {
		t.Fatalf("multi3: %v", err)
	}
	out := make([]byte, len(in))
	xf3.DoTransform(in, out, uint32(nPix))
}

// ---------------------------------------------------------------------------
// Proofing: SOFTPROOFING alone builds and runs (through the 4-profile linked
// pipeline); GAMUTCHECK cleanly errors until the gamut-check pipeline (W14).
// ---------------------------------------------------------------------------

func TestProofingSoftAndGamut(t *testing.T) {
	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pSRGB, "r")
	proof, err := OpenProfileFromFile(pCMYK, "r")
	if err != nil {
		t.Fatalf("open proof: %v", err)
	}

	// Soft proofing (no gamut check) must build and run without panicking.
	xf, err := CreateProofingTransform(inP, tRGB8, outP, tRGB8, proof, 0, 0,
		FlagsSoftProofing|FlagsNoOptimize)
	if err != nil {
		t.Fatalf("soft-proof create: %v", err)
	}
	in := randomPixels(4, tRGB8, 300)
	out := make([]byte, len(in))
	xf.DoTransform(in, out, uint32(len(in)/3))

	// Gamut check now builds a real marker pipeline (W14) and runs.
	xfG, err := CreateProofingTransform(inP, tRGB8, outP, tRGB8, proof, 0, 0,
		FlagsGamutCheck|FlagsNoOptimize)
	if err != nil {
		t.Fatalf("gamut-check create: %v", err)
	}
	if xfG.GetTransformGamutCheckPipeline() == nil {
		t.Fatalf("gamut-check transform has no gamut-check pipeline")
	}
	outG := make([]byte, len(in))
	xfG.DoTransform(in, outG, uint32(len(in)/3))
}

// ---------------------------------------------------------------------------
// Fuzz: DoTransform must never panic on an arbitrarily-sized / mis-sized input
// buffer (the formatter deltas and stride offsets are all bounds-checked). This
// exercises the untrusted-length surface of the transform engine and alpha copy.
// ---------------------------------------------------------------------------

func FuzzDoTransform(f *testing.F) {
	inP, err := OpenProfileFromFile(pSRGB, "r")
	if err != nil {
		f.Skip("cannot open profile")
	}

	type variant struct {
		inFmt, outFmt uint32
		flags         uint32
		outProf       string
	}
	variants := []variant{
		{tRGB8, tLab16, FlagsNoOptimize, pLab4},
		{tRGB16, tLab16, FlagsNoOptimize | FlagsNoCache, pLab4},
		{tRGBA8, tRGBA8, FlagsNoOptimize | FlagsCopyAlpha, pSRGB},
		{tRGBFlt, tLabFlt, FlagsNoOptimize, pLab4},
	}
	xforms := make([]*Transform, 0, len(variants))
	for _, v := range variants {
		outP, err := OpenProfileFromFile(v.outProf, "r")
		if err != nil {
			continue
		}
		if x, err := CreateTransform(inP, v.inFmt, outP, v.outFmt, 0, v.flags); err == nil {
			xforms = append(xforms, x)
		}
	}

	f.Add(0, 0, 7)
	f.Add(3, 100, 0)
	f.Add(1, 5, 3)

	f.Fuzz(func(t *testing.T, which int, inLen int, nPix int) {
		if len(xforms) == 0 {
			t.Skip()
		}
		if which < 0 {
			which = -which
		}
		x := xforms[which%len(xforms)]
		if inLen < 0 {
			inLen = -inLen
		}
		if inLen > 1<<16 {
			inLen = 1 << 16
		}
		if nPix < 0 {
			nPix = -nPix
		}
		if nPix > 1<<14 {
			nPix = 1 << 14
		}
		in := make([]byte, inLen)
		out := make([]byte, nPix*bytesPerPixel(x.OutputFormat)+16)
		// Must not panic regardless of the (mis)match between nPix and buffers.
		x.DoTransform(in, out, uint32(nPix))
	})
}
