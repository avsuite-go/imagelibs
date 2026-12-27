package lcms

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// ---------------------------------------------------------------------------
// Handler test plumbing
// ---------------------------------------------------------------------------

// handlerFor returns the registered built-in handler for a type signature.
func handlerFor(t *testing.T, sig TagTypeSignature) *TagTypeHandler {
	t.Helper()
	h := builtinTagTypes[sig]
	if h == nil {
		t.Fatalf("no built-in handler for type %s", sig)
	}
	return h
}

// writeVia serializes value through h exactly as the container does: an 8-byte
// type base followed by the handler body. It returns the whole block.
func writeVia(t *testing.T, h *TagTypeHandler, value any, version uint32) []byte {
	t.Helper()
	buf := make([]byte, 1<<20)
	io, err := defaultContext.OpenIOhandlerFromMem(buf, true)
	if err != nil {
		t.Fatalf("OpenIOhandlerFromMem(write): %v", err)
	}
	if !writeTypeBase(io, h.Signature) {
		t.Fatal("writeTypeBase failed")
	}
	local := *h
	local.ContextID = defaultContext
	local.ICCVersion = version
	if err := local.Write(&local, io, value, 1); err != nil {
		t.Fatalf("handler write: %v", err)
	}
	return append([]byte(nil), buf[:io.UsedSpace]...)
}

// readVia deserializes a block (type base + body) through h.
func readVia(t *testing.T, h *TagTypeHandler, block []byte, version uint32) (any, uint32, error) {
	t.Helper()
	io, err := defaultContext.OpenIOhandlerFromMem(block, false)
	if err != nil {
		t.Fatalf("OpenIOhandlerFromMem(read): %v", err)
	}
	io.Seek(tagBaseSize)
	local := *h
	local.ContextID = defaultContext
	local.ICCVersion = version
	return local.Read(&local, io, uint32(len(block))-tagBaseSize)
}

// roundTrip verifies that write -> read -> write reproduces identical bytes.
func roundTrip(t *testing.T, sig TagTypeSignature, value any, version uint32) {
	t.Helper()
	h := handlerFor(t, sig)
	b1 := writeVia(t, h, value, version)
	v2, _, err := readVia(t, h, b1, version)
	if err != nil {
		t.Fatalf("%s read-back: %v", sig, err)
	}
	b2 := writeVia(t, h, v2, version)
	if !bytes.Equal(b1, b2) {
		t.Errorf("%s round trip mismatch:\n first=%x\n second=%x", sig, b1, b2)
	}
}

// ---------------------------------------------------------------------------
// Exact byte-vector unit tests
// ---------------------------------------------------------------------------

func TestTypeSignatureExact(t *testing.T) {
	h := handlerFor(t, SigSignatureType)
	block := append([]byte{'s', 'i', 'g', ' ', 0, 0, 0, 0}, 'A', 'B', 'C', 'D')
	v, n, err := readVia(t, h, block, 0x02000000)
	if err != nil || n != 1 {
		t.Fatalf("read: %v n=%d", err, n)
	}
	if v.(Signature) != Signature(0x41424344) {
		t.Fatalf("got %s", v.(Signature))
	}
	out := writeVia(t, h, v, 0x02000000)
	if !bytes.Equal(out[8:], []byte{'A', 'B', 'C', 'D'}) {
		t.Errorf("write body = %x", out[8:])
	}
}

func TestTypeCurveGammaExact(t *testing.T) {
	h := handlerFor(t, SigCurveType)
	// count=1, gamma 1.5 in 8.8 fixed = 0x0180.
	body := []byte{0, 0, 0, 1, 0x01, 0x80}
	block := append([]byte{'c', 'u', 'r', 'v', 0, 0, 0, 0}, body...)
	v, _, err := readVia(t, h, block, 0x02000000)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	curve := v.(*ToneCurve)
	if curve.nSegments != 1 || curve.segments[0].Type != 1 {
		t.Fatalf("segments=%d type=%d", curve.nSegments, curve.segments[0].Type)
	}
	if g := curve.segments[0].Params[0]; g < 1.49 || g > 1.51 {
		t.Fatalf("gamma = %v", g)
	}
	out := writeVia(t, h, v, 0x02000000)
	if !bytes.Equal(out[8:], body) {
		t.Errorf("write body = %x want %x", out[8:], body)
	}
}

