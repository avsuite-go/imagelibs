package lcms

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// ------------------------------------------------------------------ helpers

var be = binary.BigEndian

// bwriter is a tiny big-endian helper for crafting tag bodies in tests.
type bwriter struct{ b bytes.Buffer }

func (w *bwriter) u8(v uint8)   { w.b.WriteByte(v) }
func (w *bwriter) u16(v uint16) { var p [2]byte; be.PutUint16(p[:], v); w.b.Write(p[:]) }
func (w *bwriter) u32(v uint32) { var p [4]byte; be.PutUint32(p[:], v); w.b.Write(p[:]) }
func (w *bwriter) f16(v float64) {
	w.u32(uint32(doubleTo15Fixed16(v)))
}
func (w *bwriter) f32(v float32) {
	var p [4]byte
	be.PutUint32(p[:], math.Float32bits(v))
	w.b.Write(p[:])
}
func (w *bwriter) bytes() []byte { return w.b.Bytes() }

// stampedHandler returns a stamped copy of a built-in tag-type handler.
func stampedHandler(t *testing.T, sig TagTypeSignature) *TagTypeHandler {
	t.Helper()
	h := defaultContext.getTagTypeHandler(sig)
	if h == nil {
		t.Fatalf("no built-in handler for %s", sig)
	}
	local := *h
	local.ContextID = defaultContext
	local.ICCVersion = 0x02000000
	return &local
}

// readBody runs a handler Read over body (positioned at 0; body excludes the
// 8-byte type base, matching the container's LUT8/LUT16 call sites).
func readBody(t *testing.T, sig TagTypeSignature, body []byte) (any, uint32, error) {
	t.Helper()
	io, err := defaultContext.OpenIOhandlerFromMem(body, false)
	if err != nil {
		t.Fatalf("mem io: %v", err)
	}
	h := stampedHandler(t, sig)
	return h.Read(h, io, uint32(len(body)))
}

// writeBody serializes value through a handler into a fresh buffer.
func writeBody(t *testing.T, sig TagTypeSignature, value any) ([]byte, error) {
	t.Helper()
	dst := make([]byte, 1<<16)
	io, err := defaultContext.OpenIOhandlerFromMem(dst, true)
	if err != nil {
		t.Fatalf("mem io: %v", err)
	}
	h := stampedHandler(t, sig)
	if err := h.Write(h, io, value, 1); err != nil {
		return nil, err
	}
	return dst[:io.UsedSpace], nil
}

// ------------------------------------------------------------------ uipow

func TestUipow(t *testing.T) {
	cases := []struct {
		n, a, b, want uint32
	}{
		{0, 5, 3, 0},
		{5, 0, 3, 0},
		{1, 0, 1, 0},                // LUT with 0 CLUT points
		{3, 2, 3, 24},               // 3 * 2^3
		{1, 2, 8, 256},              // 2^8
		{16, 255, 4, uipowSentinel}, // 255^4 overflows uint32
		{1, 256, 4, uipowSentinel},  // 256^4 == 2^32 overflow
	}
	for _, c := range cases {
		if got := uipow(c.n, c.a, c.b); got != c.want {
			t.Errorf("uipow(%d,%d,%d)=%d want %d", c.n, c.a, c.b, got, c.want)
		}
	}
}

// ------------------------------------------------------------------ LUT16

func craftLUT16_1x1() []byte {
	var w bwriter
	w.u8(1) // input channels
	w.u8(1) // output channels
	w.u8(0) // CLUT points (none)
	w.u8(0) // padding
	for _, v := range []float64{1, 0, 0, 0, 1, 0, 0, 0, 1} {
		w.f16(v)
	}
	w.u16(2) // input entries
	w.u16(2) // output entries
	w.u16(0)
	w.u16(0xffff) // input table
	w.u16(0)
	w.u16(0xffff) // output table
	return w.bytes()
}

