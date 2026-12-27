package lcms

import (
	"errors"
	"testing"
)

// Regression tests for the allocation/overflow/index hardening layer. Each case
// reproduces a public-API input that previously panicked or attempted an
// unbounded allocation; the hard rule is that library code must instead return
// an error (or produce a bounded, valid result) on any input.

// C3: a tabulated tone curve larger than 32768 entries drove the 16-bit
// interpolator's fixed-point arithmetic past int32, yielding a negative table
// index and a panic. It must now evaluate without panicking across the domain.
func TestToneCurveLargeTableNoPanic(t *testing.T) {
	vals := make([]uint16, 40000)
	for i := range vals {
		vals[i] = uint16(i)
	}
	c, err := BuildTabulatedToneCurve16(vals)
	if err != nil {
		t.Fatalf("BuildTabulatedToneCurve16(40000): %v", err)
	}
	for _, v := range []uint16{0, 1, 30000, 32768, 40000, 60000, 0xffff} {
		_ = c.Eval16(v) // must not panic
	}
}

// C4: a sampled (Type 0) segment with zero grid points wrapped the interpolation
// domain to 0xFFFFFFFF and indexed an empty table.
func TestSegmentedToneCurveZeroGridRejected(t *testing.T) {
	_, err := BuildSegmentedToneCurve([]CurveSegment{
		{X0: -1e22, X1: 1e22, Type: 0, NGridPoints: 0},
	})
	if err == nil {
		t.Fatal("expected error for zero-grid sampled segment, got nil")
	}
}

// C4: an absurd grid-point count must be rejected rather than allocated.
func TestSegmentedToneCurveHugeGridRejected(t *testing.T) {
	_, err := BuildSegmentedToneCurve([]CurveSegment{
		{X0: 0, X1: 1, Type: 0, NGridPoints: 1 << 30},
	})
	if err == nil {
		t.Fatal("expected error for oversized sampled segment, got nil")
	}
}

// C19: a tone-curve stage wider than the pipeline's fixed channel buffers must
// be rejected at construction, not panic during evaluation.
func TestStageToneCurvesChannelCap(t *testing.T) {
	if _, err := StageAllocToneCurves(200, nil); err == nil {
		t.Fatal("expected error for 200-channel tone-curve stage, got nil")
	}
}

