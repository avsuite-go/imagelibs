package jxl

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/avsuite-go/imagelibs/jxl/internal/jxl"
)

// reference runs the program jxlref, which uses libjxl. It skips the test if the program is not available.
func reference(t testing.TB, arguments ...string) {
	t.Helper()
	root := os.Getenv("IMAGELIBS_REFERENCE")
	if root == "" {
		t.Skip("IMAGELIBS_REFERENCE is not set")
	}
	out, err := exec.Command(filepath.Join(root, "jxl", "jxlref"), arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("jxlref %s: %v\n%s", strings.Join(arguments, " "), err, out)
	}
}

// temporary writes data to a temporary file and returns its path.
func temporary(t testing.TB, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// readFile returns the contents of a file.
func readFile(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// referenceDecode decodes a JPEG XL file with libjxl.
//
// Parameters:
//   - data: the file.
//   - options: "srgb" converts XYB images to sRGB, and not to the color space of the original image.
func referenceDecode(t testing.TB, data []byte, options ...string) *picture {
	t.Helper()
	out := filepath.Join(t.TempDir(), "raw")
	reference(t, append([]string{"decode", temporary(t, data), out, "1"}, options...)...)
	raw := readFile(t, out)
	var header [10]int32
	n, err := binary.Decode(raw, binary.LittleEndian, &header)
	if err != nil {
		t.Fatal(err)
	}
	p := &picture{width: int(header[0]), height: int(header[1]), bits: int(header[4]),
		format: PixelFormat{Channels: int(header[2] + header[3]), Type: Float32}}
	if header[6] != 0 {
		p.animation = &Animation{uint32(header[6]), uint32(header[7]), uint32(header[8])}
	}
	p.icc, raw = raw[n:n+int(header[9])], raw[n+int(header[9]):]
	for len(raw) > 0 {
		p.durations = append(p.durations, binary.LittleEndian.Uint32(raw))
		samples := make([]float32, p.width*p.height*p.format.Channels)
		n, err := binary.Decode(raw[4:], binary.LittleEndian, samples)
		if err != nil {
			t.Fatal(err)
		}
		p.frames = append(p.frames, samples)
		raw = raw[4+n:]
	}
	return p
}

// referenceEncode compresses a picture with libjxl.
//
// Parameters:
//   - distance: the distance, or 0 for lossless.
//   - settings: options in the form SETTING=VALUE for jxlref.
func (p *picture) referenceEncode(t testing.TB, distance float64, settings ...string) []byte {
	t.Helper()
	alpha := p.format.Channels&1 ^ 1
	header := [10]int32{int32(p.width), int32(p.height), int32(p.format.Channels - alpha), int32(alpha), int32(p.bits),
		0, 0, 0, 0, int32(len(p.icc))}
	switch p.format.Type {
	case Float16:
		header[5] = 5
	case Float32:
		header[5] = 8
	}
	if a := p.animation; a != nil {
		header[6], header[7], header[8] = int32(a.TicksNumerator), int32(a.TicksDenominator), int32(a.Loops)
	}
	raw, _ := binary.Append(nil, binary.LittleEndian, header)
	raw = append(raw, p.icc...)
	for f, samples := range p.frames {
		raw, _ = binary.Append(raw, binary.LittleEndian, p.durations[f])
		raw, _ = binary.Append(raw, binary.LittleEndian, samples)
	}
	out := filepath.Join(t.TempDir(), "jxl")
	arguments := []string{"encode", temporary(t, raw), out, "1", strconv.FormatFloat(distance, 'g', -1, 64)}
	reference(t, append(arguments, settings...)...)
	return readFile(t, out)
}

// The largest differences between the results of the two decoders. The limit for lossless files is one unit in the last
// place of a floating point number, because this package does not calculate a division in the same way as libjxl. The
// limit for lossy files is less than 1/3 of a step of an 8-bit sample.
const (
	exact     = 1e-7
	tolerance = 1e-3
)

// compareDecoders decodes a file with this package and with libjxl.
func compareDecoders(t *testing.T, data []byte, limit float64) {
	t.Helper()
	want := referenceDecode(t, data)
	got, err := decodePicture(data, DecodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if largest, rms := difference(t, got, want); largest > limit {
		t.Errorf("the largest difference is %.2g (RMS %.2g), more than %.2g", largest, rms, limit)
	}
}

// formats are the pixel formats for the tests, with their numbers of bits per sample.
var formats = []struct {
	name   string
	format PixelFormat
	bits   int
}{
	{"gray8", PixelFormat{1, Uint8}, 8},
	{"rgb8", PixelFormat{3, Uint8}, 8},
	{"rgba8", PixelFormat{4, Uint8}, 8},
	{"rgb10", PixelFormat{3, Uint16}, 10},
	{"graya16", PixelFormat{2, Uint16}, 16},
	{"rgba16", PixelFormat{4, Uint16}, 16},
	{"rgbaf16", PixelFormat{4, Float16}, 16},
	{"rgbf32", PixelFormat{3, Float32}, 32},
}

// TestDecodeReference decodes files that libjxl made with many different settings.
func TestDecodeReference(t *testing.T) {
	cases := []struct {
		name     string
		distance float64
		settings []string
	}{
		// The numbers are those of JxlEncoderFrameSettingId.
		{"lossless", 0, []string{"0=3"}},
		{"lossless effort 1", 0, []string{"0=1"}},
		{"lossless effort 7", 0, []string{"0=7"}},
		{"lossless effort 9", 0, []string{"0=9"}},
		{"lossless progressive", 0, []string{"0=3", "16=1"}},
		{"lossy", 1, []string{"0=7"}},
		{"lossy effort 3", 1, []string{"0=3"}},
		{"lossy effort 9", 1.5, []string{"0=9"}},
		{"high quality", 0.2, []string{"0=7"}},
		{"low quality", 12, []string{"0=7"}},
		{"noise", 2, []string{"0=5", "5=3200"}},
		{"half size", 2, []string{"0=5", "2=2"}},
		{"quarter size", 2, []string{"0=5", "2=4"}},
		{"eighth size", 2, []string{"0=5", "2=8"}},
		{"center first", 1, []string{"0=5", "13=1"}},
		{"progressive", 1, []string{"0=5", "17=1", "18=1", "19=1"}},
		{"no filters", 1, []string{"0=5", "9=0", "10=0"}},
		{"strong filters", 1, []string{"0=5", "9=3", "10=1"}},
		{"modular lossy", 2, []string{"0=5", "11=1"}},
	}
	for _, f := range formats {
		p := synthetic(301, 270, f.format, f.bits, 1).exact(t)
		for _, c := range cases {
			// The encoder of libjxl fails if it makes the alpha channel smaller and 16 bits cannot represent the mean
			// values. It does this for the resampling setting (2) and for large distances.
			if f.format.Type == Float16 && (c.distance > 10 || strings.HasPrefix(strings.Join(c.settings, " "), "0=5 2=")) {
				continue
			}
			t.Run(f.name+" "+c.name, func(t *testing.T) {
				t.Parallel()
				limit := float64(tolerance)
				if c.distance == 0 {
					limit = exact
				}
				compareDecoders(t, p.referenceEncode(t, c.distance, c.settings...), limit)
			})
		}
	}
}

// TestDecodeReferenceAnimation decodes animations that libjxl made.
func TestDecodeReferenceAnimation(t *testing.T) {
	p := synthetic(150, 90, PixelFormat{4, Uint8}, 8, 4)
	t.Run("lossless", func(t *testing.T) { compareDecoders(t, p.referenceEncode(t, 0, "0=5"), exact) })
	t.Run("lossy", func(t *testing.T) { compareDecoders(t, p.referenceEncode(t, 1, "0=5"), tolerance) })
}

// TestEncodeReference makes sure that libjxl decodes the files of this package, with the same result.
func TestEncodeReference(t *testing.T) {
	for _, f := range formats {
		for _, size := range [][2]int{{1, 1}, {17, 9}, {301, 270}} {
			p := synthetic(size[0], size[1], f.format, f.bits, 1)
			for _, effort := range []int{1, 2, 3, 7, 8, 10} {
				for _, distance := range []float32{0, 1, 10} {
					name := fmt.Sprintf("%s %dx%d effort %d distance %g", f.name, size[0], size[1], effort, distance)
					t.Run(name, func(t *testing.T) {
						t.Parallel()
						data := p.encode(t, p.options(distance, effort))
						if distance > 0 {
							compareDecoders(t, data, tolerance)
							return
						}
						if largest, _ := difference(t, referenceDecode(t, data), p.exact(t)); largest > exact {
							t.Errorf("libjxl gives a different image: the largest difference is %g", largest)
						}
					})
				}
			}
		}
	}
}

// exact returns the picture with the values that a decoder must give for a lossless file.
func (p *picture) exact(t testing.TB) *picture {
	if p.format.Type != Float16 {
		return p
	}
	rounded := *p
	rounded.frames = nil
	for f := range p.frames {
		pixels := p.pixels(f)
		samples := make([]float32, len(pixels)/2)
		for i := range samples {
			samples[i] = halfToFloat(binary.LittleEndian.Uint16(pixels[2*i:]))
		}
		rounded.frames = append(rounded.frames, samples)
	}
	return &rounded
}

// TestEncodeReferenceAnimation makes sure that libjxl decodes the animations of this package.
func TestEncodeReferenceAnimation(t *testing.T) {
	p := synthetic(300, 90, PixelFormat{4, Uint8}, 8, 5)
	// Two equal frames must stay two frames.
	p.frames[2] = p.frames[1]
	got := referenceDecode(t, p.encode(t, p.options(0, 0)))
	if largest, _ := difference(t, got, p); largest > exact {
		t.Errorf("libjxl gives a different animation: the largest difference is %g", largest)
	}
	if *got.animation != *p.animation {
		t.Errorf("animation %+v, expected %+v", *got.animation, *p.animation)
	}
	compareDecoders(t, p.encode(t, p.options(1, 0)), tolerance)
}

// conformanceMode tells how to compare a conformance file for which the usual comparison is not possible.
var conformanceMode = map[string]string{
	// libjxl cannot convert to profiles with tables. Thus both decoders convert to sRGB.
	"grayscale": "srgb", "grayscale_5": "srgb", "patches": "srgb", "patches_5": "srgb",
	// This package converts CMYK to sRGB. libjxl gives the CMY channels.
	"cmyk_layers": "skip",
}

// TestConformance decodes the official test files. The variable JXL_CONFORMANCE contains the directory testcases of
// https://github.com/libjxl/conformance.
func TestConformance(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(os.Getenv("JXL_CONFORMANCE"), "*", "input.jxl"))
	if os.Getenv("JXL_CONFORMANCE") == "" || len(files) == 0 {
		t.Skip("JXL_CONFORMANCE is not set")
	}
	for _, file := range files {
		name := filepath.Base(filepath.Dir(file))
		t.Run(name, func(t *testing.T) {
			mode := conformanceMode[name]
			if mode == "skip" {
				t.Skip("the two decoders give different color spaces")
			}
			data := readFile(t, file)
			var options []string
			if mode == "srgb" {
				options = append(options, mode)
			}
			want := referenceDecode(t, data, options...)
			got, err := decodePicture(data, DecodeOptions{SRGB: mode == "srgb"})
			if err != nil {
				t.Fatal(err)
			}
			largest, rms := difference(t, got, want)
			t.Logf("largest difference %.2g, RMS %.2g", largest, rms)
			if rms > 1e-4 || math.IsNaN(rms) {
				t.Error("the difference is too large")
			}
		})
	}
}

// TestProfileReference compares the ICC profiles for the decoded samples with those of libjxl.
func TestProfileReference(t *testing.T) {
	space := func(primaries, transfer uint8) ColorSpace {
		return ColorSpace{Primaries: primaries, Transfer: transfer}
	}
	// The library makes these color spaces only from a profile. The test puts them directly into the file.
	custom := func(gamma, white, red, green, blue float64) *jxl.ColourEncoding {
		return &jxl.ColourEncoding{
			ColourSpace: jxl.CSRGB, WhitePoint: jxl.WPCustom, White: [2]float64{white, 0.36}, Primaries: jxl.PrimCustom,
			Red: [2]float64{red, 0.3}, Green: [2]float64{green, 0.65}, Blue: [2]float64{blue, 0.07},
			TransferFunction: jxl.TFGamma, Gamma: gamma, RenderingIntent: 2,
		}
	}
	customs := map[uint8]*jxl.ColourEncoding{250: custom(0.5, 0.35, 0.66, 0.27, 0.15), 251: custom(0.4, 0.31, 0.7, 0.2, 0.14)}
	spaces := []ColorSpace{{}, space(250, 0), space(251, 0)}
	for _, primaries := range []uint8{1, 9, 11, 12} {
		for _, transfer := range []uint8{1, 4, 5, 8, 13, 16, 17, 18} {
			spaces = append(spaces, space(primaries, transfer))
		}
	}
	for _, color := range spaces {
		for channels := 1; channels <= 3; channels += 2 {
			special := customs[color.Primaries]
			if channels == 1 && special != nil {
				continue
			}
			name := fmt.Sprintf("primaries %d, transfer %d, %d channels", color.Primaries, color.Transfer, channels)
			var file bytes.Buffer
			pixels := make([]byte, 8*8*channels)
			options := EncodeOptions{Width: 8, Height: 8, Format: PixelFormat{Channels: channels}, Color: color}
			if special != nil {
				options.Color = ColorSpace{}
			}
			encoder, err := NewEncoder(&file, options)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if special != nil {
				encoder.template.Colour = special
			}
			if err := errors.Join(encoder.WriteFrame(Image{Pixels: pixels, Stride: 8 * channels}), encoder.Close()); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			decoder, err := NewDecoder(file.Bytes(), DecodeOptions{})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if decoder.Encoding() == nil {
				t.Errorf("%s: there is no encoding", name)
			}
			if want := referenceDecode(t, file.Bytes()).icc; !bytes.Equal(decoder.Profile(), want) {
				t.Errorf("%s: the profile has %d bytes and is different from that of libjxl with %d bytes",
					name, len(decoder.Profile()), len(want))
			}
		}
	}
}

// TestJPEGReference exchanges compressed JPEG files with libjxl.
func TestJPEGReference(t *testing.T) {
	files := jpegFiles(t)
	delete(files, "unused table")
	for name, original := range files {
		t.Run(name, func(t *testing.T) {
			ours, err := EncodeJPEG(original, 0)
			if err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "out")
			reference(t, "reconstruct", temporary(t, ours), out)
			if !bytes.Equal(readFile(t, out), original) {
				t.Error("libjxl does not restore the JPEG file from the file of this package")
			}
			compareDecoders(t, ours, tolerance)

			reference(t, "transcode", temporary(t, original), out)
			theirs := readFile(t, out)
			restored, err := RestoreJPEG(theirs)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(restored, original) {
				t.Error("this package does not restore the JPEG file from the file of libjxl")
			}
			compareDecoders(t, theirs, tolerance)
		})
	}
}
