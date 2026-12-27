package jpeg

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"testing"
)

// TestEncodeExtremeReference compares files for samples that jump between the smallest and the largest value. They need
// the longest codes. Some pictures also have an unusual number of components.
func TestEncodeExtremeReference(t *testing.T) {
	cases := []EncodeOptions{
		{Precision: 8, Components: 3, InputColor: ColorRGB, Quality: 100},
		{Precision: 8, Components: 3, InputColor: ColorRGB, Quality: 100, DCT: DCTFast},
		{Precision: 8, Components: 3, InputColor: ColorRGB, Quality: 100, DCT: DCTFloat},
		{Precision: 8, Components: 1, InputColor: ColorGray, Quality: 100, Optimize: true},
		{Precision: 8, Components: 1, InputColor: ColorGray, Quality: 100, Progressive: true},
		{Precision: 12, Components: 3, InputColor: ColorRGB, Quality: 100},
		{Precision: 12, Components: 1, InputColor: ColorGray, Quality: 100, Arithmetic: true},
		{Precision: 12, Components: 1, InputColor: ColorGray, Quality: 100, Arithmetic: true, Progressive: true},
		{Precision: 8, Components: 2},
		{Precision: 8, Components: 5, Progressive: true},
		{Precision: 8, Components: 10, Progressive: true, Arithmetic: true},
		{Precision: 8, Components: 5},
		{Precision: 16, Components: 1, InputColor: ColorGray, Lossless: &LosslessOptions{1, 0}},
		{Precision: 16, Components: 3, InputColor: ColorRGB, Lossless: &LosslessOptions{7, 0}},
		{Precision: 8, Components: 4, InputColor: ColorCMYK, Lossless: &LosslessOptions{4, 1}, RestartInterval: 70},
		{Precision: 8, Components: 4, InputColor: ColorCMYK, Lossless: &LosslessOptions{4, 1}, RestartInterval: 71},
	}
	for _, o := range cases {
		o.Width, o.Height = 70, 50
		rng := rand.New(rand.NewPCG(1, 2))
		var samples []byte
		for range o.Width * o.Height * o.Components {
			// Differences of half the range have a special code in lossless pictures.
			v := []int{0, 1<<o.Precision - 1, 1 << (o.Precision - 1)}[rng.IntN(3)]
			samples = binary.LittleEndian.AppendUint16(samples, uint16(v))
		}
		args := referenceArgs(o)
		want, wantErr := runReference(t, samples, args)
		got, err := encodeAll(samples, o)
		if (err != nil) != (wantErr != nil) {
			t.Errorf("%s: error %v, want %v", args, err, wantErr)
		} else if err == nil && !bytes.Equal(got, want) {
			t.Errorf("%s: the files are different", args)
		}
	}
}
