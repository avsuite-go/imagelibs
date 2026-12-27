package lcms

import (
	"math"
	"testing"
)

// TestFrom8To16Exhaustive checks all 256 inputs against the defining formula.
func TestFrom8To16Exhaustive(t *testing.T) {
	for i := 0; i < 256; i++ {
		b := uint8(i)
		want := uint16(b)<<8 | uint16(b)
		if got := from8to16(b); got != want {
			t.Fatalf("from8to16(0x%02x) = 0x%04x, want 0x%04x", b, got, want)
		}
	}
}

// TestFrom16To8Exhaustive checks all 65536 inputs against the defining formula.
func TestFrom16To8Exhaustive(t *testing.T) {
	for i := 0; i <= 0xffff; i++ {
		w := uint16(i)
		want := uint8(((uint32(w)*65281 + 8388608) >> 24) & 0xFF)
		if got := from16to8(w); got != want {
			t.Fatalf("from16to8(0x%04x) = 0x%02x, want 0x%02x", w, got, want)
		}
	}
}

// TestFrom8To16RoundTrip verifies the C round-trip law: narrowing the widened
// 8-bit value recovers the original for every byte.
func TestFrom8To16RoundTrip(t *testing.T) {
	for i := 0; i < 256; i++ {
		b := uint8(i)
		if got := from16to8(from8to16(b)); got != b {
			t.Fatalf("from16to8(from8to16(0x%02x)) = 0x%02x", b, got)
		}
	}
}

// TestQuickFloorDomain sweeps the valid magic-trick domain and compares against
// math.Floor. Fractional offsets are chosen well away from integer boundaries
// (further than the ~1.5e-5 granularity the magic constant imposes), so the fast
// floor agrees exactly with true floor here.
func TestQuickFloorDomain(t *testing.T) {
	offsets := []float64{0.0, 0.1, 0.25, 0.5, 0.75, 0.9}
	for base := -32000; base <= 32000; base++ {
		for _, off := range offsets {
			v := float64(base) + off
			want := int(math.Floor(v))
			if got := quickFloor(v); got != want {
				t.Fatalf("quickFloor(%v) = %d, want %d", v, got, want)
			}
		}
	}
	// Negative fractional values (floor rounds toward -inf).
	for _, tc := range []struct {
		v    float64
		want int
	}{
		{-0.5, -1}, {-0.1, -1}, {-1.5, -2}, {-2.9, -3},
		{0.0, 0}, {32767.0, 32767}, {-32767.0, -32767},
	} {
		if got := quickFloor(tc.v); got != tc.want {
			t.Errorf("quickFloor(%v) = %d, want %d", tc.v, got, tc.want)
		}
	}
}

// TestQuickFloorWord checks the 32767-biased word floor against the composed
// definition over a fractional sweep of the 0..65535 range.
func TestQuickFloorWord(t *testing.T) {
	for i := 0; i <= 65535; i++ {
		d := float64(i) + 0.25
		want := uint16(quickFloor(d-32767.0)) + 32767
		if got := quickFloorWord(d); got != want {
			t.Fatalf("quickFloorWord(%v) = %d, want %d", d, got, want)
		}
	}
}

// TestQuickSaturateWord checks the saturation boundaries and the +0.5 rounding.
func TestQuickSaturateWord(t *testing.T) {
	cases := []struct {
		d    float64
		want uint16
	}{
		{-100, 0},
		{-0.5, 0},    // d+0.5 == 0 -> <= 0 -> 0
		{-0.4, 0},    // d+0.5 == 0.1 -> floor 0
		{0, 0},       // d+0.5 == 0.5 -> floor 0
		{0.5, 1},     // d+0.5 == 1.0 -> 1
		{0.4, 0},     // d+0.5 == 0.9 -> 0
		{1.5, 2},     // d+0.5 == 2.0
		{100.5, 101}, //
		{65534.4, 65534},
		{65534.5, 0xffff}, // d+0.5 == 65535.0 -> >= 65535 -> saturates
		{65535, 0xffff},
		{70000, 0xffff},
	}
	for _, c := range cases {
		if got := quickSaturateWord(c.d); got != c.want {
			t.Errorf("quickSaturateWord(%v) = %d, want %d", c.d, got, c.want)
		}
	}
}

// TestFixedDomainRoundTrip validates toFixedDomain/fromFixedDomain against the C
// formulas over the full 0..0xffff domain and the round-trip property.
func TestFixedDomainRoundTrip(t *testing.T) {
	for a := 0; a <= 0xffff; a++ {
		gotTo := toFixedDomain(a)
		wantTo := int32(a + (a+0x7fff)/0xffff)
		if gotTo != wantTo {
			t.Fatalf("toFixedDomain(%d) = %d, want %d", a, gotTo, wantTo)
		}
		gotFrom := fromFixedDomain(gotTo)
		wantFrom := int(gotTo) - int((gotTo+0x7fff)>>16)
		if gotFrom != wantFrom {
			t.Fatalf("fromFixedDomain(%d) = %d, want %d", gotTo, gotFrom, wantFrom)
		}
		if gotFrom != a {
			t.Fatalf("round-trip fromFixedDomain(toFixedDomain(%d)) = %d", a, gotFrom)
		}
	}
}

