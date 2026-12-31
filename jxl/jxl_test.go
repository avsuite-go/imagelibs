package jxl

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"slices"
	"testing"

	internal "github.com/avsuite-go/imagelibs/jxl/internal/jxl"
)

// halfToFloat gives the tests of the public API access to the conversion.
func halfToFloat(h uint16) float32 { return internal.HalfToFloat(h) }

// jpegFiles returns JPEG files for the tests: a color file with fewer chroma samples, and a gray file.
func jpegFiles(t testing.TB) map[string][]byte {
	t.Helper()
	p := synthetic(203, 131, PixelFormat{4, Uint8}, 8, 1)
	rgba := &image.NRGBA{Pix: p.pixels(0), Stride: 4 * p.width, Rect: image.Rect(0, 0, p.width, p.height)}
	gray := image.NewGray(rgba.Rect)
	for y := range p.height {
		for x := range p.width {
			c := rgba.NRGBAAt(x, y)
			c.A = 255
			rgba.SetNRGBA(x, y, c)
			gray.SetGray(x, y, color.Gray{Y: c.G})
		}
	}
	files := map[string][]byte{}
	for name, img := range map[string]image.Image{"color": rgba, "gray": gray} {
		var out bytes.Buffer
		if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 85}); err != nil {
			t.Fatal(err)
		}
		files[name] = out.Bytes()
	}
	// The encoder of Go writes a second quantization table that a gray image does not use. JPEG XL cannot store such a
	// file, so remove the table: it has 65 bytes, and is at the end of its segment.
	files["unused table"] = files["gray"]
	head, tail, _ := bytes.Cut(files["gray"], []byte{0xff, 0xdb, 0, 132})
	files["gray"] = slices.Concat(head, []byte{0xff, 0xdb, 0, 67}, tail[:65], tail[130:])
	return files
}

