package lcms

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

func f32One(b []byte) float32 {
	return math.Float32frombits(binary.LittleEndian.Uint32(b))
}

func absF32(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

// ---------------------------------------------------------------------------
// M3: the OPTIMIZED Go transform must match the OPTIMIZED reference. Unlike the
// NOOPTIMIZE differentials in xform_test.go, here both sides run with flags=0,
// so the oracle optimizes (cmsCreateTransform default) and Go optimizes through
// (*Context).optimizePipeline. Integer paths must be bit-exact.
// ---------------------------------------------------------------------------

func TestOptimizedDifferentialBitExact(t *testing.T) {
	oracletest.Skip(t)

	cases := []struct {
		name              string
		inProf            string
		inFmt8, inFmt16   uint32
		outProf           string
		outFmt8, outFmt16 uint32
	}{
		{"sRGB->sRGB", pSRGB, tRGB8, tRGB16, pSRGB, tRGB8, tRGB16},          // identity/curves collapse
		{"sRGB->XYZ", pSRGB, tRGB8, tRGB16, pXYZ, tXYZ16, tXYZ16},           // matrix-shaper
		{"sRGB->Lab4", pSRGB, tRGB8, tRGB16, pLab4, tLab16, tLab16},         // resampling (CLUT)
		{"Gray22->sRGB", pGray22, tGray8, tGray16, pSRGB, tRGB8, tRGB16},    // resampling
		{"CMYK(test1)->sRGB", pCMYK, tCMYK8, tCMYK16, pSRGB, tRGB8, tRGB16}, // resampling + prelin
	}

	const flags = 0

	for _, tc := range cases {
		for intent := uint32(0); intent <= 3; intent++ {
			t.Run(tc.name+"/8bit/intent"+strconv.Itoa(int(intent)), func(t *testing.T) {
				in := cornerPixels(tc.inFmt8)
				in = append(in, randomPixels(int64(intent)+1, tc.inFmt8, 4000)...)
				want := oracleXform(t, tc.inProf, tc.inFmt8, tc.outProf, tc.outFmt8, intent, flags, in)
				got := goXform(t, tc.inProf, tc.inFmt8, tc.outProf, tc.outFmt8, intent, flags, in)
				if !bytes.Equal(got, want) {
					t.Fatalf("%s 8bit intent %d: %s", tc.name, intent, xfFirstDiff(got, want))
				}
			})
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

// ---------------------------------------------------------------------------
// Optimization must not change results beyond the permitted precision: compare
// Go-optimized (flags=0) against Go-unoptimized (NOOPTIMIZE) and report the
// maximum per-sample delta. Matrix-shaper (sRGB->XYZ) is near-exact; the CLUT
// resampling paths carry the grid-interpolation error the reference accepts.
// ---------------------------------------------------------------------------

func TestOptimizedVsUnoptimizedDelta(t *testing.T) {
	cases := []struct {
		name    string
		inProf  string
		inFmt   uint32
		outProf string
		outFmt  uint32
		bytes16 bool
		maxDlt  int // permitted max |delta| per sample (in sample units)
	}{
		// Matrix-shaper is near-exact; the CLUT resampling paths carry the
		// documented grid-interpolation error (bounded, but larger for the
		// 4-channel CMYK grid resampled to 17 points).
		{"sRGB->XYZ/8 matshaper", pSRGB, tRGB8, pXYZ, tXYZ16, true, 16},
		{"sRGB->Lab4/8 resample", pSRGB, tRGB8, pLab4, tLab16, true, 160},
		{"CMYK->sRGB/8 resample", pCMYK, tCMYK8, pSRGB, tRGB8, false, 32},
		{"CMYK->sRGB/16 resample", pCMYK, tCMYK16, pSRGB, tRGB16, true, 5000},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := randomPixels(7, tc.inFmt, 4000)
			opt := goXform(t, tc.inProf, tc.inFmt, tc.outProf, tc.outFmt, 0, 0, in)
			unopt := goXform(t, tc.inProf, tc.inFmt, tc.outProf, tc.outFmt, 0, FlagsNoOptimize, in)
			if len(opt) != len(unopt) {
				t.Fatalf("length mismatch %d vs %d", len(opt), len(unopt))
			}
			maxDelta := 0
			if tc.bytes16 {
				for i := 0; i+1 < len(opt); i += 2 {
					a := int(opt[i]) | int(opt[i+1])<<8
					b := int(unopt[i]) | int(unopt[i+1])<<8
					if d := abs(a - b); d > maxDelta {
						maxDelta = d
					}
				}
			} else {
				for i := range opt {
					if d := abs(int(opt[i]) - int(unopt[i])); d > maxDelta {
						maxDelta = d
					}
				}
			}
			t.Logf("%s: max |opt-unopt| = %d (permitted %d)", tc.name, maxDelta, tc.maxDlt)
			if maxDelta > tc.maxDlt {
				t.Fatalf("%s: optimization changed results by %d, exceeds %d", tc.name, maxDelta, tc.maxDlt)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Optimizer selection: each profile class must pick the expected optimizer,
// observable through the specialized private data installed on the pipeline.
// ---------------------------------------------------------------------------

func TestOptimizerSelection(t *testing.T) {
	cases := []struct {
		name    string
		inProf  string
		inFmt   uint32
		outProf string
		outFmt  uint32
		want    string // "%T" of Lut.data
	}{
		// sRGB round-trip collapses to identity (curves cancel).
		{"sRGB->sRGB/8 identity", pSRGB, tRGB8, pSRGB, tRGB8, "*lcms.Pipeline"},
		// Non-identity RGB matrix + shapers -> matrix-shaper fast evaluator.
		{"sRGB->XYZ/8 matshaper", pSRGB, tRGB8, pXYZ, tXYZ16, "*lcms.matShaper8Data"},
		// CMYK -> RGB is a CLUT profile: resampled to a CLUT (direct Lerp16).
		{"CMYK->sRGB/8 resample", pCMYK, tCMYK8, pSRGB, tRGB8, "*lcms.InterpParams"},
		{"CMYK->sRGB/16 resample", pCMYK, tCMYK16, pSRGB, tRGB16, "*lcms.InterpParams"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inP, _ := OpenProfileFromFile(tc.inProf, "r")
			outP, _ := OpenProfileFromFile(tc.outProf, "r")
			xf, err := CreateTransform(inP, tc.inFmt, outP, tc.outFmt, 0, 0)
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			got := fmt.Sprintf("%T", xf.Lut.data)
			if got != tc.want {
				t.Fatalf("%s: optimizer installed %s, want %s", tc.name, got, tc.want)
			}
		})
	}
}

// The 8-bit matrix-shaper marks the output format OPTIMIZED for the fast
// packer, but only when the OUTPUT is 8-bit RGB. sRGB->XYZ has a 16-bit output,
// so it uses the matrix-shaper evaluator without the optimized packer flag.
func TestMatrixShaperMarksData(t *testing.T) {
	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pXYZ, "r")
	xf, err := CreateTransform(inP, tRGB8, outP, tXYZ16, 0, 0)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, ok := xf.Lut.data.(*matShaper8Data); !ok {
		t.Fatalf("expected *matShaper8Data, got %T", xf.Lut.data)
	}
}

// ---------------------------------------------------------------------------
// NOOPTIMIZE bypass: with cmsFLAGS_NOOPTIMIZE the pipeline is NOT specialized;
// it keeps evaluating the linked stages (data stays the pipeline itself).
// ---------------------------------------------------------------------------

func TestNoOptimizeBypass(t *testing.T) {
	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pXYZ, "r")

	xfOpt, err := CreateTransform(inP, tRGB8, outP, tXYZ16, 0, 0)
	if err != nil {
		t.Fatalf("opt create: %v", err)
	}
	if _, ok := xfOpt.Lut.data.(*matShaper8Data); !ok {
		t.Fatalf("optimized: expected *matShaper8Data, got %T", xfOpt.Lut.data)
	}

	xfNo, err := CreateTransform(inP, tRGB8, outP, tXYZ16, 0, FlagsNoOptimize)
	if err != nil {
		t.Fatalf("noopt create: %v", err)
	}
	if _, ok := xfNo.Lut.data.(*matShaper8Data); ok {
		t.Fatalf("NOOPTIMIZE still installed a matrix-shaper evaluator")
	}
	if _, ok := xfNo.Lut.data.(*Pipeline); !ok {
		t.Fatalf("NOOPTIMIZE: expected the linked pipeline, got %T", xfNo.Lut.data)
	}
}

// ---------------------------------------------------------------------------
// Plug-in override: a registered optimization plug-in is consulted before the
// built-in collection, exactly like _cmsOptimizePipeline.
// ---------------------------------------------------------------------------

type markerOptData struct{ hit bool }

func markerEval16(in, out []uint16, d any) {
	// Identity marker: just copy 3 channels (only used to prove selection).
	for i := 0; i < 3 && i < len(out) && i < len(in); i++ {
		out[i] = in[i]
	}
}

func TestPluginOptimizationOverride(t *testing.T) {
	ctx, err := NewContext(nil, nil)
	if err != nil {
		t.Fatalf("context: %v", err)
	}
	defer ctx.Delete()

	fired := false
	plugin := &PluginOptimization{
		PluginBase: PluginBase{
			Magic:           pluginMagicNumber,
			ExpectedVersion: Version,
			Type:            pluginOptimizationSig,
		},
		OptimizePtr: func(c *Context, lut **Pipeline, intent uint32, inF, outF, dwF *uint32) bool {
			fired = true
			(*lut).setOptimizationParameters(markerEval16, &markerOptData{hit: true}, nil, shareDataDup)
			return true
		},
	}
	if err := ctx.RegisterPlugins(plugin); err != nil {
		t.Fatalf("register: %v", err)
	}

	inP, _ := ctx.OpenProfileFromFile(pSRGB, "r")
	outP, _ := ctx.OpenProfileFromFile(pLab4, "r")
	xf, err := ctx.CreateTransform(inP, tRGB8, outP, tLab16, 0, 0)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !fired {
		t.Fatalf("registered optimization plug-in was not consulted")
	}
	if _, ok := xf.Lut.data.(*markerOptData); !ok {
		t.Fatalf("plug-in optimizer did not win: data=%T", xf.Lut.data)
	}
}

// ---------------------------------------------------------------------------
// Zero allocation on the optimized matrix-shaper hot path.
// ---------------------------------------------------------------------------

func TestMatrixShaperZeroAllocs(t *testing.T) {
	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pXYZ, "r")
	xf, err := CreateTransform(inP, tRGB8, outP, tXYZ16, 0, 0)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, ok := xf.Lut.data.(*matShaper8Data); !ok {
		t.Fatalf("expected matrix-shaper, got %T", xf.Lut.data)
	}
	in := randomPixels(1, tRGB8, 256)
	out := make([]byte, 256*6)
	xf.DoTransform(in, out, 256) // warm the pool

	allocs := testing.AllocsPerRun(50, func() {
		xf.DoTransform(in, out, 256)
	})
	if allocs != 0 {
		t.Fatalf("optimized matrix-shaper DoTransform allocated %v times per run, want 0", allocs)
	}
}

// Float transforms are integer-optimizer-agnostic: the built-in optimizers all
// bail on float formats, so the optimized (flags=0) float path equals the
// reference optimized float path within tolerance.
func TestOptimizedFloatTolerance(t *testing.T) {
	oracletest.Skip(t)

	in := randomPixels(9, tRGBFlt, 2000)
	want := oracleXform(t, pSRGB, tRGBFlt, pLab4, tLabFlt, 0, 0, in)
	got := goXform(t, pSRGB, tRGBFlt, pLab4, tLabFlt, 0, 0, in)

	maxDelta := float32(0)
	for i := 0; i+3 < len(got) && i+3 < len(want); i += 4 {
		a := f32One(got[i:])
		b := f32One(want[i:])
		if d := absF32(a - b); d > maxDelta {
			maxDelta = d
		}
	}
	t.Logf("optimized float sRGB->Lab: max |Go-oracle| = %g", maxDelta)
	if maxDelta > 1e-4 {
		t.Fatalf("optimized float delta %g exceeds tolerance", maxDelta)
	}
}

// ---------------------------------------------------------------------------
// Optimized benchmarks (compare against the NOOPTIMIZE numbers in xform_test).
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Fuzz: the optimized evaluators (matrix-shaper, prelinearized/resampled CLUT)
// index precomputed tables with pixel-derived offsets. DoTransform must never
// panic on an arbitrarily-sized / mis-sized buffer, even on the optimized path.
// ---------------------------------------------------------------------------

func FuzzOptimizedDoTransform(f *testing.F) {
	inP, err := OpenProfileFromFile(pSRGB, "r")
	if err != nil {
		f.Skip("cannot open sRGB")
	}
	xyz, err := OpenProfileFromFile(pXYZ, "r")
	if err != nil {
		f.Skip("cannot open XYZ")
	}
	cmyk, err := OpenProfileFromFile(pCMYK, "r")
	if err != nil {
		f.Skip("cannot open CMYK")
	}
	lab, err := OpenProfileFromFile(pLab4, "r")
	if err != nil {
		f.Skip("cannot open Lab4")
	}

	type variant struct {
		in, out       *Profile
		inFmt, outFmt uint32
	}
	variants := []variant{
		{inP, xyz, tRGB8, tXYZ16},  // matrix-shaper
		{cmyk, inP, tCMYK8, tRGB8}, // resampling (4->3 CLUT)
		{inP, lab, tRGB8, tLab16},  // resampling (3->3 CLUT)
		{inP, inP, tRGB8, tRGB8},   // identity collapse
	}
	xforms := make([]*Transform, 0, len(variants))
	for _, v := range variants {
		if x, err := CreateTransform(v.in, v.inFmt, v.out, v.outFmt, 0, 0); err == nil {
			xforms = append(xforms, x)
		}
	}

	f.Add(0, 300, 100)
	f.Add(1, 0, 7)
	f.Add(2, 64, 0)
	f.Add(3, 5, 3)

	f.Fuzz(func(t *testing.T, which, inLen, nPix int) {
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
		x.DoTransform(in, out, uint32(nPix))
	})
}

func BenchmarkTransformRGB8Optimized(b *testing.B) {
	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pSRGB, "r")
	xf, err := CreateTransform(inP, tRGB8, outP, tRGB8, 0, 0)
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

func BenchmarkTransformRGB8MatShaperOptimized(b *testing.B) {
	inP, _ := OpenProfileFromFile(pSRGB, "r")
	outP, _ := OpenProfileFromFile(pXYZ, "r")
	xf, err := CreateTransform(inP, tRGB8, outP, tXYZ16, 0, 0)
	if err != nil {
		b.Fatalf("create: %v", err)
	}
	const nPix = 4096
	in := randomPixels(2, tRGB8, nPix)
	out := make([]byte, nPix*6)
	b.SetBytes(int64(nPix * 3))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		xf.DoTransform(in, out, nPix)
	}
}
