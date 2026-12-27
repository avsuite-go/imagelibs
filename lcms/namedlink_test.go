package lcms

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// buildNamedColorProfile constructs an RGB-device named-color profile with a
// small Pantone-like ncl2 list (prefix "Pantone ", suffix " C"), PCS = Lab.
// It mirrors what a real spot-color profile carries so both the device-link and
// the PostScript spot-table paths have real data to serialize.
func buildNamedColorProfile(t *testing.T) *Profile {
	t.Helper()

	ncl := AllocNamedColorList(3, 3, "Pantone ", " C")
	if ncl == nil {
		t.Fatal("AllocNamedColorList returned nil")
	}
	lab := func(l, a, b float64) *[3]uint16 {
		e := Float2LabEncoded(CIELab{L: l, A: a, B: b})
		return &e
	}
	dev := func(r, g, b uint16) *[maxChannels]uint16 {
		var d [maxChannels]uint16
		d[0], d[1], d[2] = r, g, b
		return &d
	}
	ncl.AppendNamedColor("Red 032", lab(53.24, 80.09, 67.20), dev(65535, 0, 0))
	ncl.AppendNamedColor("Green", lab(87.74, -86.18, 83.18), dev(0, 65535, 0))
	ncl.AppendNamedColor("Reflex Blue", lab(32.30, 79.19, -107.86), dev(4369, 8738, 52428))

	p := CreateProfilePlaceholder()
	if p == nil {
		t.Fatal("CreateProfilePlaceholder returned nil")
	}
	p.SetProfileVersion(4.3)
	p.SetDeviceClass(SigNamedColorClass)
	p.SetColorSpace(SigRgbData)
	p.SetPCS(SigLabData)
	if err := p.WriteTag(SigNamedColor2Tag, ncl); err != nil {
		t.Fatalf("write ncl2: %v", err)
	}
	if err := p.setTextTags("named color test"); err != nil {
		t.Fatalf("setTextTags: %v", err)
	}
	return p
}

// saveNamedColorProfile writes the constructed named-color profile to a temp
// .icc and returns the path (for oracle commands that open by filename).
func saveNamedColorProfile(t *testing.T, p *Profile) string {
	t.Helper()
	b, err := p.SaveProfileToMem()
	if err != nil {
		t.Fatalf("SaveProfileToMem: %v", err)
	}
	path := filepath.Join(t.TempDir(), "named.icc")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatalf("write named profile: %v", err)
	}
	return path
}

// TestNamedColorDevicelinkStructural builds a named-color transform, converts it
// to a device link, and checks the resulting profile is a NamedColorClass
// profile whose ncl2 tag round-trips the original names/count. Runs without the
// oracle.
func TestNamedColorDevicelinkStructural(t *testing.T) {
	named := buildNamedColorProfile(t)
	out, err := Create_sRGBProfile()
	if err != nil {
		t.Fatalf("Create_sRGBProfile: %v", err)
	}

	xf, err := CreateTransform(named, psTypeNamedColorIdx, out, rgb16Fmt, IntentPerceptual, 0)
	if err != nil {
		t.Fatalf("CreateTransform: %v", err)
	}

	// GetNamedColorList must expose the transform's list.
	if got := xf.GetNamedColorList(); got == nil || got.Count() != 3 {
		t.Fatalf("GetNamedColorList: %v", got)
	}

	dl, err := Transform2DeviceLink(xf, 4.3, 0)
	if err != nil {
		t.Fatalf("Transform2DeviceLink: %v", err)
	}
	if dl.GetDeviceClass() != SigNamedColorClass {
		t.Errorf("device class = %#x, want NamedColor", uint32(dl.GetDeviceClass()))
	}
	if dl.GetPCS() != SigLabData {
		t.Errorf("PCS = %#x, want Lab", uint32(dl.GetPCS()))
	}
	if dl.GetColorSpace() != SigRgbData {
		t.Errorf("colorspace = %#x, want RGB (exit space)", uint32(dl.GetColorSpace()))
	}

	ncl, ok := dl.readTagPtr(SigNamedColor2Tag).(*NamedColorList)
	if !ok || ncl == nil {
		t.Fatalf("device link missing ncl2 tag")
	}
	if ncl.Count() != 3 {
		t.Fatalf("ncl2 count = %d, want 3", ncl.Count())
	}
	if ncl.ColorantCount() != 3 {
		t.Errorf("ncl2 colorant count = %d, want 3", ncl.ColorantCount())
	}
	wantNames := []string{"Red 032", "Green", "Reflex Blue"}
	for i, want := range wantNames {
		name, _, _, _, _, ok := ncl.Info(uint32(i))
		if !ok || name != want {
			t.Errorf("color %d name = %q, want %q", i, name, want)
		}
	}
}

