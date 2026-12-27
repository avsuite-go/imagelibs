// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import (
	"image"
	"runtime"
	"testing"
)

// benchmarkModes are the options for the benchmarks. The rate is usual for photographs.
var benchmarkModes = []struct {
	name    string
	options EncodeOptions
}{
	{"reversible", EncodeOptions{Raw: true}},
	{"irreversible", EncodeOptions{Raw: true, Irreversible: true, Rates: []float32{10}}},
	{"tiles", EncodeOptions{Raw: true, Irreversible: true, Rates: []float32{10}, TileSize: image.Pt(256, 256)}},
}

// benchmark calls a function for each mode, with one goroutine and with all.
//
// Parameters:
//   - f: does the work b.N times. It gets the picture, the options, and the picture as a
//     stream.
func benchmark(b *testing.B, f func(b *testing.B, img *Image, o EncodeOptions, data []byte)) {
	img := colorPicture(1024, 1024, ColorSRGB, 8, ChannelColor, ChannelColor, ChannelColor)
	for _, mode := range benchmarkModes {
		data, err := Encode(img, &mode.options)
		if err != nil {
			b.Fatal(err)
		}
		for _, workers := range []int{1, runtime.GOMAXPROCS(0)} {
			name := mode.name + "/one"
			if workers > 1 {
				name = mode.name + "/all"
			}
			mode.options.Workers = workers
			b.Run(name, func(b *testing.B) {
				b.SetBytes(1024 * 1024 * 3)
				b.ReportAllocs()
				f(b, img, mode.options, data)
			})
		}
	}
}

func BenchmarkEncode(b *testing.B) {
	benchmark(b, func(b *testing.B, img *Image, o EncodeOptions, _ []byte) {
		for b.Loop() {
			if _, err := Encode(img, &o); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkDecode(b *testing.B) {
	benchmark(b, func(b *testing.B, _ *Image, o EncodeOptions, data []byte) {
		for b.Loop() {
			d, err := NewDecoder(data)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := d.Decode(&DecodeOptions{Workers: o.Workers}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkReference measures the C library, which uses one thread. The time contains the
// transfer of the samples between the processes.
func BenchmarkReference(b *testing.B) {
	c := startOracle(b)
	benchmark(b, func(b *testing.B, img *Image, o EncodeOptions, data []byte) {
		if o.Workers != 1 {
			b.Skip("the C library uses one thread")
		}
		b.Run("encode", func(b *testing.B) {
			for b.Loop() {
				c.encode(img, o.settings(img))
			}
		})
		b.Run("decode", func(b *testing.B) {
			for b.Loop() {
				c.decode(data, "")
			}
		})
	})
}
