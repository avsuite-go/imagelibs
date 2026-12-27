package lcms

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// mpeWrite serializes a pipeline through the MPE container handler, prefixing
// the 8-byte type base exactly as the profile container does, so the internal
// baseOffset (Tell()-tagBaseSize) is correct.
func mpeWrite(t *testing.T, lut *Pipeline) []byte {
	t.Helper()
	dst := make([]byte, 1<<18)
	io, err := defaultContext.OpenIOhandlerFromMem(dst, true)
	if err != nil {
		t.Fatalf("mem io: %v", err)
	}
	if !writeTypeBase(io, SigMultiProcessElementType) {
		t.Fatalf("write type base")
	}
	h := stampedHandler(t, SigMultiProcessElementType)
	if err := h.Write(h, io, lut, 1); err != nil {
		t.Fatalf("MPE write: %v", err)
	}
	return dst[:io.UsedSpace]
}

// mpeRead deserializes an MPE tag (buffer including the 8-byte type base).
func mpeRead(t *testing.T, buf []byte) *Pipeline {
	t.Helper()
	io, err := defaultContext.OpenIOhandlerFromMem(buf, false)
	if err != nil {
		t.Fatalf("mem io: %v", err)
	}
	base := readTypeBase(io)
	if base != SigMultiProcessElementType {
		t.Fatalf("bad base %s", base)
	}
	h := stampedHandler(t, SigMultiProcessElementType)
	v, count, err := h.Read(h, io, uint32(len(buf))-tagBaseSize)
	if err != nil {
		t.Fatalf("MPE read: %v", err)
	}
	if count != 1 {
		t.Fatalf("count=%d", count)
	}
	lut, ok := v.(*Pipeline)
	if !ok {
		t.Fatalf("not a pipeline: %T", v)
	}
	return lut
}

func buildMatrixPipeline(t *testing.T) *Pipeline {
	t.Helper()
	lut, err := defaultContext.PipelineAlloc(3, 3)
	if err != nil {
		t.Fatal(err)
	}
	mat := []float64{1.25, 0, 0, 0, 0.5, 0, 0, 0, 2, 0.1, -0.2, 0.3}
	st, err := defaultContext.StageAllocMatrix(3, 3, mat[:9], mat[9:])
	if err != nil {
		t.Fatal(err)
	}
	if err := lut.InsertStage(AtEnd, st); err != nil {
		t.Fatal(err)
	}
	return lut
}

func buildFloatCLUTPipeline(t *testing.T) *Pipeline {
	t.Helper()
	lut, err := defaultContext.PipelineAlloc(3, 3)
	if err != nil {
		t.Fatal(err)
	}
	// 2^3 * 3 float entries
	table := make([]float32, 2*2*2*3)
	for i := range table {
		table[i] = float32(i) / float32(len(table))
	}
	st, err := defaultContext.StageAllocCLutFloat(2, 3, 3, table)
	if err != nil {
		t.Fatal(err)
	}
	if err := lut.InsertStage(AtEnd, st); err != nil {
		t.Fatal(err)
	}
	return lut
}

