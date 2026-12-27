package jpeg

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

// TestChecksums compares the files of all encode cases, and their pixels, with fixed checksums. The checksums come from
// a version for which all comparisons with the C library were correct.
func TestChecksums(t *testing.T) {
	files, pixels := sha256.New(), sha256.New()
	for _, o := range encodeCases() {
		file, err := encodeAll(testSamples(o.Width, o.Height, o.Components, o.Precision), o)
		if err != nil {
			continue // the encoder rejects some sampling factors
		}
		files.Write(file)
		p, err := decodeAll(file, DecodeOptions{DCT: o.DCT})
		if err != nil {
			t.Fatalf("%s: %v", referenceArgs(o), err)
		}
		for _, v := range p.samples {
			pixels.Write([]byte{byte(v), byte(v >> 8)})
		}
	}
	const (
		wantFiles  = "fcf073b57056377ac931d2373cfba6e89291c4f08dd6cf11429055e077e3973e"
		wantPixels = "a97bc1689f16f121429295dd9680f2134af0a52bc10d4c1bd2ea21ac155bf056"
	)
	if got := hex.EncodeToString(files.Sum(nil)); got != wantFiles {
		t.Errorf("checksum of the files: %s, want %s", got, wantFiles)
	}
	if got := hex.EncodeToString(pixels.Sum(nil)); got != wantPixels {
		t.Errorf("checksum of the pixels: %s, want %s", got, wantPixels)
	}
}