func TestTypeCurveTableExact(t *testing.T) {
	h := handlerFor(t, SigCurveType)
	body := []byte{0, 0, 0, 3, 0x00, 0x00, 0x80, 0x00, 0xFF, 0xFF}
	block := append([]byte{'c', 'u', 'r', 'v', 0, 0, 0, 0}, body...)
	v, _, err := readVia(t, h, block, 0x02000000)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	curve := v.(*ToneCurve)
	if curve.nEntries != 3 || curve.table16[0] != 0 || curve.table16[1] != 0x8000 || curve.table16[2] != 0xFFFF {
		t.Fatalf("table = %v", curve.table16)
	}
	out := writeVia(t, h, v, 0x02000000)
	if !bytes.Equal(out[8:], body) {
		t.Errorf("write body = %x want %x", out[8:], body)
	}
}

func TestTypeXYZExact(t *testing.T) {
	h := handlerFor(t, SigXYZType)
	// 0.5, 1.0, 0.25 as s15Fixed16.
	body := make([]byte, 12)
	binary.BigEndian.PutUint32(body[0:], 0x8000)  // 0.5
	binary.BigEndian.PutUint32(body[4:], 0x10000) // 1.0
	binary.BigEndian.PutUint32(body[8:], 0x4000)  // 0.25
	block := append([]byte{'X', 'Y', 'Z', ' ', 0, 0, 0, 0}, body...)
	v, _, err := readVia(t, h, block, 0x02000000)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	xyz := v.(*CIEXYZ)
	if xyz.X != 0.5 || xyz.Y != 1.0 || xyz.Z != 0.25 {
		t.Fatalf("xyz = %+v", *xyz)
	}
	out := writeVia(t, h, v, 0x02000000)
	if !bytes.Equal(out[8:], body) {
		t.Errorf("write body = %x", out[8:])
	}
}

func TestTypeDateTimeExact(t *testing.T) {
	h := handlerFor(t, SigDateTimeType)
	dt := &DateTimeNumber{Year: 2026, Month: 7, Day: 22, Hours: 13, Minutes: 5, Seconds: 59}
	out := writeVia(t, h, dt, 0x02000000)
	want := make([]byte, 12)
	binary.BigEndian.PutUint16(want[0:], 2026)
	binary.BigEndian.PutUint16(want[2:], 7)
	binary.BigEndian.PutUint16(want[4:], 22)
	binary.BigEndian.PutUint16(want[6:], 13)
	binary.BigEndian.PutUint16(want[8:], 5)
	binary.BigEndian.PutUint16(want[10:], 59)
	if !bytes.Equal(out[8:], want) {
		t.Errorf("write body = %x want %x", out[8:], want)
	}
	v, _, err := readVia(t, h, out, 0x02000000)
	if err != nil || *v.(*DateTimeNumber) != *dt {
		t.Fatalf("read back %+v err %v", v, err)
	}
}

// ---------------------------------------------------------------------------
// Round-trip tests across all owned types (write -> read -> write stable)
// ---------------------------------------------------------------------------

