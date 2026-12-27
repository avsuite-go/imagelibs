package lcms

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// openProfile is a test helper to open a testdata profile.
func openProfile(t testing.TB, name string) *Profile {
	t.Helper()
	registerTestTagDescriptors()
	p, err := OpenProfileFromMem(readTestProfile(t, name))
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	return p
}

// ---------------------------------------------------------------------------
// Supported intents
// ---------------------------------------------------------------------------

func TestGetSupportedIntents(t *testing.T) {
	total, codes, descs := GetSupportedIntents(200)
	if total != 10 {
		t.Fatalf("total supported intents = %d, want 10", total)
	}
	if len(codes) != 10 || len(descs) != 10 {
		t.Fatalf("returned %d codes / %d descs, want 10/10", len(codes), len(descs))
	}
	wantCodes := []uint32{0, 1, 2, 3, 10, 11, 12, 13, 14, 15}
	for i, c := range wantCodes {
		if codes[i] != c {
			t.Errorf("code[%d] = %d, want %d", i, codes[i], c)
		}
	}
	if descs[0] != "Perceptual" || descs[3] != "Absolute colorimetric" ||
		descs[4] != "Perceptual preserving black ink" ||
		descs[9] != "Saturation preserving black plane" {
		t.Errorf("unexpected descriptions: %v", descs)
	}
}

// TestGetSupportedIntentsCapped checks the nMax truncation while total counts all.
func TestGetSupportedIntentsCapped(t *testing.T) {
	total, codes, descs := GetSupportedIntents(3)
	if total != 10 {
		t.Fatalf("total = %d, want 10", total)
	}
	if len(codes) != 3 || len(descs) != 3 {
		t.Fatalf("capped to %d/%d, want 3/3", len(codes), len(descs))
	}
}

