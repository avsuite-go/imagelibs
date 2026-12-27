package lcms

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// rgbFloatFmt is TYPE_RGB_FLT: three float32 channels.
const rgbFloatFmt = uint32(1)<<22 | uint32(PTRGB)<<16 | uint32(3)<<3 | uint32(4)<<0

// cubeGrid builds a deterministic grid of RGB float32 pixels in [0,1] as the
// little-endian bytes the oracle "cube" command and Go transforms both consume.
func cubeGrid() ([]byte, int) {
	var pix []float32
	steps := []float32{0.0, 0.2, 0.4, 0.6, 0.8, 1.0}
	for _, r := range steps {
		for _, g := range steps {
			for _, b := range steps {
				pix = append(pix, r, g, b)
			}
		}
	}
	buf := make([]byte, len(pix)*4)
	for i, v := range pix {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf, len(pix) / 3
}

func floatsFromBytes(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

// sampleCubes are small but non-trivial .cube files exercising the shaper-only,
// CLUT-only and combined shaper+CLUT layouts.
func sampleCubes() map[string]string {
	cubes := map[string]string{}

	// 2x2x2 identity CLUT.
	var b strings.Builder
	b.WriteString("TITLE \"identity 2\"\nLUT_3D_SIZE 2\n")
	for k := 0; k < 2; k++ {
		for j := 0; j < 2; j++ {
			for i := 0; i < 2; i++ {
				fmt.Fprintf(&b, "%.6f %.6f %.6f\n", float64(i), float64(j), float64(k))
			}
		}
	}
	cubes["identity2"] = b.String()

	// 3x3x3 CLUT: a channel-swap-ish non-identity map.
	b.Reset()
	b.WriteString("TITLE \"swap 3\"\nDOMAIN_MIN 0 0 0\nDOMAIN_MAX 1 1 1\nLUT_3D_SIZE 3\n")
	for k := 0; k < 3; k++ {
		for j := 0; j < 3; j++ {
			for i := 0; i < 3; i++ {
				r := float64(k) / 2.0
				g := 1.0 - float64(j)/2.0
				bl := float64(i) / 2.0
				fmt.Fprintf(&b, "%.6f %.6f %.6f\n", r, g, bl)
			}
		}
	}
	cubes["swap3"] = b.String()

	// 1D shaper only (size 5), a gamma-ish curve per channel.
	b.Reset()
	b.WriteString("TITLE \"shaper only\"\nLUT_1D_SIZE 5\n")
	for i := 0; i < 5; i++ {
		x := float64(i) / 4.0
		fmt.Fprintf(&b, "%.6f %.6f %.6f\n", x*x, x, math.Sqrt(x))
	}
	cubes["shaper5"] = b.String()

	// Shaper (size 3) + CLUT (size 2) combined.
	b.Reset()
	b.WriteString("TITLE \"shaper+clut\"\nLUT_1D_SIZE 3\nLUT_3D_SIZE 2\n")
	for i := 0; i < 3; i++ {
		x := float64(i) / 2.0
		fmt.Fprintf(&b, "%.6f %.6f %.6f\n", x, x, x)
	}
	for k := 0; k < 2; k++ {
		for j := 0; j < 2; j++ {
			for i := 0; i < 2; i++ {
				fmt.Fprintf(&b, "%.6f %.6f %.6f\n", float64(i), float64(j), float64(k))
			}
		}
	}
	cubes["shaperclut"] = b.String()

	return cubes
}

// TestCubeStructural verifies the built device-link profile shape and that an
// identity cube transforms as identity, without needing the oracle.
func TestCubeStructural(t *testing.T) {
	p, err := CreateDeviceLinkFromCubeMem([]byte(sampleCubes()["identity2"]))
	if err != nil {
		t.Fatalf("CreateDeviceLinkFromCubeMem: %v", err)
	}
	if p.GetDeviceClass() != SigLinkClass {
		t.Errorf("device class = %#x, want Link", uint32(p.GetDeviceClass()))
	}
	if p.GetColorSpace() != SigRgbData || p.GetPCS() != SigRgbData {
		t.Errorf("colorspace/pcs = %#x/%#x, want RGB/RGB", uint32(p.GetColorSpace()), uint32(p.GetPCS()))
	}
	if !p.IsTag(SigAToB0Tag) {
		t.Errorf("missing AToB0 tag")
	}

	xf, err := CreateTransform(p, rgbFloatFmt, nil, rgbFloatFmt, IntentPerceptual, FlagsNoCache)
	if err != nil {
		t.Fatalf("CreateTransform: %v", err)
	}
	in, n := cubeGrid()
	out := make([]byte, len(in))
	xf.DoTransform(in, out, uint32(n))
	gi, go_ := floatsFromBytes(in), floatsFromBytes(out)
	for i := range gi {
		if math.Abs(float64(gi[i]-go_[i])) > 1e-5 {
			t.Fatalf("identity cube not identity at %d: in=%v out=%v", i, gi[i], go_[i])
		}
	}
}

// TestCubeDifferential builds each sample cube on both sides and compares the
// transformed pixel grid within float tolerance (a float path).
func TestCubeDifferential(t *testing.T) {
	oracletest.Skip(t)

	dir := t.TempDir()
	in, n := cubeGrid()

	for name, text := range sampleCubes() {
		name, text := name, text
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name+".cube")
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatalf("write cube: %v", err)
			}

			ref, err := oracletest.Run("cube", []string{path}, in)
			if err != nil {
				t.Fatalf("oracle cube: %v", err)
			}

			p, err := CreateDeviceLinkFromCubeMem([]byte(text))
			if err != nil {
				t.Fatalf("CreateDeviceLinkFromCubeMem: %v", err)
			}
			xf, err := CreateTransform(p, rgbFloatFmt, nil, rgbFloatFmt, IntentPerceptual, FlagsNoCache)
			if err != nil {
				t.Fatalf("CreateTransform: %v", err)
			}
			out := make([]byte, len(in))
			xf.DoTransform(in, out, uint32(n))

			refF, gotF := floatsFromBytes(ref), floatsFromBytes(out)
			if len(refF) != len(gotF) {
				t.Fatalf("length mismatch: oracle %d, go %d", len(refF), len(gotF))
			}
			var maxErr float64
			for i := range refF {
				d := math.Abs(float64(refF[i] - gotF[i]))
				if d > maxErr {
					maxErr = d
				}
			}
			if maxErr > 1e-4 {
				t.Errorf("%s: max abs float diff %g exceeds tolerance", name, maxErr)
			}
		})
	}
}