func TestRoundTrips(t *testing.T) {
	mkMLU := func(s string) *MLU {
		m := NewMLU(0)
		m.SetWideString("en", "US", s)
		return m
	}
	mkCurveTable := func() *ToneCurve {
		c, err := BuildTabulatedToneCurve16([]uint16{0, 0x4000, 0x8000, 0xC000, 0xFFFF})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	mkGamma := func() *ToneCurve {
		c, _ := BuildParametricToneCurve(1, []float64{2.2})
		return c
	}

	xyz := &CIEXYZ{X: 0.9642, Y: 1.0, Z: 0.8249}
	chrm := &CIExyYTRIPLE{Red: CIExyY{0.64, 0.33, 1}, Green: CIExyY{0.3, 0.6, 1}, Blue: CIExyY{0.15, 0.06, 1}}
	order := make([]uint8, maxChannels)
	for i := range order {
		order[i] = 0xFF
	}
	order[0], order[1], order[2], order[3] = 3, 1, 0, 2

	nc := AllocNamedColorList(0, 4, "pre", "suf")
	for i := 0; i < 3; i++ {
		pcs := [3]uint16{uint16(i), uint16(i * 2), uint16(i * 3)}
		col := [maxChannels]uint16{uint16(i), uint16(i + 1), uint16(i + 2), uint16(i + 3)}
		nc.AppendNamedColor("color", &pcs, &col)
	}
	ct := AllocNamedColorList(0, 0, "", "")
	ct.AppendNamedColor("cyan", &[3]uint16{1, 2, 3}, nil)
	ct.AppendNamedColor("magenta", &[3]uint16{4, 5, 6}, nil)

	// The v2 embedded 'desc' pads to a 32-bit boundary, and the pseq reader (unlike
	// psid, which uses a position table) reads embedded text sequentially without
	// consuming that padding — a reference quirk. Using 5-char strings makes the
	// desc body already aligned (len_text=6), so the read-back is exact.
	seq := AllocProfileSequenceDescription(2)
	seq.seq[0].DeviceMfg = 0x41414141
	seq.seq[0].Manufacturer = mkMLU("mfg00")
	seq.seq[0].Model = mkMLU("modl0")
	seq.seq[1].Manufacturer = mkMLU("mfg11")
	seq.seq[1].Model = mkMLU("modl1")

	seqID := AllocProfileSequenceDescription(2)
	seqID.seq[0].ProfileID = [16]byte{1, 2, 3, 4}
	seqID.seq[0].Description = mkMLU("desc0")
	seqID.seq[1].Description = mkMLU("desc1")

	ucr := &UcrBg{Ucr: mkCurveTable(), Bg: mkCurveTable(), Desc: mkMLU("ucr text")}

	crd := NewMLU(5)
	crd.SetASCII("PS", "nm", "product")
	crd.SetASCII("PS", "#0", "crd0")
	crd.SetASCII("PS", "#1", "crd1")
	crd.SetASCII("PS", "#2", "crd2")
	crd.SetASCII("PS", "#3", "crd3")

	scr := &Screening{Flag: 1, NChannels: 2}
	scr.Channels[0] = ScreeningChannel{Frequency: 120, ScreenAngle: 45, SpotShape: 1}
	scr.Channels[1] = ScreeningChannel{Frequency: 60, ScreenAngle: 15, SpotShape: 2}

	vc := &ICCViewingConditions{IlluminantXYZ: *xyz, SurroundXYZ: CIEXYZ{1, 2, 3}, IlluminantType: 2}
	meas := &ICCMeasurementConditions{Observer: 1, Backing: CIEXYZ{0, 0, 0}, Geometry: 1, Flare: 0.01, IlluminantType: 2}
	cicp := &VideoSignalType{ColourPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, VideoFullRangeFlag: 1}

	vcgtTable := []*ToneCurve{mkCurveTable(), mkCurveTable(), mkCurveTable()}
	vcgtFormula := []*ToneCurve{mkGamma(), mkGamma(), mkGamma()}

	mhc2 := &MHC2Type{
		CurveEntries: 3,
		RedCurve:     []float64{0, 0.5, 1},
		GreenCurve:   []float64{0, 0.5, 1},
		BlueCurve:    []float64{0, 0.5, 1},
		MinLuminance: 0.1, PeakLuminance: 100,
	}
	mhc2SetIdentity(&mhc2.XYZ2XYZmatrix)
	mhc2NonId := *mhc2
	mhc2NonId.XYZ2XYZmatrix[0][0] = 1.5

	data := &ICCData{Flag: 0, Data: []byte("hello data")}

	cases := []struct {
		name    string
		sig     TagTypeSignature
		value   any
		version uint32
	}{
		{"XYZ", SigXYZType, xyz, 0x02000000},
		{"Chromaticity", SigChromaticityType, chrm, 0x02000000},
		{"ColorantOrder", SigColorantOrderType, order, 0x02000000},
		{"UInt8", SigUInt8ArrayType, []uint8{1, 2, 3, 4}, 0x02000000},
		{"UInt32", SigUInt32ArrayType, []uint32{1, 2, 0xDEADBEEF}, 0x02000000},
		{"UInt64", SigUInt64ArrayType, []uint64{1, 0x1122334455667788}, 0x02000000},
		{"S15Fixed16", SigS15Fixed16ArrayType, []float64{1.0, -0.5, 0.25, 2.0, 0, -1, 0.1, 0.9, 1.5}, 0x02000000},
		{"U16Fixed16", SigU16Fixed16ArrayType, []float64{1.0, 0.5, 0.25, 2.0}, 0x02000000},
		{"Signature", SigSignatureType, Signature(0x74657374), 0x02000000},
		{"Text", SigTextType, mkMLU("copyright text"), 0x02000000},
		{"Data", SigDataType, data, 0x02000000},
		{"TextDescription", SigTextDescriptionType, mkMLU("a description"), 0x02000000},
		{"CurveTable", SigCurveType, mkCurveTable(), 0x02000000},
		{"CurveGamma", SigCurveType, mkGamma(), 0x02000000},
		{"Parametric", SigParametricCurveType, mkGamma(), 0x04000000},
		{"DateTime", SigDateTimeType, &DateTimeNumber{2026, 7, 22, 13, 5, 59}, 0x02000000},
		{"Measurement", SigMeasurementType, meas, 0x02000000},
		{"MLU", SigMultiLocalizedUnicodeType, mkMLU("localized"), 0x04000000},
		{"ColorantTable", SigColorantTableType, ct, 0x02000000},
		{"NamedColor2", SigNamedColor2Type, nc, 0x02000000},
		{"ProfileSeqDesc-v2", SigProfileSequenceDescType, seq, 0x02000000},
		{"ProfileSeqDesc-v4", SigProfileSequenceDescType, seq, 0x04000000},
		{"ProfileSeqId-v2", SigProfileSequenceIdType, seqID, 0x02000000},
		{"ProfileSeqId-v4", SigProfileSequenceIdType, seqID, 0x04000000},
		{"UcrBg", SigUcrBgType, ucr, 0x02000000},
		{"CrdInfo", SigCrdInfoType, crd, 0x02000000},
		{"Screening", SigScreeningType, scr, 0x02000000},
		{"ViewingConditions", SigViewingConditionsType, vc, 0x02000000},
		{"cicp", SigcicpType, cicp, 0x04000000},
		{"vcgt-table", SigVcgtType, vcgtTable, 0x02000000},
		{"vcgt-formula", SigVcgtType, vcgtFormula, 0x02000000},
		{"MHC2-identity", SigMHC2Type, mhc2, 0x04000000},
		{"MHC2-matrix", SigMHC2Type, &mhc2NonId, 0x04000000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			roundTrip(t, c.sig, c.value, c.version)
		})
	}
}

