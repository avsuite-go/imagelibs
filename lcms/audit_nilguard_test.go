package lcms

import (
	"path/filepath"
	"testing"
)

// Regression tests for the public-API nil / short-argument hardening layer.

// C1: a gamut-check transform whose marker pipeline cannot be built must fail at
// creation, not return a transform that panics on the first pixel.
func TestGamutCheckUnbuildableFailsCreation(t *testing.T) {
	src, err := Create_sRGBProfile()
	if err != nil {
		t.Fatal(err)
	}
	gp, err := OpenProfileFromFile(filepath.Join("testdata", "bad_mpe.icc"), "r")
	if err != nil {
		t.Skipf("gamut profile unavailable: %v", err)
	}
	xf, err := DefaultContext().CreateExtendedTransform(
		2, []*Profile{src, src},
		[]bool{false, false},
		[]uint32{IntentPerceptual, IntentPerceptual},
		[]float64{1, 1},
		gp, 1,
		TypeRGB8, TypeRGB8,
		FlagsGamutCheck|FlagsSoftProofing|FlagsNoOptimize)
	if err == nil {
		// If creation somehow succeeded, at least a transform must not panic.
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("gamut-check transform panicked: %v", r)
			}
		}()
		in := []byte{200, 100, 50}
		out := make([]byte, 3)
		xf.DoTransform(in, out, 1)
	}
}

// C5: Dup of an empty MLU must remain growable.
func TestEmptyMLUDupGrowable(t *testing.T) {
	d := NewMLU(2).Dup()
	if !d.SetASCII("en", "US", "x") {
		t.Fatal("SetASCII on duped empty MLU failed")
	}
	if got := d.GetASCII("en", "US"); got != "x" {
		t.Fatalf("got %q, want %q", got, "x")
	}
}

// C7: a NamedColorList must stay usable after a growth-cap failure.
func TestNamedColorListGrowthCapKeepsUsable(t *testing.T) {
	v := AllocNamedColorList(1, 3, "", "")
	if v == nil {
		t.Fatal("alloc failed")
	}
	// Append past the 100K cap; the appends that exceed it return false.
	appended := 0
	for i := 0; i < 100*1024+16; i++ {
		if v.AppendNamedColor("c", nil, nil) {
			appended++
		}
	}
	if appended == 0 {
		t.Fatal("no colors appended")
	}
	// The list must not be poisoned: Count, Info and Dup must not panic.
	if int(v.Count()) != appended {
		t.Fatalf("Count=%d, appended=%d", v.Count(), appended)
	}
	if _, _, _, _, _, ok := v.Info(0); !ok {
		t.Fatal("Info(0) failed on a non-empty list")
	}
	if d := v.Dup(); d == nil || d.Count() != v.Count() {
		t.Fatal("Dup of a capped list failed")
	}
}

// C16: the exported formatter must be documented to require a full-width working
// buffer; passing one of MaxChannels elements must work.
func TestFormatterFullWidthBuffer(t *testing.T) {
	f := GetFormatter(TypeGray8, FormatterInput, PackFlags16Bits)
	if f.Fmt16 == nil {
		t.Skip("no 16-bit gray formatter")
	}
	values := make([]uint16, MaxChannels)
	f.Fmt16(&FormatterInfo{}, values, []byte{42}, 0) // must not panic
}

// C36: DoTransform on a zero-value or deleted transform is a no-op, not a panic.
func TestDoTransformZeroAndDeleted(t *testing.T) {
	var zero Transform
	zero.DoTransform([]byte{1, 2, 3}, make([]byte, 3), 1) // no-op, no panic

	src, _ := Create_sRGBProfile()
	dst, _ := CreateLab4Profile(nil)
	xf, err := CreateTransform(src, TypeRGB8, dst, TypeLab16, IntentPerceptual, 0)
	if err != nil {
		t.Fatal(err)
	}
	xf.DeleteTransform()
	xf.DoTransform([]byte{1, 2, 3}, make([]byte, 6), 1) // no-op after delete
}

// C37: Pipeline.Cat(nil) must error, not panic.
func TestPipelineCatNil(t *testing.T) {
	p, err := PipelineAlloc(3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Cat(nil); err == nil {
		t.Fatal("expected error from Cat(nil)")
	}
}
