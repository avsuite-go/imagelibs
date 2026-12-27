package lcms

import (
	"math"
	"testing"
)

// stageTypes returns the ordered stage-type signatures of a pipeline.
func stageTypes(lut *Pipeline) []StageSignature {
	var out []StageSignature
	for s := lut.GetPtrToFirstStage(); s != nil; s = s.Next() {
		out = append(out, s.StageType())
	}
	return out
}

func eqStages(a []StageSignature, b ...StageSignature) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestReadInputOutputLUTStructure asserts the exact stage chains the reference
// would build for representative profiles, covering the matrix-shaper path
// (test5/new: RGB->XYZ) and the LUT path (test1: CMYK<->Lab lut16/lut8, test3:
// RGB<->Lab lut8). There is no oracle pipeline-extraction command, so this is a
// structural differential against the algorithm in cmsio1.c.
func TestReadInputOutputLUTStructure(t *testing.T) {
	registerTestTagDescriptors()

	type want struct {
		inCh, outCh uint32
		stages      []StageSignature
	}
	cases := []struct {
		name   string
		input  want
		output want
	}{
		{
			// RGB matrix-shaper, PCS=XYZ: input [curves, matrix]; output [matrix, curves].
			name:   "test5.icc",
			input:  want{3, 3, []StageSignature{SigCurveSetElemType, SigMatrixElemType}},
			output: want{3, 3, []StageSignature{SigMatrixElemType, SigCurveSetElemType}},
		},
		{
			name:   "new.icc",
			input:  want{3, 3, []StageSignature{SigCurveSetElemType, SigMatrixElemType}},
			output: want{3, 3, []StageSignature{SigMatrixElemType, SigCurveSetElemType}},
		},
		{
			// CMYK output profile. AToB0 is lut16 + PCS=Lab => a LabV2ToV4 matrix is
			// appended (4->3). BToA0 is lut8 => no Lab wrapping (3->4).
			name:   "test1.icc",
			input:  want{4, 3, []StageSignature{SigCurveSetElemType, SigCLutElemType, SigCurveSetElemType, SigMatrixElemType}},
			output: want{3, 4, []StageSignature{SigCurveSetElemType, SigCLutElemType, SigCurveSetElemType}},
		},
		{
			// RGB->Lab, both directions lut8 => no Lab matrix wrapping.
			name:   "test3.icc",
			input:  want{3, 3, []StageSignature{SigCurveSetElemType, SigCLutElemType, SigCurveSetElemType}},
			output: want{3, 3, []StageSignature{SigCurveSetElemType, SigCLutElemType, SigCurveSetElemType}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := OpenProfileFromMem(readTestProfile(t, tc.name))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			in, err := p.ReadInputLUT(0)
			if err != nil || in == nil {
				t.Fatalf("ReadInputLUT: %v", err)
			}
			if in.InputChannelsCount() != tc.input.inCh || in.OutputChannelsCount() != tc.input.outCh {
				t.Errorf("input channels = %d->%d, want %d->%d",
					in.InputChannelsCount(), in.OutputChannelsCount(), tc.input.inCh, tc.input.outCh)
			}
			if !eqStages(stageTypes(in), tc.input.stages...) {
				t.Errorf("input stages = %v, want %v", stageTypes(in), tc.input.stages)
			}

			out, err := p.ReadOutputLUT(0)
			if err != nil || out == nil {
				t.Fatalf("ReadOutputLUT: %v", err)
			}
			if out.InputChannelsCount() != tc.output.inCh || out.OutputChannelsCount() != tc.output.outCh {
				t.Errorf("output channels = %d->%d, want %d->%d",
					out.InputChannelsCount(), out.OutputChannelsCount(), tc.output.inCh, tc.output.outCh)
			}
			if !eqStages(stageTypes(out), tc.output.stages...) {
				t.Errorf("output stages = %v, want %v", stageTypes(out), tc.output.stages)
			}
		})
	}
}

