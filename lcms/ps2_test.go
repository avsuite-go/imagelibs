package lcms

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// createdLine matches the single non-deterministic line of CRD output (the
// ctime stamp emitted by emitHeader). Differential comparisons neutralize it on
// both sides so the rest of the bytes must match exactly.
var createdLine = regexp.MustCompile(`(?m)^% Created: .*$`)

func maskCreated(b []byte) []byte {
	return createdLine.ReplaceAll(b, []byte("% Created: X"))
}

// psOpenGo opens the profile named by arg for the Go side. "*sRGB" uses the
// built-in virtual profile; anything else is a file under testdata.
func psOpenGo(t *testing.T, arg string) *Profile {
	t.Helper()
	switch arg {
	case "*sRGB":
		p, err := Create_sRGBProfile()
		if err != nil {
			t.Fatalf("Create_sRGBProfile: %v", err)
		}
		return p
	case "*Gray22":
		// Same construction as the oracle *Gray22 builtin (BuildGamma 2.2,
		// D50 white). TestVirtualProfileByteParity proves the two are
		// byte-identical, so the PS output is a fair byte-exact differential.
		g, err := BuildGamma(2.2)
		if err != nil {
			t.Fatalf("BuildGamma: %v", err)
		}
		d := D50xyY()
		p, err := CreateGrayProfile(&d, g)
		if err != nil {
			t.Fatalf("CreateGrayProfile: %v", err)
		}
		return p
	}
	p, err := OpenProfileFromMem(readTestProfile(t, arg))
	if err != nil {
		t.Fatalf("open %s: %v", arg, err)
	}
	return p
}

// psOracleArg maps arg to the argument the oracle open_profile understands.
func psOracleArg(arg string) string {
	if len(arg) > 0 && arg[0] == '*' {
		return arg
	}
	return "testdata/" + arg
}

type psCase struct {
	profile  string
	resource string // "csa" or "crd"
	intent   uint32
	flags    uint32
}

func (c psCase) name() string {
	return fmt.Sprintf("%s_%s_i%d_f0x%x", c.profile, c.resource, c.intent, c.flags)
}

func (c psCase) goGen(t *testing.T) []byte {
	p := psOpenGo(t, c.profile)
	var out []byte
	var err error
	if c.resource == "csa" {
		out, err = GetPostScriptCSA(p, c.intent, c.flags)
	} else {
		out, err = GetPostScriptCRD(p, c.intent, c.flags)
	}
	if err != nil {
		t.Fatalf("%s: Go generation failed: %v", c.name(), err)
	}
	return out
}

// psCases enumerates the profile x resource x intent x flags matrix exercised
// by the differential test. File profiles are byte-for-byte differential
// targets (identical input bytes on both sides). *sRGB depends on the virtual
// profile port matching the reference.
var psCases = []psCase{
	// RGB matrix-shaper, PCS=XYZ -> CIEBasedABC CSA.
	{"test5.icc", "csa", IntentPerceptual, 0},
	{"test5.icc", "crd", IntentPerceptual, 0},
	{"test5.icc", "crd", IntentRelativeColorimetric, 0},
	{"test5.icc", "crd", IntentRelativeColorimetric, FlagsBlackPointCompensation},
	{"test5.icc", "crd", IntentAbsoluteColorimetric, 0},
	// RGB LUT, PCS=Lab -> CIEBasedDEF (3 channel) CSA.
	{"test3.icc", "csa", IntentPerceptual, 0},
	{"test3.icc", "crd", IntentPerceptual, 0},
	{"test3.icc", "crd", IntentRelativeColorimetric, FlagsBlackPointCompensation},
	// CMYK LUT, PCS=Lab -> CIEBasedDEFG (4 channel) CSA.
	{"test1.icc", "csa", IntentPerceptual, 0},
	{"test1.icc", "crd", IntentPerceptual, 0},
	{"test1.icc", "crd", IntentRelativeColorimetric, 0},
	{"test1.icc", "crd", IntentAbsoluteColorimetric, 0},
	// Other well-formed profiles.
	{"test2.icc", "csa", IntentPerceptual, 0},
	{"test2.icc", "crd", IntentPerceptual, 0},
	{"test4.icc", "csa", IntentPerceptual, 0},
	{"test4.icc", "crd", IntentPerceptual, 0},
	{"new.icc", "csa", IntentPerceptual, 0},
	{"new.icc", "crd", IntentPerceptual, 0},
	// Virtual sRGB (depends on the virtual-profile port).
	{"*sRGB", "csa", IntentPerceptual, 0},
	{"*sRGB", "crd", IntentPerceptual, 0},
	// Virtual gray (2.2 gamma, D50) -> CIEBasedA CSA / gray CRD path. The Go
	// profile is byte-identical to the oracle *Gray22 builtin.
	{"*Gray22", "csa", IntentPerceptual, 0},
	{"*Gray22", "crd", IntentPerceptual, 0},
	{"*Gray22", "crd", IntentRelativeColorimetric, 0},
}

