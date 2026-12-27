package webp

import (
	"bytes"
	"encoding/binary"
	"image"
	"testing"

	"github.com/avsuite-go/imagelibs/webp/internal/oracletest"
)

// decodeRequest makes a request for the command "decode" of reference/oracle.c.
//
// Parameters:
//   - file: the picture.
//   - o: the options.
//   - yuv: true for planes, false for RGBA pixels.
func decodeRequest(file []byte, o DecodeOptions, yuv bool) (request []byte) {
	flag := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	for _, v := range []int{
		o.Crop.Min.X, o.Crop.Min.Y, o.Crop.Dx(), o.Crop.Dy(), o.ScaledWidth, o.ScaledHeight, flag(o.NoFilter),
		flag(o.NoFancyUpsampling), flag(o.Flip), o.Dithering, o.AlphaDithering, flag(yuv),
	} {
		request = binary.NativeEndian.AppendUint32(request, uint32(v))
	}
	return append(request, file...)
}

// decodeAll decodes a picture and returns its rows without space between them.
//
// Parameters:
//   - t: the current test.
//   - file, o, yuv: see decodeRequest.
func decodeAll(t *testing.T, file []byte, o DecodeOptions, yuv bool) (result []byte) {
	t.Helper()
	if !yuv {
		width, height, err := DecodedSize(file, &o)
		check(t, err)
		// The stride is larger than a row, to examine the copy to the destination.
		stride := 4*width + 12
		pixels := make([]byte, stride*height)
		check(t, DecodeRGBA(file, pixels, stride, &o))
		for y := range height {
			result = append(result, pixels[y*stride:][:4*width]...)
		}
		return result
	}
	p, err := DecodeYUV(file, &o)
	check(t, err)
	add := func(plane []byte, stride, width, height int) {
		for y := range height {
			result = append(result, plane[y*stride:][:width]...)
		}
	}
	add(p.Y, p.YStride, p.Width, p.Height)
	add(p.U, p.UVStride, (p.Width+1)/2, (p.Height+1)/2)
	add(p.V, p.UVStride, (p.Width+1)/2, (p.Height+1)/2)
	if p.A == nil {
		return append(result, bytes.Repeat([]byte{0xff}, p.Width*p.Height)...)
	}
	add(p.A, p.AStride, p.Width, p.Height)
	return result
}

// TestDecodeAgainstC compares pixels and planes with those of the C library.
func TestDecodeAgainstC(t *testing.T) {
	options := []DecodeOptions{
		{}, {Threads: true}, {Crop: image.Rect(10, 6, 81, 57)}, {ScaledWidth: 50, ScaledHeight: 33},
		{ScaledWidth: 200, ScaledHeight: 171}, {Crop: image.Rect(4, 8, 90, 70), ScaledWidth: 43, ScaledHeight: 90, Flip: true},
		{NoFilter: true}, {NoFancyUpsampling: true}, {Flip: true}, {Dithering: 70}, {AlphaDithering: 60},
	}
	type test struct {
		file    []byte
		options DecodeOptions
		yuv     bool
	}
	var tests []test
	var requests [][]byte
	for i := range 8 {
		lossless := i&1 != 0
		file := encodeTestImage(t, lossless, 101+i, 80-i, i&2 != 0, uint64(i))
		for _, o := range options {
			tests = append(tests, test{file, o, false})
			requests = append(requests, decodeRequest(file, o, false))
			if !lossless && o.ScaledWidth == 0 {
				tests = append(tests, test{file, o, true})
				requests = append(requests, decodeRequest(file, o, true))
			}
		}
	}
	for i, want := range oracletest.Run(t, "decode", requests) {
		if got := decodeAll(t, tests[i].file, tests[i].options, tests[i].yuv); !bytes.Equal(got, want) {
			t.Errorf("test %d, yuv %v, %+v: %d bytes are different from the %d bytes of C", i, tests[i].yuv, tests[i].options, len(got), len(want))
		}
	}
}

// TestDecodeErrors makes sure that wrong parameters and files give an error.
func TestDecodeErrors(t *testing.T) {
	file := encodeTestImage(t, true, 20, 10, false, 1)
	if err := DecodeRGBA(file, make([]byte, 4*20*10-1), 4*20, nil); err == nil {
		t.Error("a destination that is too small gives no error")
	}
	if _, err := DecodeYUV(file, nil); err == nil {
		t.Error("the planes of a lossless picture give no error")
	}
	for n := range file {
		if err := DecodeRGBA(file[:n], make([]byte, 4*20*10), 4*20, nil); err == nil {
			t.Errorf("the first %d bytes of the file give no error", n)
		}
	}
}

// BenchmarkDecode measures the decoder with a lossy and a lossless picture.
func BenchmarkDecode(b *testing.B) {
	for _, lossless := range []bool{false, true} {
		b.Run(map[bool]string{false: "lossy", true: "lossless"}[lossless], func(b *testing.B) {
			file := encodeTestImage(b, lossless, 1024, 768, false, 1)
			pixels := make([]byte, 4*1024*768)
			b.SetBytes(int64(len(pixels)))
			for b.Loop() {
				check(b, DecodeRGBA(file, pixels, 4*1024, nil))
			}
		})
	}
}
