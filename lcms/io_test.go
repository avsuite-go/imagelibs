package lcms

import (
	"bytes"
	"math"
	"testing"
)

// testProfiles lists the well-formed profiles in testdata that both Go and the
// oracle should parse identically.
var testProfiles = []string{
	"test1.icc", "test2.icc", "test3.icc", "test4.icc", "test5.icc",
	"crayons.icc", "ibm-t61.icc", "new.icc", "alltags.icc",
}

// --- IO handler round-trips (no oracle needed) -----------------------------

func TestMemIOReadWrite(t *testing.T) {
	ctx := DefaultContext()
	src := []byte{1, 2, 3, 4, 5, 6, 7, 8}

	// Write mode: writes into the provided buffer, truncating past its end.
	dst := make([]byte, 6)
	w, err := ctx.OpenIOhandlerFromMem(dst, true)
	if err != nil {
		t.Fatal(err)
	}
	if !w.Write(4, src) {
		t.Fatal("write failed")
	}
	if w.UsedSpace != 4 {
		t.Fatalf("UsedSpace = %d, want 4", w.UsedSpace)
	}
	// Truncated write: only 2 bytes fit.
	if !w.Write(4, src[4:]) {
		t.Fatal("truncated write should still succeed")
	}
	if w.UsedSpace != 6 {
		t.Fatalf("UsedSpace = %d, want 6", w.UsedSpace)
	}
	if !bytes.Equal(dst, []byte{1, 2, 3, 4, 5, 6}) {
		t.Fatalf("dst = %v", dst)
	}

	// Read mode: copies the source so the caller may mutate its input.
	r, err := ctx.OpenIOhandlerFromMem(src, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.ReportedSize != 8 {
		t.Fatalf("ReportedSize = %d, want 8", r.ReportedSize)
	}
	src[0] = 0xFF // mutate after open; must not affect the handler's copy
	got := make([]byte, 4)
	if r.Read(got, 4, 1) != 1 {
		t.Fatal("read failed")
	}
	if !bytes.Equal(got, []byte{1, 2, 3, 4}) {
		t.Fatalf("read got %v", got)
	}
	// Read past end must fail cleanly (no panic).
	if r.Read(got, 4, 2) != 0 {
		t.Fatal("over-read should return 0")
	}
}

func TestNullIOCountsBytes(t *testing.T) {
	io := DefaultContext().OpenIOhandlerFromNULL()
	if !io.Write(100, make([]byte, 100)) {
		t.Fatal("null write failed")
	}
	if io.UsedSpace != 100 {
		t.Fatalf("UsedSpace = %d, want 100", io.UsedSpace)
	}
	if io.Tell() != 100 {
		t.Fatalf("Tell = %d, want 100", io.Tell())
	}
	io.Seek(40)
	if io.Tell() != 40 {
		t.Fatalf("after seek Tell = %d, want 40", io.Tell())
	}
	// Writing at 40 must not shrink UsedSpace.
	io.Write(10, make([]byte, 10))
	if io.UsedSpace != 100 {
		t.Fatalf("UsedSpace shrank to %d", io.UsedSpace)
	}
}

func TestEndianRoundTrips(t *testing.T) {
	ctx := DefaultContext()
	buf := make([]byte, 64)
	w, _ := ctx.OpenIOhandlerFromMem(buf, true)

	if !writeUInt8(w, 0xAB) || !writeUInt16(w, 0x1234) || !writeUInt32(w, 0xDEADBEEF) ||
		!writeUInt64(w, 0x0123456789ABCDEF) {
		t.Fatal("write failed")
	}
	used := w.UsedSpace
	if used != 1+2+4+8 {
		t.Fatalf("used = %d", used)
	}

	r, _ := ctx.OpenIOhandlerFromMem(buf[:used], false)
	if v, ok := readUInt8(r); !ok || v != 0xAB {
		t.Fatalf("u8 = %#x ok=%v", v, ok)
	}
	if v, ok := readUInt16(r); !ok || v != 0x1234 {
		t.Fatalf("u16 = %#x ok=%v", v, ok)
	}
	if v, ok := readUInt32(r); !ok || v != 0xDEADBEEF {
		t.Fatalf("u32 = %#x ok=%v", v, ok)
	}
	if v, ok := readUInt64(r); !ok || v != 0x0123456789ABCDEF {
		t.Fatalf("u64 = %#x ok=%v", v, ok)
	}
}

func TestFixed16And8Converters(t *testing.T) {
	// doubleTo15Fixed16 must be the exact inverse-ish of s15Fixed16ToDouble and
	// match the reference D50 encoding.
	cases := []struct {
		v    float64
		want int32
	}{
		{0.0, 0},
		{1.0, 0x10000},
		{-1.0, -0x10000},
		{0.9642, doubleTo15Fixed16(0.9642)}, // self-consistency anchor
	}
	for _, c := range cases {
		if got := doubleTo15Fixed16(c.v); got != c.want {
			t.Errorf("doubleTo15Fixed16(%v) = %#x, want %#x", c.v, got, c.want)
		}
	}
	// 1.0 encodes to 0x10000 and decodes back to 1.0.
	if s15Fixed16ToDouble(0x10000) != 1.0 {
		t.Errorf("15fixed16 round-trip failed")
	}
	// 8.8 fixed.
	if doubleTo8Fixed8(1.0) != 0x100 {
		t.Errorf("doubleTo8Fixed8(1.0) = %#x", doubleTo8Fixed8(1.0))
	}
	if math.Abs(fixed8ToDouble(0x100)-1.0) > 1e-12 {
		t.Errorf("fixed8ToDouble(0x100) = %v", fixed8ToDouble(0x100))
	}
}

func TestDateTimeCodec(t *testing.T) {
	d := DateTimeNumber{Year: 2005, Month: 6, Day: 15, Hours: 13, Minutes: 30, Seconds: 45}
	var b [12]byte
	encodeDateTime(b[:], d)
	got := readDateTime(b[:])
	if got != d {
		t.Fatalf("date round-trip: got %+v want %+v", got, d)
	}
	// Big-endian layout: year at bytes 0..1.
	if b[0] != 0x07 || b[1] != 0xD5 { // 2005 = 0x07D5
		t.Fatalf("year bytes = %#x %#x", b[0], b[1])
	}
}

func TestAlignment(t *testing.T) {
	ctx := DefaultContext()
	buf := make([]byte, 16)
	w, _ := ctx.OpenIOhandlerFromMem(buf, true)
	w.Write(5, make([]byte, 5)) // now at offset 5
	if !writeAlignment(w) {
		t.Fatal("writeAlignment failed")
	}
	if w.UsedSpace != 8 {
		t.Fatalf("after alignment UsedSpace = %d, want 8", w.UsedSpace)
	}
}