// TestFixedIntMacros checks FIXED_TO_INT / FIXED_REST_TO_INT / ROUND_FIXED_TO_INT.
func TestFixedIntMacros(t *testing.T) {
	cases := []struct {
		x                       int32
		toInt, rest, roundToInt int32
	}{
		{0x00000000, 0, 0x0000, 0},
		{0x00010000, 1, 0x0000, 1},
		{0x00018000, 1, 0x8000, 2},    // 1.5 rounds to 2
		{0x00017fff, 1, 0x7fff, 1},    // just under 1.5 rounds to 1
		{0x00028000, 2, 0x8000, 3},    // 2.5 rounds to 3 (ties toward +inf)
		{-0x00010000, -1, 0x0000, -1}, // -1.0
		{-0x00018000, -2, 0x8000, -1}, // -1.5 -> floor -2, round (x+0x8000)>>16 = -1
	}
	for _, c := range cases {
		if got := fixedToInt(c.x); got != c.toInt {
			t.Errorf("fixedToInt(0x%08x) = %d, want %d", uint32(c.x), got, c.toInt)
		}
		if got := fixedRestToInt(c.x); got != c.rest {
			t.Errorf("fixedRestToInt(0x%08x) = 0x%x, want 0x%x", uint32(c.x), got, c.rest)
		}
		if got := roundFixedToInt(c.x); got != c.roundToInt {
			t.Errorf("roundFixedToInt(0x%08x) = %d, want %d", uint32(c.x), got, c.roundToInt)
		}
	}
}

// TestAlign checks the alignment helpers.
func TestAlign(t *testing.T) {
	for _, c := range []struct{ in, wantLong uint32 }{
		{0, 0}, {1, 4}, {3, 4}, {4, 4}, {5, 8}, {7, 8}, {8, 8},
	} {
		if got := alignLong(c.in); got != c.wantLong {
			t.Errorf("alignLong(%d) = %d, want %d", c.in, got, c.wantLong)
		}
	}
	// alignMem rounds up to ptrAlignment (8 on 64-bit, 4 on 32-bit).
	a := uint32(ptrAlignment)
	for _, in := range []uint32{0, 1, a - 1, a, a + 1, 2*a - 1, 2 * a} {
		want := (in + a - 1) &^ (a - 1)
		if got := alignMem(in); got != want {
			t.Errorf("alignMem(%d) = %d, want %d", in, got, want)
		}
		if got := alignMem(in); got%a != 0 || got < in {
			t.Errorf("alignMem(%d) = %d not a valid alignment", in, got)
		}
	}
}

func TestFixedNoAlloc(t *testing.T) {
	var i32 int32
	var u16 uint16
	checks := []struct {
		name string
		fn   func()
	}{
		{"quickFloor", func() { i32 = int32(quickFloor(1234.5)) }},
		{"quickFloorWord", func() { u16 = quickFloorWord(1234.5) }},
		{"quickSaturateWord", func() { u16 = quickSaturateWord(1234.5) }},
		{"from8to16", func() { u16 = from8to16(0xab) }},
		{"from16to8", func() { i32 = int32(from16to8(0xabcd)) }},
		{"toFixedDomain", func() { i32 = toFixedDomain(1234) }},
	}
	for _, c := range checks {
		if n := testing.AllocsPerRun(1000, c.fn); n != 0 {
			t.Errorf("%s allocates %v/op, want 0", c.name, n)
		}
	}
	_ = i32
	_ = u16
}

var quickFloorSink int
var saturateSink uint16
var from8Sink uint16
var from16Sink uint8

func BenchmarkQuickFloor(b *testing.B) {
	var s int
	for i := 0; i < b.N; i++ {
		s += quickFloor(float64(i&0xffff) - 32768.0 + 0.25)
	}
	quickFloorSink = s
}

func BenchmarkQuickSaturateWord(b *testing.B) {
	var s uint16
	for i := 0; i < b.N; i++ {
		s += quickSaturateWord(float64(i&0x1ffff) - 1.0)
	}
	saturateSink = s
}

func BenchmarkFrom8To16(b *testing.B) {
	var s uint16
	for i := 0; i < b.N; i++ {
		s += from8to16(uint8(i))
	}
	from8Sink = s
}

func BenchmarkFrom16To8(b *testing.B) {
	var s uint8
	for i := 0; i < b.N; i++ {
		s += from16to8(uint16(i))
	}
	from16Sink = s
}
