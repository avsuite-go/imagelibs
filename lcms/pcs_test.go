package lcms

import (
	"math"
	"testing"
)

// CheckLab2LCh: Lab to LCh and back should be accurate to at least 1E-12.
// Ported from testcms2.c CheckLab2LCh.
func TestCheckLab2LCh(t *testing.T) {
	max := 0.0
	for l := 0; l <= 100; l += 10 {
		for a := -128; a <= 128; a += 8 {
			for b := -128; b <= 128; b += 8 {
				lab := CIELab{L: float64(l), A: float64(a), B: float64(b)}
				lch := Lab2LCh(lab)
				lab2 := LCh2Lab(lch)
				if d := DeltaE(lab, lab2); d > max {
					max = d
				}
			}
		}
	}
	if !(max < 1e-12) {
		t.Fatalf("Lab<->LCh max deltaE = %g, want < 1e-12", max)
	}
}

// CheckLab2XYZ: Lab to XYZ and back should be accurate to at least 1E-12.
// Ported from testcms2.c CheckLab2XYZ.
func TestCheckLab2XYZ(t *testing.T) {
	max := 0.0
	for l := 0; l <= 100; l += 10 {
		for a := -128; a <= 128; a += 8 {
			for b := -128; b <= 128; b += 8 {
				lab := CIELab{L: float64(l), A: float64(a), B: float64(b)}
				xyz := Lab2XYZ(nil, lab)
				lab2 := XYZ2Lab(nil, xyz)
				if d := DeltaE(lab, lab2); d > max {
					max = d
				}
			}
		}
	}
	if !(max < 1e-12) {
		t.Fatalf("Lab<->XYZ max deltaE = %g, want < 1e-12", max)
	}
}

// CheckLab2xyY: Lab to xyY and back should be accurate to at least 1E-12.
// Ported from testcms2.c CheckLab2xyY.
func TestCheckLab2xyY(t *testing.T) {
	max := 0.0
	for l := 0; l <= 100; l += 10 {
		for a := -128; a <= 128; a += 8 {
			for b := -128; b <= 128; b += 8 {
				lab := CIELab{L: float64(l), A: float64(a), B: float64(b)}
				xyz := Lab2XYZ(nil, lab)
				xyY := XYZ2xyY(xyz)
				xyz = XyY2XYZ(xyY)
				lab2 := XYZ2Lab(nil, xyz)
				if d := DeltaE(lab, lab2); d > max {
					max = d
				}
			}
		}
	}
	if !(max < 1e-12) {
		t.Fatalf("Lab<->xyY max deltaE = %g, want < 1e-12", max)
	}
}

// CheckLabV2encoding: full 16-bit sweep round-trips exactly.
// Ported from testcms2.c CheckLabV2encoding.
func TestCheckLabV2encoding(t *testing.T) {
	n2 := 0
	for j := 0; j < 65535; j++ {
		w := uint16(j)
		in := [3]uint16{w, w, w}
		lab := LabEncoded2FloatV2(in)
		aw := Float2LabEncodedV2(lab)
		for i := 0; i < 3; i++ {
			if aw[i] != w {
				n2++
			}
		}
	}
	if n2 != 0 {
		t.Fatalf("Lab V2 encoding round-trip mismatches = %d, want 0", n2)
	}
}

// CheckLabV4encoding: full 16-bit sweep round-trips exactly.
// Ported from testcms2.c CheckLabV4encoding.
func TestCheckLabV4encoding(t *testing.T) {
	n2 := 0
	for j := 0; j < 65535; j++ {
		w := uint16(j)
		in := [3]uint16{w, w, w}
		lab := LabEncoded2Float(in)
		aw := Float2LabEncoded(lab)
		for i := 0; i < 3; i++ {
			if aw[i] != w {
				n2++
			}
		}
	}
	if n2 != 0 {
		t.Fatalf("Lab V4 encoding round-trip mismatches = %d, want 0", n2)
	}
}

// CheckD50Roundtrip: D50 constants survive 15.16 fixed-point round-trip within
// 1E-5. Ported from testcms2.c CheckD50Roundtrip.
func TestCheckD50Roundtrip(t *testing.T) {
	check := func(cx, cy, cz float64) {
		xe := doubleTo15Fixed16(cx)
		ye := doubleTo15Fixed16(cy)
		ze := doubleTo15Fixed16(cz)

		x := s15Fixed16ToDouble(xe)
		y := s15Fixed16ToDouble(ye)
		z := s15Fixed16ToDouble(ze)

		dx := math.Abs(cx - x)
		dy := math.Abs(cy - y)
		dz := math.Abs(cz - z)

		euc := math.Sqrt(dx*dx + dy*dy + dz*dz)
		if euc > 1e-5 {
			t.Fatalf("D50 roundtrip |err| = %f > 1e-5", euc)
		}
	}
	check(D50X, D50Y, D50Z)
	check(0.96420288, 1.0, 0.82490540)
}