// TestRegisterIntentPlugin verifies a plug-in intent is discoverable and takes
// precedence over the built-in of the same code.
func TestRegisterIntentPlugin(t *testing.T) {
	ctx, err := NewContext(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	pl := &PluginRenderingIntent{
		PluginBase:  PluginBase{Magic: pluginMagicNumber, ExpectedVersion: Version, Type: pluginRenderingIntentSig},
		Intent:      0,
		Description: "My Perceptual",
		Link: func(ctx *Context, n uint32, intents []uint32, profiles []*Profile,
			bpc []bool, states []float64, flags uint32) (*Pipeline, error) {
			called = true
			return ctx.PipelineAlloc(3, 3)
		},
	}
	if err := ctx.RegisterPlugins(pl); err != nil {
		t.Fatal(err)
	}

	it := ctx.searchIntent(0)
	if it == nil || it.Description != "My Perceptual" {
		t.Fatalf("plugin intent not found first: %+v", it)
	}

	total, _, descs := ctx.GetSupportedIntents(200)
	if total != 11 {
		t.Fatalf("total = %d, want 11 after plugin", total)
	}
	if descs[len(descs)-1] != "My Perceptual" {
		t.Errorf("plugin desc not last: %v", descs)
	}

	// Dispatch through the plugin.
	p := openProfile(t, "test5.icc")
	if _, err := ctx.LinkProfiles(1, []uint32{0}, []*Profile{p}, []bool{false}, []float64{1.0}, 0); err != nil {
		t.Fatalf("LinkProfiles with plugin: %v", err)
	}
	if !called {
		t.Error("plugin Link was not invoked")
	}
}

// ---------------------------------------------------------------------------
// Black point compensation math
// ---------------------------------------------------------------------------

func TestComputeBlackPointCompensation(t *testing.T) {
	// Hand-check: with equal in/out black points the layer is identity (a=1,b=0).
	bp := CIEXYZ{X: 0.02, Y: 0.02, Z: 0.02}
	m, off := computeBlackPointCompensation(bp, bp)
	for i := 0; i < 3; i++ {
		if math.Abs(m[i][i]-1.0) > 1e-12 {
			t.Errorf("equal BP: m[%d][%d]=%v, want 1", i, i, m[i][i])
		}
		if math.Abs(off[i]) > 1e-12 {
			t.Errorf("equal BP: off[%d]=%v, want 0", i, off[i])
		}
	}

	// General case: verify the defining equations m*bpin+off=bpout, m*D50+off=D50.
	bpin := CIEXYZ{X: 0.01, Y: 0.011, Z: 0.009}
	bpout := CIEXYZ{X: 0.02, Y: 0.021, Z: 0.018}
	m, off = computeBlackPointCompensation(bpin, bpout)
	d50 := D50XYZ()
	checkMap := func(in, want CIEXYZ) {
		gx := m[0][0]*in.X + off[0]
		gy := m[1][1]*in.Y + off[1]
		gz := m[2][2]*in.Z + off[2]
		if math.Abs(gx-want.X) > 1e-9 || math.Abs(gy-want.Y) > 1e-9 || math.Abs(gz-want.Z) > 1e-9 {
			t.Errorf("map %v -> (%v,%v,%v), want %v", in, gx, gy, gz, want)
		}
	}
	checkMap(bpin, bpout)
	checkMap(d50, d50)
}

// ---------------------------------------------------------------------------
// Black point detection — differential vs oracle
// ---------------------------------------------------------------------------

type bpCase struct {
	profile string
	intent  uint32
	src     bool // cmsDetectBlackPoint instead of destination
}

func (c bpCase) name() string {
	kind := "dst"
	if c.src {
		kind = "src"
	}
	return fmt.Sprintf("%s_i%d_%s", strings.TrimSuffix(c.profile, ".icc"), c.intent, kind)
}

var blackPointCases = []bpCase{
	{"test5.icc", 1, false},
	{"test5.icc", 1, true},
	{"test1.icc", 1, false},
	{"test1.icc", 1, true},
	{"test1.icc", 0, false},
	{"test2.icc", 1, false},
	{"test2.icc", 1, true},
	{"new.icc", 1, false},
	{"new.icc", 1, true},
	{"ibm-t61.icc", 1, false},
}

func parseBP(b []byte) (CIEXYZ, bool, error) {
	f := strings.Fields(strings.TrimSpace(string(b)))
	if len(f) != 4 {
		return CIEXYZ{}, false, fmt.Errorf("bad oracle output %q", string(b))
	}
	var v [3]float64
	for i := 0; i < 3; i++ {
		x, err := strconv.ParseFloat(f[i], 64)
		if err != nil {
			return CIEXYZ{}, false, err
		}
		v[i] = x
	}
	ok := f[3] == "1"
	return CIEXYZ{X: v[0], Y: v[1], Z: v[2]}, ok, nil
}

func TestBlackPointDifferential(t *testing.T) {
	for _, c := range blackPointCases {
		t.Run(c.name(), func(t *testing.T) {
			golden := oracletest.Want(t, func(t *testing.T) []byte {
				a := []string{"testdata/" + c.profile, strconv.FormatUint(uint64(c.intent), 10)}
				if c.src {
					a = append(a, "src")
				}
				out, err := oracletest.Run("blackpoint", a, nil)
				if err != nil {
					t.Fatalf("oracle blackpoint: %v", err)
				}
				return out
			})

			wantXYZ, _, err := parseBP(golden)
			if err != nil {
				t.Fatal(err)
			}

			p := openProfile(t, c.profile)
			var gotXYZ CIEXYZ
			if c.src {
				gotXYZ, _ = p.DetectBlackPoint(c.intent, 0)
			} else {
				gotXYZ, _ = p.DetectDestinationBlackPoint(c.intent, 0)
			}

			const tol = 1e-6
			if math.Abs(gotXYZ.X-wantXYZ.X) > tol ||
				math.Abs(gotXYZ.Y-wantXYZ.Y) > tol ||
				math.Abs(gotXYZ.Z-wantXYZ.Z) > tol {
				t.Errorf("black point mismatch\n got  %+v\n want %+v", gotXYZ, wantXYZ)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Profile chaining structure
// ---------------------------------------------------------------------------

func hasStage(lut *Pipeline, typ StageSignature) bool {
	for _, s := range stageTypes(lut) {
		if s == typ {
			return true
		}
	}
	return false
}

// TestLinkStructureRGBtoCMYK links an RGB (XYZ-PCS) profile to a CMYK (Lab-PCS)
// profile and checks the chained pipeline's channel counts and that the
// XYZ->Lab PCS-connection stage was inserted by AddConversion.
func TestLinkStructureRGBtoCMYK(t *testing.T) {
	rgb := openProfile(t, "test5.icc")  // RGB display, XYZ PCS (matrix shaper)
	cmyk := openProfile(t, "test1.icc") // CMYK output, Lab PCS (CLUT)

	lut, err := DefaultContext().DefaultICCintents(2,
		[]uint32{IntentRelativeColorimetric, IntentRelativeColorimetric},
		[]*Profile{rgb, cmyk},
		[]bool{false, false},
		[]float64{1.0, 1.0}, 0)
	if err != nil {
		t.Fatalf("link RGB->CMYK: %v", err)
	}

	if lut.InputChannelsCount() != 3 {
		t.Errorf("input channels = %d, want 3", lut.InputChannelsCount())
	}
	if lut.OutputChannelsCount() != 4 {
		t.Errorf("output channels = %d, want 4", lut.OutputChannelsCount())
	}
	// The RGB profile's PCS is XYZ and the CMYK profile's PCS is Lab, so a
	// XYZ->Lab conversion stage must be present.
	if !hasStage(lut, SigXYZ2LabElemType) {
		t.Errorf("missing XYZ->Lab PCS-connection stage; stages = %v", stageTypes(lut))
	}

	// Behavioural spot check: a mid-gray RGB maps to finite in-range CMYK.
	in := []float32{0.5, 0.5, 0.5}
	out := make([]float32, 4)
	lut.EvalFloat(in, out)
	for i, v := range out {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("CMYK[%d] not finite: %v", i, v)
		}
		if v < -0.001 || v > 1.001 {
			t.Errorf("CMYK[%d] out of range: %v", i, v)
		}
	}
}

// TestLinkStructureLabConnection links two Lab-PCS profiles (RGB->CMYK) and
// verifies NO XYZ conversion stage is needed because both connect in Lab.
func TestLinkStructureLabConnection(t *testing.T) {
	rgb := openProfile(t, "test3.icc")  // RGB, Lab PCS
	cmyk := openProfile(t, "test1.icc") // CMYK, Lab PCS

	lut, err := DefaultContext().DefaultICCintents(2,
		[]uint32{IntentPerceptual, IntentPerceptual},
		[]*Profile{rgb, cmyk},
		[]bool{false, false},
		[]float64{1.0, 1.0}, 0)
	if err != nil {
		t.Fatalf("link Lab-connected RGB->CMYK: %v", err)
	}
	if lut.InputChannelsCount() != 3 || lut.OutputChannelsCount() != 4 {
		t.Errorf("channels = %d->%d, want 3->4", lut.InputChannelsCount(), lut.OutputChannelsCount())
	}
	// Both PCS are Lab and BPC is off, so the conversion layer is empty: no
	// XYZ<->Lab stages inserted by AddConversion.
	if hasStage(lut, SigXYZ2LabElemType) || hasStage(lut, SigLab2XYZElemType) {
		t.Errorf("unexpected XYZ/Lab conversion in Lab-connected chain; stages = %v", stageTypes(lut))
	}
}

// TestLinkAbsoluteColorimetric checks that absolute colorimetric inserts a
// non-empty conversion layer (a matrix stage) that relative colorimetric omits.
func TestLinkAbsoluteColorimetric(t *testing.T) {
	rgb := openProfile(t, "test5.icc")  // XYZ PCS
	cmyk := openProfile(t, "test1.icc") // Lab PCS

	build := func(intent uint32) *Pipeline {
		lut, err := DefaultContext().DefaultICCintents(2,
			[]uint32{intent, intent},
			[]*Profile{rgb, cmyk},
			[]bool{false, false},
			[]float64{1.0, 1.0}, 0)
		if err != nil {
			t.Fatalf("link intent %d: %v", intent, err)
		}
		return lut
	}

	rel := build(IntentRelativeColorimetric)
	abs := build(IntentAbsoluteColorimetric)

	// Absolute colorimetric adds a matrix (white-point scaling) before XYZ->Lab
	// that the identity relative-colorimetric layer omits.
	relMatrices := countStage(rel, SigMatrixElemType)
	absMatrices := countStage(abs, SigMatrixElemType)
	if absMatrices <= relMatrices {
		t.Errorf("absolute colorimetric should add a matrix stage: rel=%d abs=%d", relMatrices, absMatrices)
	}
}

func countStage(lut *Pipeline, typ StageSignature) int {
	n := 0
	for _, s := range stageTypes(lut) {
		if s == typ {
			n++
		}
	}
	return n
}

// ---------------------------------------------------------------------------
// LinkProfiles guards and robustness
// ---------------------------------------------------------------------------

func TestLinkProfilesGuards(t *testing.T) {
	p := openProfile(t, "test5.icc")

	// Zero profiles.
	if _, err := DefaultContext().LinkProfiles(0, nil, nil, nil, nil, 0); err == nil {
		t.Error("LinkProfiles(0) should fail")
	}

	// Unknown intent.
	_, err := DefaultContext().LinkProfiles(1, []uint32{99}, []*Profile{p},
		[]bool{false}, []float64{1.0}, 0)
	if err == nil {
		t.Error("unknown intent should fail")
	} else if e, ok := err.(*Error); !ok || e.Code != ErrUnknownExtension {
		t.Errorf("unknown intent error = %v, want ErrUnknownExtension", err)
	}
}

// TestLinkNoPanic exercises many profile pairs and intents; the contract is that
// the linker returns a pipeline or an error but never panics.
func TestLinkNoPanic(t *testing.T) {
	names := []string{"test1.icc", "test2.icc", "test3.icc", "test5.icc", "new.icc"}
	profiles := map[string]*Profile{}
	for _, n := range names {
		profiles[n] = openProfile(t, n)
	}
	intents := []uint32{IntentPerceptual, IntentRelativeColorimetric, IntentSaturation, IntentAbsoluteColorimetric}

	for _, a := range names {
		for _, b := range names {
			for _, intent := range intents {
				lut, err := DefaultContext().LinkProfiles(2,
					[]uint32{intent, intent},
					[]*Profile{profiles[a], profiles[b]},
					[]bool{false, false},
					[]float64{1.0, 1.0}, 0)
				if err == nil && lut == nil {
					t.Errorf("%s->%s intent %d: nil pipeline and nil error", a, b, intent)
				}
			}
		}
	}
}

// TestBlackPreservingFallback checks that a K-preserving intent on non-CMYK
// profiles falls back to the plain ICC intent and links successfully.
func TestBlackPreservingFallback(t *testing.T) {
	rgb := openProfile(t, "test5.icc")
	cmyk := openProfile(t, "test1.icc")

	// RGB source is not CMYK, so K-only preservation must fall back.
	lut, err := DefaultContext().LinkProfiles(2,
		[]uint32{IntentPreserveKOnlyPerceptual, IntentPreserveKOnlyPerceptual},
		[]*Profile{rgb, cmyk},
		[]bool{false, false},
		[]float64{1.0, 1.0}, 0)
	if err != nil {
		t.Fatalf("K-only fallback link: %v", err)
	}
	if lut.InputChannelsCount() != 3 || lut.OutputChannelsCount() != 4 {
		t.Errorf("fallback channels = %d->%d, want 3->4", lut.InputChannelsCount(), lut.OutputChannelsCount())
	}
}

// BenchmarkComputeConversion benchmarks the absolute-colorimetric conversion
// matrix computation (the ComputeConversion hot path).
func BenchmarkComputeConversion(b *testing.B) {
	registerTestTagDescriptors()
	src := openProfile(b, "test5.icc")
	dst := openProfile(b, "test1.icc")
	profiles := []*Profile{src, dst}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, ok := computeConversion(1, profiles, IntentAbsoluteColorimetric, false, 1.0)
		if !ok {
			b.Fatal("computeConversion failed")
		}
	}
}