// TestTextDescriptionAlignment checks that a v2 'desc' tag is written padded to
// a 32-bit boundary (a documented byte-exactness trap).
func TestTextDescriptionAlignment(t *testing.T) {
	h := handlerFor(t, SigTextDescriptionType)
	m := NewMLU(0)
	m.SetWideString("en", "US", "abc") // odd-ish length to force padding
	out := writeVia(t, h, m, 0x02000000)
	if len(out)%4 != 0 {
		t.Errorf("desc block length %d not 32-bit aligned", len(out))
	}
}

// ---------------------------------------------------------------------------
// Differential test against the oracle's rewrite-tags output
// ---------------------------------------------------------------------------

var diffProfiles = []string{
	"test1.icc", "test2.icc", "test3.icc", "test4.icc", "test5.icc",
	"ibm-t61.icc", "crayons.icc", "new.icc", "alltags.icc",
}

func TestDifferentialRewriteTags(t *testing.T) {
	oracletest.Skip(t)
	registerTestTagDescriptors()

	for _, name := range diffProfiles {
		name := name
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", name)
			orig, err := os.ReadFile(path)
			if err != nil {
				t.Skipf("cannot read %s: %v", name, err)
			}
			oracleOut, err := oracletest.Run("rewrite-tags", []string{path}, nil)
			if err != nil {
				t.Fatalf("oracle rewrite-tags: %v", err)
			}

			p, err := OpenProfileFromMem(orig)
			if err != nil {
				t.Fatalf("OpenProfileFromMem: %v", err)
			}
			n := p.GetTagCount()
			for i := 0; i < n; i++ {
				sig := p.GetTagSignature(uint32(i))
				_, _ = p.ReadTag(sig) // load cooked value; ignore unsupported types
			}
			goOut, err := p.SaveProfileToMem()
			if err != nil {
				t.Fatalf("SaveProfileToMem: %v", err)
			}

			oDir := parseTagDirectory(oracleOut)
			gDir := parseTagDirectory(goOut)

			compared := 0
			for sig, gblk := range gDir {
				if !ownedWrittenTypes[gblk.typeSig] {
					continue
				}
				oblk, ok := oDir[sig]
				if !ok {
					continue
				}
				compared++
				if !bytes.Equal(gblk.bytes, oblk.bytes) {
					t.Errorf("tag %s (type %s): serialization differs\n go(%d)=%x\n or(%d)=%x",
						sig, gblk.typeSig, len(gblk.bytes), truncHex(gblk.bytes),
						len(oblk.bytes), truncHex(oblk.bytes))
				}
			}
			t.Logf("%s: compared %d owned tags", name, compared)
		})
	}
}

