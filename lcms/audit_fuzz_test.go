package lcms

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// This file broadens fuzz coverage beyond the per-decoder byte-parsers to the
// two surfaces that held the audit's nastiest panics: every registered tag-type
// decoder (not just the ten with dedicated targets), and the public constructor
// / transform-creation APIs, which take adversarial scalar arguments no
// byte-parser fuzzer ever reaches.

// sortedTagTypeSigs returns the built-in tag-type signatures in a deterministic
// order so a fuzz index maps to a stable handler across runs.
func sortedTagTypeSigs() []TagTypeSignature {
	sigs := make([]TagTypeSignature, 0, len(builtinTagTypes))
	for sig := range builtinTagTypes {
		sigs = append(sigs, sig)
	}
	sort.Slice(sigs, func(i, j int) bool { return sigs[i] < sigs[j] })
	return sigs
}

// FuzzAllTagTypeDecoders drives every registered tag-type Read handler with
// arbitrary bytes. This is the generic version of the per-type fuzzers and
// covers the decoders that had no dedicated target (ucrBg, chromaticity, vcgt,
// measurement, screening, CICP, MHC2, ...). Invariant: never panic, never OOM.
func FuzzAllTagTypeDecoders(f *testing.F) {
	sigs := sortedTagTypeSigs()

	// Seed with a real tag body so the corpus starts from valid structure.
	if buf, err := os.ReadFile(filepath.Join("testdata", "alltags.icc")); err == nil {
		f.Add(0, buf)
	}
	f.Add(0, []byte{})
	f.Add(3, []byte{0xff, 0xff, 0xff, 0xff, 0, 0, 0, 0})

	f.Fuzz(func(t *testing.T, which int, body []byte) {
		if len(sigs) == 0 {
			return
		}
		h := builtinTagTypes[sigs[((which%len(sigs))+len(sigs))%len(sigs)]]
		if h == nil || h.Read == nil {
			return
		}
		// Build a block of type base + body and read it exactly as the container
		// does. A hostile body must yield an error, not a panic or a giant alloc.
		block := make([]byte, tagBaseSize+len(body))
		copy(block[tagBaseSize:], body)
		io, err := defaultContext.OpenIOhandlerFromMem(block, false)
		if err != nil {
			return
		}
		io.Seek(tagBaseSize)
		local := *h
		local.ContextID = defaultContext
		_, _, _ = local.Read(&local, io, uint32(len(body)))
	})
}

// FuzzToneCurveConstructors exercises the public tone-curve builders with
// adversarial sizes and segment parameters (the class that held C3/C4/C39).
func FuzzToneCurveConstructors(f *testing.F) {
	f.Add(uint16(256), uint32(16), int32(0), float32(0), float32(1), uint16(30000))
	f.Add(uint16(40000), uint32(0), int32(4), float32(-1e20), float32(1e20), uint16(60000))

	f.Fuzz(func(t *testing.T, nEntries uint16, nGrid uint32, segType int32, x0, x1 float32, evalAt uint16) {
		if c, err := BuildTabulatedToneCurve16(make([]uint16, nEntries)); err == nil {
			_ = c.Eval16(evalAt) // must not panic for any table size
		}

		var seg CurveSegment
		seg.X0, seg.X1, seg.Type, seg.NGridPoints = x0, x1, segType, nGrid
		if c, err := BuildSegmentedToneCurve([]CurveSegment{seg}); err == nil {
			_ = c.EvalFloat(0.5)
		}
	})
}

// FuzzStageConstructors exercises the pipeline stage builders with adversarial
// channel counts and grid sizes (the class that held C19/C20).
func FuzzStageConstructors(f *testing.F) {
	f.Add(uint16(3), uint8(3), uint8(3), uint8(2))
	f.Add(uint16(200), uint8(1), uint8(200), uint8(0))

	f.Fuzz(func(t *testing.T, nChan uint16, inCh, outCh, grid uint8) {
		_, _ = StageAllocToneCurves(uint32(nChan), nil)
		if inCh == 0 {
			inCh = 1
		}
		clutPoints := make([]uint32, inCh)
		for i := range clutPoints {
			clutPoints[i] = uint32(grid)
		}
		_, _ = StageAllocCLut16bitGranular(clutPoints, uint32(inCh), uint32(outCh), nil)
		_, _ = StageAllocCLutFloatGranular(clutPoints, uint32(inCh), uint32(outCh), nil)
	})
}

// FuzzTransformFromProfiles opens two profiles from fuzzed bytes and builds a
// transform between them, then applies it to one pixel. This covers the
// promised-but-missing "transform creation from fuzzed profile pairs" target and
// exercises undersized DoTransform buffers. Invariant: never panic.
func FuzzTransformFromProfiles(f *testing.F) {
	seeds := []string{"test1.icc", "test2.icc"}
	var blobs [][]byte
	for _, name := range seeds {
		if b, err := os.ReadFile(filepath.Join("testdata", name)); err == nil {
			blobs = append(blobs, b)
		}
	}
	if len(blobs) == 2 {
		f.Add(blobs[0], blobs[1], TypeRGB8, TypeRGB8, uint32(IntentPerceptual))
		f.Add(blobs[0], blobs[1], TypeRGB16, TypeLab16, uint32(IntentRelativeColorimetric))
	}
	f.Add([]byte{}, []byte{}, uint32(0xffffffff), uint32(0), uint32(99))

	f.Fuzz(func(t *testing.T, a, b []byte, inFmt, outFmt, intent uint32) {
		pa, err := OpenProfileFromMem(a)
		if err != nil {
			return
		}
		pb, err := OpenProfileFromMem(b)
		if err != nil {
			return
		}
		xf, err := CreateTransform(pa, inFmt, pb, outFmt, intent, 0)
		if err != nil {
			return
		}
		// Deliberately small buffers: a hostile format must clamp, not panic.
		in := make([]byte, 16)
		out := make([]byte, 16)
		xf.DoTransform(in, out, 1)
	})
}
