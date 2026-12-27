package jxl

import (
	"bytes"
	"fmt"
	"testing"
)

// BenchmarkDecode measures a lossless file, a lossy file, and a JPEG file in JPEG XL. The result has 8 bits per sample.
func BenchmarkDecode(b *testing.B) {
	p := synthetic(1024, 768, PixelFormat{3, Uint8}, 8, 1)
	jpegFile, err := EncodeJPEG(jpegFiles(b)["color"], 0)
	if err != nil {
		b.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"lossless": p.encode(b, p.options(0, 0)), "lossy": p.encode(b, p.options(1, 0)), "jpeg": jpegFile,
	} {
		b.Run(name, func(b *testing.B) {
			info, err := ReadInfo(data)
			if err != nil {
				b.Fatal(err)
			}
			format := PixelFormat{3, Uint8}
			stride := info.Width * format.PixelSize()
			pixels := make([]byte, stride*info.Height)
			b.SetBytes(int64(len(pixels)))
			for b.Loop() {
				decoder, err := NewDecoder(data, DecodeOptions{})
				if err != nil {
					b.Fatal(err)
				}
				frame, err := decoder.Next()
				if err != nil {
					b.Fatal(err)
				}
				if err := frame.Read(pixels, stride, format); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkEncode measures the encoder at different efforts.
func BenchmarkEncode(b *testing.B) {
	p := synthetic(1024, 768, PixelFormat{3, Uint8}, 8, 1)
	pixels := p.pixels(0)
	for _, distance := range []float32{0, 1} {
		for _, effort := range []int{1, 4, 7, 9} {
			b.Run(fmt.Sprintf("distance=%g/effort=%d", distance, effort), func(b *testing.B) {
				b.SetBytes(int64(len(pixels)))
				var out bytes.Buffer
				for b.Loop() {
					out.Reset()
					if err := Encode(&out, Image{Pixels: pixels, Stride: 3 * p.width}, p.options(distance, effort)); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(8*float64(out.Len())/float64(p.width*p.height), "bits/pixel")
			})
		}
	}
}