func truncHex(b []byte) []byte {
	if len(b) > 96 {
		return b[:96]
	}
	return b
}

// ---------------------------------------------------------------------------
// Fuzz targets over raw tag bodies (must never panic; allocations capped)
// ---------------------------------------------------------------------------

// seedBodies collects tag bodies of a given stored type from the testdata
// profiles, to seed a fuzz corpus with realistic inputs.
func seedBodies(f *testing.F, typeSig TagTypeSignature) {
	for _, name := range diffProfiles {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			continue
		}
		for _, blk := range parseTagDirectory(data) {
			if blk.typeSig == typeSig && len(blk.bytes) >= 8 {
				f.Add(blk.bytes[8:]) // body after type base
			}
		}
	}
}

// fuzzReadBody runs a handler's Read over an arbitrary body; it must not panic.
func fuzzReadBody(sig TagTypeSignature, body []byte) {
	h := builtinTagTypes[sig]
	if h == nil {
		return
	}
	io, err := defaultContext.OpenIOhandlerFromMem(body, false)
	if err != nil {
		return
	}
	local := *h
	local.ContextID = defaultContext
	local.ICCVersion = 0x04000000
	_, _, _ = local.Read(&local, io, uint32(len(body)))
}

func FuzzTypeMLURead(f *testing.F) {
	seedBodies(f, SigMultiLocalizedUnicodeType)
	f.Add([]byte{0, 0, 0, 1, 0, 0, 0, 12})
	f.Fuzz(func(t *testing.T, body []byte) { fuzzReadBody(SigMultiLocalizedUnicodeType, body) })
}

func FuzzTypeCurveRead(f *testing.F) {
	seedBodies(f, SigCurveType)
	f.Add([]byte{0, 0, 0, 1, 1, 0x80})
	f.Add([]byte{0, 0, 0, 3, 0, 0, 0x80, 0, 0xFF, 0xFF})
	f.Fuzz(func(t *testing.T, body []byte) { fuzzReadBody(SigCurveType, body) })
}

func FuzzTypeNamedColor2Read(f *testing.F) {
	seedBodies(f, SigNamedColor2Type)
	f.Fuzz(func(t *testing.T, body []byte) { fuzzReadBody(SigNamedColor2Type, body) })
}

func FuzzTypeTextDescriptionRead(f *testing.F) {
	seedBodies(f, SigTextDescriptionType)
	f.Add([]byte{0, 0, 0, 4, 'a', 'b', 'c', 0})
	f.Fuzz(func(t *testing.T, body []byte) { fuzzReadBody(SigTextDescriptionType, body) })
}

// ---------------------------------------------------------------------------
// Benchmarks
// ---------------------------------------------------------------------------

func BenchmarkMLUSetGet(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m := NewMLU(0)
		m.SetWideString("en", "US", "Hello, world")
		m.SetWideString("es", "ES", "Hola, mundo")
		_ = m.GetASCII("en", "US")
		_ = m.GetASCII("es", "ES")
	}
}

func BenchmarkCurveRead(b *testing.B) {
	h := builtinTagTypes[SigCurveType]
	body := []byte{0, 0, 0, 5, 0, 0, 0x40, 0, 0x80, 0, 0xC0, 0, 0xFF, 0xFF}
	block := append([]byte{'c', 'u', 'r', 'v', 0, 0, 0, 0}, body...)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		io, _ := defaultContext.OpenIOhandlerFromMem(block, false)
		io.Seek(tagBaseSize)
		local := *h
		local.ContextID = defaultContext
		_, _, _ = local.Read(&local, io, uint32(len(block))-tagBaseSize)
	}
}
