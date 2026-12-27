package jpeg

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// referenceProgram returns the path of the program that uses the C library. It skips the test if the program is not
// available.
//
// Parameters: t is the test.
func referenceProgram(t testing.TB) string {
	dir := os.Getenv("IMAGELIBS_REFERENCE")
	if dir == "" {
		t.Skip("IMAGELIBS_REFERENCE is empty, the C library is not available")
	}
	return filepath.Join(dir, "jpeg", "bin", "reference")
}

// runReference starts the C program. It returns the output, and an error if the C library reports one.
//
// Parameters: t is the test; input is the standard input; plain disables the vector code of the C library; args are the
// arguments, separated by spaces.
func runReference(t testing.TB, input []byte, plain bool, args string) ([]byte, error) {
	cmd := exec.Command(referenceProgram(t), strings.Fields(args)...)
	cmd.Stdin = bytes.NewReader(input)
	if plain {
		cmd.Env = append(os.Environ(), "JSIMD_FORCENONE=1")
	}
	var message bytes.Buffer
	cmd.Stderr = &message
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
			t.Fatalf("the C program failed: %v: %s", err, message.String())
		}
		return nil, fmt.Errorf("%s", message.String())
	}
	return out, nil
}

// picture is a decoded picture in the format of the C program.
type picture struct {
	width, height, comps, colors, offset int
	samples                              []uint16 // the palette and the samples
}

// decodeReference decodes with the C library.
//
// Parameters: t is the test; file is the JPEG file; plain disables the vector code; args are the options.
func decodeReference(t testing.TB, file []byte, plain bool, args string) (*picture, error) {
	out, err := runReference(t, file, plain, "decode "+args)
	if err != nil {
		return nil, err
	}
	line, data, _ := bytes.Cut(out, []byte("\n"))
	p := new(picture)
	if _, err := fmt.Sscan(string(line), &p.width, &p.height, &p.comps, &p.colors, &p.offset); err != nil {
		t.Fatal(err)
	}
	p.samples = make([]uint16, len(data)/2)
	for i := range p.samples {
		p.samples[i] = binary.LittleEndian.Uint16(data[2*i:])
	}
	return p, nil
}

// decodeAll decodes with this package.
//
// Parameters: file is the JPEG file; opts are the options.
func decodeAll(file []byte, opts DecodeOptions) (*picture, error) {
	d := NewDecoder(file)
	out, err := d.Start(opts)
	if err != nil {
		return nil, err
	}
	p := &picture{width: out.Width, height: out.Height, comps: out.Components}
	for _, list := range out.Palette {
		p.colors = len(list)
		p.samples = append(p.samples, list...)
	}
	row := out.Width * out.Components
	if out.Precision <= 8 {
		pixels := make([]byte, row*out.Height)
		if _, err := d.ReadRows(pixels, row, out.Height); err != nil {
			return nil, err
		}
		for _, v := range pixels {
			p.samples = append(p.samples, uint16(v))
		}
	} else {
		pixels := make([]uint16, row*out.Height)
		if _, err := d.ReadRows16(pixels, row, out.Height); err != nil {
			return nil, err
		}
		p.samples = append(p.samples, pixels...)
	}
	if err := d.Finish(); err != nil {
		return nil, err
	}
	p.offset = d.Offset()
	return p, nil
}

// comparePictures reports the first difference between two pictures.
//
// Parameters: t is the test; got and want are the pictures.
func comparePictures(t *testing.T, got, want *picture) {
	t.Helper()
	if got.width != want.width || got.height != want.height || got.comps != want.comps || got.colors != want.colors {
		t.Fatalf("got %dx%d, %d components, %d colors; want %dx%d, %d components, %d colors", got.width, got.height,
			got.comps, got.colors, want.width, want.height, want.comps, want.colors)
	}
	if got.offset != want.offset {
		t.Errorf("the picture ends at %d, want %d", got.offset, want.offset)
	}
	if len(got.samples) != len(want.samples) {
		t.Fatalf("got %d samples, want %d", len(got.samples), len(want.samples))
	}
	different, first := 0, -1
	for i, v := range got.samples {
		if v != want.samples[i] {
			if different++; first < 0 {
				first = i
			}
		}
	}
	if different > 0 {
		pos := first - got.colors*3
		x, y := pos/got.comps%got.width, pos/got.comps/got.width
		t.Errorf("%d of %d samples are different, the first is number %d (near x=%d y=%d): got %d, want %d", different,
			len(got.samples), first, x, y, got.samples[first], want.samples[first])
	}
}

