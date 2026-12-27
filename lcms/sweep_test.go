package lcms

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// These constants are the same as in reference/sweep.c.
const (
	sweepPixels    = 2000
	sweepBlockSize = sweepPixels * 32
)

// sweepSpace has a color space with the pixel formats to test.
type sweepSpace struct {
	profiles []string
	formats  []uint32
}

// sweepSpaces has all profiles and formats of the sweep.
var sweepSpaces = []sweepSpace{
	{
		profiles: []string{"srgb", "testdata/test3.icc", "testdata/test4.icc", "testdata/test5.icc", "testdata/ibm-t61.icc", "testdata/crayons.icc"},
		formats:  []uint32{TypeRGB8, TypeRGB16, TypeRGBA8, TypeRGBA16, TypeRGBFlt, TypeBGR8, TypeRGB16Planar},
	},
	{
		profiles: []string{"testdata/test1.icc", "testdata/test2.icc"},
		formats:  []uint32{TypeCMYK8, TypeCMYK16, TypeCMYKFlt},
	},
	{profiles: []string{"lab2", "lab4"}, formats: []uint32{TypeLab8, TypeLab16, TypeLabFlt}},
	{profiles: []string{"xyz"}, formats: []uint32{TypeXYZ16}},
}

// sweepTransform is one transform of the sweep.
type sweepTransform struct {
	from, to            string
	inFormat, outFormat uint32
	intent, flags       uint32
}

// String returns the transform in the format of reference/sweep.c.
func (s sweepTransform) String() string {
	return fmt.Sprintln(s.from, s.to, s.inFormat, s.outFormat, s.intent, s.flags)
}

// run makes the pixels, transforms them, and returns a block with the format of reference/sweep.c.
func (s sweepTransform) run() []byte {
	out := make([]byte, sweepBlockSize)
	transform := s.open()
	if transform == nil {
		for i := range out {
			out[i] = 0xff
		}
		return out
	}
	transform.DoTransform(sweepInput(s.inFormat), out, sweepPixels)
	return out
}

// open makes the transform. The result is nil if the library refuses it.
func (s sweepTransform) open() *Transform {
	source, err := openSweepProfile(s.from)
	if err != nil {
		return nil
	}
	target, err := openSweepProfile(s.to)
	if err != nil {
		return nil
	}
	transform, err := CreateTransform(source, s.inFormat, target, s.outFormat, s.intent, s.flags)
	if err != nil {
		return nil
	}
	return transform
}

// openSweepProfile opens a file or a built-in profile.
//
// Parameters:
//   - name: the path, or the name of the built-in profile.
func openSweepProfile(name string) (*Profile, error) {
	switch name {
	case "srgb":
		return Create_sRGBProfile()
	case "lab2":
		return CreateLab2Profile(nil)
	case "lab4":
		return CreateLab4Profile(nil)
	case "xyz":
		return CreateXYZProfile()
	}
	return OpenProfileFromFile(name, "r")
}

// sweepInput makes the same pseudorandom pixels as reference/sweep.c.
//
// Parameters:
//   - format: the pixel format.
func sweepInput(format uint32) []byte {
	in := make([]byte, sweepBlockSize)
	seed := uint32(12345)
	next := func() uint32 {
		seed = seed*1103515245 + 12345
		return seed >> 16
	}
	if tFloat(format) == 0 {
		for i := range in {
			in[i] = byte(next())
		}
		return in
	}
	scale := float32(1)
	if space := tColorspace(format); space == PTCMYK || space == PTLab {
		scale = 100
	}
	for i := range sweepPixels * (tChannels(format) + tExtra(format)) {
		binary.NativeEndian.PutUint32(in[4*i:], math.Float32bits(float32(next()&0x3fff)/16383*scale))
	}
	return in
}

// sweepTransforms returns all pairs of profiles and formats. The intents and the flags change from one transform to
// the next.
func sweepTransforms() []sweepTransform {
	flags := []uint32{0, FlagsBlackPointCompensation, FlagsNoOptimize, FlagsHighResPrecalc, FlagsNoCache, FlagsCopyAlpha}
	var list []sweepTransform
	for _, source := range sweepSpaces {
		for _, from := range source.profiles {
			for _, target := range sweepSpaces {
				for _, to := range target.profiles {
					n := uint32(0)
					for _, in := range source.formats {
						for _, out := range target.formats {
							list = append(list, sweepTransform{from, to, in, out, n % 4, flags[n/2%6]})
							n++
						}
					}
				}
			}
		}
	}
	return list
}

// TestSweep compares many transforms with the C library. The integer results must be equal. The results with
// floating-point numbers can have a difference in the last bits, because the C library calculates them with more
// than one precision.
func TestSweep(t *testing.T) {
	oracletest.Skip(t)
	const shards = 16
	all := sweepTransforms()
	for shard := range shards {
		t.Run(fmt.Sprint(shard), func(t *testing.T) {
			t.Parallel()
			var list []sweepTransform
			var input strings.Builder
			for i := shard; i < len(all); i += shards {
				list = append(list, all[i])
				input.WriteString(all[i].String())
			}
			want, err := oracletest.Sweep([]byte(input.String()))
			if err != nil {
				t.Fatal(err)
			}
			for i, transform := range list {
				compareSweep(t, transform, transform.run(), want[i*sweepBlockSize:][:sweepBlockSize])
			}
		})
	}
}

// compareSweep reports the number of bytes that are different. Floating point numbers must be equal too.
//
// Parameters:
//   - t: the current test.
//   - s: the transform.
//   - got: the result of the port.
//   - want: the result of the C library.
func compareSweep(t *testing.T, s sweepTransform, got, want []byte) {
	t.Helper()
	if bytes.Equal(got, want) {
		return
	}
	different := 0
	for i := range got {
		if got[i] != want[i] {
			different++
		}
	}
	t.Errorf("%s: %d bytes of %d are different", strings.TrimSpace(s.String()), different, len(got))
}