func craftLUT16_3x3_matrix_clut() []byte {
	var w bwriter
	w.u8(3) // input
	w.u8(3) // output
	w.u8(2) // CLUT points
	w.u8(0) // padding
	// Non-identity matrix so it is preserved as a stage.
	for _, v := range []float64{2, 0, 0, 0, 1, 0, 0, 0, 1} {
		w.f16(v)
	}
	w.u16(2)                 // input entries
	w.u16(2)                 // output entries
	for i := 0; i < 3; i++ { // input tables (3 channels x 2 entries)
		w.u16(0)
		w.u16(0xffff)
	}
	nTab := 3 * 2 * 2 * 2 // out * points^in = 3 * 8
	for i := 0; i < nTab; i++ {
		w.u16(uint16(i * 100))
	}
	for i := 0; i < 3; i++ { // output tables
		w.u16(0)
		w.u16(0xffff)
	}
	return w.bytes()
}

func TestLUT16CraftedRoundTrip(t *testing.T) {
	for name, body := range map[string][]byte{
		"1x1":             craftLUT16_1x1(),
		"3x3-matrix-clut": craftLUT16_3x3_matrix_clut(),
	} {
		t.Run(name, func(t *testing.T) {
			v, count, err := readBody(t, SigLut16Type, body)
			if err != nil || v == nil {
				t.Fatalf("read: %v (v=%v)", err, v)
			}
			if count != 1 {
				t.Fatalf("count=%d", count)
			}
			out, err := writeBody(t, SigLut16Type, v)
			if err != nil {
				t.Fatalf("write: %v", err)
			}
			if !bytes.Equal(out, body) {
				t.Fatalf("round-trip mismatch\n got %d bytes\nwant %d bytes\n got=%x\nwant=%x", len(out), len(body), out, body)
			}
		})
	}
}

func TestLUT16StructureRoundTrip(t *testing.T) {
	v, _, err := readBody(t, SigLut16Type, craftLUT16_3x3_matrix_clut())
	if err != nil {
		t.Fatal(err)
	}
	lut := v.(*Pipeline)
	if lut.InputChannelsCount() != 3 || lut.OutputChannelsCount() != 3 {
		t.Fatalf("channels %d->%d", lut.InputChannelsCount(), lut.OutputChannelsCount())
	}
	if _, ok := lut.CheckAndRetrieveStages(SigMatrixElemType, SigCurveSetElemType, SigCLutElemType, SigCurveSetElemType); !ok {
		t.Fatalf("unexpected stage sequence")
	}
}

// ------------------------------------------------------------------ LUT8

func craftLUT8_3x3_matrix_clut() []byte {
	var w bwriter
	w.u8(3) // input
	w.u8(3) // output
	w.u8(2) // CLUT points
	w.u8(0) // padding
	for _, v := range []float64{2, 0, 0, 0, 1, 0, 0, 0, 1} {
		w.f16(v)
	}
	// input tables: 3 channels x 256 bytes (identity ramp)
	for c := 0; c < 3; c++ {
		for j := 0; j < 256; j++ {
			w.u8(uint8(j))
		}
	}
	// CLUT: out * points^in = 3 * 8 = 24 bytes
	for i := 0; i < 24; i++ {
		w.u8(uint8(i * 5))
	}
	// output tables
	for c := 0; c < 3; c++ {
		for j := 0; j < 256; j++ {
			w.u8(uint8(j))
		}
	}
	return w.bytes()
}

func TestLUT8CraftedRoundTrip(t *testing.T) {
	body := craftLUT8_3x3_matrix_clut()
	v, count, err := readBody(t, SigLut8Type, body)
	if err != nil || v == nil {
		t.Fatalf("read: %v", err)
	}
	if count != 1 {
		t.Fatalf("count=%d", count)
	}
	out, err := writeBody(t, SigLut8Type, v)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if !bytes.Equal(out, body) {
		t.Fatalf("LUT8 round-trip mismatch: got %d want %d bytes", len(out), len(body))
	}
}

// ------------------------------------------------------------- error paths

