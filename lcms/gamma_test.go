package lcms

import (
	"bytes"
	"encoding/binary"
	"math"
	"strconv"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// ----------------------------------------------------------- ported testbed

const fixedPrecision1516 = 1.0 / 65535.0
const floatPrecission = 0.00001

func mustBuildGamma(t *testing.T, g float64) *ToneCurve {
	t.Helper()
	c, err := BuildGamma(g)
	if err != nil {
		t.Fatalf("BuildGamma(%v): %v", g, err)
	}
	return c
}

// checkGammaEstimation ports CheckGammaEstimation.
func checkGammaEstimation(t *testing.T, c *ToneCurve, g float64) {
	t.Helper()
	est := c.EstimateGamma(0.001)
	if math.Abs(est-g) > 0.001 {
		t.Fatalf("gamma estimation: got %v want %v", est, g)
	}
}

// TestGammaCreation16 ports CheckGammaCreation16.
func TestGammaCreation16(t *testing.T) {
	lin := mustBuildGamma(t, 1.0)
	for i := 0; i < 0xffff; i++ {
		in := uint16(i)
		out := lin.Eval16(in)
		if in != out {
			t.Fatalf("lin gamma: in=%x out=%x", in, out)
		}
	}
	checkGammaEstimation(t, lin, 1.0)
}

// TestGammaCreationFloat ports CheckGammaCreationFlt.
func TestGammaCreationFloat(t *testing.T) {
	lin := mustBuildGamma(t, 1.0)
	for i := 0; i < 0xffff; i++ {
		in := float32(float64(i) / 65535.0)
		out := lin.EvalFloat(in)
		if math.Abs(float64(in-out)) > 1.0/65535.0 {
			t.Fatalf("lin gamma float: in=%v out=%v", in, out)
		}
	}
	checkGammaEstimation(t, lin, 1.0)
}

// checkGammaFloat ports CheckGammaFloat.
func checkGammaFloat(t *testing.T, g float64) {
	c := mustBuildGamma(t, g)
	var maxErr float64
	for i := 0; i < 0xffff; i++ {
		in := float32(float64(i) / 65535.0)
		out := c.EvalFloat(in)
		val := math.Pow(float64(in), g)
		if err := math.Abs(val - float64(out)); err > maxErr {
			maxErr = err
		}
	}
	t.Logf("gamma %v: |Err|<%v", g, maxErr*65535.0)
	checkGammaEstimation(t, c, g)
}

func TestGamma18(t *testing.T) { checkGammaFloat(t, 1.8) }
func TestGamma22(t *testing.T) { checkGammaFloat(t, 2.2) }
func TestGamma30(t *testing.T) { checkGammaFloat(t, 3.0) }

// checkGammaFloatTable ports CheckGammaFloatTable.
func checkGammaFloatTable(t *testing.T, g float64) {
	values := make([]float32, 1025)
	for i := 0; i <= 1024; i++ {
		in := float32(float64(i) / 1024.0)
		values[i] = float32(math.Pow(float64(in), g))
	}
	c, err := BuildTabulatedToneCurveFloat(values)
	if err != nil {
		t.Fatalf("BuildTabulatedToneCurveFloat: %v", err)
	}
	var maxErr float64
	for i := 0; i <= 0xffff; i++ {
		in := float32(float64(i) / 65535.0)
		out := c.EvalFloat(in)
		val := math.Pow(float64(in), g)
		if e := math.Abs(val - float64(out)); e > maxErr {
			maxErr = e
		}
	}
	t.Logf("gamma table %v: |Err|<%v", g, maxErr*65535.0)
	checkGammaEstimation(t, c, g)
}

func TestGamma18Table(t *testing.T) { checkGammaFloatTable(t, 1.8) }
func TestGamma22Table(t *testing.T) { checkGammaFloatTable(t, 2.2) }
func TestGamma30Table(t *testing.T) { checkGammaFloatTable(t, 3.0) }

// checkGammaWordTable ports CheckGammaWordTable.
func checkGammaWordTable(t *testing.T, g float64) {
	values := make([]uint16, 1025)
	for i := 0; i <= 1024; i++ {
		in := float64(i) / 1024.0
		values[i] = uint16(math.Floor(math.Pow(in, g)*65535.0 + 0.5))
	}
	c, err := BuildTabulatedToneCurve16(values)
	if err != nil {
		t.Fatalf("BuildTabulatedToneCurve16: %v", err)
	}
	var maxErr float64
	for i := 0; i <= 0xffff; i++ {
		in := float32(float64(i) / 65535.0)
		out := c.EvalFloat(in)
		val := math.Pow(float64(in), g)
		if e := math.Abs(val - float64(out)); e > maxErr {
			maxErr = e
		}
	}
	t.Logf("gamma word table %v: |Err|<%v", g, maxErr*65535.0)
	checkGammaEstimation(t, c, g)
}

func TestGamma18TableWord(t *testing.T) { checkGammaWordTable(t, 1.8) }
func TestGamma22TableWord(t *testing.T) { checkGammaWordTable(t, 2.2) }
func TestGamma30TableWord(t *testing.T) { checkGammaWordTable(t, 3.0) }

// TestJointCurves ports CheckJointCurves.
func TestJointCurves(t *testing.T) {
	fwd := mustBuildGamma(t, 3.0)
	rev := mustBuildGamma(t, 3.0)
	res, err := JoinToneCurve(fwd, rev, 256)
	if err != nil {
		t.Fatalf("JoinToneCurve: %v", err)
	}
	if !res.IsLinear() {
		t.Fatal("joining same curve twice does not result in a linear ramp")
	}
}

// TestJointCurvesDescending ports CheckJointCurvesDescending.
func TestJointCurvesDescending(t *testing.T) {
	fwd := mustBuildGamma(t, 2.2)
	// Fake the curve to be table-based, inverted.
	for i := 0; i < 4096; i++ {
		fwd.table16[i] = 0xffff - fwd.table16[i]
	}
	fwd.segments[0].Type = 0

	rev, err := fwd.Reverse()
	if err != nil {
		t.Fatalf("Reverse: %v", err)
	}
	res, err := JoinToneCurve(rev, rev, 256)
	if err != nil {
		t.Fatalf("JoinToneCurve: %v", err)
	}
	if !res.IsLinear() {
		t.Fatal("descending join not linear")
	}
}

// evalPoint mirrors CheckFToneCurvePoint's single evaluation (Eval16 is a
// method here, so the curve leads).
func evalPoint(c *ToneCurve, point uint16) int { return int(c.Eval16(point)) }

// TestReverseDegenerated ports CheckReverseDegenerated.
func TestReverseDegenerated(t *testing.T) {
	tab := []uint16{
		0, 0, 0, 0, 0,
		0x5555, 0x6666, 0x7777, 0x8888, 0x9999,
		0xffff, 0xffff, 0xffff, 0xffff, 0xffff, 0xffff,
	}
	p, err := BuildTabulatedToneCurve16(tab)
	if err != nil {
		t.Fatalf("BuildTabulatedToneCurve16: %v", err)
	}
	g, err := p.Reverse()
	if err != nil {
		t.Fatalf("Reverse: %v", err)
	}

	check := func(point uint16, value int) {
		res := evalPoint(g, point)
		if absInt(value-res) >= 2 {
			t.Fatalf("point %x: got %x want ~%x", point, res, value)
		}
	}
	check(0x5555, 0x5555)
	check(0x7777, 0x7777)
	check(0x0000, 0x4444)
	check(0xFFFF, 0xFFFF)
}

// buildSRGBGamma ports Build_sRGBGamma.
func buildSRGBGamma(t *testing.T) *ToneCurve {
	t.Helper()
	params := []float64{2.4, 1. / 1.055, 0.055 / 1.055, 1. / 12.92, 0.04045}
	c, err := BuildParametricToneCurve(4, params)
	if err != nil {
		t.Fatalf("Build_sRGBGamma: %v", err)
	}
	return c
}

// combineGammaFloat ports CombineGammaFloat.
func combineGammaFloat(t *testing.T, g1, g2 *ToneCurve) *ToneCurve {
	t.Helper()
	tab := make([]uint16, 256)
	for i := 0; i < 256; i++ {
		f := float32(i) / 255.0
		f = g2.EvalFloat(g1.EvalFloat(f))
		tab[i] = uint16(math.Floor(float64(f)*65535.0 + 0.5))
	}
	c, err := BuildTabulatedToneCurve16(tab)
	if err != nil {
		t.Fatalf("BuildTabulatedToneCurve16: %v", err)
	}
	return c
}

// combineGamma16 ports CombineGamma16.
func combineGamma16(t *testing.T, g1, g2 *ToneCurve) *ToneCurve {
	t.Helper()
	tab := make([]uint16, 256)
	for i := 0; i < 256; i++ {
		wValIn := quickSaturateWord(float64(i) * 65535.0 / 255.0)
		tab[i] = g2.Eval16(g1.Eval16(wValIn))
	}
	c, err := BuildTabulatedToneCurve16(tab)
	if err != nil {
		t.Fatalf("BuildTabulatedToneCurve16: %v", err)
	}
	return c
}

// TestJointFloatCurvesSRGB ports CheckJointFloatCurves_sRGB.
func TestJointFloatCurvesSRGB(t *testing.T) {
	fwd := buildSRGBGamma(t)
	rev, err := fwd.Reverse()
	if err != nil {
		t.Fatalf("Reverse: %v", err)
	}
	res := combineGammaFloat(t, fwd, rev)
	if !res.IsLinear() {
		t.Fatal("sRGB float join not linear")
	}
}

// TestJoint16CurvesSRGB ports CheckJoint16Curves_sRGB.
func TestJoint16CurvesSRGB(t *testing.T) {
	fwd := buildSRGBGamma(t)
	rev, err := fwd.Reverse()
	if err != nil {
		t.Fatalf("Reverse: %v", err)
	}
	res := combineGamma16(t, fwd, rev)
	if !res.IsLinear() {
		t.Fatal("sRGB 16 join not linear")
	}
}

// TestJointCurvesSShaped ports CheckJointCurvesSShaped.
func TestJointCurvesSShaped(t *testing.T) {
	p := 3.2
	fwd, err := BuildParametricToneCurve(108, []float64{p})
	if err != nil {
		t.Fatalf("BuildParametricToneCurve(108): %v", err)
	}
	res, err := JoinToneCurve(fwd, fwd, 4096)
	if err != nil {
		t.Fatalf("JoinToneCurve: %v", err)
	}
	if !res.IsLinear() {
		t.Fatal("sigmoidal join not linear")
	}
}

// ---- parametric reference functions (ported from testcms2.c) ----

func fnGamma(x float32, p []float64) float32 { return float32(math.Pow(float64(x), p[0])) }

func fnCIE122(x float32, p []float64) float32 {
	var e, val float64
	if float64(x) >= -p[2]/p[1] {
		e = p[1]*float64(x) + p[2]
		if e > 0 {
			val = math.Pow(e, p[0])
		}
	}
	return float32(val)
}

func fnIEC61966_3(x float32, p []float64) float32 {
	var e, val float64
	if float64(x) >= -p[2]/p[1] {
		e = p[1]*float64(x) + p[2]
		if e > 0 {
			val = math.Pow(e, p[0]) + p[3]
		}
	} else {
		val = p[3]
	}
	return float32(val)
}

func fnIEC61966_21(x float32, p []float64) float32 {
	var e, val float64
	if float64(x) >= p[4] {
		e = p[1]*float64(x) + p[2]
		if e > 0 {
			val = math.Pow(e, p[0])
		}
	} else {
		val = float64(x) * p[3]
	}
	return float32(val)
}

func fnParam5(x float32, p []float64) float32 {
	var e, val float64
	if float64(x) >= p[4] {
		e = p[1]*float64(x) + p[2]
		if e > 0 {
			val = math.Pow(e, p[0]) + p[5]
		}
	} else {
		val = float64(x)*p[3] + p[6]
	}
	return float32(val)
}

func fnParam6(x float32, p []float64) float32 {
	var e, val float64
	e = p[1]*float64(x) + p[2]
	if e > 0 {
		val = math.Pow(e, p[0]) + p[3]
	}
	return float32(val)
}

func fnParam7(x float32, p []float64) float32 {
	val := p[1]*math.Log10(p[2]*math.Pow(float64(x), p[0])+p[3]) + p[4]
	return float32(val)
}

func fnParam8(x float32, p []float64) float32 {
	val := p[0]*math.Pow(p[1], p[2]*float64(x)+p[3]) + p[4]
	return float32(val)
}

func fnSigmoidal(x float32, p []float64) float32 {
	val := math.Pow(1.0-math.Pow(1-float64(x), 1/p[0]), 1/p[0])
	return float32(val)
}

// checkSingleParametric ports CheckSingleParametric.
func checkSingleParametric(t *testing.T, name string, fn func(float32, []float64) float32, typ int32, params []float64) {
	t.Helper()
	tc, err := BuildParametricToneCurve(typ, params)
	if err != nil {
		t.Fatalf("%s: BuildParametricToneCurve(%d): %v", name, typ, err)
	}
	tc1, err := BuildParametricToneCurve(-typ, params)
	if err != nil {
		t.Fatalf("%s: BuildParametricToneCurve(%d): %v", name, -typ, err)
	}

	for i := 0; i <= 1000; i++ {
		x := float32(i) / 1000
		yFn := fn(x, params)
		yParam := tc.EvalFloat(x)
		xParam := tc1.EvalFloat(yParam)
		yParam2 := fn(xParam, params)

		if math.Abs(float64(yFn)-float64(yParam)) > fixedPrecision1516 {
			t.Fatalf("%s at x=%v: must be %v but is %v", name, x, yFn, yParam)
		}
		if math.Abs(float64(yFn)-float64(yParam2)) > fixedPrecision1516 {
			t.Fatalf("Inverse %s at x=%v: must be %v but is %v", name, x, yFn, yParam2)
		}
	}
}

// TestParametricToneCurves ports CheckParametricToneCurves.
func TestParametricToneCurves(t *testing.T) {
	checkSingleParametric(t, "Gamma", fnGamma, 1, []float64{2.2})
	checkSingleParametric(t, "CIE122-1966", fnCIE122, 2, []float64{2.2, 1.5, -0.5})
	checkSingleParametric(t, "IEC 61966-3", fnIEC61966_3, 3, []float64{2.2, 1.5, -0.5, 0.3})
	checkSingleParametric(t, "IEC 61966-2.1", fnIEC61966_21, 4,
		[]float64{2.4, 1. / 1.055, 0.055 / 1.055, 1. / 12.92, 0.04045})
	checkSingleParametric(t, "param_5", fnParam5, 5,
		[]float64{2.2, 0.7, 0.2, 0.3, 0.1, 0.5, 0.2})
	checkSingleParametric(t, "param_6", fnParam6, 6, []float64{2.2, 0.7, 0.2, 0.3})
	checkSingleParametric(t, "param_7", fnParam7, 7, []float64{2.2, 0.9, 0.9, 0.02, 0.1})
	checkSingleParametric(t, "param_8", fnParam8, 8, []float64{0.9, 0.9, 1.02, 0.1, 0.2})
	checkSingleParametric(t, "sigmoidal", fnSigmoidal, 108, []float64{1.9})
}

// rec709 ports Rec709.
func rec709(l float64) float64 {
	if l < 0.018 {
		return 4.5 * l
	}
	a := 1.099 * math.Pow(l, 0.45)
	return a - 0.099
}

// TestParametricRec709 ports CheckParametricRec709.
func TestParametricRec709(t *testing.T) {
	params := []float64{
		0.45,
		math.Pow(1.099, 1.0/0.45),
		0.0,
		4.5,
		0.018,
		-0.099,
		0.0,
	}
	tc, err := BuildParametricToneCurve(5, params)
	if err != nil {
		t.Fatalf("BuildParametricToneCurve(5): %v", err)
	}
	for i := 0; i < 256; i++ {
		n := float32(i) / 255.0
		f1 := uint16(math.Floor(255.0*float64(tc.EvalFloat(n)) + 0.5))
		f2 := uint16(math.Floor(255.0*rec709(float64(i)/255.0) + 0.5))
		if f1 != f2 {
			t.Fatalf("Rec709 at i=%d: f1=%d f2=%d", i, f1, f2)
		}
	}
}

const kNumPoints = 10

func straightLine(x float32) float32 { return float32(0.1 + 0.9*float64(x)) }

func testCurve(t *testing.T, label string, curve *ToneCurve, fn func(float32) float32) {
	t.Helper()
	for i := 0; i < kNumPoints*3; i++ {
		x := float32(i) / float32(kNumPoints*3-1)
		expected := fn(x)
		out := curve.EvalFloat(x)
		if math.Abs(float64(expected)-float64(out)) > floatPrecission {
			t.Fatalf("%s at x=%v: must be %v but is %v", label, x, expected, out)
		}
	}
}

// TestFloatSamples ports CheckFloatSamples.
func TestFloatSamples(t *testing.T) {
	y := make([]float32, kNumPoints)
	for i := 0; i < kNumPoints; i++ {
		x := float32(i) / float32(kNumPoints-1)
		y[i] = straightLine(x)
	}
	curve, err := BuildTabulatedToneCurveFloat(y)
	if err != nil {
		t.Fatalf("BuildTabulatedToneCurveFloat: %v", err)
	}
	testCurve(t, "Float Samples", curve, straightLine)
}

// TestFloatSegments ports CheckFloatSegments.
func TestFloatSegments(t *testing.T) {
	y := make([]float32, kNumPoints)
	seg := make([]CurveSegment, 3)

	seg[0].X0 = -1e22
	seg[0].X1 = 0.1
	seg[0].Type = 6
	seg[0].Params[0] = 1.0
	seg[0].Params[1] = 0.9
	seg[0].Params[2] = 0.0
	seg[0].Params[3] = 0.1
	seg[0].Params[4] = 0.0

	seg[1].X0 = 0.1
	seg[1].X1 = 0.9
	seg[1].Type = 0
	seg[1].NGridPoints = kNumPoints
	seg[1].SampledPoints = y

	for i := 0; i < kNumPoints; i++ {
		x := float32(0.1 + (float64(i)/float64(kNumPoints-1))*(0.9-0.1))
		y[i] = straightLine(x)
	}

	seg[2].X0 = 0.9
	seg[2].X1 = 1e22
	seg[2].Type = 6
	seg[2].Params[0] = 1.0
	seg[2].Params[1] = 0.9
	seg[2].Params[2] = 0.0
	seg[2].Params[3] = 0.1
	seg[2].Params[4] = 0.0

	curve, err := BuildSegmentedToneCurve(seg)
	if err != nil {
		t.Fatalf("BuildSegmentedToneCurve: %v", err)
	}
	testCurve(t, "Float Segmented Curve", curve, straightLine)
}

// ------------------------------------------------- predicates & accessors

func TestPredicates(t *testing.T) {
	lin := mustBuildGamma(t, 1.0)
	if !lin.IsLinear() {
		t.Error("gamma 1.0 should be linear")
	}
	if !lin.IsMonotonic() {
		t.Error("gamma 1.0 should be monotonic")
	}
	if lin.IsDescending() {
		t.Error("gamma 1.0 should not be descending")
	}
	if lin.IsMultisegment() {
		t.Error("gamma 1.0 should be single-segment")
	}
	if lin.ParametricType() != 1 {
		t.Errorf("gamma parametric type: got %d want 1", lin.ParametricType())
	}

	g22 := mustBuildGamma(t, 2.2)
	if g22.IsLinear() {
		t.Error("gamma 2.2 should not be linear")
	}
	if !g22.IsMonotonic() {
		t.Error("gamma 2.2 should be monotonic")
	}

	// Float sampled curve is multisegment (3 segments).
	fc, err := BuildTabulatedToneCurveFloat([]float32{0, 0.5, 1.0})
	if err != nil {
		t.Fatalf("BuildTabulatedToneCurveFloat: %v", err)
	}
	if !fc.IsMultisegment() {
		t.Error("float tabulated curve should be multisegment")
	}
	if fc.ParametricType() != 0 {
		t.Errorf("float tabulated parametric type: got %d want 0", fc.ParametricType())
	}
	if got := fc.EstimatedTableEntries(); got != 4096 {
		t.Errorf("estimated table entries: got %d want 4096", got)
	}
	if len(fc.EstimatedTable()) != 4096 {
		t.Errorf("estimated table len: got %d want 4096", len(fc.EstimatedTable()))
	}
	if fc.GetSegment(0) == nil || fc.GetSegment(1) == nil || fc.GetSegment(2) == nil {
		t.Error("segments 0..2 should be non-nil")
	}
	if fc.GetSegment(3) != nil || fc.GetSegment(-1) != nil {
		t.Error("out-of-range segments should be nil")
	}
}

func TestSmoothToneCurve(t *testing.T) {
	// Build a noisy monotonic table and smooth it.
	tab := make([]uint16, 256)
	for i := range tab {
		v := float64(i) * 65535.0 / 255.0
		if i%2 == 0 {
			v += 200
		} else {
			v -= 200
		}
		if v < 0 {
			v = 0
		}
		if v > 65535 {
			v = 65535
		}
		tab[i] = uint16(v)
	}
	c, err := BuildTabulatedToneCurve16(tab)
	if err != nil {
		t.Fatalf("BuildTabulatedToneCurve16: %v", err)
	}
	// Negative lambda disables sanity checks -> must succeed.
	if err := c.Smooth(-1.0); err != nil {
		t.Fatalf("Smooth(-1.0): %v", err)
	}

	// Linear curve: smoothing is a no-op success.
	lin := mustBuildGamma(t, 1.0)
	if err := lin.Smooth(1.0); err != nil {
		t.Fatalf("Smooth linear: %v", err)
	}
}

func TestDupToneCurve(t *testing.T) {
	fwd := buildSRGBGamma(t)
	dup, err := fwd.Dup()
	if err != nil {
		t.Fatalf("Dup: %v", err)
	}
	for i := 0; i <= 0xffff; i += 7 {
		v := uint16(i)
		if fwd.Eval16(v) != dup.Eval16(v) {
			t.Fatalf("dup mismatch at %x: %x vs %x", v, fwd.Eval16(v), dup.Eval16(v))
		}
	}
	// Ensure independence.
	dup.table16[0] = 0x1234
	if fwd.table16[0] == 0x1234 {
		t.Fatal("Dup is not independent")
	}
}

func TestBuildErrors(t *testing.T) {
	if _, err := BuildParametricToneCurve(42, []float64{1}); err == nil {
		t.Error("unknown parametric type should error")
	}
	if _, err := BuildTabulatedToneCurveFloat(nil); err == nil {
		t.Error("nil float table should error")
	}
	if _, err := BuildTabulatedToneCurve16(nil); err == nil {
		t.Error("empty 16 table should error")
	}
}

// ---------------------------------------------- parametric-curve plug-in

// TestParametricCurvePlugin ports the spirit of CheckParametricCurvePlugin:
// register custom sin/cos/tan parametric types and verify the build context's
// registry (and its duplicates) resolve them, including analytic reversal.
func TestParametricCurvePlugin(t *testing.T) {
	const (
		typeSin int32 = 1000
		typeCos int32 = 1010
		typeTan int32 = 1020
	)

	myFns := func(typ int32, params []float64, r float64) float64 {
		switch typ {
		case typeSin:
			return params[0] * math.Sin(r*math.Pi)
		case -typeSin:
			return math.Asin(r) / (math.Pi * params[0])
		case typeCos:
			return params[0] * math.Cos(r*math.Pi)
		case -typeCos:
			return math.Acos(r) / (math.Pi * params[0])
		}
		return -1.0
	}
	myFns2 := func(typ int32, params []float64, r float64) float64 {
		switch typ {
		case typeTan:
			return params[0] * math.Tan(r*math.Pi)
		case -typeTan:
			return math.Atan(r) / (math.Pi * params[0])
		}
		return -1.0
	}

	ctx, err := NewContext(nil, nil)
	if err != nil {
		t.Fatalf("NewContext: %v", err)
	}
	sinCos := &PluginParametricCurves{
		PluginBase:     PluginBase{Magic: pluginMagicNumber, ExpectedVersion: 2060, Type: pluginParametricCurveSig},
		NFunctions:     2,
		FunctionTypes:  []int32{typeSin, typeCos},
		ParameterCount: []uint32{1, 1},
		Evaluator:      myFns,
	}
	if err := ctx.RegisterPlugins(sinCos); err != nil {
		t.Fatalf("RegisterPlugins: %v", err)
	}

	// Duplicate the context, then add TAN to the copy only.
	cpy, err := ctx.Dup(nil)
	if err != nil {
		t.Fatalf("Dup context: %v", err)
	}
	tanPlugin := &PluginParametricCurves{
		PluginBase:     PluginBase{Magic: pluginMagicNumber, ExpectedVersion: 2060, Type: pluginParametricCurveSig},
		NFunctions:     1,
		FunctionTypes:  []int32{typeTan},
		ParameterCount: []uint32{1},
		Evaluator:      myFns2,
	}
	if err := cpy.RegisterPlugins(tanPlugin); err != nil {
		t.Fatalf("RegisterPlugins tan: %v", err)
	}

	scale := []float64{1.0}
	sinus, err := cpy.BuildParametricToneCurve(typeSin, scale)
	if err != nil {
		t.Fatalf("build sinus: %v", err)
	}
	cosinus, err := cpy.BuildParametricToneCurve(typeCos, scale)
	if err != nil {
		t.Fatalf("build cosinus: %v", err)
	}
	tangent, err := cpy.BuildParametricToneCurve(typeTan, scale)
	if err != nil {
		t.Fatalf("build tangent: %v", err)
	}
	reverseSinus, err := sinus.Reverse()
	if err != nil {
		t.Fatalf("reverse sinus: %v", err)
	}
	reverseCosinus, err := cosinus.Reverse()
	if err != nil {
		t.Fatalf("reverse cosinus: %v", err)
	}

	good := func(label string, got, want float64) {
		if math.Abs(got-want) > 0.001 {
			t.Fatalf("%s: got %v want %v", label, got, want)
		}
	}
	good("sin 0.10", float64(sinus.EvalFloat(0.10)), math.Sin(0.10*math.Pi))
	good("sin 0.60", float64(sinus.EvalFloat(0.60)), math.Sin(0.60*math.Pi))
	good("sin 0.90", float64(sinus.EvalFloat(0.90)), math.Sin(0.90*math.Pi))

	good("cos 0.10", float64(cosinus.EvalFloat(0.10)), math.Cos(0.10*math.Pi))
	good("cos 0.60", float64(cosinus.EvalFloat(0.60)), math.Cos(0.60*math.Pi))
	good("cos 0.90", float64(cosinus.EvalFloat(0.90)), math.Cos(0.90*math.Pi))

	good("tan 0.10", float64(tangent.EvalFloat(0.10)), math.Tan(0.10*math.Pi))
	good("tan 0.60", float64(tangent.EvalFloat(0.60)), math.Tan(0.60*math.Pi))
	good("tan 0.90", float64(tangent.EvalFloat(0.90)), math.Tan(0.90*math.Pi))

	good("asin 0.10", float64(reverseSinus.EvalFloat(0.10)), math.Asin(0.10)/math.Pi)
	good("asin 0.60", float64(reverseSinus.EvalFloat(0.60)), math.Asin(0.60)/math.Pi)
	good("asin 0.90", float64(reverseSinus.EvalFloat(0.90)), math.Asin(0.90)/math.Pi)

	good("acos 0.10", float64(reverseCosinus.EvalFloat(0.10)), math.Acos(0.10)/math.Pi)

	// The original context must NOT know TAN.
	if _, err := ctx.BuildParametricToneCurve(typeTan, scale); err == nil {
		t.Error("original context should not resolve TAN")
	}
	// The default context must not know SIN.
	if _, err := BuildParametricToneCurve(typeSin, scale); err == nil {
		t.Error("default context should not resolve SIN")
	}
}

// ------------------------------------------------------ oracle differential

// oracleCurve16 runs `curve-eval 16 <type> <params...>` over all 65536 inputs.
func oracleCurve16(t *testing.T, typ int32, params []float64) []uint16 {
	t.Helper()
	args := []string{"16", itoa(int(typ))}
	for _, p := range params {
		args = append(args, ftoa(p))
	}
	in := make([]byte, 2*65536)
	for i := 0; i < 65536; i++ {
		binary.LittleEndian.PutUint16(in[2*i:], uint16(i))
	}
	out, err := oracletest.Run("curve-eval", args, in)
	if err != nil {
		t.Fatalf("oracle curve-eval: %v", err)
	}
	if len(out) != len(in) {
		t.Fatalf("oracle returned %d bytes, want %d", len(out), len(in))
	}
	res := make([]uint16, 65536)
	for i := range res {
		res[i] = binary.LittleEndian.Uint16(out[2*i:])
	}
	return res
}

// oracleCurveFloat runs `curve-eval f <type> <params...>` over the given inputs.
func oracleCurveFloat(t *testing.T, typ int32, params []float64, inputs []float32) []float32 {
	t.Helper()
	args := []string{"f", itoa(int(typ))}
	for _, p := range params {
		args = append(args, ftoa(p))
	}
	var buf bytes.Buffer
	for _, v := range inputs {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], math.Float32bits(v))
		buf.Write(b[:])
	}
	out, err := oracletest.Run("curve-eval", args, buf.Bytes())
	if err != nil {
		t.Fatalf("oracle curve-eval f: %v", err)
	}
	if len(out) != len(inputs)*4 {
		t.Fatalf("oracle returned %d bytes, want %d", len(out), len(inputs)*4)
	}
	res := make([]float32, len(inputs))
	for i := range res {
		res[i] = math.Float32frombits(binary.LittleEndian.Uint32(out[4*i:]))
	}
	return res
}