// XYZ 1.15 fixed-point encoding round-trip over a grid, plus clamping checks.
func TestXYZEncodingRoundtrip(t *testing.T) {
	// Encoded -> float -> encoded is exact for all 16-bit values because the
	// 1.15 encoding is a pure scaling.
	for j := 0; j <= 0xffff; j++ {
		w := uint16(j)
		in := [3]uint16{w, w, w}
		xyz := XYZEncoded2Float(in)
		out := Float2XYZEncoded(xyz)
		if out != in {
			t.Fatalf("XYZ encoding round-trip mismatch at %d: got %v want %v", j, out, in)
		}
	}
}

func TestFloat2XYZEncodedClamp(t *testing.T) {
	// Y <= 0 zeroes all channels.
	out := Float2XYZEncoded(CIEXYZ{X: 0.5, Y: 0, Z: 0.5})
	if out != [3]uint16{0, 0, 0} {
		t.Fatalf("Y<=0 clamp: got %v, want [0 0 0]", out)
	}
	// Over-range saturates to 0xffff.
	out = Float2XYZEncoded(CIEXYZ{X: 10, Y: 10, Z: 10})
	if out != [3]uint16{0xffff, 0xffff, 0xffff} {
		t.Fatalf("over-range clamp: got %v, want [ffff ffff ffff]", out)
	}
	// Negative X/Z with positive Y clamps those to 0.
	out = Float2XYZEncoded(CIEXYZ{X: -1, Y: 1.0, Z: -1})
	if out[0] != 0 || out[2] != 0 {
		t.Fatalf("negative clamp: got %v, want X=0 Z=0", out)
	}
}

// CheckTemp2CHRM: white point from temperature and back agrees within 100K over
// 4000..25000K. Ported from testcms2.c CheckTemp2CHRM.
func TestCheckTemp2CHRM(t *testing.T) {
	max := 0.0
	for j := 4000; j < 25000; j++ {
		white, err := WhitePointFromTemp(float64(j))
		if err != nil {
			t.Fatalf("WhitePointFromTemp(%d) error: %v", j, err)
		}
		v, err := TempFromWhitePoint(white)
		if err != nil {
			t.Fatalf("TempFromWhitePoint at %dK: %v", j, err)
		}
		if d := math.Abs(v - float64(j)); d > max {
			max = d
		}
	}
	if !(max < 100) {
		t.Fatalf("Temp round-trip max err = %g K, want < 100", max)
	}
}

// D65 white point from temperature (testcms2.c uses cmsWhitePointFromTemp(&D65, 6504)).
func TestWhitePointFromTempD65(t *testing.T) {
	d65, err := WhitePointFromTemp(6504)
	if err != nil {
		t.Fatal(err)
	}
	// Known D65 chromaticity is approximately (0.3127, 0.3290).
	if math.Abs(d65.X-0.3127) > 1e-3 || math.Abs(d65.Y-0.3290) > 1e-3 {
		t.Fatalf("D65 from 6504K = (%g, %g), want approx (0.3127, 0.3290)", d65.X, d65.Y)
	}
	if d65.YY != 1.0 {
		t.Fatalf("D65 Y = %g, want 1.0", d65.YY)
	}
}

func TestWhitePointFromTempOutOfRange(t *testing.T) {
	for _, temp := range []float64{100, 3999, 25001, 100000} {
		if _, err := WhitePointFromTemp(temp); err == nil {
			t.Fatalf("WhitePointFromTemp(%g) expected error, got nil", temp)
		} else if e, ok := err.(*Error); !ok || e.Code != ErrRange {
			t.Fatalf("WhitePointFromTemp(%g) error = %v, want ErrRange", temp, err)
		}
	}
}

// deltaE sanity: identical colors -> 0 for every metric.
func TestDeltaEIdentity(t *testing.T) {
	lab := CIELab{L: 50, A: 20, B: -30}
	if d := DeltaE(lab, lab); d != 0 {
		t.Errorf("DeltaE identity = %g, want 0", d)
	}
	if d := CIE94DeltaE(lab, lab); d != 0 {
		t.Errorf("CIE94DeltaE identity = %g, want 0", d)
	}
	if d := CIE2000DeltaE(lab, lab, 1, 1, 1); d != 0 {
		t.Errorf("CIE2000DeltaE identity = %g, want 0", d)
	}
	if d := CMCdeltaE(lab, lab, 1, 1); d != 0 {
		t.Errorf("CMCdeltaE identity = %g, want 0", d)
	}
	if d := BFDdeltaE(lab, lab); d != 0 {
		t.Errorf("BFDdeltaE identity = %g, want 0", d)
	}
}

