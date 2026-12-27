package lcms

import (
	"math"
	"testing"
)

// decodeHalf is an independent, straightforward IEEE 754-2008 binary16 decoder
// used to validate half2Float. It intentionally does NOT share any code or
// tables with the implementation under test.
func decodeHalf(h uint16) float32 {
	sign := uint32(h>>15) & 1
	exp := uint32(h>>10) & 0x1f
	mant := uint32(h) & 0x3ff

	var bits uint32
	switch {
	case exp == 0:
		if mant == 0 {
			// Signed zero.
			bits = sign << 31
		} else {
			// Subnormal half: value = mant * 2^-24. Renormalize into a
			// float32 (which can always represent it exactly).
			k := 9
			for (mant>>uint(k))&1 == 0 {
				k-- // mant != 0, so this terminates.
			}
			expF := uint32(k - 24 + 127)
			frac := (mant &^ (1 << uint(k))) << uint(23-k)
			bits = sign<<31 | expF<<23 | frac
		}
	case exp == 0x1f:
		if mant == 0 {
			bits = sign<<31 | 0xff<<23 // Infinity
		} else {
			bits = sign<<31 | 0xff<<23 | mant<<13 // NaN, payload preserved
		}
	default:
		// Normal half.
		expF := exp - 15 + 127
		bits = sign<<31 | expF<<23 | mant<<13
	}
	return math.Float32frombits(bits)
}

// TestHalf2FloatExhaustive checks all 65536 half values against the independent
// decoder, comparing raw float32 bit patterns (so NaN payloads are compared too).
func TestHalf2FloatExhaustive(t *testing.T) {
	for i := 0; i <= 0xffff; i++ {
		h := uint16(i)
		got := math.Float32bits(half2Float(h))
		want := math.Float32bits(decodeHalf(h))
		if got != want {
			t.Fatalf("half2Float(0x%04x) bits = 0x%08x, want 0x%08x", h, got, want)
		}
	}
}

// TestHalfRoundTrip ports testbed CheckFormattersHalf: for every half whose
// decoded float is not NaN, float2Half(half2Float(h)) must return h exactly.
// (my_isfinite in the testbed is actually an is-NaN test: (x != x).)
func TestHalfRoundTrip(t *testing.T) {
	for i := 0; i <= 0xffff; i++ {
		h := uint16(i)
		f := half2Float(h)
		if f != f {
			continue // NaN: skip, matching the testbed.
		}
		if j := float2Half(f); j != h {
			t.Fatalf("round-trip 0x%04x -> %v -> 0x%04x", h, f, j)
		}
	}
}

// TestFloat2HalfSpecials covers ±0, ±Inf, NaN, saturation beyond half range,
// and the denormal/normal boundary.
func TestFloat2HalfSpecials(t *testing.T) {
	cases := []struct {
		in   float32
		want uint16
	}{
		{0.0, 0x0000},
		{float32(math.Copysign(0, -1)), 0x8000}, // negative zero
		{1.0, 0x3c00},
		{-1.0, 0xbc00},
		{2.0, 0x4000},
		{0.5, 0x3800},
		{65504.0, 0x7bff},  // largest finite half
		{-65504.0, 0xfbff}, //
		{math.Float32frombits(0x33800000), 0x0001}, // 2^-24, smallest subnormal
		{math.Float32frombits(0x38800000), 0x0400}, // 2^-14, smallest normal
		{float32(math.Inf(1)), 0x7c00},
		{float32(math.Inf(-1)), 0xfc00},
		{1e30, 0x7c00},  // overflow saturates to +Inf
		{-1e30, 0xfc00}, // overflow saturates to -Inf
	}
	for _, c := range cases {
		if got := float2Half(c.in); got != c.want {
			t.Errorf("float2Half(%v) = 0x%04x, want 0x%04x", c.in, got, c.want)
		}
	}

	// NaN must map to a half NaN (exponent all ones, mantissa non-zero).
	nan := float2Half(float32(math.NaN()))
	if nan>>10&0x1f != 0x1f || nan&0x3ff == 0 {
		t.Errorf("float2Half(NaN) = 0x%04x, want a half NaN", nan)
	}
}

// TestFloat2HalfTruncates verifies the reference's truncating (shift, not round)
// narrowing: a value just above 1.0 whose extra bits fall below the half
// precision is truncated down to exactly 1.0 (0x3c00).
func TestFloat2HalfTruncates(t *testing.T) {
	// 1.0 has float32 bits 0x3f800000; the low 13 bits are discarded by the
	// shift, so 0x3f800000 | 0x000000ff truncates back to 0x3c00.
	v := math.Float32frombits(0x3f800000 | 0x00000fff)
	if got := float2Half(v); got != 0x3c00 {
		t.Errorf("float2Half(%v) = 0x%04x, want 0x3c00 (truncation)", v, got)
	}
}

var halfFloatSink float32
var floatHalfSink uint16

func BenchmarkHalf2Float(b *testing.B) {
	var s float32
	for i := 0; i < b.N; i++ {
		s += half2Float(uint16(i))
	}
	halfFloatSink = s
}

func BenchmarkFloat2Half(b *testing.B) {
	var s uint16
	f := float32(1.25)
	for i := 0; i < b.N; i++ {
		f += 1.0
		s += float2Half(f)
	}
	floatHalfSink = s
}

func TestHalfNoAlloc(t *testing.T) {
	if n := testing.AllocsPerRun(1000, func() { halfFloatSink = half2Float(0x3c01) }); n != 0 {
		t.Errorf("half2Float allocates %v/op, want 0", n)
	}
	if n := testing.AllocsPerRun(1000, func() { floatHalfSink = float2Half(1.5) }); n != 0 {
		t.Errorf("float2Half allocates %v/op, want 0", n)
	}
}