// BenchmarkCreateDeviceLinkFromCubeMem builds the shaper+CLUT device link.
func BenchmarkCreateDeviceLinkFromCubeMem(b *testing.B) {
	data := []byte(sampleCubes()["shaperclut"])
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := CreateDeviceLinkFromCubeMem(data)
		if err != nil {
			b.Fatal(err)
		}
		_ = p
	}
}

// FuzzParseCube feeds arbitrary bytes to the .cube reader. It must never panic;
// any malformed input returns an error.
func FuzzParseCube(f *testing.F) {
	for _, text := range sampleCubes() {
		f.Add([]byte(text))
	}
	f.Add([]byte("TITLE \"x\"\nLUT_3D_SIZE 2\n"))
	f.Add([]byte("LUT_3D_SIZE 999999999\n0 0 0\n"))
	f.Add([]byte("LUT_1D_SIZE 1\n"))
	f.Add([]byte("LUT_1D_SIZE 70000\n"))
	f.Add([]byte("LUT_3D_SIZE 66\n0 0 0\n"))
	f.Add([]byte("DOMAIN_MIN 1 1 1\nDOMAIN_MAX 0 0 0\nLUT_3D_SIZE 2\n0 0 0\n"))
	f.Add([]byte("LUT_IN_VIDEO_RANGE 0 1\n"))
	f.Add([]byte("LUT_3D_INPUT_RANGE 0 2\nLUT_3D_SIZE 2\n"))
	f.Add([]byte("TITLE\n"))
	f.Add([]byte("\x00\x01\x02garbage"))

	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := CreateDeviceLinkFromCubeMem(data)
		if err != nil {
			return
		}
		if p == nil {
			t.Fatal("nil profile with nil error")
		}
		// A built profile must be a usable RGB device link.
		if p.GetDeviceClass() != SigLinkClass {
			t.Fatalf("built profile is not a device link")
		}
		_, _ = p.SaveProfileToMem()
	})
}