// buildFor builds the Go curve the same way the harness does: type 0 ->
// BuildGamma(params[0]); otherwise BuildParametricToneCurve(type, params).
func buildFor(t *testing.T, typ int32, params []float64) *ToneCurve {
	t.Helper()
	if typ == 0 {
		c, err := BuildGamma(params[0])
		if err != nil {
			t.Fatalf("BuildGamma: %v", err)
		}
		return c
	}
	c, err := BuildParametricToneCurve(typ, params)
	if err != nil {
		t.Fatalf("BuildParametricToneCurve(%d): %v", typ, err)
	}
	return c
}

type oracleCase struct {
	typ    int32
	params []float64
}

func oracleCases() []oracleCase {
	return []oracleCase{
		// Gamma (harness type 0 == cmsBuildGamma).
		{0, []float64{1.0}},
		{0, []float64{1.8}},
		{0, []float64{2.2}},
		{0, []float64{3.0}},
		// Parametric types with 2-3 parameter sets each.
		{1, []float64{2.2}},
		{1, []float64{0.45}},
		{2, []float64{2.2, 1.5, -0.5}},
		{2, []float64{1.8, 1.0, 0.0}},
		{3, []float64{2.2, 1.5, -0.5, 0.3}},
		{3, []float64{2.4, 0.9, 0.1, 0.05}},
		{4, []float64{2.4, 1. / 1.055, 0.055 / 1.055, 1. / 12.92, 0.04045}},
		{4, []float64{2.2, 0.9, 0.05, 0.06}},
		{5, []float64{2.2, 0.7, 0.2, 0.3, 0.1, 0.5, 0.2}},
		{5, []float64{0.45, math.Pow(1.099, 1.0/0.45), 0.0, 4.5, 0.018, -0.099, 0.0}},
		{6, []float64{2.2, 0.7, 0.2, 0.3}},
		{6, []float64{1.0, 0.9, 0.0, 0.1}},
		{7, []float64{2.2, 0.9, 0.9, 0.02, 0.1}},
		{8, []float64{0.9, 0.9, 1.02, 0.1, 0.2}},
		{108, []float64{1.9}},
		{108, []float64{3.2}},
		{109, []float64{2.5}},
	}
}