// DeltaE known value: pure lightness difference equals the L difference.
func TestDeltaEKnown(t *testing.T) {
	a := CIELab{L: 40, A: 0, B: 0}
	b := CIELab{L: 50, A: 0, B: 0}
	if d := DeltaE(a, b); math.Abs(d-10) > 1e-12 {
		t.Fatalf("DeltaE = %g, want 10", d)
	}
}

// CIEDE2000 reference values from Sharma, Wu, Dalal (2005) test data. The
// published dE00 values are quoted to 4 decimals; check within 1e-4.
func TestCIE2000DeltaEReference(t *testing.T) {
	cases := []struct {
		lab1, lab2 CIELab
		want       float64
	}{
		{CIELab{50.0000, 2.6772, -79.7751}, CIELab{50.0000, 0.0000, -82.7485}, 2.0425},
		{CIELab{50.0000, 3.1571, -77.2803}, CIELab{50.0000, 0.0000, -82.7485}, 2.8615},
		{CIELab{50.0000, 2.8361, -74.0200}, CIELab{50.0000, 0.0000, -82.7485}, 3.4412},
		{CIELab{50.0000, -1.3802, -84.2814}, CIELab{50.0000, 0.0000, -82.7485}, 1.0000},
		{CIELab{50.0000, -1.1848, -84.8006}, CIELab{50.0000, 0.0000, -82.7485}, 1.0000},
		{CIELab{50.0000, -0.9009, -85.5211}, CIELab{50.0000, 0.0000, -82.7485}, 1.0000},
		{CIELab{50.0000, 0.0000, 0.0000}, CIELab{50.0000, -1.0000, 2.0000}, 2.3669},
		{CIELab{50.0000, -1.0000, 2.0000}, CIELab{50.0000, 0.0000, 0.0000}, 2.3669},
		{CIELab{50.0000, 2.4900, -0.0010}, CIELab{50.0000, -2.4900, 0.0009}, 7.1792},
		{CIELab{50.0000, 2.5000, 0.0000}, CIELab{73.0000, 25.0000, -18.0000}, 27.1492},
		{CIELab{50.0000, 2.5000, 0.0000}, CIELab{61.0000, -5.0000, 29.0000}, 22.8977},
		{CIELab{50.0000, 2.5000, 0.0000}, CIELab{56.0000, -27.0000, -3.0000}, 31.9030},
		{CIELab{50.0000, 2.5000, 0.0000}, CIELab{58.0000, 24.0000, 15.0000}, 19.4535},
		{CIELab{50.0000, 2.5000, 0.0000}, CIELab{50.0000, 3.1736, 0.5854}, 1.0000},
		{CIELab{50.0000, 2.5000, 0.0000}, CIELab{50.0000, 3.2972, 0.0000}, 1.0000},
		{CIELab{50.0000, 2.5000, 0.0000}, CIELab{50.0000, 1.8634, 0.5757}, 1.0000},
		{CIELab{50.0000, 2.5000, 0.0000}, CIELab{50.0000, 3.2592, 0.3350}, 1.0000},
		{CIELab{60.2574, -34.0099, 36.2677}, CIELab{60.4626, -34.1751, 39.4387}, 1.2644},
		{CIELab{63.0109, -31.0961, -5.8663}, CIELab{62.8187, -29.7946, -4.0864}, 1.2630},
		{CIELab{61.2901, 3.7196, -5.3901}, CIELab{61.4292, 2.2480, -4.9620}, 1.8731},
		{CIELab{35.0831, -44.1164, 3.7933}, CIELab{35.0232, -40.0716, 1.5901}, 1.8645},
		{CIELab{22.7233, 20.0904, -46.6940}, CIELab{23.0331, 14.9730, -42.5619}, 2.0373},
		{CIELab{36.4612, 47.8580, 18.3852}, CIELab{36.2715, 50.5065, 21.2231}, 1.4146},
		{CIELab{90.8027, -2.0831, 1.4410}, CIELab{91.1528, -1.6435, 0.0447}, 1.4441},
		{CIELab{90.9257, -0.5406, -0.9208}, CIELab{88.6381, -0.8985, -0.7239}, 1.5381},
		{CIELab{6.7747, -0.2908, -2.4247}, CIELab{5.8714, -0.0985, -2.2286}, 0.6377},
		{CIELab{2.0776, 0.0795, -1.1350}, CIELab{0.9033, -0.0636, -0.5514}, 0.9082},
	}
	for i, c := range cases {
		got := CIE2000DeltaE(c.lab1, c.lab2, 1, 1, 1)
		if math.Abs(got-c.want) > 1e-4 {
			t.Errorf("case %d: CIE2000DeltaE = %.4f, want %.4f", i, got, c.want)
		}
	}
}