// C6/C19: fewer curves than channels must error, not index out of range.
func TestStageToneCurvesShortCurves(t *testing.T) {
	g, err := BuildGamma(2.2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StageAllocToneCurves(4, []*ToneCurve{g, g, g}); err == nil {
		t.Fatal("expected error for 3 curves / 4 channels, got nil")
	}
}

// C19: an over-wide CLUT output channel count must be rejected.
func TestStageCLUTOutputChannelCap(t *testing.T) {
	if _, err := StageAllocCLut16bitGranular([]uint32{2}, 1, 200, nil); err == nil {
		t.Fatal("expected error for 200-output-channel CLUT, got nil")
	}
}

// C20: outputChan*cubeSize must not wrap uint32 into a short table paired with a
// large output-channel count (which then indexes out of bounds at eval).
func TestStageCLUTEntriesOverflowRejected(t *testing.T) {
	if _, err := StageAllocCLut16bitGranular([]uint32{2}, 1, 0x80000001, nil); err == nil {
		t.Fatal("expected error for overflowing CLUT entry count, got nil")
	}
}

// A CLUT whose entry count fits in a uint32 but whose table would exceed the
// reference memory manager's 512 MB ceiling must be refused rather than
// allocated: _cmsCalloc returns NULL for it and cmsStageAllocCLut*Granular then
// returns NULL. This is the FuzzStageConstructors crasher
// (testdata/fuzz/FuzzStageConstructors/75bba0e361d52b4d): a 54-point grid over
// 4 input channels with 53 output channels is 54^4*53 = 450661968 entries,
// 901 MB as uint16 and 1.8 GB as float32.
func TestStageCLUTOverMemoryLimitRejected(t *testing.T) {
	const grid, inCh, outCh = 54, 4, 53
	points := make([]uint32, inCh)
	for i := range points {
		points[i] = grid
	}
	if _, err := StageAllocCLut16bitGranular(points, inCh, outCh, nil); err == nil {
		t.Fatal("expected error for a 901 MB 16-bit CLUT, got nil")
	}
	if _, err := StageAllocCLutFloatGranular(points, inCh, outCh, nil); err == nil {
		t.Fatal("expected error for a 1.8 GB float CLUT, got nil")
	}

	// The float table is twice as wide, so there is a band that the 16-bit
	// constructor accepts and the float one refuses, exactly as in C. 2^27+1
	// float entries is 512 MB + 4 bytes.
	if allocSizeOK(1<<27+1, 4) {
		t.Error("allocSizeOK: 512 MB + 4 bytes of float32 must be refused")
	}
	if !allocSizeOK(1<<27, 4) {
		t.Error("allocSizeOK: exactly 512 MB must be allowed, as in _cmsCallocDefaultFn")
	}
	if allocSizeOK(0, 4) || allocSizeOK(4, 0) {
		t.Error("allocSizeOK: a zero-byte total must be refused, preserving calloc behaviour")
	}
	// num*size wrapping uint32 to a small (or zero) product must not slip past.
	if allocSizeOK(1<<31, 2) {
		t.Error("allocSizeOK: overflowing product must be refused")
	}

	// The guard must not disturb CLUTs of any plausible size.
	if _, err := StageAllocCLut16bitGranular([]uint32{33, 33, 33}, 3, 3, nil); err != nil {
		t.Errorf("33^3 x 3 CLUT unexpectedly rejected: %v", err)
	}
	if _, err := StageAllocCLutFloatGranular([]uint32{33, 33, 33}, 3, 3, nil); err != nil {
		t.Errorf("33^3 x 3 float CLUT unexpectedly rejected: %v", err)
	}
}

// cmsMLUalloc's entry directory comes from _cmsCalloc(nItems,
// sizeof(_cmsMLUentry)) (cmsnamed.c:47), so a request past 512 MB yields NULL.
// NewMLU takes a raw uint32 count, making this the sharpest amplifier in the
// public API: 0xFFFFFFFF entries would be ~51 GB from a four-byte argument.
func TestNewMLUOverMemoryLimitRejected(t *testing.T) {
	const maxItems = maxMemoryForAlloc / mluEntrySize

	if mlu := NewMLU(0xFFFFFFFF); mlu != nil {
		t.Error("NewMLU(0xFFFFFFFF) must return nil, as cmsMLUalloc returns NULL")
	}
	if mlu := NewMLU(maxItems + 1); mlu != nil {
		t.Error("NewMLU one entry past the limit must return nil")
	}
	// Boundary: the last accepted count is checked through the predicate rather
	// than by really reserving half a gigabyte in a unit test.
	if !allocSizeOK(maxItems, mluEntrySize) {
		t.Errorf("allocSizeOK(%d, %d): the exactly-512 MB directory must be allowed", maxItems, mluEntrySize)
	}

	// Ordinary use is untouched, including cmsMLUalloc's "nItems <= 0 means 2"
	// floor, which runs before the limit check exactly as in the reference.
	for _, n := range []uint32{0, 1, 2, 16} {
		mlu := NewMLU(n)
		if mlu == nil {
			t.Fatalf("NewMLU(%d) unexpectedly nil", n)
		}
		want := n
		if want == 0 {
			want = 2
		}
		if mlu.allocatedEntries != want {
			t.Errorf("NewMLU(%d): allocatedEntries = %d, want %d", n, mlu.allocatedEntries, want)
		}
	}
	if mlu := NewMLU(4); mlu == nil {
		t.Fatal("NewMLU(4) nil")
	} else if !mlu.SetASCII("en", "US", "hello") {
		t.Error("SetASCII on a normal MLU failed")
	} else if got := mlu.GetASCII("en", "US"); got != "hello" {
		t.Errorf("GetASCII = %q, want %q", got, "hello")
	}

	// GrowMLUtable doubles, and _cmsRealloc is capped as well (cmserr.c:176), so
	// a table already past half the limit must refuse to grow rather than walk
	// around the constructor's guard.
	big := &MLU{ctx: defaultContext, allocatedEntries: maxItems/2 + 1}
	if big.growMLUtable() {
		t.Error("growMLUtable past the 512 MB ceiling must fail, as _cmsRealloc returns NULL")
	}
}

// The MLU tag reader passes a parsed count straight to NewMLU, so it must cope
// with the NULL the reference checks for at cmstypes.c:1718 instead of
// dereferencing it. Note this input does not itself reach that branch: the
// reader's own directory-versus-tag-size bound rejects it first, and getting
// past that bound to a nil MLU would take a tag body over 512 MB. The nil check
// is therefore unreachable defence-in-depth, and this case pins the outcome
// that matters either way — an error, never a panic.
func TestMLUReadRejectsOversizedDirectory(t *testing.T) {
	body := []byte{
		0xff, 0xff, 0xff, 0xff, // count
		0x00, 0x00, 0x00, 0x0c, // recLen = 12
	}
	block := make([]byte, tagBaseSize+len(body))
	copy(block[tagBaseSize:], body)
	io, err := defaultContext.OpenIOhandlerFromMem(block, false)
	if err != nil {
		t.Fatalf("OpenIOhandlerFromMem: %v", err)
	}
	io.Seek(tagBaseSize)
	h := &TagTypeHandler{ContextID: defaultContext}
	if _, _, err := typeMLURead(h, io, uint32(len(body))); err == nil {
		t.Error("expected an error for a 4-billion-entry MLU directory, got nil")
	}
}

// cmsJoinToneCurve allocates nResultingPoints floats via _cmsCalloc. The
// preceding cmsReverseToneCurveEx does not bound the count: for a single-segment
// parametric curve it returns through the analytic-inverse path without ever
// consulting the 65530-entry limit, so the count arrives here unexamined.
func TestJoinToneCurveOverMemoryLimitRejected(t *testing.T) {
	g, err := BuildGamma(2.2) // one parametric segment: takes the analytic path
	if err != nil {
		t.Fatalf("BuildGamma: %v", err)
	}

	if _, err := JoinToneCurve(g, g, 0xFFFFFFFF); err == nil {
		t.Error("expected an error for a 17 GB join, got nil")
	}
	if _, err := JoinToneCurve(g, g, maxMemoryForAlloc/4+1); err == nil {
		t.Error("expected an error one point past the limit, got nil")
	}
	if !allocSizeOK(maxMemoryForAlloc/4, 4) {
		t.Error("allocSizeOK: an exactly-512 MB float buffer must be allowed")
	}

	// A normal join still works and still produces a usable curve.
	j, err := JoinToneCurve(g, g, 256)
	if err != nil {
		t.Fatalf("JoinToneCurve(256): %v", err)
	}
	if v := j.EvalFloat(0.5); v < 0 || v > 1 {
		t.Errorf("joined curve at 0.5 = %v, outside [0,1]", v)
	}
}

// ComputeKToLstar allocates nPoints floats via _cmsCalloc (cmsgmt.c:111). The
// port exports this path as BuildKToneCurve, so the sample count is a public
// scalar argument.
func TestBuildKToneCurveOverMemoryLimitRejected(t *testing.T) {
	a, err := OpenProfileFromFile("testdata/test1.icc", "r")
	if err != nil {
		t.Fatalf("open test1: %v", err)
	}
	b, err := OpenProfileFromFile("testdata/test1.icc", "r")
	if err != nil {
		t.Fatalf("open test1: %v", err)
	}

	profiles := []*Profile{a, b}
	intents := []uint32{IntentPreserveKOnlyRelativeColorimetric, IntentPreserveKOnlyRelativeColorimetric}
	bpc := []bool{false, false}
	states := []float64{1.0, 1.0}

	ctx := DefaultContext()
	if tc := ctx.BuildKToneCurve(0xFFFFFFFF, 2, intents, profiles, bpc, states, 0); tc != nil {
		t.Error("expected nil for a 17 GB K tone curve, got a curve")
	}
	if tc := ctx.BuildKToneCurve(maxMemoryForAlloc/4+1, 2, intents, profiles, bpc, states, 0); tc != nil {
		t.Error("expected nil one point past the limit, got a curve")
	}

	// The normal sample count the K-preserving intents actually use still works.
	if tc := ctx.BuildKToneCurve(256, 2, intents, profiles, bpc, states, 0); tc == nil {
		t.Error("BuildKToneCurve(256) unexpectedly nil")
	}
}

// A segmented curve whose parametric segment type has no registered evaluator
// previously constructed successfully with a nil evaluator that evalSegmentedFn
// later called (panic). Construction must instead return an error — for any
// segment domain. (The C reference does not guard this: it calls a NULL
// function pointer, segfaulting inside the constructor when the domain
// intersects [0,1] and at first evaluation otherwise.)
func TestSegmentedCurveUnknownTypeError(t *testing.T) {
	for _, dom := range []struct{ x0, x1 float32 }{{0, 1}, {2, 3}} {
		seg := CurveSegment{X0: dom.x0, X1: dom.x1, Type: 999}
		c, err := BuildSegmentedToneCurve([]CurveSegment{seg})
		if err == nil {
			t.Fatalf("domain [%g,%g]: expected error for unregistered segment type, got a curve", dom.x0, dom.x1)
		}
		if c != nil {
			t.Fatalf("domain [%g,%g]: expected nil curve alongside the error", dom.x0, dom.x1)
		}
		var le *Error
		if !errors.As(err, &le) || le.Code != ErrUnknownExtension {
			t.Fatalf("domain [%g,%g]: expected *Error with ErrUnknownExtension, got %#v", dom.x0, dom.x1, err)
		}
	}
}