// TestLossless makes sure that lossless files keep each sample.
func TestLossless(t *testing.T) {
	for _, bits := range []int{2, 8, 9, 12, 16} {
		o := EncodeOptions{
			Width: 41, Height: 23, Components: 3, Precision: bits, InputColor: ColorRGB,
			Lossless: &LosslessOptions{Predictor: 5}, RestartRows: 4,
		}
		samples := testSamples(o.Width, o.Height, 3, bits)
		file, err := encodeAll(samples, o)
		if err != nil {
			t.Fatal(err)
		}
		p, err := decodeAll(file, DecodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for i, v := range p.samples {
			if want := uint16(samples[2*i]) | uint16(samples[2*i+1])<<8; v != want {
				t.Fatalf("%d bits: sample %d is %d, want %d", bits, i, v, want)
			}
		}
	}
}

// smallPicture returns the options and the samples of a small RGB picture.
func smallPicture() (EncodeOptions, []byte) {
	o := EncodeOptions{Width: 20, Height: 12, Components: 3, InputColor: ColorRGB}
	wide := testSamples(20, 12, 3, 8)
	samples := make([]byte, len(wide)/2)
	for i := range samples {
		samples[i] = wide[2*i]
	}
	return o, samples
}

// encodeSmall encodes the small picture with two markers.
//
// Parameters: change modifies the options.
func encodeSmall(t *testing.T, change func(o *EncodeOptions)) []byte {
	t.Helper()
	o, samples := smallPicture()
	change(&o)
	var file bytes.Buffer
	e, err := NewEncoder(&file, o)
	if err != nil {
		t.Fatal(err)
	}
	err = errors.Join(e.WriteMarker(0xFE, []byte("a comment")), e.WriteMarker(0xE1, bytes.Repeat([]byte("x"), 65533)))
	// Write the rows in parts, with bytes between the rows.
	const stride = 64
	padded := make([]byte, stride*o.Height)
	for y := range o.Height {
		copy(padded[y*stride:], samples[y*60:][:60])
	}
	err = errors.Join(err, e.WriteRows(padded, stride, 5), e.WriteRows(padded[5*stride:], stride, 7), e.Close(), e.Close())
	if err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

// TestHeader examines the data of a file header.
func TestHeader(t *testing.T) {
	file := encodeSmall(t, func(o *EncodeOptions) {
		o.Density = Density{Unit: 1, X: 300, Y: 150}
		o.Progressive, o.RestartInterval, o.Quality = true, 2, 50
	})
	h, err := NewDecoder(file).ReadHeader()
	if err != nil {
		t.Fatal(err)
	}
	standard := StandardQuantTables()
	want := &Header{
		Width: 20, Height: 12, Precision: 8, ColorSpace: ColorYCbCr, Progressive: true,
		Components: []Component{{1, 2, 2, 0}, {2, 1, 1, 1}, {3, 1, 1, 1}},
		HasJFIF:    true, Density: Density{Unit: 1, X: 300, Y: 150}, RestartInterval: 2,
		QuantTables: [numTables]*QuantTable{&standard[0], &standard[1]}, Markers: h.Markers,
	}
	if !reflect.DeepEqual(h, want) {
		t.Errorf("got %+v, want %+v", h, want)
	}
	text := []string{}
	for _, m := range h.Markers {
		text = append(text, string(m.Data[:9]))
	}
	if len(text) < 2 || text[len(text)-2] != "a comment" || text[len(text)-1] != "xxxxxxxxx" {
		t.Errorf("incorrect markers %q", text)
	}

	h, err = NewDecoder(encodeSmall(t, func(o *EncodeOptions) { o.ColorSpace, o.ForceJFIF = ColorRGB, true })).ReadHeader()
	if err != nil {
		t.Fatal(err)
	}
	if !h.HasJFIF || !h.HasAdobe || h.AdobeTransform != 0 || h.Density != (Density{X: 1, Y: 1}) {
		t.Errorf("incorrect header %+v", h)
	}
}

// TestRowParts reads a picture in parts and examines the offset after the picture.
func TestRowParts(t *testing.T) {
	file := encodeSmall(t, func(*EncodeOptions) {})
	want, err := decodeAll(file, DecodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := ReadDecoder(io.MultiReader(bytes.NewReader(file), strings.NewReader("more data")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Start(DecodeOptions{}); err != nil {
		t.Fatal(err)
	}
	const stride = 70
	pixels := make([]byte, 5*stride)
	y := 0
	for {
		n, err := d.ReadRows(pixels, stride, 5)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		for i := range n {
			for x, v := range pixels[i*stride:][:60] {
				if uint16(v) != want.samples[y*60+x] {
					t.Fatalf("row %d is different", y)
				}
			}
			y++
		}
	}
	if err := d.Finish(); err != nil || y != 12 || d.Offset() != len(file) {
		t.Errorf("error %v, %d rows, offset %d, want 12 rows and %d", err, y, d.Offset(), len(file))
	}
}

// TestWarnings decodes an incomplete file, which must give all rows and a warning.
func TestWarnings(t *testing.T) {
	file := encodeSmall(t, func(*EncodeOptions) {})
	d := NewDecoder(file[:len(file)-60])
	var texts []string
	d.OnWarning = func(text string) { texts = append(texts, text) }
	if _, err := d.Start(DecodeOptions{}); err != nil {
		t.Fatal(err)
	}
	if n, err := d.ReadRows(make([]byte, 12*60), 60, 12); n != 12 || err != nil {
		t.Errorf("%d rows, error %v", n, err)
	}
	if len(texts) == 0 {
		t.Error("no warning")
	}
}

// TestUsageErrors examines the errors for incorrect calls.
func TestUsageErrors(t *testing.T) {
	bad := map[string]func(o *EncodeOptions){
		"width":       func(o *EncodeOptions) { o.Width = 0 },
		"height":      func(o *EncodeOptions) { o.Height = 70000 },
		"components":  func(o *EncodeOptions) { o.Components = 4 },
		"color space": func(o *EncodeOptions) { o.InputColor = 9 },
		"conversion":  func(o *EncodeOptions) { o.ColorSpace = ColorCMYK },
		"quality":     func(o *EncodeOptions) { o.Quality = 101 },
		"precision":   func(o *EncodeOptions) { o.Precision = 10 },
		"predictor":   func(o *EncodeOptions) { o.Lossless = &LosslessOptions{Predictor: 8} },
		"lossless":    func(o *EncodeOptions) { o.Lossless, o.ColorSpace = &LosslessOptions{Predictor: 1}, ColorYCbCr },
		"restart":     func(o *EncodeOptions) { o.RestartInterval = -1 },
		"sampling":    func(o *EncodeOptions) { o.Sampling = [][2]int{{5, 1}} },
		"many":        func(o *EncodeOptions) { o.Sampling = make([][2]int, 4) },
		"table":       func(o *EncodeOptions) { o.TableNumbers = []int{2} },
		"tables":      func(o *EncodeOptions) { o.TableNumbers = make([]int, 4) },
		"no table":    func(o *EncodeOptions) { o.TableNumbers = []int{-1} },
		"fraction":    func(o *EncodeOptions) { o.Sampling = [][2]int{{3, 1}, {2, 1}} },
		"quantizer":   func(o *EncodeOptions) { o.QuantTables[0] = new(QuantTable) },
	}
	isUsage := func(err error) bool {
		var usage UsageError
		return errors.As(err, &usage)
	}
	for name, change := range bad {
		o, _ := smallPicture()
		change(&o)
		if _, err := NewEncoder(io.Discard, o); !isUsage(err) {
			t.Errorf("%s: error %v", name, err)
		}
	}
	o, samples := smallPicture()
	e, err := NewEncoder(io.Discard, o)
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]error{
		"marker code":   e.WriteMarker(0xDB, nil),
		"marker length": e.WriteMarker(0xE1, make([]byte, 65534)),
		"short source":  e.WriteRows(samples, 60, 13),
		"small stride":  e.WriteRows(samples, 59, 2),
		"sample type":   e.WriteRows16(make([]uint16, 60), 60, 1),
		"early close":   e.Close(),
	}
	if err := e.WriteRows(samples, 60, 1); err != nil {
		t.Fatal(err)
	}
	calls["late marker"] = e.WriteMarker(0xFE, nil)
	d := NewDecoder(encodeSmall(t, func(*EncodeOptions) {}))
	_, calls["rows before start"] = d.ReadRows(samples, 60, 1)
	for name, err := range calls {
		if !isUsage(err) {
			t.Errorf("%s: error %v", name, err)
		}
	}
}

// failingWriter returns an error for each call.
type failingWriter struct{}

// Write implements io.Writer.
func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// TestWriteError makes sure that the encoder returns the error of the writer.
func TestWriteError(t *testing.T) {
	o, samples := smallPicture()
	e, err := NewEncoder(failingWriter{}, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(e.WriteRows(samples, 60, 12), e.Close()); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("error %v", err)
	}
}

// TestVectorTransforms compares the vector transforms with the plain ones for random blocks.
func TestVectorTransforms(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for i := range 20000 {
		var quant QuantTable
		var coef block
		for k := range quant {
			quant[k] = uint16(1 + rng.IntN(1<<(i%16)))
			if rng.IntN(64) < i%67 {
				coef[k] = int16(rng.IntN(1<<(i%17+1)) - 1<<(i%17))
			}
		}
		r := newSampleRange(8)
		plain := newSlowIDCT[uint8](r, &quant, dctSize)
		var got, want [blockSize]uint8
		plain.transform(&coef, want[:], dctSize)
		withVectorIDCT(plain).transform(&coef, got[:], dctSize)
		if got != want {
			t.Fatalf("different samples for the block %v, table %v", coef, quant)
		}
		src := want
		if i%2 == 0 {
			for k := range src {
				src[k] = uint8(-(rng.IntN(2)))
			}
		}
		var gotCoef, wantCoef block
		forward := newIntFDCT[uint8, int16](r, DCTSlow, &quant)
		forward.transform(&wantCoef, src[:], dctSize)
		withVectorFDCT(forward, &quant).transform(&gotCoef, src[:], dctSize)
		if gotCoef != wantCoef {
			t.Fatalf("different coefficients for the samples %v, table %v", src, quant)
		}
	}
}

// FuzzDecode makes sure that damaged files do not stop the program.
func FuzzDecode(f *testing.F) {
	for i, o := range encodeCases() {
		if i%40 != 0 {
			continue
		}
		if file, err := encodeAll(testSamples(o.Width, o.Height, o.Components, o.Precision), o); err == nil {
			f.Add(file, uint8(8), i%80 == 0)
		}
	}
	f.Fuzz(func(_ *testing.T, file []byte, scale uint8, palette bool) {
		if h, err := NewDecoder(file).ReadHeader(); err != nil || h.Width*h.Height > 1<<18 {
			return
		}
		opts := DecodeOptions{ScaleNum: int(scale%16) + 1, ScaleDenom: 8, MaxScans: 20}
		if palette {
			opts.Palette = &PaletteOptions{Colors: 60}
		}
		_, _ = decodeAll(file, opts)
	})
}