func TestLossless(t *testing.T) {
	for _, f := range formats {
		t.Run(f.name, func(t *testing.T) {
			p := synthetic(280, 263, f.format, f.bits, 1)
			got, err := decodePicture(p.encode(t, p.options(0, 0)), DecodeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if largest, _ := difference(t, got, p.exact(t)); largest > 0 {
				t.Errorf("the largest difference is %g", largest)
			}
			if got.bits != p.bits {
				t.Errorf("%d bits per sample, expected %d", got.bits, p.bits)
			}
		})
	}
}

// TestExtremeFloats makes sure that lossless compression keeps all floating point numbers.
func TestExtremeFloats(t *testing.T) {
	p := synthetic(270, 40, PixelFormat{4, Float32}, 32, 1)
	special := []float32{-1, float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()), math.MaxFloat32,
		-math.MaxFloat32, math.SmallestNonzeroFloat32, float32(math.Copysign(0, -1)), 1e10, -1e-10}
	for i := 0; i < len(p.frames[0]); i += 3 {
		p.frames[0][i] = special[i/3%len(special)]
	}
	data := p.encode(t, p.options(0, 0))
	got, err := decodePicture(data, DecodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if largest, _ := difference(t, got, p); largest > 0 {
		t.Errorf("the largest difference is %g", largest)
	}
	if largest, _ := difference(t, referenceDecode(t, data), p); largest > 0 {
		t.Errorf("libjxl: the largest difference is %g", largest)
	}
}

func TestLossy(t *testing.T) {
	for _, f := range formats {
		t.Run(f.name, func(t *testing.T) {
			p := synthetic(280, 263, f.format, f.bits, 1)
			got, err := decodePicture(p.encode(t, p.options(1, 0)), DecodeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if _, rms := difference(t, got, p); rms > 0.03 {
				t.Errorf("the RMS difference is %g", rms)
			}
		})
	}
}

func TestAnimation(t *testing.T) {
	p := synthetic(120, 80, PixelFormat{3, Uint8}, 8, 6)
	got, err := decodePicture(p.encode(t, p.options(0, 0)), DecodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if largest, _ := difference(t, got, p); largest > 0 {
		t.Errorf("the largest difference is %g", largest)
	}
	if *got.animation != *p.animation {
		t.Errorf("animation %+v, expected %+v", *got.animation, *p.animation)
	}
}

func TestJPEG(t *testing.T) {
	files := jpegFiles(t)
	if _, err := EncodeJPEG(files["unused table"], 0); !errors.Is(err, ErrUnsupported) {
		t.Errorf("error %v, expected ErrUnsupported", err)
	}
	delete(files, "unused table")
	for name, original := range files {
		data, err := EncodeJPEG(original, 0)
		if err != nil {
			t.Fatal(name, err)
		}
		if len(data) >= len(original) {
			t.Errorf("%s: %d bytes from %d bytes", name, len(data), len(original))
		}
		info, err := ReadInfo(data)
		if err != nil || !info.JPEG {
			t.Errorf("%s: info %+v, error %v", name, info, err)
		}
		restored, err := RestoreJPEG(data)
		if err != nil || !bytes.Equal(restored, original) {
			t.Errorf("%s: the restored file is different, error %v", name, err)
		}
	}
	p := synthetic(8, 8, PixelFormat{3, Uint8}, 8, 1)
	if _, err := RestoreJPEG(p.encode(t, p.options(0, 0))); !errors.Is(err, ErrNoJPEG) {
		t.Errorf("error %v, expected ErrNoJPEG", err)
	}
}

// TestMetadata makes sure that the description of a file is correct.
func TestMetadata(t *testing.T) {
	p := synthetic(20, 10, PixelFormat{4, Uint16}, 12, 1)
	options := p.options(0, 0)
	options.Premultiplied = true
	options.Color = ColorSpace{Primaries: 9, Transfer: 16}
	// This Exif data has only the orientation tag, with the value 6.
	options.Exif = []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	options.XMP = bytes.Repeat([]byte("<x:xmpmeta/>"), 50)
	info, err := ReadInfo(p.encode(t, options))
	if err != nil {
		t.Fatal(err)
	}
	if info.Width != 10 || info.Height != 20 || info.Orientation != 6 || info.BitsPerSample != 12 || !info.Alpha ||
		!info.Premultiplied || !info.Lossless || info.Gray || info.JPEG || info.Animation != nil {
		t.Errorf("incorrect info %+v", info)
	}
	if info.Color.Primaries != 9 || info.Color.Transfer != 16 || len(info.Color.ICC) == 0 {
		t.Errorf("incorrect color space %+v", info.Color)
	}
	if !bytes.Equal(info.Exif, options.Exif) || !bytes.Equal(info.XMP, options.XMP) {
		t.Error("the Exif or XMP data is different")
	}
}

// TestOrientation compares the rotation of the decoder with a direct calculation of each position.
func TestOrientation(t *testing.T) {
	const width, height = 5, 3
	pixels := make([]byte, width*height)
	for i := range pixels {
		pixels[i] = byte(i)
	}
	// These are the positions in the file for the pixel (x, y) of the result.
	source := map[int]func(x, y int) (int, int){
		1: func(x, y int) (int, int) { return x, y },
		2: func(x, y int) (int, int) { return width - 1 - x, y },
		3: func(x, y int) (int, int) { return width - 1 - x, height - 1 - y },
		4: func(x, y int) (int, int) { return x, height - 1 - y },
		5: func(x, y int) (int, int) { return y, x },
		6: func(x, y int) (int, int) { return y, height - 1 - x },
		7: func(x, y int) (int, int) { return width - 1 - y, height - 1 - x },
		8: func(x, y int) (int, int) { return width - 1 - y, x },
	}
	format := PixelFormat{1, Uint8}
	for orientation, position := range source {
		var file bytes.Buffer
		options := EncodeOptions{Width: width, Height: height, Format: format, Orientation: orientation}
		if err := Encode(&file, Image{Pixels: pixels, Stride: width}, options); err != nil {
			t.Fatal(err)
		}
		decoder, err := NewDecoder(file.Bytes(), DecodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		frame, err := decoder.Next()
		if err != nil {
			t.Fatal(err)
		}
		// The larger stride makes sure that Read does not write between the rows.
		info := decoder.Info()
		stride := info.Width + 2
		got := bytes.Repeat([]byte{99}, stride*info.Height)
		if err := frame.Read(got, stride, format); err != nil {
			t.Fatal(err)
		}
		for i, v := range got {
			x, y, want := i%stride, i/stride, byte(99)
			if x < info.Width {
				sx, sy := position(x, y)
				want = pixels[sy*width+sx]
			}
			if v != want {
				t.Fatalf("orientation %d: %d at (%d, %d), expected %d", orientation, v, x, y, want)
			}
		}
	}
}

func TestHalf(t *testing.T) {
	for h := range 1 << 16 {
		f := internal.HalfToFloat(uint16(h))
		if got := internal.FloatToHalf(f); f == f && got != uint16(h) {
			t.Fatalf("%#x becomes %g and then %#x", h, f, got)
		}
	}
	for f, want := range map[float32]uint16{65519: 0x7bff, 65520: 0x7c00, 1e-9: 0, 1 + 1.0/2048: 0x3c00, 1 + 3.0/2048: 0x3c02} {
		if got := internal.FloatToHalf(f); got != want {
			t.Errorf("%g becomes %#x, expected %#x", f, got, want)
		}
	}
}

// TestOptions makes sure that incorrect arguments give an error.
func TestOptions(t *testing.T) {
	good := EncodeOptions{Width: 4, Height: 4, Format: PixelFormat{3, Uint8}}
	for name, change := range map[string]func(o *EncodeOptions){
		"width":       func(o *EncodeOptions) { o.Width = 0 },
		"channels":    func(o *EncodeOptions) { o.Format.Channels = 5 },
		"type":        func(o *EncodeOptions) { o.Format.Type = 9 },
		"bits":        func(o *EncodeOptions) { o.BitsPerSample = 9 },
		"distance":    func(o *EncodeOptions) { o.Distance = float32(math.NaN()) },
		"effort":      func(o *EncodeOptions) { o.Effort = 11 },
		"orientation": func(o *EncodeOptions) { o.Orientation = 9 },
		"ICC":         func(o *EncodeOptions) { o.Color.ICC = []byte("no profile") },
		"primaries":   func(o *EncodeOptions) { o.Color.Primaries = 200 },
		"encoding":    func(o *EncodeOptions) { o.Color.Encoding = &Encoding{White: [2]float64{0.3127, 0.329}, Transfer: 13} },
		"ticks":       func(o *EncodeOptions) { o.Animation = &Animation{} },
	} {
		options := good
		change(&options)
		if _, err := NewEncoder(nil, options); !errors.Is(err, ErrOption) {
			t.Errorf("%s: error %v, expected ErrOption", name, err)
		}
	}
	for _, img := range []Image{{Pixels: make([]byte, 47), Stride: 12}, {Pixels: make([]byte, 48), Stride: 11}} {
		if err := Encode(new(bytes.Buffer), img, good); !errors.Is(err, ErrOption) {
			t.Errorf("error %v, expected ErrOption", err)
		}
	}
	var file bytes.Buffer
	if err := Encode(&file, Image{Pixels: make([]byte, 48), Stride: 12}, good); err != nil {
		t.Fatal(err)
	}
	if _, err := NewDecoder(file.Bytes(), DecodeOptions{MaxPixels: 15}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("error %v, expected ErrUnsupported", err)
	}
	if _, err := ReadInfo([]byte("GIF89a")); !errors.Is(err, ErrFormat) {
		t.Errorf("error %v, expected ErrFormat", err)
	}
}

// TestLinear compares linear samples with sRGB samples, and reads the encoding and the profile.
func TestLinear(t *testing.T) {
	toLinear := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	for _, format := range []PixelFormat{{Channels: 1, Type: Float32}, {Channels: 3, Type: Float32}} {
		p := synthetic(70, 60, format, 32, 1)
		file := p.encode(t, p.options(1, 3))
		want, err := decodePicture(file, DecodeOptions{SRGB: true})
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodePicture(file, DecodeOptions{SRGB: true, Linear: true})
		if err != nil {
			t.Fatal(err)
		}
		for i, v := range want.frames[0] {
			if v > 0 && math.Abs(float64(got.frames[0][i])-toLinear(float64(v))) > 1e-4 {
				t.Fatalf("%v, sample %d: %v is not the linear value of %v", format, i, got.frames[0][i], v)
			}
		}
		decoder, err := NewDecoder(file, DecodeOptions{SRGB: true, Linear: true})
		if err != nil {
			t.Fatal(err)
		}
		e := decoder.Encoding()
		if e == nil || e.Transfer != 8 || e.Gamma != 0 || e.Intent != Relative || e.White != [2]float64{0.3127, 0.329} {
			t.Errorf("%v: the encoding is %+v", format, e)
		}
		if decoder.Profile() == nil {
			t.Errorf("%v: there is no profile", format)
		}
	}
}

// TestCustomEncoding makes sure that a file keeps numbers for a color space without a name, and that it has these numbers
// in place of a profile if the option Short is set.
func TestCustomEncoding(t *testing.T) {
	// These are the primaries of old television sets in Europe, with the transfer function of BT.709 and with a power function.
	want := Encoding{White: [2]float64{0.3127, 0.329}, Red: [2]float64{0.64, 0.33}, Green: [2]float64{0.29, 0.6}, Blue: [2]float64{0.15, 0.06},
		Transfer: 1, Intent: Relative}
	power := want
	power.Transfer, power.Gamma = 0, 0.4
	for _, want := range []Encoding{want, power} {
		for _, distance := range []float32{0, 1} {
			for _, format := range []PixelFormat{{Channels: 3}, {Channels: 1}} {
				p := synthetic(16, 16, format, 8, 1)
				options := p.options(distance, 0)
				options.Color = ColorSpace{Encoding: &want}
				for range 2 {
					decoder, err := NewDecoder(p.encode(t, options), DecodeOptions{})
					if err != nil {
						t.Fatal(err)
					}
					got := decoder.Encoding()
					if got == nil || math.Abs(got.White[0]-want.White[0]) > 1e-3 || got.Transfer != want.Transfer ||
						math.Abs(got.Gamma-want.Gamma) > 1e-3 || format.Channels == 3 && math.Abs(got.Green[0]-want.Green[0]) > 1e-3 {
						t.Fatalf("%d channels, distance %v: got %+v, expected %+v", format.Channels, distance, got, want)
					}
					// The second file starts with a profile that is almost the same.
					profile := bytes.Clone(decoder.Profile())
					profile[24]++ // The year.
					options.Color = ColorSpace{ICC: profile, Short: true}
				}
			}
		}
	}
}

// TestProfileIsKept makes sure that a file has the same bytes of the profile, also if the format has a short equivalent.
func TestProfileIsKept(t *testing.T) {
	const gamma, sRGB = 4, 13
	for _, transfer := range []uint8{gamma, sRGB} {
		for _, distance := range []float32{0, 1} {
			options := EncodeOptions{Width: 8, Height: 8, Format: PixelFormat{Channels: 3}, Color: ColorSpace{Primaries: 1, Transfer: transfer}}
			// encode returns the profile in a file with the options.
			encode := func() []byte {
				var file bytes.Buffer
				if err := Encode(&file, Image{Pixels: make([]byte, 8*8*3), Stride: 8 * 3}, options); err != nil {
					t.Fatal(err)
				}
				decoder, err := NewDecoder(file.Bytes(), DecodeOptions{})
				if err != nil {
					t.Fatal(err)
				}
				return decoder.Profile()
			}
			usual := encode()
			changed := bytes.Clone(usual)
			changed[bytes.Index(changed, []byte("para"))+14] += 9 // The gamma has a small difference.
			for _, profile := range [][]byte{usual, changed} {
				options.Color, options.Distance = ColorSpace{ICC: profile}, distance
				if got := encode(); !bytes.Equal(got, profile) {
					t.Errorf("transfer %d, distance %v: the file has a different profile", transfer, distance)
				}
			}
			options.Distance = 0
		}
	}
}