func TestChannelsOf(t *testing.T) {
	cases := []struct {
		sig  ColorSpaceSignature
		want int32
	}{
		{SigGrayData, 1},
		{SigRgbData, 3},
		{SigLabData, 3},
		{SigXYZData, 3},
		{SigCmykData, 4},
		{SigCmyData, 3},
		{SigMCH5Data, 5},
		{Sig8colorData, 8},
		{SigMCHFData, 15},
		{0, -1},
	}
	for _, c := range cases {
		if got := ChannelsOfColorSpace(c.sig); got != c.want {
			t.Errorf("ChannelsOfColorSpace(%#x) = %d, want %d", uint32(c.sig), got, c.want)
		}
	}
	// ChannelsOf defaults unknown to 3.
	if got := ChannelsOf(0); got != 3 {
		t.Errorf("ChannelsOf(unknown) = %d, want 3", got)
	}
	if got := ChannelsOf(SigCmykData); got != 4 {
		t.Errorf("ChannelsOf(CMYK) = %d, want 4", got)
	}
}

func TestColorSpaceNotationRoundtrip(t *testing.T) {
	// Every ICC signature maps to a PT_* and back to the same signature for the
	// canonical (non-xCLR-aliased) cases.
	sigs := []ColorSpaceSignature{
		SigGrayData, SigRgbData, SigCmyData, SigCmykData, SigYCbCrData,
		SigLuvData, SigXYZData, SigLabData, SigLuvKData, SigHsvData,
		SigHlsData, SigYxyData,
	}
	for _, s := range sigs {
		pt := LCMScolorSpace(s)
		back := ICCcolorSpace(pt)
		if back != s {
			t.Errorf("sig %#x -> PT %d -> sig %#x, want round-trip", uint32(s), pt, uint32(back))
		}
	}
	// Unknown notation and signature return 0.
	if got := ICCcolorSpace(9999); got != 0 {
		t.Errorf("ICCcolorSpace(unknown) = %#x, want 0", uint32(got))
	}
	if got := LCMScolorSpace(0); got != 0 {
		t.Errorf("LCMScolorSpace(unknown) = %d, want 0", got)
	}
}

func TestReasonableGridpoints(t *testing.T) {
	// Explicit override via flags.
	if got := ReasonableGridpointsByColorspace(SigRgbData, 0x00110000); got != 0x11 {
		t.Errorf("explicit gridpoints = %d, want 17", got)
	}
	// Defaults.
	if got := ReasonableGridpointsByColorspace(SigRgbData, 0); got != 33 {
		t.Errorf("RGB default gridpoints = %d, want 33", got)
	}
	if got := ReasonableGridpointsByColorspace(SigCmykData, 0); got != 17 {
		t.Errorf("CMYK default gridpoints = %d, want 17", got)
	}
	// High res.
	if got := ReasonableGridpointsByColorspace(SigRgbData, FlagsHighResPrecalc); got != 49 {
		t.Errorf("RGB high-res gridpoints = %d, want 49", got)
	}
	// Low res monochrome.
	if got := ReasonableGridpointsByColorspace(SigGrayData, FlagsLowResPrecalc); got != 33 {
		t.Errorf("gray low-res gridpoints = %d, want 33", got)
	}
}

func TestEndPointsBySpace(t *testing.T) {
	white, black, n, ok := EndPointsBySpace(SigLabData)
	if !ok || n != 3 {
		t.Fatalf("Lab end points: ok=%v n=%d", ok, n)
	}
	if white[0] != 0xFFFF || white[1] != 0x8080 || white[2] != 0x8080 {
		t.Errorf("Lab white = %v, want [ffff 8080 8080]", white)
	}
	if black[0] != 0 || black[1] != 0x8080 || black[2] != 0x8080 {
		t.Errorf("Lab black = %v, want [0 8080 8080]", black)
	}
	if _, _, _, ok := EndPointsBySpace(SigXYZData); ok {
		t.Errorf("XYZ should not have end points")
	}
}