// TestNamedColorDevicelinkDifferential builds the device link on both sides from
// the identical saved named-color profile and compares the serialized bytes
// (header date/time masked).
func TestNamedColorDevicelinkDifferential(t *testing.T) {
	oracletest.Skip(t)

	named := buildNamedColorProfile(t)
	path := saveNamedColorProfile(t, named)

	ref, err := oracletest.Run("t2dl-named", []string{path}, nil)
	if err != nil {
		t.Fatalf("oracle t2dl-named: %v", err)
	}

	// Reload from the same bytes so both sides start identical.
	reloaded, err := OpenProfileFromFile(path, "r")
	if err != nil {
		t.Fatalf("reopen named profile: %v", err)
	}
	out, err := Create_sRGBProfile()
	if err != nil {
		t.Fatalf("Create_sRGBProfile: %v", err)
	}
	xf, err := CreateTransform(reloaded, psTypeNamedColorIdx, out, rgb16Fmt, IntentPerceptual, 0)
	if err != nil {
		t.Fatalf("CreateTransform: %v", err)
	}
	dl, err := Transform2DeviceLink(xf, 4.3, 0)
	if err != nil {
		t.Fatalf("Transform2DeviceLink: %v", err)
	}
	got, err := dl.SaveProfileToMem()
	if err != nil {
		t.Fatalf("SaveProfileToMem: %v", err)
	}

	gm := append([]byte(nil), got...)
	rm := append([]byte(nil), ref...)
	maskVirtHeader(gm)
	maskVirtHeader(rm)
	if !bytes.Equal(gm, rm) {
		t.Errorf("device-link byte mismatch (oracle %d, go %d bytes); first diff at %d",
			len(ref), len(got), firstDiff(gm, rm))
	}
}

// rgb16Fmt is TYPE_RGB_16.
const rgb16Fmt = uint32(PTRGB)<<16 | uint32(3)<<3 | uint32(2)<<0

// TestPostScriptNamedColorDifferential runs the HP spot-table CSA/CRD generator
// (WriteNamedColorCSA / WriteNamedColorCRD) on a constructed named-color profile
// and compares byte-for-byte with the oracle running ps2 on the identical saved
// profile. The single CRD ctime line is masked; everything else is byte-exact.
func TestPostScriptNamedColorDifferential(t *testing.T) {
	oracletest.Skip(t)

	named := buildNamedColorProfile(t)
	path := saveNamedColorProfile(t, named)

	reloaded, err := OpenProfileFromFile(path, "r")
	if err != nil {
		t.Fatalf("reopen named profile: %v", err)
	}

	cases := []struct {
		resource string
		intent   uint32
	}{
		{"csa", IntentPerceptual},
		{"crd", IntentPerceptual},
	}

	for _, c := range cases {
		c := c
		t.Run(c.resource, func(t *testing.T) {
			ref, err := oracletest.Run("ps2", []string{
				c.resource, path,
				strconv.FormatUint(uint64(c.intent), 10), "0x0",
			}, nil)
			if err != nil {
				t.Fatalf("oracle ps2 %s: %v", c.resource, err)
			}

			var got []byte
			if c.resource == "csa" {
				got, err = GetPostScriptCSA(reloaded, c.intent, 0)
			} else {
				got, err = GetPostScriptCRD(reloaded, c.intent, 0)
			}
			if err != nil {
				t.Fatalf("Go ps2 %s: %v", c.resource, err)
			}

			if !bytes.Equal(maskCreated(ref), maskCreated(got)) {
				t.Errorf("%s byte mismatch (oracle %d, go %d)\n%s",
					c.resource, len(ref), len(got), psFirstDiff(maskCreated(ref), maskCreated(got)))
			}
		})
	}
}