func TestLUTTruncatedNoPanic(t *testing.T) {
	full16 := craftLUT16_3x3_matrix_clut()
	full8 := craftLUT8_3x3_matrix_clut()
	for i := 0; i < len(full16); i += 3 {
		if _, _, err := readBody(t, SigLut16Type, full16[:i]); err == nil && i < len(full16) {
			// truncation may still parse a prefix as a shorter valid LUT; that
			// is fine as long as it does not panic. Only require no panic.
		}
	}
	for i := 0; i < len(full8); i += 37 {
		readBody(t, SigLut8Type, full8[:i]) // must not panic
	}
}

func TestLUT16BadChannels(t *testing.T) {
	// Zero input channels.
	var w bwriter
	w.u8(0)
	w.u8(3)
	w.u8(2)
	w.u8(0)
	if _, _, err := readBody(t, SigLut16Type, w.bytes()); err == nil {
		t.Fatalf("expected error for 0 input channels")
	}
	// Too many channels.
	var w2 bwriter
	w2.u8(200)
	w2.u8(3)
	w2.u8(2)
	w2.u8(0)
	if _, _, err := readBody(t, SigLut16Type, w2.bytes()); err == nil {
		t.Fatalf("expected error for >max channels")
	}
}

func TestLUT16CLUTPoints1Rejected(t *testing.T) {
	var w bwriter
	w.u8(3)
	w.u8(3)
	w.u8(1) // impossible CLUT point count
	w.u8(0)
	for i := 0; i < 9; i++ {
		w.f16(1)
	}
	w.u16(2)
	w.u16(2)
	if _, _, err := readBody(t, SigLut16Type, w.bytes()); err == nil {
		t.Fatalf("expected error for CLUTpoints==1")
	}
}

