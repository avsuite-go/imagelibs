package jxl

import (
	"bytes"
	"image/jpeg"
	"path/filepath"
	"testing"
)

// fuzzLimit is the largest number of pixels for the fuzz tests. It keeps each test short.
const fuzzLimit = 1 << 20

// FuzzDecode makes sure that damaged files give an error, and not a panic or a very long calculation.
func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.jxl")
	for _, file := range files {
		f.Add(readFile(f, file))
	}
	for _, format := range []PixelFormat{{3, Uint8}, {2, Uint16}, {4, Float32}} {
		p := synthetic(40, 30, format, 8*format.Type.Size(), 2)
		f.Add(p.encode(f, p.options(0, 3)))
		f.Add(p.encode(f, p.options(1, 3)))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		decoder, err := NewDecoder(data, DecodeOptions{MaxPixels: fuzzLimit})
		if err != nil {
			return
		}
		info := decoder.Info()
		format := PixelFormat{4, Uint8}
		pixels := make([]byte, info.Width*info.Height*4)
		for range 4 {
			frame, err := decoder.Next()
			if err != nil {
				return
			}
			if err := frame.Read(pixels, info.Width*4, format); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// FuzzEncode makes sure that a lossless file gives the same samples for all dimensions, formats, and efforts.
func FuzzEncode(f *testing.F) {
	f.Add([]byte("some samples for a very small picture"), uint8(5), uint8(1), uint8(3))
	f.Fuzz(func(t *testing.T, pixels []byte, width, layout, effort uint8) {
		format := PixelFormat{Channels: int(layout&3) + 1, Type: SampleType(layout >> 2 & 1)}
		stride := (int(width) + 1) * format.PixelSize()
		height := len(pixels) / stride
		if height == 0 {
			return
		}
		pixels = pixels[:stride*height]
		options := EncodeOptions{Width: int(width) + 1, Height: height, Format: format, Effort: int(effort%10) + 1}
		var out bytes.Buffer
		if err := Encode(&out, Image{Pixels: pixels, Stride: stride}, options); err != nil {
			t.Fatal(err)
		}
		decoder, err := NewDecoder(out.Bytes(), DecodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		frame, err := decoder.Next()
		if err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(pixels))
		if err := frame.Read(got, stride, format); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, pixels) {
			t.Error("the samples are different")
		}
	})
}

// FuzzJPEG makes sure that each JPEG file that the package accepts can be restored, and that damaged files give an
// error.
func FuzzJPEG(f *testing.F) {
	for _, data := range jpegFiles(f) {
		f.Add(data)
		if file, err := EncodeJPEG(data, 1); err == nil {
			f.Add(file)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		RestoreJPEG(data)
		// The dimensions of a JPEG file can be very large without much data.
		config, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err == nil && config.Width*config.Height > fuzzLimit {
			return
		}
		file, err := EncodeJPEG(data, 1)
		if err != nil {
			return
		}
		restored, err := RestoreJPEG(file)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(restored, data) {
			t.Error("the JPEG file is different")
		}
	})
}
