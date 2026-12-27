package lcms

import (
	"math"
	"testing"
)

// ---- helpers mirroring the testbed's IsGood* predicates ----

func isGoodWordPrec(a, b uint16, maxErr int) bool {
	d := int(a) - int(b)
	if d < 0 {
		d = -d
	}
	return d <= maxErr
}

// ---- stage builders mirroring the testbed helpers ----

func addIdentityMatrix(t *testing.T, lut *Pipeline) {
	t.Helper()
	identity := []float64{
		1, 0, 0,
		0, 1, 0,
		0, 0, 1,
	}
	mpe, err := StageAllocMatrix(3, 3, identity, nil)
	if err != nil {
		t.Fatalf("StageAllocMatrix: %v", err)
	}
	if err := lut.InsertStage(AtEnd, mpe); err != nil {
		t.Fatalf("InsertStage matrix: %v", err)
	}
}

func addIdentityCLUTfloat(t *testing.T, lut *Pipeline) {
	t.Helper()
	table := []float32{
		0, 0, 0,
		0, 0, 1.0,
		0, 1.0, 0,
		0, 1.0, 1.0,
		1.0, 0, 0,
		1.0, 0, 1.0,
		1.0, 1.0, 0,
		1.0, 1.0, 1.0,
	}
	mpe, err := StageAllocCLutFloat(2, 3, 3, table)
	if err != nil {
		t.Fatalf("StageAllocCLutFloat: %v", err)
	}
	if err := lut.InsertStage(AtEnd, mpe); err != nil {
		t.Fatalf("InsertStage clutf: %v", err)
	}
}

func addIdentityCLUT16(t *testing.T, lut *Pipeline) {
	t.Helper()
	table := []uint16{
		0, 0, 0,
		0, 0, 0xffff,
		0, 0xffff, 0,
		0, 0xffff, 0xffff,
		0xffff, 0, 0,
		0xffff, 0, 0xffff,
		0xffff, 0xffff, 0,
		0xffff, 0xffff, 0xffff,
	}
	mpe, err := StageAllocCLut16bit(2, 3, 3, table)
	if err != nil {
		t.Fatalf("StageAllocCLut16bit: %v", err)
	}
	if err := lut.InsertStage(AtEnd, mpe); err != nil {
		t.Fatalf("InsertStage clut16: %v", err)
	}
}

func add3GammaCurves(t *testing.T, lut *Pipeline, gamma float64) {
	t.Helper()
	id, err := BuildGamma(gamma)
	if err != nil {
		t.Fatalf("BuildGamma: %v", err)
	}
	mpe, err := StageAllocToneCurves(3, []*ToneCurve{id, id, id})
	if err != nil {
		t.Fatalf("StageAllocToneCurves: %v", err)
	}
	if err := lut.InsertStage(AtEnd, mpe); err != nil {
		t.Fatalf("InsertStage curves: %v", err)
	}
}

// checkFloatLUT ports CheckFloatLUT.
func checkFloatLUT(t *testing.T, lut *Pipeline) bool {
	t.Helper()
	var inf, outf [3]float32
	n1 := 0
	for j := 0; j < 65535; j++ {
		inf[0], inf[1], inf[2] = float32(j)/65535.0, float32(j)/65535.0, float32(j)/65535.0
		lut.EvalFloat(inf[:], outf[:])
		for i := 0; i < 3; i++ {
			af := int(math.Floor(float64(outf[i])*65535.0 + 0.5))
			if af != j {
				n1++
			}
		}
	}
	return n1 == 0
}

// check16LUT ports Check16LUT.
func check16LUT(t *testing.T, lut *Pipeline) bool {
	t.Helper()
	var inw, outw [3]uint16
	n2 := 0
	for j := 0; j < 65535; j++ {
		inw[0], inw[1], inw[2] = uint16(j), uint16(j), uint16(j)
		lut.Eval16(inw[:], outw[:])
		for i := 0; i < 3; i++ {
			if int(outw[i]) != j {
				n2++
			}
		}
	}
	return n2 == 0
}

// checkStagesLUT ports CheckStagesLUT.
func checkStagesLUT(lut *Pipeline, expectedStages uint32) bool {
	return lut.InputChannelsCount() == 3 && lut.OutputChannelsCount() == 3 && lut.StageCount() == expectedStages
}