// The numbers of the C library for the color spaces.
var referenceColors = map[ColorSpace]int{
	ColorUnknown: 0, ColorGray: 1, ColorRGB: 2, ColorYCbCr: 3, ColorCMYK: 4, ColorYCCK: 5,
}

// testSamples makes a picture with smooth areas, edges and noise. The words are little-endian.
//
// Parameters: width, height and comps give the size; bits is the precision.
func testSamples(width, height, comps, bits int) []byte {
	rng := rand.New(rand.NewPCG(uint64(width), uint64(height*comps+bits)))
	limit := float64(int(1)<<bits - 1)
	data := make([]byte, 0, width*height*comps*2)
	for y := range height {
		for x := range width {
			for c := range comps {
				fx, fy := float64(x)/20, float64(y)/15
				v := 0.5 + 0.3*math.Sin(fx+float64(c))*math.Cos(fy) + 0.2*math.Sin(fx*fy/5)
				if (x/16+y/16+c)%5 == 0 {
					v = 1 - v // edges
				}
				if x*4 > width*3 {
					v += (rng.Float64() - 0.5) * 0.6 // noise
				}
				data = binary.LittleEndian.AppendUint16(data, uint16(min(max(v, 0), 1)*limit))
			}
		}
	}
	return data
}

// encodeReference encodes a test picture with the C library.
//
// Parameters: t is the test; width, height, comps and bits describe the picture; args are the options.
func encodeReference(t testing.TB, width, height, comps, bits int, args string) []byte {
	t.Helper()
	in := map[int]int{1: 1, 3: 2, 4: 4}[comps]
	args = fmt.Sprintf("encode width=%d height=%d comps=%d bits=%d in=%d %s", width, height, comps, bits, in, args)
	file, err := runReference(t, testSamples(width, height, comps, bits), false, args)
	if err != nil {
		t.Fatalf("%s: %v", args, err)
	}
	return file
}

// source describes a file for the decoder tests.
type sourceFile struct {
	name                 string
	width, height, comps int
	bits                 int
	args                 string
}

var sourceFiles = []sourceFile{
	{"gray", 131, 77, 1, 8, ""},
	{"gray-2x2", 131, 77, 1, 8, "samp=22"},
	{"420", 227, 149, 3, 8, "quality=80"},
	{"420-narrow", 3, 5, 3, 8, ""},
	{"420-one-pixel", 1, 1, 3, 8, ""},
	{"422", 130, 67, 3, 8, "samp=211111 quality=30"},
	{"440", 130, 67, 3, 8, "samp=121111 quality=95"},
	{"444", 130, 67, 3, 8, "samp=111111 quality=100"},
	{"411", 131, 66, 3, 8, "samp=411111"},
	{"mixed", 131, 66, 3, 8, "samp=221221"},
	{"chroma-larger", 131, 66, 3, 8, "samp=112211"},
	{"rgb", 100, 101, 3, 8, "jpeg=2"},
	{"cmyk", 90, 61, 4, 8, ""},
	{"ycck", 90, 61, 4, 8, "jpeg=5"},
	{"restart", 200, 120, 3, 8, "restart=5"},
	{"optimized", 200, 120, 3, 8, "optimize=1"},
	{"progressive", 227, 149, 3, 8, "progressive=1"},
	{"progressive-444-restart", 120, 99, 3, 8, "progressive=1 samp=111111 restart=7"},
	{"progressive-gray", 120, 99, 1, 8, "progressive=1"},
	{"progressive-cmyk", 120, 99, 4, 8, "progressive=1"},
	{"arithmetic", 227, 149, 3, 8, "arith=1"},
	{"arithmetic-restart", 200, 120, 3, 8, "arith=1 restart=6"},
	{"arithmetic-progressive", 227, 149, 3, 8, "arith=1 progressive=1"},
	{"12-bit", 227, 149, 3, 12, ""},
	{"12-bit-progressive", 130, 67, 3, 12, "progressive=1 quality=95 baseline=0"},
	{"12-bit-arithmetic", 130, 67, 3, 12, "arith=1 samp=211111"},
	{"lossless-8", 130, 67, 3, 8, "predictor=1"},
	{"lossless-8-point", 130, 67, 3, 8, "predictor=4 point=2"},
	{"lossless-gray-5", 130, 67, 1, 5, "predictor=7"},
	{"lossless-12", 130, 67, 3, 12, "predictor=5"},
	{"lossless-16", 130, 67, 3, 16, "predictor=6"},
	{"lossless-16-restart", 130, 67, 1, 16, "predictor=2 rows=3"},
	{"lossless-cmyk", 60, 67, 4, 8, "predictor=3"},
}

