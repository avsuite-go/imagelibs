package jpeg

import (
	"fmt"
	"io"
	"testing"
)

// benchWidth and benchHeight give the size of the synthetic picture for the benchmarks.
const benchWidth, benchHeight = 1920, 1080

// benchCases returns the compression modes for the benchmarks.
func benchCases() map[string]EncodeOptions {
	base := EncodeOptions{Width: benchWidth, Height: benchHeight, Components: 3, Precision: 8, InputColor: ColorRGB, Quality: 85}
	full, optimize, progressive, arithmetic, lossless := base, base, base, base, base
	full.Sampling = [][2]int{{1, 1}}
	optimize.Optimize = true
	progressive.Progressive = true
	arithmetic.Arithmetic = true
	lossless.Lossless = &LosslessOptions{Predictor: 1}
	return map[string]EncodeOptions{
		"420": base, "444": full, "420optimize": optimize, "420progressive": progressive, "420arithmetic": arithmetic,
		"lossless": lossless,
	}
}

// benchPicture returns RGB samples with 8 bits.
func benchPicture() []byte {
	wide := testSamples(benchWidth, benchHeight, 3, 8)
	data := make([]byte, len(wide)/2)
	for i := range data {
		data[i] = wide[2*i]
	}
	return data
}

// BenchmarkEncode measures the encoder.
func BenchmarkEncode(b *testing.B) {
	data := benchPicture()
	for name, o := range benchCases() {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				e, err := NewEncoder(io.Discard, o)
				if err != nil {
					b.Fatal(err)
				}
				if err := e.WriteRows(data, benchWidth*3, benchHeight); err != nil {
					b.Fatal(err)
				}
				if err := e.Close(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkDecode measures the decoder with the full size and with 1/2 and 1/8 of the size.
func BenchmarkDecode(b *testing.B) {
	samples := testSamples(benchWidth, benchHeight, 3, 8)
	for name, o := range benchCases() {
		file, err := encodeAll(samples, o)
		if err != nil {
			b.Fatal(err)
		}
		for _, scale := range []int{8, 4, 1} {
			if scale != 8 && name != "420" {
				continue
			}
			b.Run(fmt.Sprintf("%s/%dof8", name, scale), func(b *testing.B) {
				b.SetBytes(benchWidth * benchHeight * 3)
				b.ReportAllocs()
				pixels := make([]byte, benchWidth*benchHeight*3)
				for b.Loop() {
					d := NewDecoder(file)
					out, err := d.Start(DecodeOptions{ScaleNum: scale, ScaleDenom: 8})
					if err != nil {
						b.Fatal(err)
					}
					if _, err := d.ReadRows(pixels, out.Width*3, out.Height); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