func checkFullLUT(t *testing.T, lut *Pipeline, expectedStages uint32) {
	t.Helper()
	if !checkStagesLUT(lut, expectedStages) {
		t.Fatalf("stage check failed: in=%d out=%d stages=%d want %d",
			lut.InputChannelsCount(), lut.OutputChannelsCount(), lut.StageCount(), expectedStages)
	}
	if !check16LUT(t, lut) {
		t.Fatal("16-bit identity LUT check failed")
	}
	if !checkFloatLUT(t, lut) {
		t.Fatal("float identity LUT check failed")
	}
}

func TestCheckLUTcreation(t *testing.T) {
	lut, err := PipelineAlloc(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	n1 := lut.StageCount()
	lut2, err := lut.Dup()
	if err != nil {
		t.Fatal(err)
	}
	n2 := lut2.StageCount()
	if n1 != 0 || n2 != 0 {
		t.Fatalf("stage counts: n1=%d n2=%d, want 0,0", n1, n2)
	}
}

func newLUT33(t *testing.T) *Pipeline {
	t.Helper()
	lut, err := PipelineAlloc(3, 3)
	if err != nil {
		t.Fatal(err)
	}
	return lut
}

func TestCheck1StageLUT(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	checkFullLUT(t, lut, 1)
}

func TestCheck2StageLUT(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	addIdentityCLUTfloat(t, lut)
	checkFullLUT(t, lut, 2)
}

func TestCheck2Stage16LUT(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	addIdentityCLUT16(t, lut)
	checkFullLUT(t, lut, 2)
}

func TestCheck3StageLUT(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	addIdentityCLUTfloat(t, lut)
	add3GammaCurves(t, lut, 1.0)
	checkFullLUT(t, lut, 3)
}

func TestCheck3Stage16LUT(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	addIdentityCLUT16(t, lut)
	add3GammaCurves(t, lut, 1.0)
	checkFullLUT(t, lut, 3)
}

func TestCheck4StageLUT(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	addIdentityCLUTfloat(t, lut)
	add3GammaCurves(t, lut, 1.0)
	addIdentityMatrix(t, lut)
	checkFullLUT(t, lut, 4)
}

func TestCheck4Stage16LUT(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	addIdentityCLUT16(t, lut)
	add3GammaCurves(t, lut, 1.0)
	addIdentityMatrix(t, lut)
	checkFullLUT(t, lut, 4)
}

func TestCheck5StageLUT(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	addIdentityCLUTfloat(t, lut)
	add3GammaCurves(t, lut, 1.0)
	addIdentityMatrix(t, lut)
	add3GammaCurves(t, lut, 1.0)
	checkFullLUT(t, lut, 5)
}

func TestCheck5Stage16LUT(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	addIdentityCLUT16(t, lut)
	add3GammaCurves(t, lut, 1.0)
	addIdentityMatrix(t, lut)
	add3GammaCurves(t, lut, 1.0)
	checkFullLUT(t, lut, 5)
}

func TestCheck6StageLUT(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	add3GammaCurves(t, lut, 1.0)
	addIdentityCLUTfloat(t, lut)
	add3GammaCurves(t, lut, 1.0)
	addIdentityMatrix(t, lut)
	add3GammaCurves(t, lut, 1.0)
	checkFullLUT(t, lut, 6)
}

func TestCheck6Stage16LUT(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	add3GammaCurves(t, lut, 1.0)
	addIdentityCLUT16(t, lut)
	add3GammaCurves(t, lut, 1.0)
	addIdentityMatrix(t, lut)
	add3GammaCurves(t, lut, 1.0)
	checkFullLUT(t, lut, 6)
}

// ---- Lab/XYZ converter stage pipelines (CheckLab2LabLUT etc.) ----

func TestCheckLab2LabLUT(t *testing.T) {
	lut := newLUT33(t)
	if err := lut.InsertStage(AtEnd, defaultContext.stageAllocLab2XYZ()); err != nil {
		t.Fatal(err)
	}
	if err := lut.InsertStage(AtEnd, defaultContext.stageAllocXYZ2Lab()); err != nil {
		t.Fatal(err)
	}
	if !checkFloatLUT(t, lut) || !checkStagesLUT(lut, 2) {
		t.Fatal("Lab->XYZ->Lab round trip failed")
	}
}

func TestCheckXYZ2XYZLUT(t *testing.T) {
	lut := newLUT33(t)
	if err := lut.InsertStage(AtEnd, defaultContext.stageAllocXYZ2Lab()); err != nil {
		t.Fatal(err)
	}
	if err := lut.InsertStage(AtEnd, defaultContext.stageAllocLab2XYZ()); err != nil {
		t.Fatal(err)
	}
	if !checkFloatLUT(t, lut) || !checkStagesLUT(lut, 2) {
		t.Fatal("XYZ->Lab->XYZ round trip failed")
	}
}

func TestCheckLab2LabMatLUT(t *testing.T) {
	lut := newLUT33(t)
	if err := lut.InsertStage(AtEnd, defaultContext.stageAllocLab2XYZ()); err != nil {
		t.Fatal(err)
	}
	addIdentityMatrix(t, lut)
	if err := lut.InsertStage(AtEnd, defaultContext.stageAllocXYZ2Lab()); err != nil {
		t.Fatal(err)
	}
	if !checkFloatLUT(t, lut) || !checkStagesLUT(lut, 3) {
		t.Fatal("Lab->XYZ->mat->Lab round trip failed")
	}
}

// ---- N-D CLUT pipeline interpolation checks (Check3Dinterp .. Check8DinterpGranular) ----

func fn8D1(a1, a2, a3, a4, a5, a6, a7, a8 uint16, m uint32) uint16 {
	return uint16((uint32(a1) + uint32(a2) + uint32(a3) + uint32(a4) + uint32(a5) + uint32(a6) + uint32(a7) + uint32(a8)) / m)
}
func fn8D2(a1, a2, a3, a4, a5, a6, a7, a8 uint16, m uint32) uint16 {
	return uint16((uint32(a1) + 3*uint32(a2) + 3*uint32(a3) + uint32(a4) + uint32(a5) + uint32(a6) + uint32(a7) + uint32(a8)) / (m + 4))
}
func fn8D3(a1, a2, a3, a4, a5, a6, a7, a8 uint16, m uint32) uint16 {
	return uint16((3*uint32(a1) + 2*uint32(a2) + 3*uint32(a3) + uint32(a4) + uint32(a5) + uint32(a6) + uint32(a7) + uint32(a8)) / (m + 5))
}

func samplerND(n uint32) Sampler16 {
	return func(in, out []uint16, cargo any) bool {
		var a [8]uint16
		for i := uint32(0); i < n && int(i) < len(in); i++ {
			a[i] = in[i]
		}
		out[0] = fn8D1(a[0], a[1], a[2], a[3], a[4], a[5], a[6], a[7], n)
		out[1] = fn8D2(a[0], a[1], a[2], a[3], a[4], a[5], a[6], a[7], n)
		out[2] = fn8D3(a[0], a[1], a[2], a[3], a[4], a[5], a[6], a[7], n)
		return true
	}
}

func checkOneND(t *testing.T, lut *Pipeline, n uint32, in []uint16) bool {
	t.Helper()
	var out1, out2 [3]uint16
	lut.Eval16(in, out1[:])
	samplerND(n)(in, out2[:], nil)
	for i := 0; i < 3; i++ {
		if !isGoodWordPrec(out1[i], out2[i], 2) {
			t.Errorf("channel %d: got %d want %d (in=%v)", i, out1[i], out2[i], in)
			return false
		}
	}
	return true
}

func buildSampledLUT(t *testing.T, nIn uint32, dims []uint32) *Pipeline {
	t.Helper()
	lut, err := PipelineAlloc(nIn, 3)
	if err != nil {
		t.Fatal(err)
	}
	mpe, err := StageAllocCLut16bitGranular(dims, nIn, 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !mpe.SampleCLut16bit(samplerND(nIn), nil, 0) {
		t.Fatal("SampleCLut16bit failed")
	}
	if err := lut.InsertStage(AtBegin, mpe); err != nil {
		t.Fatal(err)
	}
	return lut
}

func uniform(n uint32, in uint32) []uint32 {
	d := make([]uint32, in)
	for i := range d {
		d[i] = n
	}
	return d
}

func TestCheck3Dinterp(t *testing.T) {
	lut := buildSampledLUT(t, 3, uniform(9, 3))
	vecs := [][]uint16{
		{0, 0, 0}, {0xffff, 0xffff, 0xffff},
		{0x8080, 0x8080, 0x8080}, {0x0000, 0xFE00, 0x80FF},
		{0x1111, 0x2222, 0x3333}, {0x0000, 0x0012, 0x0013},
		{0x3141, 0x1415, 0x1592}, {0xFF00, 0xFF01, 0xFF12},
	}
	for _, v := range vecs {
		checkOneND(t, lut, 3, v)
	}
}

func TestCheck3DinterpGranular(t *testing.T) {
	lut := buildSampledLUT(t, 3, []uint32{7, 8, 9})
	vecs := [][]uint16{
		{0, 0, 0}, {0xffff, 0xffff, 0xffff},
		{0x8080, 0x8080, 0x8080}, {0x0000, 0xFE00, 0x80FF},
		{0x1111, 0x2222, 0x3333}, {0x0000, 0x0012, 0x0013},
		{0x3141, 0x1415, 0x1592}, {0xFF00, 0xFF01, 0xFF12},
	}
	for _, v := range vecs {
		checkOneND(t, lut, 3, v)
	}
}

func TestCheck4Dinterp(t *testing.T) {
	lut := buildSampledLUT(t, 4, uniform(9, 4))
	vecs := [][]uint16{
		{0, 0, 0, 0}, {0xffff, 0xffff, 0xffff, 0xffff},
		{0x8080, 0x8080, 0x8080, 0x8080}, {0x0000, 0xFE00, 0x80FF, 0x8888},
		{0x1111, 0x2222, 0x3333, 0x4444}, {0x0000, 0x0012, 0x0013, 0x0014},
		{0x3141, 0x1415, 0x1592, 0x9261}, {0xFF00, 0xFF01, 0xFF12, 0xFF13},
	}
	for _, v := range vecs {
		checkOneND(t, lut, 4, v)
	}
}

func TestCheck4DinterpGranular(t *testing.T) {
	lut := buildSampledLUT(t, 4, []uint32{9, 8, 7, 6})
	vecs := [][]uint16{
		{0, 0, 0, 0}, {0xffff, 0xffff, 0xffff, 0xffff},
		{0x8080, 0x8080, 0x8080, 0x8080}, {0x0000, 0xFE00, 0x80FF, 0x8888},
		{0x1111, 0x2222, 0x3333, 0x4444}, {0x0000, 0x0012, 0x0013, 0x0014},
		{0x3141, 0x1415, 0x1592, 0x9261}, {0xFF00, 0xFF01, 0xFF12, 0xFF13},
	}
	for _, v := range vecs {
		checkOneND(t, lut, 4, v)
	}
}

func TestCheck5DinterpGranular(t *testing.T) {
	lut := buildSampledLUT(t, 5, []uint32{3, 2, 2, 2, 2})
	vecs := [][]uint16{
		{0, 0, 0, 0, 0}, {0xffff, 0xffff, 0xffff, 0xffff, 0xffff},
		{0x8080, 0x8080, 0x8080, 0x8080, 0x1234}, {0x0000, 0xFE00, 0x80FF, 0x8888, 0x8078},
		{0x1111, 0x2222, 0x3333, 0x4444, 0x1455}, {0x0000, 0x0012, 0x0013, 0x0014, 0x2333},
		{0x3141, 0x1415, 0x1592, 0x9261, 0x4567}, {0xFF00, 0xFF01, 0xFF12, 0xFF13, 0xF344},
	}
	for _, v := range vecs {
		checkOneND(t, lut, 5, v)
	}
}

func TestCheck6DinterpGranular(t *testing.T) {
	lut := buildSampledLUT(t, 6, []uint32{4, 3, 3, 2, 2, 2})
	vecs := [][]uint16{
		{0, 0, 0, 0, 0, 0}, {0xffff, 0xffff, 0xffff, 0xffff, 0xffff, 0xffff},
		{0x8080, 0x8080, 0x8080, 0x8080, 0x1234, 0x1122}, {0x0000, 0xFE00, 0x80FF, 0x8888, 0x8078, 0x2233},
		{0x1111, 0x2222, 0x3333, 0x4444, 0x1455, 0x3344}, {0x0000, 0x0012, 0x0013, 0x0014, 0x2333, 0x4455},
		{0x3141, 0x1415, 0x1592, 0x9261, 0x4567, 0x5566}, {0xFF00, 0xFF01, 0xFF12, 0xFF13, 0xF344, 0x6677},
	}
	for _, v := range vecs {
		checkOneND(t, lut, 6, v)
	}
}

func TestCheck7DinterpGranular(t *testing.T) {
	lut := buildSampledLUT(t, 7, []uint32{4, 3, 3, 2, 2, 2, 2})
	vecs := [][]uint16{
		{0, 0, 0, 0, 0, 0, 0}, {0xffff, 0xffff, 0xffff, 0xffff, 0xffff, 0xffff, 0xffff},
		{0x8080, 0x8080, 0x8080, 0x8080, 0x1234, 0x1122, 0x0056},
		{0x0000, 0xFE00, 0x80FF, 0x8888, 0x8078, 0x2233, 0x0088},
		{0x1111, 0x2222, 0x3333, 0x4444, 0x1455, 0x3344, 0x1987},
		{0x0000, 0x0012, 0x0013, 0x0014, 0x2333, 0x4455, 0x9988},
		{0x3141, 0x1415, 0x1592, 0x9261, 0x4567, 0x5566, 0xfe56},
		{0xFF00, 0xFF01, 0xFF12, 0xFF13, 0xF344, 0x6677, 0xbabe},
	}
	for _, v := range vecs {
		checkOneND(t, lut, 7, v)
	}
}

func TestCheck8DinterpGranular(t *testing.T) {
	lut := buildSampledLUT(t, 8, []uint32{4, 3, 3, 2, 2, 2, 2, 2})
	vecs := [][]uint16{
		{0, 0, 0, 0, 0, 0, 0, 0}, {0xffff, 0xffff, 0xffff, 0xffff, 0xffff, 0xffff, 0xffff, 0xffff},
		{0x8080, 0x8080, 0x8080, 0x8080, 0x1234, 0x1122, 0x0056, 0x0011},
		{0x0000, 0xFE00, 0x80FF, 0x8888, 0x8078, 0x2233, 0x0088, 0x2020},
		{0x1111, 0x2222, 0x3333, 0x4444, 0x1455, 0x3344, 0x1987, 0x4532},
		{0x0000, 0x0012, 0x0013, 0x0014, 0x2333, 0x4455, 0x9988, 0x1200},
		{0x3141, 0x1415, 0x1592, 0x9261, 0x4567, 0x5566, 0xfe56, 0x6666},
		{0xFF00, 0xFF01, 0xFF12, 0xFF13, 0xF344, 0x6677, 0xbabe, 0xface},
	}
	for _, v := range vecs {
		checkOneND(t, lut, 8, v)
	}
}

// ---- Reverse interpolation (CheckReverseInterpolation3x3 / 4x3) ----

func TestCheckReverseInterpolation3x3(t *testing.T) {
	table := []uint16{
		0, 0, 0,
		0, 0, 0xffff,
		0, 0xffff, 0,
		0, 0xffff, 0xffff,
		0xffff, 0, 0,
		0xffff, 0, 0xffff,
		0xffff, 0xffff, 0,
		0xffff, 0xffff, 0xffff,
	}
	lut, err := PipelineAlloc(3, 3)
	if err != nil {
		t.Fatal(err)
	}
	clut, err := StageAllocCLut16bit(2, 3, 3, table)
	if err != nil {
		t.Fatal(err)
	}
	if err := lut.InsertStage(AtBegin, clut); err != nil {
		t.Fatal(err)
	}

	var target, result, hint [4]float32
	lut.EvalReverseFloat(target[:], result[:], nil)
	if result[0] != 0 || result[1] != 0 || result[2] != 0 {
		t.Fatalf("reverse interpolation didn't find zero: %v", result[:3])
	}

	var max float32
	for i := 0; i <= 100; i++ {
		in := float32(i) / 100.0
		target[0], target[1], target[2] = in, 0, 0
		lut.EvalReverseFloat(target[:], result[:], hint[:])
		err := float32(math.Abs(float64(in - result[0])))
		if err > max {
			max = err
		}
		copy(hint[:], result[:])
	}
	if float64(max) > floatPrecission {
		t.Fatalf("reverse 3x3 max err %g > %g", max, floatPrecission)
	}
}

func TestCheckReverseInterpolation4x3(t *testing.T) {
	table := []uint16{
		0, 0, 0, 0, 0, 0,
		0, 0, 0xffff, 0, 0, 0xffff,
		0, 0xffff, 0, 0, 0xffff, 0,
		0, 0xffff, 0xffff, 0, 0xffff, 0xffff,
		0xffff, 0, 0, 0xffff, 0, 0,
		0xffff, 0, 0xffff, 0xffff, 0, 0xffff,
		0xffff, 0xffff, 0, 0xffff, 0xffff, 0,
		0xffff, 0xffff, 0xffff, 0xffff, 0xffff, 0xffff,
	}
	lut, err := PipelineAlloc(4, 3)
	if err != nil {
		t.Fatal(err)
	}
	clut, err := StageAllocCLut16bit(2, 4, 3, table)
	if err != nil {
		t.Fatal(err)
	}
	if err := lut.InsertStage(AtBegin, clut); err != nil {
		t.Fatal(err)
	}

	var target, result, hint [4]float32

	// Feasibility of the forward 4->3.
	for i := 0; i <= 100; i++ {
		target[0] = float32(i) / 100.0
		target[1] = target[0]
		target[2] = 0
		target[3] = 12
		lut.EvalFloat(target[:], result[:])
		for k := 0; k < 3; k++ {
			if math.Abs(float64(target[k]-result[k])) > floatPrecission {
				t.Fatalf("4->3 feasibility channel %d: %g vs %g", k, target[k], result[k])
			}
		}
	}

	// Zero.
	target[0], target[1], target[2], target[3] = 0, 0, 0, 0
	hint[0], hint[1], hint[2] = 0.1, 0.1, 0.1
	lut.EvalReverseFloat(target[:], result[:], hint[:])
	if result[0] != 0 || result[1] != 0 || result[2] != 0 || result[3] != 0 {
		t.Fatalf("reverse 4x3 didn't find zero: %v", result)
	}

	// Find CMY.
	var max float32
	for i := 0; i <= 100; i++ {
		in := float32(i) / 100.0
		target[0], target[1], target[2] = in, 0, 0
		lut.EvalReverseFloat(target[:], result[:], hint[:])
		err := float32(math.Abs(float64(in - result[0])))
		if err > max {
			max = err
		}
		copy(hint[:], result[:])
	}
	if float64(max) > floatPrecission {
		t.Fatalf("reverse 4x3 max err %g > %g", max, floatPrecission)
	}
}

// ---- Matrix stage offset behaviour ----

func TestMatrixStageOffset(t *testing.T) {
	matrix := []float64{1, 0, 0, 0, 1, 0, 0, 0, 1}
	offset := []float64{0.1, 0.2, 0.3}
	mpe, err := StageAllocMatrix(3, 3, matrix, offset)
	if err != nil {
		t.Fatal(err)
	}
	lut := newLUT33(t)
	if err := lut.InsertStage(AtEnd, mpe); err != nil {
		t.Fatal(err)
	}
	in := []float32{0.5, 0.5, 0.5}
	var out [3]float32
	lut.EvalFloat(in, out[:])
	want := []float32{0.6, 0.7, 0.8}
	for i := 0; i < 3; i++ {
		if math.Abs(float64(out[i]-want[i])) > 1e-6 {
			t.Fatalf("channel %d: got %g want %g", i, out[i], want[i])
		}
	}

	// Retrieve stored payload.
	d, o := mpe.MatrixData()
	if len(d) != 9 || len(o) != 3 || o[2] != 0.3 {
		t.Fatalf("matrix payload wrong: double=%v offset=%v", d, o)
	}
}

// ---- Pipeline cat / insert / unlink / dup semantics ----

func TestPipelineCatChannelMismatch(t *testing.T) {
	l1 := newLUT33(t)
	addIdentityMatrix(t, l1)

	l2, err := PipelineAlloc(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	m, err := StageAllocMatrix(1, 1, []float64{1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := l2.InsertStage(AtEnd, m); err != nil {
		t.Fatal(err)
	}

	if err := l1.Cat(l2); err == nil {
		t.Fatal("expected channel-mismatch error from Cat, got nil")
	}
}

func TestPipelineCatOK(t *testing.T) {
	l1 := newLUT33(t)
	addIdentityMatrix(t, l1)
	l2 := newLUT33(t)
	addIdentityCLUT16(t, l2)

	if err := l1.Cat(l2); err != nil {
		t.Fatalf("Cat: %v", err)
	}
	if l1.StageCount() != 2 {
		t.Fatalf("stage count %d, want 2", l1.StageCount())
	}
	if !check16LUT(t, l1) {
		t.Fatal("concatenated identity LUT not identity")
	}
}

func TestPipelineInsertUnlink(t *testing.T) {
	lut := newLUT33(t)
	m1, _ := StageAllocMatrix(3, 3, []float64{1, 0, 0, 0, 1, 0, 0, 0, 1}, nil)
	c1, _ := StageAllocCLut16bit(2, 3, 3, nil)
	// Insert c1 at end then m1 at begin => order [m1, c1].
	if err := lut.InsertStage(AtEnd, c1); err != nil {
		t.Fatal(err)
	}
	if err := lut.InsertStage(AtBegin, m1); err != nil {
		t.Fatal(err)
	}
	if lut.GetPtrToFirstStage() != m1 || lut.GetPtrToLastStage() != c1 {
		t.Fatal("unexpected stage order after inserts")
	}
	if lut.StageCount() != 2 {
		t.Fatalf("stage count %d, want 2", lut.StageCount())
	}

	// Unlink from begin returns m1.
	got := lut.UnlinkStage(AtBegin)
	if got != m1 {
		t.Fatal("UnlinkStage(AtBegin) returned wrong stage")
	}
	if lut.StageCount() != 1 || lut.GetPtrToFirstStage() != c1 {
		t.Fatal("state wrong after unlink begin")
	}

	// Unlink from end returns c1, leaving empty.
	got = lut.UnlinkStage(AtEnd)
	if got != c1 {
		t.Fatal("UnlinkStage(AtEnd) returned wrong stage")
	}
	if lut.StageCount() != 0 {
		t.Fatalf("stage count %d, want 0", lut.StageCount())
	}
	if lut.UnlinkStage(AtBegin) != nil {
		t.Fatal("UnlinkStage on empty pipeline should return nil")
	}
}

func TestPipelineDupIsolation(t *testing.T) {
	// A CLUT sampled to a non-identity function; dup then mutate original.
	lut, err := PipelineAlloc(3, 3)
	if err != nil {
		t.Fatal(err)
	}
	mpe, err := StageAllocCLut16bit(9, 3, 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	mpe.SampleCLut16bit(samplerND(3), nil, 0)
	if err := lut.InsertStage(AtBegin, mpe); err != nil {
		t.Fatal(err)
	}

	dup, err := lut.Dup()
	if err != nil {
		t.Fatal(err)
	}

	in := []uint16{0x3141, 0x1415, 0x1592}
	var a, b [3]uint16
	lut.Eval16(in, a[:])
	dup.Eval16(in, b[:])
	if a != b {
		t.Fatalf("dup differs from original before mutation: %v vs %v", a, b)
	}

	// Mutate the original's CLUT by re-sampling with a zero function.
	zero := func(in, out []uint16, cargo any) bool { out[0], out[1], out[2] = 0, 0, 0; return true }
	mpe.SampleCLut16bit(Sampler16(zero), nil, 0)

	var a2, b2 [3]uint16
	lut.Eval16(in, a2[:])
	dup.Eval16(in, b2[:])
	if a2 == a {
		t.Fatal("mutation did not affect the original")
	}
	if b2 != b {
		t.Fatalf("mutation leaked into the dup: %v vs %v", b2, b)
	}
}

func TestCheckAndRetrieveStages(t *testing.T) {
	lut := newLUT33(t)
	addIdentityMatrix(t, lut)
	addIdentityCLUT16(t, lut)

	stages, ok := lut.CheckAndRetrieveStages(SigMatrixElemType, SigCLutElemType)
	if !ok || len(stages) != 2 {
		t.Fatalf("CheckAndRetrieveStages match failed: ok=%v n=%d", ok, len(stages))
	}
	if stages[0].StageType() != SigMatrixElemType || stages[1].StageType() != SigCLutElemType {
		t.Fatal("wrong stage types returned")
	}
	if _, ok := lut.CheckAndRetrieveStages(SigCLutElemType, SigMatrixElemType); ok {
		t.Fatal("mismatched type order should not match")
	}
	if _, ok := lut.CheckAndRetrieveStages(SigMatrixElemType); ok {
		t.Fatal("wrong count should not match")
	}
}

// ---- Space slicing (samp.go) ----

func TestSliceSpace16(t *testing.T) {
	dims := []uint32{3, 3, 3}
	var count int
	var last [3]uint16
	ok := SliceSpace16(3, dims, func(in, out []uint16, cargo any) bool {
		if out != nil {
			t.Fatal("SliceSpace16 should pass a nil output")
		}
		count++
		last[0], last[1], last[2] = in[0], in[1], in[2]
		return true
	}, nil)
	if !ok {
		t.Fatal("SliceSpace16 returned false")
	}
	if count != 27 {
		t.Fatalf("visited %d knots, want 27", count)
	}
	// Last knot is the all-max corner (each colorant quantized to 0xffff).
	if last != [3]uint16{0xffff, 0xffff, 0xffff} {
		t.Fatalf("last knot %v, want all 0xffff", last)
	}
}

func TestSliceSpaceFloat(t *testing.T) {
	dims := []uint32{2, 2, 2, 2}
	var count int
	ok := SliceSpaceFloat(4, dims, func(in, out []float32, cargo any) bool {
		count++
		return true
	}, nil)
	if !ok {
		t.Fatal("SliceSpaceFloat returned false")
	}
	if count != 16 {
		t.Fatalf("visited %d knots, want 16", count)
	}
}

func TestSliceSpaceAbort(t *testing.T) {
	dims := []uint32{4, 4}
	var count int
	ok := SliceSpace16(2, dims, func(in, out []uint16, cargo any) bool {
		count++
		return count < 3 // abort on the third knot
	}, nil)
	if ok {
		t.Fatal("expected SliceSpace16 to report the abort")
	}
	if count != 3 {
		t.Fatalf("aborted after %d knots, want 3", count)
	}
}

// ---- Zero-allocation & benchmark for the throughput evaluator ----

func build3StageEvalLUT(t testing.TB) *Pipeline {
	lut, err := PipelineAlloc(3, 3)
	if err != nil {
		t.Fatal(err)
	}
	m1, err := StageAllocMatrix(3, 3, []float64{1, 0, 0, 0, 1, 0, 0, 0, 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	clut, err := StageAllocCLut16bit(9, 3, 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	clut.SampleCLut16bit(samplerND(3), nil, 0)
	m2, err := StageAllocMatrix(3, 3, []float64{1, 0, 0, 0, 1, 0, 0, 0, 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []*Stage{m1, clut, m2} {
		if err := lut.InsertStage(AtEnd, s); err != nil {
			t.Fatal(err)
		}
	}
	return lut
}

func TestPipelineEval16ZeroAlloc(t *testing.T) {
	lut := build3StageEvalLUT(t)
	in := []uint16{0x2000, 0x8000, 0xC000}
	var out [3]uint16
	allocs := testing.AllocsPerRun(200, func() {
		lut.Eval16(in, out[:])
	})
	if allocs != 0 {
		t.Fatalf("PipelineEval16 steady state allocations = %g, want 0", allocs)
	}
}

func TestPipelineEvalFloatZeroAlloc(t *testing.T) {
	lut := build3StageEvalLUT(t)
	in := []float32{0.125, 0.5, 0.75}
	var out [3]float32
	allocs := testing.AllocsPerRun(200, func() {
		lut.EvalFloat(in, out[:])
	})
	if allocs != 0 {
		t.Fatalf("PipelineEvalFloat steady state allocations = %g, want 0", allocs)
	}
}

func BenchmarkPipelineEval16(b *testing.B) {
	lut := build3StageEvalLUT(b)
	in := []uint16{0x2000, 0x8000, 0xC000}
	var out [3]uint16
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		lut.Eval16(in, out[:])
	}
}

func BenchmarkPipelineEvalFloat(b *testing.B) {
	lut := build3StageEvalLUT(b)
	in := []float32{0.125, 0.5, 0.75}
	var out [3]float32
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		lut.EvalFloat(in, out[:])
	}
}

// FuzzPipelineCLut exercises the CLUT constructor, sampler and pipeline
// evaluators with adversarial dimension / channel counts, asserting the library
// never panics and bounds-checks the geometry (the caps mirror C's
// MAX_INPUT_DIMENSIONS / cmsMAXCHANNELS guards). Inputs are kept small so a
// malformed geometry cannot drive an unbounded allocation.
func FuzzPipelineCLut(f *testing.F) {
	f.Add(uint8(3), uint8(3), uint8(9), uint16(0x8080))
	f.Add(uint8(4), uint8(3), uint8(2), uint16(0))
	f.Add(uint8(1), uint8(1), uint8(5), uint16(0xffff))
	f.Add(uint8(17), uint8(20), uint8(3), uint16(1)) // out-of-range channels

	f.Fuzz(func(t *testing.T, inCh, outCh, grid uint8, sample uint16) {
		nIn := uint32(inCh % 9)   // 0..8 input channels
		nOut := uint32(outCh % 6) // 0..5 output channels
		nGrid := uint32(grid % 6) // 0..5 grid points

		mpe, err := StageAllocCLut16bit(nGrid, nIn, nOut, nil)
		if err != nil {
			return // rejected geometry: must not panic, which it did not
		}

		// Sample it (identity where possible) and evaluate at a few points.
		mpe.SampleCLut16bit(func(in, out []uint16, cargo any) bool {
			for i := range out {
				out[i] = sample
			}
			return true
		}, nil, 0)

		lut, err := PipelineAlloc(nIn, nOut)
		if err != nil {
			return
		}
		if err := lut.InsertStage(AtBegin, mpe); err != nil {
			return
		}

		in := make([]uint16, nIn)
		out := make([]uint16, nOut)
		for i := range in {
			in[i] = sample
		}
		lut.Eval16(in, out)

		inf := make([]float32, nIn)
		outf := make([]float32, nOut)
		lut.EvalFloat(inf, outf)

		if d, _ := lut.Dup(); d != nil {
			d.Eval16(in, out)
		}
	})
}
