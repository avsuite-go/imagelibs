package lcms

import (
	"encoding/binary"
	"math"
	"math/rand"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// d50 white point in the 0..100 XYZ scale used by the CAM02 viewing conditions.
var camWhite = CIEXYZ{X: 96.42, Y: 100.0, Z: 82.49}

func newVC(surround uint32, dval float64) *ViewingConditions {
	return &ViewingConditions{
		WhitePoint: camWhite,
		Yb:         20,
		La:         20,
		Surround:   surround,
		DValue:     dval,
	}
}

// TestCIECAM02RoundTrip checks that forward then reverse recovers the input XYZ
// to a tight tolerance, across surrounds and D handling.
func TestCIECAM02RoundTrip(t *testing.T) {
	cases := []*ViewingConditions{
		newVC(AvgSurround, 1.0),
		newVC(DimSurround, 1.0),
		newVC(DarkSurround, 1.0),
		newVC(CutsheetSurround, 1.0),
		newVC(AvgSurround, DCalculate),
	}

	inputs := []CIEXYZ{
		{19.01, 20.00, 21.78},
		{57.06, 43.06, 31.96},
		{3.53, 6.56, 2.14},
		{19.01, 20.00, 21.78},
		{80.0, 90.0, 70.0},
	}

	for _, vc := range cases {
		m := CIECAM02Init(vc)
		if m == nil {
			t.Fatal("CIECAM02Init returned nil")
		}
		for _, xyz := range inputs {
			var jch JCh
			m.CIECAM02Forward(&xyz, &jch)
			var back CIEXYZ
			m.CIECAM02Reverse(&jch, &back)

			// CIECAM02 forward/reverse is not a perfect analytic inverse; the
			// reference itself round-trips with an error of a few 1e-3 (verified
			// against the oracle). This is a gross-error sanity bound, not a
			// bit-exactness check — parity is proven by TestCIECAM02Differential.
			if math.Abs(back.X-xyz.X) > 5e-2 ||
				math.Abs(back.Y-xyz.Y) > 5e-2 ||
				math.Abs(back.Z-xyz.Z) > 5e-2 {
				t.Errorf("round trip mismatch: in %v -> JCh %v -> out %v", xyz, jch, back)
			}
		}
		m.CIECAM02Done()
	}
}

// encodeXYZTriples packs XYZ/JCh triples as little-endian float64 (24 bytes each).
func encodeTriples(tris [][3]float64) []byte {
	b := make([]byte, len(tris)*24)
	for i, t := range tris {
		binary.LittleEndian.PutUint64(b[i*24+0:], math.Float64bits(t[0]))
		binary.LittleEndian.PutUint64(b[i*24+8:], math.Float64bits(t[1]))
		binary.LittleEndian.PutUint64(b[i*24+16:], math.Float64bits(t[2]))
	}
	return b
}

func decodeTriples(b []byte) [][3]float64 {
	n := len(b) / 24
	out := make([][3]float64, n)
	for i := 0; i < n; i++ {
		out[i][0] = math.Float64frombits(binary.LittleEndian.Uint64(b[i*24+0:]))
		out[i][1] = math.Float64frombits(binary.LittleEndian.Uint64(b[i*24+8:]))
		out[i][2] = math.Float64frombits(binary.LittleEndian.Uint64(b[i*24+16:]))
	}
	return out
}

// TestCIECAM02Differential compares forward and reverse against the oracle over
// random inputs and viewing conditions.
func TestCIECAM02Differential(t *testing.T) {
	oracletest.Skip(t)

	rng := rand.New(rand.NewSource(0xCAFE))

	// Forward: random XYZ in 0..100.
	var fwdIn [][3]float64
	for i := 0; i < 400; i++ {
		fwdIn = append(fwdIn, [3]float64{
			rng.Float64() * 100, rng.Float64()*100 + 1, rng.Float64() * 100,
		})
	}
	// Reverse: plausible JCh (J 1..100, C 0..80, h 0..360).
	var revIn [][3]float64
	for i := 0; i < 400; i++ {
		revIn = append(revIn, [3]float64{
			rng.Float64()*99 + 1, rng.Float64() * 80, rng.Float64() * 360,
		})
	}

	vcArgs := []string{"96.42", "100.0", "82.49", "20", "18", "1", "1.0"}
	vc := &ViewingConditions{WhitePoint: camWhite, Yb: 18, La: 20, Surround: AvgSurround, DValue: 1.0}
	m := CIECAM02Init(vc)

	// Forward.
	got, err := oracletest.Run("cam02", append([]string{"forward"}, vcArgs...), encodeTriples(fwdIn))
	if err != nil {
		t.Fatalf("oracle cam02 forward: %v", err)
	}
	want := decodeTriples(got)
	for i, in := range fwdIn {
		xyz := CIEXYZ{in[0], in[1], in[2]}
		var jch JCh
		m.CIECAM02Forward(&xyz, &jch)
		if reldiff(jch.J, want[i][0]) > 1e-9 ||
			reldiff(jch.C, want[i][1]) > 1e-9 ||
			reldiff(jch.h, want[i][2]) > 1e-9 {
			t.Fatalf("forward %v: got JCh(%.15g,%.15g,%.15g) want (%.15g,%.15g,%.15g)",
				in, jch.J, jch.C, jch.h, want[i][0], want[i][1], want[i][2])
		}
	}

	// Reverse.
	got, err = oracletest.Run("cam02", append([]string{"reverse"}, vcArgs...), encodeTriples(revIn))
	if err != nil {
		t.Fatalf("oracle cam02 reverse: %v", err)
	}
	want = decodeTriples(got)
	for i, in := range revIn {
		jch := JCh{in[0], in[1], in[2]}
		var xyz CIEXYZ
		m.CIECAM02Reverse(&jch, &xyz)
		if reldiff(xyz.X, want[i][0]) > 1e-9 ||
			reldiff(xyz.Y, want[i][1]) > 1e-9 ||
			reldiff(xyz.Z, want[i][2]) > 1e-9 {
			t.Fatalf("reverse %v: got XYZ(%.15g,%.15g,%.15g) want (%.15g,%.15g,%.15g)",
				in, xyz.X, xyz.Y, xyz.Z, want[i][0], want[i][1], want[i][2])
		}
	}
}

// reldiff is a relative difference that degrades to absolute near zero.
func reldiff(a, b float64) float64 {
	d := math.Abs(a - b)
	m := math.Max(math.Abs(a), math.Abs(b))
	if m < 1e-6 {
		return d
	}
	return d / m
}

func BenchmarkCIECAM02Forward(b *testing.B) {
	vc := &ViewingConditions{WhitePoint: camWhite, Yb: 20, La: 20, Surround: AvgSurround, DValue: 1.0}
	m := CIECAM02Init(vc)
	xyz := CIEXYZ{19.01, 20.00, 21.78}
	var jch JCh
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.CIECAM02Forward(&xyz, &jch)
	}
	_ = jch
}

func BenchmarkCIECAM02Reverse(b *testing.B) {
	vc := &ViewingConditions{WhitePoint: camWhite, Yb: 20, La: 20, Surround: AvgSurround, DValue: 1.0}
	m := CIECAM02Init(vc)
	jch := JCh{40, 30, 200}
	var xyz CIEXYZ
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.CIECAM02Reverse(&jch, &xyz)
	}
	_ = xyz
}
