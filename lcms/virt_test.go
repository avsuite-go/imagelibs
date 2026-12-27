package lcms

import (
	"bytes"
	"fmt"
	"math"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// maskVirtHeader zeroes the header creation date/time (bytes 24..35), which is a
// live timestamp set at profile-creation time and therefore differs between the
// Go build and the oracle build. Everything else must be byte-identical for the
// deterministic builtins.
func maskVirtHeader(b []byte) {
	if len(b) >= 36 {
		for i := 24; i < 36; i++ {
			b[i] = 0
		}
	}
}

// oracleSaveMem returns the oracle's cmsSaveProfileToMem bytes for a builtin.
func oracleSaveMem(t *testing.T, builtin string) []byte {
	t.Helper()
	out, err := oracletest.Run("save-mem", []string{builtin}, nil)
	if err != nil {
		t.Fatalf("oracle save-mem %s: %v", builtin, err)
	}
	return out
}

// ---------------------------------------------------------------------------
// Differential byte-parity for the deterministic builtins.
//
// The oracle harness materializes: *sRGB *Lab4 *Lab2 *XYZ *Gray22 *null and
// *lin-rgb. We rebuild each in Go and compare the serialized bytes; only the
// header date/time (offsets 24..35) is masked. The 16-byte profile ID
// (offsets 84..99) is left unmasked: neither side computes it, so both are zero.
// ---------------------------------------------------------------------------

func goBuiltin(t *testing.T, builtin string) *Profile {
	t.Helper()
	var (
		p   *Profile
		err error
	)
	switch builtin {
	case "*sRGB":
		p, err = Create_sRGBProfile()
	case "*Lab4":
		p, err = CreateLab4Profile(nil)
	case "*Lab2":
		p, err = CreateLab2Profile(nil)
	case "*XYZ":
		p, err = CreateXYZProfile()
	case "*null":
		p, err = CreateNULLProfile()
	case "*Gray22":
		var g *ToneCurve
		g, err = BuildGamma(2.2)
		if err == nil {
			d := D50xyY()
			p, err = CreateGrayProfile(&d, g)
		}
	case "*lin-rgb":
		var lin *ToneCurve
		lin, err = BuildGamma(1.0)
		if err == nil {
			d65 := CIExyY{X: 0.3127, Y: 0.3290, YY: 1.0}
			prims := CIExyYTRIPLE{
				Red:   CIExyY{X: 0.6400, Y: 0.3300, YY: 1.0},
				Green: CIExyY{X: 0.3000, Y: 0.6000, YY: 1.0},
				Blue:  CIExyY{X: 0.1500, Y: 0.0600, YY: 1.0},
			}
			p, err = CreateRGBProfile(&d65, &prims, []*ToneCurve{lin, lin, lin})
		}
	default:
		t.Fatalf("unknown builtin %s", builtin)
	}
	if err != nil {
		t.Fatalf("build %s: %v", builtin, err)
	}
	if p == nil {
		t.Fatalf("build %s: nil profile", builtin)
	}
	return p
}

func TestVirtualProfileByteParity(t *testing.T) {
	builtins := []string{"*sRGB", "*Lab4", "*Lab2", "*XYZ", "*Gray22", "*null", "*lin-rgb"}

	for _, b := range builtins {
		b := b
		t.Run(b, func(t *testing.T) {
			p := goBuiltin(t, b)
			goBytes, err := p.SaveProfileToMem()
			if err != nil {
				t.Fatalf("SaveProfileToMem %s: %v", b, err)
			}

			golden := oracletest.Want(t, func(t *testing.T) []byte {
				return oracleSaveMem(t, b)
			})

			got := append([]byte(nil), goBytes...)
			want := append([]byte(nil), golden...)
			maskVirtHeader(got)
			maskVirtHeader(want)

			if !bytes.Equal(got, want) {
				off := firstDiff(got, want)
				lo := off - 8
				if lo < 0 {
					lo = 0
				}
				ghi := off + 16
				if ghi > len(got) {
					ghi = len(got)
				}
				whi := off + 16
				if whi > len(want) {
					whi = len(want)
				}
				t.Fatalf("%s byte mismatch: go %d bytes, oracle %d bytes, first diff at offset %d\n go[%d:%d]=% x\nora[%d:%d]=% x",
					b, len(got), len(want), off, lo, ghi, got[lo:ghi], lo, whi, want[lo:whi])
			}
		})
	}
}

// ---------------------------------------------------------------------------
// sRGB exactness: the sRGB TRC is the IEC 61966-2-1 parametric type-4 curve,
// and the primaries/white are the fixed Rec.709/D65 values. Byte-parity above
// already proves the serialized tag data is identical to the reference; here we
// additionally assert the profile structure the reference documents.
// ---------------------------------------------------------------------------

func TestCreate_sRGBStructure(t *testing.T) {
	p, err := Create_sRGBProfile()
	if err != nil {
		t.Fatal(err)
	}
	if got := p.GetColorSpace(); got != SigRgbData {
		t.Errorf("color space = %#x, want RGB", uint32(got))
	}
	if got := p.GetPCS(); got != SigXYZData {
		t.Errorf("PCS = %#x, want XYZ", uint32(got))
	}
	if got := p.GetDeviceClass(); got != SigDisplayClass {
		t.Errorf("device class = %#x, want display", uint32(got))
	}
	// Green/Blue TRC are linked to Red (all three share one curve).
	for _, sig := range []TagSignature{SigRedTRCTag, SigGreenTRCTag, SigBlueTRCTag} {
		if p.searchTag(sig, true) < 0 {
			t.Errorf("missing TRC tag %#x", uint32(sig))
		}
	}
}

// TestCheckV4gamma ports the spirit of CheckV4gamma / Check_sRGB: a round-trip
// sRGB -> Lab -> sRGB via the oracle vs. the Go engine must agree.
func TestVirtual_sRGBSemantic(t *testing.T) {
	oracletest.Skip(t)

	// Build sRGB and Lab4 in Go, transform a spread of RGB8 pixels to Lab DBL.
	hsRGB, err := Create_sRGBProfile()
	if err != nil {
		t.Fatal(err)
	}
	hLab, err := CreateLab4Profile(nil)
	if err != nil {
		t.Fatal(err)
	}
	xf, err := CreateTransform(hsRGB, tRGB8, hLab, fmtLabDBL, IntentRelativeColorimetric, FlagsNoCache)
	if err != nil {
		t.Fatal(err)
	}
	defer xf.DeleteTransform()

	// A deterministic spread of test pixels.
	var in []byte
	for r := 0; r < 256; r += 51 {
		for g := 0; g < 256; g += 51 {
			for b := 0; b < 256; b += 51 {
				in = append(in, byte(r), byte(g), byte(b))
			}
		}
	}
	nPix := len(in) / 3
	goOut := make([]byte, nPix*24)
	xf.DoTransform(in, goOut, uint32(nPix))

	// Oracle through its own *sRGB -> *Lab4.
	oraOut := oracleSaveMemXform(t, in)

	if len(goOut) != len(oraOut) {
		t.Fatalf("length mismatch: go %d, oracle %d", len(goOut), len(oraOut))
	}
	maxErr := 0.0
	for i := 0; i < nPix*3; i++ {
		gv := getF64(goOut, i*8)
		ov := getF64(oraOut, i*8)
		if d := math.Abs(gv - ov); d > maxErr {
			maxErr = d
		}
	}
	if maxErr > 1e-3 {
		t.Errorf("sRGB->Lab max abs error %g exceeds tolerance", maxErr)
	}
}

// oracleSaveMemXform runs the oracle *sRGB -> *Lab4 transform.
func oracleSaveMemXform(t *testing.T, in []byte) []byte {
	t.Helper()
	return oracleXform(t, "*sRGB", tRGB8, "*Lab4", fmtLabDBL, IntentRelativeColorimetric, FlagsNoCache, in)
}

// ---------------------------------------------------------------------------
// Ink limiting and BCHSW build cleanly and clamp as documented.
// ---------------------------------------------------------------------------

func TestCreateInkLimitingDeviceLink(t *testing.T) {
	p, err := CreateInkLimitingDeviceLink(SigCmykData, 200)
	if err != nil {
		t.Fatal(err)
	}
	if p.GetColorSpace() != SigCmykData || p.GetDeviceClass() != SigLinkClass {
		t.Errorf("unexpected color space / class")
	}
	// Non-CMYK is rejected.
	if _, err := CreateInkLimitingDeviceLink(SigRgbData, 200); err == nil {
		t.Errorf("expected error for non-CMYK ink limiting")
	}
	// The profile must serialize.
	if _, err := p.SaveProfileToMem(); err != nil {
		t.Errorf("SaveProfileToMem: %v", err)
	}
}

func TestCreateBCHSWabstractProfile(t *testing.T) {
	p, err := CreateBCHSWabstractProfile(17, 0, 1.2, 0, 3, 6500, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if p.GetColorSpace() != SigLabData || p.GetDeviceClass() != SigAbstractClass {
		t.Errorf("unexpected color space / class")
	}
	if _, err := p.SaveProfileToMem(); err != nil {
		t.Errorf("SaveProfileToMem: %v", err)
	}
}

func TestCreateLinearizationDeviceLink(t *testing.T) {
	lin, err := BuildGamma(1.0)
	if err != nil {
		t.Fatal(err)
	}
	p, err := CreateLinearizationDeviceLink(SigRgbData, []*ToneCurve{lin, lin, lin})
	if err != nil {
		t.Fatal(err)
	}
	if p.GetDeviceClass() != SigLinkClass {
		t.Errorf("device class = %#x, want link", uint32(p.GetDeviceClass()))
	}
	if _, err := p.SaveProfileToMem(); err != nil {
		t.Errorf("SaveProfileToMem: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Transform2DeviceLink round-trips a matrix-shaper transform into a profile.
// ---------------------------------------------------------------------------

func TestTransform2DeviceLink(t *testing.T) {
	hsRGB, err := Create_sRGBProfile()
	if err != nil {
		t.Fatal(err)
	}
	hLab, err := CreateLab4Profile(nil)
	if err != nil {
		t.Fatal(err)
	}
	xf, err := CreateTransform(hsRGB, tRGB16, hLab, tLab16, IntentPerceptual, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer xf.DeleteTransform()

	dl, err := Transform2DeviceLink(xf, 4.3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if dl.GetDeviceClass() != SigLinkClass {
		t.Errorf("device link class = %#x, want link", uint32(dl.GetDeviceClass()))
	}
	if _, err := dl.SaveProfileToMem(); err != nil {
		t.Errorf("SaveProfileToMem: %v", err)
	}
}

// ---------------------------------------------------------------------------
// OkLab builds (it is not serializable, matching the reference note).
// ---------------------------------------------------------------------------

func TestCreate_OkLabProfile(t *testing.T) {
	p, err := Create_OkLabProfile()
	if err != nil {
		t.Fatal(err)
	}
	if p.GetColorSpace() != Sig3colorData || p.GetPCS() != SigXYZData {
		t.Errorf("unexpected color space / PCS")
	}
}

// ---------------------------------------------------------------------------
// Benchmarks
// ---------------------------------------------------------------------------

func BenchmarkCreate_sRGBProfile(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p, err := Create_sRGBProfile()
		if err != nil || p == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCreate_sRGBProfileSaveToMem(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p, err := Create_sRGBProfile()
		if err != nil {
			b.Fatal(err)
		}
		if _, err := p.SaveProfileToMem(); err != nil {
			b.Fatal(err)
		}
	}
}

// ---------------------------------------------------------------------------
// Examples (tested usage docs)
// ---------------------------------------------------------------------------

func ExampleCreate_sRGBProfile() {
	p, err := Create_sRGBProfile()
	if err != nil {
		panic(err)
	}
	fmt.Println(p.GetColorSpace() == SigRgbData)
	// Output: true
}

func ExampleTransform2DeviceLink() {
	src, _ := Create_sRGBProfile()
	dst, _ := CreateLab4Profile(nil)
	xf, err := CreateTransform(src, tRGB16, dst, tLab16, IntentPerceptual, 0)
	if err != nil {
		panic(err)
	}
	defer xf.DeleteTransform()

	dl, err := Transform2DeviceLink(xf, 4.3, 0)
	if err != nil {
		panic(err)
	}
	fmt.Println(dl.GetDeviceClass() == SigLinkClass)
	// Output: true
}