// TestOracleEval16 requires bit-exact equality over all 65536 16-bit inputs.
func TestOracleEval16(t *testing.T) {
	oracletest.Skip(t)
	for _, tc := range oracleCases() {
		tc := tc
		t.Run(caseName(tc), func(t *testing.T) {
			want := oracleCurve16(t, tc.typ, tc.params)
			c := buildFor(t, tc.typ, tc.params)
			for i := 0; i < 65536; i++ {
				got := c.Eval16(uint16(i))
				if got != want[i] {
					t.Fatalf("type=%d in=%d: got %d want %d", tc.typ, i, got, want[i])
				}
			}
		})
	}
}

// TestOracleEvalFloat compares a dense sweep [-0.1, 1.1] with the oracle. The
// harness's float path routes through the 16-bit table for tabulated curves,
// but parametric/gamma curves evaluate the segment analytically; equality is
// asserted bit-exact where possible, otherwise within 1e-6 absolute.
func TestOracleEvalFloat(t *testing.T) {
	oracletest.Skip(t)

	const n = 12001
	inputs := make([]float32, n)
	for i := 0; i < n; i++ {
		inputs[i] = float32(-0.1 + 1.2*float64(i)/float64(n-1))
	}

	for _, tc := range oracleCases() {
		tc := tc
		t.Run(caseName(tc), func(t *testing.T) {
			want := oracleCurveFloat(t, tc.typ, tc.params, inputs)
			c := buildFor(t, tc.typ, tc.params)

			exact := true
			var maxAbs float64
			for i, x := range inputs {
				got := c.EvalFloat(x)
				if got != want[i] {
					exact = false
				}
				d := math.Abs(float64(got) - float64(want[i]))
				if d > maxAbs {
					maxAbs = d
				}
				if d > 1e-6 {
					t.Fatalf("type=%d x=%v: got %v want %v (|d|=%g)", tc.typ, x, got, want[i], d)
				}
			}
			if exact {
				t.Logf("type=%d: bit-exact over %d float samples", tc.typ, n)
			} else {
				t.Logf("type=%d: within %g abs over %d float samples", tc.typ, maxAbs, n)
			}
		})
	}
}

func itoa(v int) string { return strconv.Itoa(v) }

// ftoa formats with 17 significant digits, which round-trips a float64 exactly
// through the oracle's strtod.
func ftoa(v float64) string { return strconv.FormatFloat(v, 'g', 17, 64) }

func caseName(tc oracleCase) string {
	return "type" + itoa(int(tc.typ)) + "_" + itoa(len(tc.params)) + "p_" + itoa(int(tc.params[0]*1000))
}

// -------------------------------------------------------------- benchmarks

func BenchmarkEvalToneCurve16(b *testing.B) {
	c, err := BuildGamma(2.2)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	var sink uint16
	for i := 0; i < b.N; i++ {
		sink += c.Eval16(uint16(i))
	}
	_ = sink
}

func BenchmarkEvalToneCurveFloat(b *testing.B) {
	c, err := BuildParametricToneCurve(4,
		[]float64{2.4, 1. / 1.055, 0.055 / 1.055, 1. / 12.92, 0.04045})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	var sink float32
	for i := 0; i < b.N; i++ {
		sink += c.EvalFloat(float32(i%1000) / 1000.0)
	}
	_ = sink
}