// TestPostScriptDifferential compares the Go-generated CSA/CRD byte-for-byte
// against the reference oracle for each case, neutralizing only the CRD ctime
// stamp.
func TestPostScriptDifferential(t *testing.T) {
	oracletest.Skip(t)

	for _, c := range psCases {
		c := c
		t.Run(c.name(), func(t *testing.T) {
			ref, err := oracletest.Run("ps2", []string{
				c.resource, psOracleArg(c.profile),
				strconv.FormatUint(uint64(c.intent), 10),
				"0x" + strconv.FormatUint(uint64(c.flags), 16),
			}, nil)
			if err != nil {
				t.Fatalf("oracle ps2: %v", err)
			}

			got := c.goGen(t)

			refM := maskCreated(ref)
			gotM := maskCreated(got)
			if !bytes.Equal(refM, gotM) {
				t.Errorf("byte mismatch (%d oracle bytes, %d Go bytes)\n%s",
					len(ref), len(got), psFirstDiff(refM, gotM))
			}
		})
	}
}

// psFirstDiff returns a short human description of the first differing region.
func psFirstDiff(a, b []byte) string {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			lo := i - 40
			if lo < 0 {
				lo = 0
			}
			ahi := i + 40
			if ahi > len(a) {
				ahi = len(a)
			}
			bhi := i + 40
			if bhi > len(b) {
				bhi = len(b)
			}
			return fmt.Sprintf("first diff at byte %d:\n  oracle: %q\n  go    : %q", i, a[lo:ahi], b[lo:bhi])
		}
	}
	return fmt.Sprintf("common prefix equal; lengths differ oracle=%d go=%d", len(a), len(b))
}

// TestCheckPostScript ports the spirit of testcms2.c CheckPostScript: generate
// CSA and CRD for a set of profiles and assert they are non-empty and carry the
// expected structural tokens.
func TestCheckPostScript(t *testing.T) {
	for _, name := range []string{"test1.icc", "test2.icc", "test3.icc", "test4.icc", "test5.icc", "new.icc"} {
		name := name
		t.Run(name, func(t *testing.T) {
			p := psOpenGo(t, name)

			csa, err := GetPostScriptCSA(p, IntentPerceptual, 0)
			if err != nil {
				t.Fatalf("CSA: %v", err)
			}
			if len(csa) == 0 {
				t.Fatal("CSA is empty")
			}
			if !bytes.Contains(csa, []byte("/CIEBased")) {
				t.Errorf("CSA lacks a /CIEBased* array:\n%s", head(csa))
			}

			crd, err := GetPostScriptCRD(p, IntentPerceptual, 0)
			if err != nil {
				t.Fatalf("CRD: %v", err)
			}
			if len(crd) == 0 {
				t.Fatal("CRD is empty")
			}
			for _, tok := range [][]byte{
				[]byte("%!PS-Adobe-3.0"),
				[]byte("/ColorRenderingType 1"),
				[]byte("/RenderTable"),
				[]byte("%%EndResource"),
			} {
				if !bytes.Contains(crd, tok) {
					t.Errorf("CRD lacks %q", tok)
				}
			}
		})
	}
}

// TestPostScriptNoDefaultResource checks that cmsFLAGS_NODEFAULTRESOURCEDEF
// suppresses the header and the defineresource trailer (deterministic output,
// no ctime).
func TestPostScriptNoDefaultResource(t *testing.T) {
	p := psOpenGo(t, "test5.icc")
	crd, err := GetPostScriptCRD(p, IntentPerceptual, FlagsNoDefaultResourceDef)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(crd, []byte("%!PS-Adobe-3.0")) {
		t.Error("header emitted despite NODEFAULTRESOURCEDEF")
	}
	if bytes.Contains(crd, []byte("defineresource")) {
		t.Error("defineresource emitted despite NODEFAULTRESOURCEDEF")
	}
	if bytes.Contains(crd, []byte("% Created:")) {
		t.Error("output is not deterministic under NODEFAULTRESOURCEDEF")
	}
}

func head(b []byte) []byte {
	if len(b) > 200 {
		return b[:200]
	}
	return b
}

// FuzzGetPostScriptCSA feeds arbitrary bytes as a profile to ensure the
// generator never panics on malformed input. Well-formed testdata profiles seed
// the corpus.
func FuzzGetPostScriptCSA(f *testing.F) {
	for _, name := range []string{"test1.icc", "test3.icc", "test5.icc"} {
		f.Add(readTestProfile(f, name))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := OpenProfileFromMem(data)
		if err != nil || p == nil {
			return
		}
		// Must not panic regardless of profile contents.
		_, _ = GetPostScriptCSA(p, IntentPerceptual, 0)
		_, _ = GetPostScriptCRD(p, IntentPerceptual, 0)
	})
}

func BenchmarkGetPostScriptCRD(b *testing.B) {
	data := readTestProfile(b, "test1.icc")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := OpenProfileFromMem(data)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := GetPostScriptCRD(p, IntentPerceptual, 0); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetPostScriptCSA(b *testing.B) {
	data := readTestProfile(b, "test5.icc")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := OpenProfileFromMem(data)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := GetPostScriptCSA(p, IntentPerceptual, 0); err != nil {
			b.Fatal(err)
		}
	}
}

func ExampleGetPostScriptCSA() {
	p, err := OpenProfileFromFile("testdata/test5.icc", "r")
	if err != nil {
		fmt.Println(err)
		return
	}
	csa, err := GetPostScriptCSA(p, IntentPerceptual, 0)
	if err != nil {
		fmt.Println(err)
		return
	}
	// The first line names the CIEBased colour-space array flavour.
	fmt.Printf("%s\n", bytes.SplitN(csa, []byte("\n"), 2)[0])
	// Output: [ /CIEBasedABC
}