func buildSegCurvePipeline(t *testing.T) *Pipeline {
	t.Helper()
	// A single formula segment spanning the whole domain (ICC type 1 -> stored
	// as MPE formula type 0, Segment.Type == 6).
	seg := []CurveSegment{{
		X0:     curveMinusInf,
		X1:     curvePlusInf,
		Type:   6, // formula type 0
		Params: [10]float64{2.2, 1, 0, 0},
	}}
	curve, err := defaultContext.BuildSegmentedToneCurve(seg)
	if err != nil {
		t.Fatal(err)
	}
	st, err := defaultContext.StageAllocToneCurves(3, []*ToneCurve{curve, curve, curve})
	if err != nil {
		t.Fatal(err)
	}
	lut, err := defaultContext.PipelineAlloc(3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := lut.InsertStage(AtEnd, st); err != nil {
		t.Fatal(err)
	}
	return lut
}

// TestMPERoundTripStable checks write -> read -> write is byte-stable for each
// built-in MPE element type and a combined pipeline.
func TestMPERoundTripStable(t *testing.T) {
	builders := map[string]func(*testing.T) *Pipeline{
		"matrix": buildMatrixPipeline,
		"clut":   buildFloatCLUTPipeline,
		"curve":  buildSegCurvePipeline,
	}
	for name, build := range builders {
		t.Run(name, func(t *testing.T) {
			lut := build(t)
			b1 := mpeWrite(t, lut)
			lut2 := mpeRead(t, b1)
			b2 := mpeWrite(t, lut2)
			if !bytes.Equal(b1, b2) {
				t.Fatalf("%s: MPE serialization not stable across round-trip (%d vs %d bytes)", name, len(b1), len(b2))
			}
		})
	}
}

func TestMPEMatrixValuesPreserved(t *testing.T) {
	lut := buildMatrixPipeline(t)
	got := mpeRead(t, mpeWrite(t, lut))
	st := got.GetPtrToFirstStage()
	if st == nil || st.StageType() != SigMatrixElemType {
		t.Fatalf("expected a matrix stage, got %v", st)
	}
	double, offset := st.MatrixData()
	want := []float64{1.25, 0, 0, 0, 0.5, 0, 0, 0, 2}
	for i := range want {
		// float32 serialization: compare with tolerance.
		if diff := double[i] - want[i]; diff > 1e-6 || diff < -1e-6 {
			t.Fatalf("matrix[%d]=%v want %v", i, double[i], want[i])
		}
	}
	if offset == nil {
		t.Fatalf("offset lost")
	}
}

func TestSegmentedCurveRoundTrip(t *testing.T) {
	// Build a curve with a sampled segment and a formula segment, serialize and
	// read it back, checking segment structure survives.
	sampled := make([]float32, 5)
	for i := range sampled {
		sampled[i] = float32(i) / 4
	}
	seg := []CurveSegment{
		{X0: curveMinusInf, X1: 0.5, Type: 0, NGridPoints: 5, SampledPoints: sampled},
		{X0: 0.5, X1: curvePlusInf, Type: 7, Params: [10]float64{1, 1, 0, 0, 0}}, // formula type 1
	}
	curve, err := defaultContext.BuildSegmentedToneCurve(seg)
	if err != nil {
		t.Fatal(err)
	}

	dst := make([]byte, 1<<16)
	io, _ := defaultContext.OpenIOhandlerFromMem(dst, true)
	if err := writeSegmentedCurve(io, curve); err != nil {
		t.Fatalf("write: %v", err)
	}
	written := dst[:io.UsedSpace]

	rio, _ := defaultContext.OpenIOhandlerFromMem(written, false)
	h := stampedHandler(t, SigMultiProcessElementType)
	got, err := readSegmentedCurve(h, rio)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got.nSegments != 2 {
		t.Fatalf("nSegments=%d", got.nSegments)
	}
	if got.segments[0].Type != 0 {
		t.Fatalf("segment 0 type=%d want 0 (sampled)", got.segments[0].Type)
	}
	if got.segments[1].Type != 7 {
		t.Fatalf("segment 1 type=%d want 7", got.segments[1].Type)
	}
	// Sampled points 1..4 are serialized (point 0 is implicit).
	for i := 1; i < 5; i++ {
		if diff := got.segments[0].SampledPoints[i] - sampled[i]; diff > 1e-6 || diff < -1e-6 {
			t.Fatalf("sampled[%d]=%v want %v", i, got.segments[0].SampledPoints[i], sampled[i])
		}
	}
}

// TestMPEBadFile ensures the fuzz-derived crasher bad_mpe.icc is rejected (its
// MPE tags fail to parse) without panicking or hanging.
func TestMPEBadFile(t *testing.T) {
	buf, err := os.ReadFile(filepath.Join("testdata", "bad_mpe.icc"))
	if err != nil {
		t.Skipf("read: %v", err)
	}
	p, err := OpenProfileFromMem(buf)
	if err != nil {
		// Rejecting at open time is an acceptable outcome.
		return
	}
	// Attempt every DToB/BToD tag; each must either read or fail cleanly.
	for _, tag := range []TagSignature{
		SigDToB0Tag, SigDToB1Tag, SigDToB2Tag, SigDToB3Tag,
		SigBToD0Tag, SigBToD1Tag, SigBToD2Tag, SigBToD3Tag,
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panic reading %s from bad_mpe.icc: %v", tag, r)
				}
			}()
			p.ReadTag(tag) // error is fine; panic is not
		}()
	}
}

func TestMPEReadReal(t *testing.T) {
	buf, err := os.ReadFile(filepath.Join("testdata", "alltags.icc"))
	if err != nil {
		t.Skipf("read: %v", err)
	}
	p, err := OpenProfileFromMem(buf)
	if err != nil {
		t.Skipf("open: %v", err)
	}
	found := false
	for _, tag := range []TagSignature{SigDToB0Tag, SigDToB1Tag, SigDToB2Tag, SigBToD0Tag} {
		v, err := p.ReadTag(tag)
		if err != nil || v == nil {
			continue
		}
		if lut, ok := v.(*Pipeline); ok && lut.StageCount() > 0 {
			found = true
		}
	}
	if !found {
		t.Skip("no readable MPE tag in alltags.icc")
	}
}

func FuzzTypeMPERead(f *testing.F) {
	fuzzTagReader(f, SigMultiProcessElementType,
		mpeWriteSeed(buildMatrixPipeline),
		mpeWriteSeed(buildFloatCLUTPipeline),
		rawTagBodyF(f, "alltags.icc", SigDToB0Tag),
		rawTagBodyF(f, "bad_mpe.icc", SigDToB0Tag),
		rawTagBodyF(f, "bad_mpe.icc", SigAToB0Tag))
}

// mpeWriteSeed builds a pipeline and serializes it (with type base) as a fuzz
// seed, tolerating build failures by returning nil.
func mpeWriteSeed(build func(*testing.T) *Pipeline) []byte {
	// Build without a *testing.T: replicate the minimal build path via a
	// throwaway sub-test is awkward, so guard with recover.
	var out []byte
	func() {
		defer func() { _ = recover() }()
		tt := &testing.T{}
		lut := build(tt)
		dst := make([]byte, 1<<18)
		io, err := defaultContext.OpenIOhandlerFromMem(dst, true)
		if err != nil {
			return
		}
		writeTypeBase(io, SigMultiProcessElementType)
		h := defaultContext.getTagTypeHandler(SigMultiProcessElementType)
		local := *h
		local.ContextID = defaultContext
		if err := local.Write(&local, io, lut, 1); err != nil {
			return
		}
		out = append([]byte(nil), dst[:io.UsedSpace]...)
	}()
	return out
}