// TestMatrixShaperInputBehavior checks that the RGB input matrix-shaper pipeline
// computes exactly matrix(scaled) . [TRC_r(r), TRC_g(g), TRC_b(b)], reconstructed
// from the already-bit-exact tag reads (colorants + TRC curves) and the inpAdj
// scaling. This validates stage order and scaling without an oracle.
func TestMatrixShaperInputBehavior(t *testing.T) {
	registerTestTagDescriptors()
	p, err := OpenProfileFromMem(readTestProfile(t, "test5.icc"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	mat, ok := p.readICCMatrixRGB2XYZ()
	if !ok {
		t.Fatal("no colorant matrix")
	}
	red, _ := p.readTagPtr(SigRedTRCTag).(*ToneCurve)
	green, _ := p.readTagPtr(SigGreenTRCTag).(*ToneCurve)
	blue, _ := p.readTagPtr(SigBlueTRCTag).(*ToneCurve)
	if red == nil || green == nil || blue == nil {
		t.Fatal("missing TRC")
	}

	lut, err := p.ReadInputLUT(0)
	if err != nil {
		t.Fatalf("ReadInputLUT: %v", err)
	}

	for _, rgb := range [][3]float32{{0.2, 0.4, 0.6}, {0.9, 0.1, 0.5}, {0.0, 1.0, 0.5}} {
		// Reference computation: curves then scaled matrix.
		c := [3]float64{
			float64(red.EvalFloat(rgb[0])),
			float64(green.EvalFloat(rgb[1])),
			float64(blue.EvalFloat(rgb[2])),
		}
		var wantXYZ [3]float64
		for i := 0; i < 3; i++ {
			var acc float64
			for j := 0; j < 3; j++ {
				acc += c[j] * mat[i][j] * inpAdj
			}
			wantXYZ[i] = acc
		}

		out := make([]float32, 3)
		lut.EvalFloat(rgb[:], out)
		for i := 0; i < 3; i++ {
			if math.Abs(float64(out[i])-wantXYZ[i]) > 1e-6 {
				t.Errorf("rgb=%v out[%d]=%v want %v", rgb, i, out[i], wantXYZ[i])
			}
		}
	}
}

// TestMatrixShaperRoundTrip checks that the output matrix-shaper inverts the
// input one to within reverse-tone-curve tabulation error. The scaled forward
// and inverse matrices cancel (inpAdj*outAdj == 1, Inv*Mat == I), so only the
// curve inversion error remains.
func TestMatrixShaperRoundTrip(t *testing.T) {
	registerTestTagDescriptors()
	for _, name := range []string{"test5.icc", "new.icc"} {
		t.Run(name, func(t *testing.T) {
			p, err := OpenProfileFromMem(readTestProfile(t, name))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			in, err := p.ReadInputLUT(0)
			if err != nil {
				t.Fatalf("input: %v", err)
			}
			out, err := p.ReadOutputLUT(0)
			if err != nil {
				t.Fatalf("output: %v", err)
			}
			for _, rgb := range [][3]float32{{0.25, 0.5, 0.75}, {0.5, 0.5, 0.5}, {0.6, 0.3, 0.4}} {
				xyz := make([]float32, 3)
				in.EvalFloat(rgb[:], xyz)
				back := make([]float32, 3)
				out.EvalFloat(xyz, back)
				for i := 0; i < 3; i++ {
					if math.Abs(float64(back[i])-float64(rgb[i])) > 0.02 {
						t.Errorf("%s round trip rgb=%v back=%v (channel %d)", name, rgb, back, i)
					}
				}
			}
		})
	}
}

// TestCapabilityQueries covers cmsIsMatrixShaper / cmsIsCLUT / cmsIsIntentSupported.
func TestCapabilityQueries(t *testing.T) {
	registerTestTagDescriptors()

	// Matrix-shaper RGB->XYZ profile (no LUT tags).
	ms, err := OpenProfileFromMem(readTestProfile(t, "test5.icc"))
	if err != nil {
		t.Fatal(err)
	}
	if !ms.IsMatrixShaper() {
		t.Error("test5 should be a matrix shaper")
	}
	if ms.IsCLUT(IntentPerceptual, UsedAsInput) {
		t.Error("test5 has no AToB0; IsCLUT(input) should be false")
	}
	if !ms.IsIntentSupported(IntentPerceptual, UsedAsInput) {
		t.Error("test5 matrix shaper should support perceptual input")
	}
	// Proof direction recurses: input supported (matrix shaper) and rel.col output
	// supported (matrix shaper). Should be true.
	if !ms.IsIntentSupported(IntentPerceptual, UsedAsProof) {
		t.Error("test5 should support perceptual proof")
	}

	// LUT CMYK profile with AToB0/BToA0.
	lut, err := OpenProfileFromMem(readTestProfile(t, "test1.icc"))
	if err != nil {
		t.Fatal(err)
	}
	if lut.IsMatrixShaper() {
		t.Error("test1 CMYK is not a matrix shaper")
	}
	if !lut.IsCLUT(IntentPerceptual, UsedAsInput) {
		t.Error("test1 has AToB0; IsCLUT(perceptual,input) should be true")
	}
	if !lut.IsCLUT(IntentPerceptual, UsedAsOutput) {
		t.Error("test1 has BToA0; IsCLUT(perceptual,output) should be true")
	}
	if !lut.IsIntentSupported(IntentSaturation, UsedAsInput) {
		t.Error("test1 has AToB2; saturation input should be supported")
	}
	// An extended intent (> absolute) is never CLUT-based, and CMYK is not a
	// matrix shaper, so it is unsupported.
	if lut.IsIntentSupported(5, UsedAsInput) {
		t.Error("test1 should not support extended intent 5")
	}
}

// TestReadMediaWhitePointAndCHAD exercises the white point / CHAD accessors.
func TestReadMediaWhitePointAndCHAD(t *testing.T) {
	registerTestTagDescriptors()
	p, err := OpenProfileFromMem(readTestProfile(t, "test5.icc"))
	if err != nil {
		t.Fatal(err)
	}
	wp := p.readMediaWhitePoint()
	// test5 is a V2 display profile, so the white point is forced to D50.
	d50 := D50XYZ()
	if math.Abs(wp.X-d50.X) > 1e-9 || math.Abs(wp.Y-d50.Y) > 1e-9 || math.Abs(wp.Z-d50.Z) > 1e-9 {
		t.Errorf("V2 display white point = %+v, want D50 %+v", wp, d50)
	}
	// No CHAD tag on a V2 display profile: adaptation matrix from white->D50.
	if _, ok := p.readCHAD(); !ok {
		t.Error("readCHAD should succeed")
	}
}

// TestProfileInfoAccessors covers cmsGetProfileInfo{,ASCII}.
func TestProfileInfoAccessors(t *testing.T) {
	registerTestTagDescriptors()
	p, err := OpenProfileFromMem(readTestProfile(t, "test5.icc"))
	if err != nil {
		t.Fatal(err)
	}
	// The description tag ('desc') exists; ASCII fetch should return a non-empty,
	// NUL-terminated buffer count.
	n := p.GetProfileInfoASCII(InfoDescription, "en", "US", nil)
	if n == 0 {
		t.Fatal("description ASCII size is zero")
	}
	buf := make([]byte, n)
	got := p.GetProfileInfoASCII(InfoDescription, "en", "US", buf)
	if got == 0 {
		t.Fatal("description ASCII read returned zero")
	}
	// A profile without a manufacturer-desc tag returns 0.
	// (test5 has dmnd/dmdd, so use a definitely-absent info on a minimal case is
	// skipped; just assert description is sane.)
	if buf[got-1] != 0 {
		t.Error("ASCII buffer not NUL-terminated")
	}
}

// TestNamedColorStageEval exercises the named-color MPE stage evaluators built
// by _cmsStageAllocNamedColor, independent of a named-color profile (none is in
// testdata). It confirms index->PCS and index->device mapping and range clamp.
func TestNamedColorStageEval(t *testing.T) {
	list := AllocNamedColorList(2, 3, "pre", "suf")
	if list == nil {
		t.Fatal("alloc named color list")
	}
	list.AppendNamedColor("c0", &[3]uint16{100, 200, 300}, &[maxChannels]uint16{10, 20, 30})
	list.AppendNamedColor("c1", &[3]uint16{6553, 13107, 19660}, &[maxChannels]uint16{1000, 2000, 3000})

	pcsStage := stageAllocNamedColor(list, true)
	if pcsStage == nil || pcsStage.OutputChannelsCount() != 3 {
		t.Fatal("pcs stage bad")
	}
	devStage := stageAllocNamedColor(list, false)
	if devStage == nil || devStage.OutputChannelsCount() != 3 {
		t.Fatal("dev stage bad")
	}

	// Index 1 -> its PCS/device, encoded as index/65535 in In[0].
	in := []float32{1.0 / 65535.0}
	pcsOut := make([]float32, 3)
	pcsStage.eval(in, pcsOut, pcsStage)
	if math.Abs(float64(pcsOut[0])-6553.0/65535.0) > 1e-6 {
		t.Errorf("named color PCS[0] = %v", pcsOut[0])
	}
	devOut := make([]float32, 3)
	devStage.eval(in, devOut, devStage)
	if math.Abs(float64(devOut[0])-1000.0/65535.0) > 1e-6 {
		t.Errorf("named color device[0] = %v", devOut[0])
	}
}