// decodeCase is one set of options for the decoder.
type decodeCase struct {
	opts DecodeOptions
	args string
}

// decodeCases returns the options that apply to a file.
//
// Parameters: f describes the file.
func decodeCases(f sourceFile) []decodeCase {
	cases := []decodeCase{{}}
	if strings.Contains(f.args, "predictor") {
		return cases
	}
	add := func(opts DecodeOptions, format string, args ...any) {
		cases = append(cases, decodeCase{opts, fmt.Sprintf(format, args...)})
	}
	for n := 1; n <= 16; n++ {
		add(DecodeOptions{ScaleNum: n, ScaleDenom: 8}, "num=%d denom=8", n)
	}
	add(DecodeOptions{DCT: DCTFast}, "dct=1")
	add(DecodeOptions{DCT: DCTFloat}, "dct=2")
	add(DecodeOptions{PlainUpsampling: true}, "fancy=0")
	add(DecodeOptions{PlainUpsampling: true, ScaleNum: 1, ScaleDenom: 2}, "fancy=0 num=1 denom=2")
	if f.comps == 3 {
		add(DecodeOptions{ColorSpace: ColorGray}, "out=1")
		if !strings.Contains(f.args, "jpeg") {
			add(DecodeOptions{ColorSpace: ColorYCbCr}, "out=3")
		}
		for _, dither := range []Dither{DitherFloydSteinberg, DitherOrdered, DitherNone} {
			n := map[Dither]int{DitherNone: 0, DitherOrdered: 1, DitherFloydSteinberg: 2}[dither]
			add(DecodeOptions{Palette: &PaletteOptions{Colors: 100, Dither: dither, OnePass: true}},
				"colors=100 onepass=1 dither=%d", n)
			add(DecodeOptions{Palette: &PaletteOptions{Colors: 50, Dither: dither}}, "colors=50 dither=%d", n)
		}
		add(DecodeOptions{Palette: &PaletteOptions{}}, "colors=256")
	}
	if f.comps == 1 {
		add(DecodeOptions{ColorSpace: ColorRGB}, "out=2")
		add(DecodeOptions{Palette: &PaletteOptions{Colors: 7}}, "colors=7")
	}
	return cases
}

// TestDecodeReference compares the pixels of undamaged files with those of the C library.
func TestDecodeReference(t *testing.T) {
	for _, f := range sourceFiles {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			file := encodeReference(t, f.width, f.height, f.comps, f.bits, f.args)
			for _, c := range decodeCases(f) {
				t.Run(strings.ReplaceAll(c.args, " ", ","), func(t *testing.T) {
					want, wantErr := decodeReference(t, file, true, c.args)
					got, err := decodeAll(file, c.opts)
					if (err != nil) != (wantErr != nil) {
						t.Fatalf("got error %v, the C library has %v", err, wantErr)
					}
					if err == nil {
						comparePictures(t, got, want)
					}
				})
			}
		})
	}
}

// TestDecodeDamagedReference compares the results for damaged files with those of the C library.
func TestDecodeDamagedReference(t *testing.T) {
	for _, f := range sourceFiles {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			file := encodeReference(t, f.width, f.height, f.comps, f.bits, f.args)
			rng := rand.New(rand.NewPCG(1, uint64(len(file))))
			for i := range damagedFiles {
				damaged := damage(rng, file, i)
				want, wantErr := decodeReference(t, damaged, true, "")
				got, err := decodeAll(damaged, DecodeOptions{})
				if (err != nil) != (wantErr != nil) {
					t.Errorf("damage %d: got error %v, the C library has %v", i, err, wantErr)
				} else if err == nil {
					t.Run(fmt.Sprint(i), func(t *testing.T) { comparePictures(t, got, want) })
				}
			}
		})
	}
}

// damagedFiles is the number of damaged files that the tests make from each file.
const damagedFiles = 40

// damage returns a changed copy of a file. The first copies end too early, the others have incorrect bytes.
//
// Parameters: rng is the source of the random numbers; file is the file; i is the number of the copy.
func damage(rng *rand.Rand, file []byte, i int) []byte {
	const header = 100 // the frame header stays correct in most cases
	if i < damagedFiles/4 {
		return file[:header+rng.IntN(len(file)-header)]
	}
	file = bytes.Clone(file)
	for range 1 + rng.IntN(4) {
		file[header+rng.IntN(len(file)-header)] = byte(rng.Uint32())
	}
	return file
}