func TestLUT8EmptyPipelineWriteRejected(t *testing.T) {
	lut, err := defaultContext.PipelineAlloc(3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writeBody(t, SigLut8Type, lut); err == nil {
		t.Fatalf("expected error writing empty LUT8")
	}
}

// ------------------------------------------------------- real profiles

func TestLUTReadRealProfiles(t *testing.T) {
	cases := []struct {
		file string
		tag  TagSignature
	}{
		{"test1.icc", SigAToB0Tag},
		{"test2.icc", SigAToB0Tag},
		{"test1.icc", SigBToA0Tag},
	}
	for _, c := range cases {
		t.Run(c.file+"/"+c.tag.String(), func(t *testing.T) {
			buf, err := os.ReadFile(filepath.Join("testdata", c.file))
			if err != nil {
				t.Skipf("read: %v", err)
			}
			p, err := OpenProfileFromMem(buf)
			if err != nil {
				t.Skipf("open: %v", err)
			}
			v, err := p.ReadTag(c.tag)
			if err != nil {
				t.Fatalf("ReadTag: %v", err)
			}
			if v == nil {
				t.Skip("tag absent")
			}
			lut, ok := v.(*Pipeline)
			if !ok {
				t.Fatalf("not a pipeline: %T", v)
			}
			if lut.InputChannelsCount() == 0 || lut.OutputChannelsCount() == 0 {
				t.Fatalf("degenerate channels %d->%d", lut.InputChannelsCount(), lut.OutputChannelsCount())
			}
		})
	}
}

// TestA2BB2AReadReal reads the V4 mAB/mBA tags of test4. Embedded curves are
// deserialized through W8a's curve handlers; skip cleanly if they are not yet
// registered in this build.
func TestA2BB2AReadReal(t *testing.T) {
	if defaultContext.getTagTypeHandler(SigCurveType) == nil {
		t.Skip("base curve handlers (W8a) not registered")
	}
	buf, err := os.ReadFile(filepath.Join("testdata", "test4.icc"))
	if err != nil {
		t.Skipf("read: %v", err)
	}
	p, err := OpenProfileFromMem(buf)
	if err != nil {
		t.Skipf("open: %v", err)
	}
	for _, tag := range []TagSignature{SigAToB0Tag, SigBToA0Tag} {
		v, err := p.ReadTag(tag)
		if err != nil {
			t.Fatalf("%s: %v", tag, err)
		}
		if v == nil {
			continue
		}
		if _, ok := v.(*Pipeline); !ok {
			t.Fatalf("%s: not a pipeline", tag)
		}
	}
}

// ------------------------------------------------------------------ fuzz

func fuzzTagReader(f *testing.F, sig TagTypeSignature, seeds ...[]byte) {
	for _, s := range seeds {
		if s != nil {
			f.Add(s)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		io, err := defaultContext.OpenIOhandlerFromMem(data, false)
		if err != nil {
			return
		}
		// Mirror the container: consume the 8-byte type base, then read.
		if len(data) >= tagBaseSize {
			io.Seek(tagBaseSize)
		}
		h := defaultContext.getTagTypeHandler(sig)
		local := *h
		local.ContextID = defaultContext
		local.ICCVersion = 0x04000000
		var size uint32
		if len(data) >= tagBaseSize {
			size = uint32(len(data)) - tagBaseSize
		}
		// Must not panic or hang on any input.
		local.Read(&local, io, size)
	})
}

func FuzzTypeLUT8Read(f *testing.F) {
	fuzzTagReader(f, SigLut8Type,
		withBase(SigLut8Type, craftLUT8_3x3_matrix_clut()),
		rawTagBodyF(f, "test1.icc", SigAToB0Tag))
}

func FuzzTypeLUT16Read(f *testing.F) {
	fuzzTagReader(f, SigLut16Type,
		withBase(SigLut16Type, craftLUT16_3x3_matrix_clut()),
		rawTagBodyF(f, "test1.icc", SigAToB0Tag),
		rawTagBodyF(f, "test2.icc", SigAToB0Tag))
}

func FuzzTypeLUTA2BRead(f *testing.F) {
	fuzzTagReader(f, SigLutAtoBType, rawTagBodyF(f, "test4.icc", SigAToB0Tag))
}

func FuzzTypeLUTB2ARead(f *testing.F) {
	fuzzTagReader(f, SigLutBtoAType, rawTagBodyF(f, "test4.icc", SigBToA0Tag))
}

// withBase prepends an 8-byte type base to a crafted body for fuzz seeding.
func withBase(sig TagTypeSignature, body []byte) []byte {
	var p [8]byte
	be.PutUint32(p[:4], uint32(sig))
	return append(p[:], body...)
}

// rawTagBodyF extracts a raw tag block (with type base) for fuzz seeding,
// returning nil when unavailable.
func rawTagBodyF(f *testing.F, file string, sig TagSignature) []byte {
	buf, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		return nil
	}
	p, err := OpenProfileFromMem(buf)
	if err != nil {
		return nil
	}
	n, err := p.ReadRawTag(sig, nil)
	if err != nil || n == 0 {
		return nil
	}
	dst := make([]byte, n)
	if _, err := p.ReadRawTag(sig, dst); err != nil {
		return nil
	}
	return dst
}

// ------------------------------------------------------------- bench

func BenchmarkReadLUT16(b *testing.B) {
	body := rawTagBodyBench(b, "test1.icc", SigAToB0Tag)
	if body == nil {
		b.Skip("test1 AToB0 unavailable")
	}
	// Strip the type base (LUT16 Read is called after it).
	if len(body) >= tagBaseSize {
		body = body[tagBaseSize:]
	}
	h := defaultContext.getTagTypeHandler(SigLut16Type)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		io, _ := defaultContext.OpenIOhandlerFromMem(body, false)
		local := *h
		local.ContextID = defaultContext
		local.Read(&local, io, uint32(len(body)))
	}
}

func rawTagBodyBench(b *testing.B, file string, sig TagSignature) []byte {
	buf, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		return nil
	}
	p, err := OpenProfileFromMem(buf)
	if err != nil {
		return nil
	}
	n, err := p.ReadRawTag(sig, nil)
	if err != nil || n == 0 {
		return nil
	}
	dst := make([]byte, n)
	if _, err := p.ReadRawTag(sig, dst); err != nil {
		return nil
	}
	return dst
}
