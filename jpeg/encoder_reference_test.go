package jpeg

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

// referenceArgs changes encode options to arguments of the C program.
//
// Parameters: o are the options.
func referenceArgs(o EncodeOptions) string {
	flag := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	args := fmt.Sprintf("encode width=%d height=%d comps=%d bits=%d in=%d dct=%d optimize=%d arith=%d restart=%d rows=%d progressive=%d",
		o.Width, o.Height, o.Components, o.Precision, o.InputColor, o.DCT, flag(o.Optimize || o.Precision > 8),
		flag(o.Arithmetic), o.RestartInterval, o.RestartRows, flag(o.Progressive))
	if o.ColorSpace != ColorUnknown {
		args += fmt.Sprintf(" jpeg=%d", o.ColorSpace)
	}
	if o.Quality != 0 {
		args += fmt.Sprintf(" quality=%d baseline=%d", o.Quality, flag(!o.WideQuantTables))
	}
	if len(o.Sampling) > 0 {
		args += " samp="
		for _, s := range o.Sampling {
			args += fmt.Sprintf("%d%d,", s[0], s[1])
		}
		args = strings.ReplaceAll(args, ",", "")
	}
	if len(o.TableNumbers) > 0 {
		args += " tables="
		for _, n := range o.TableNumbers {
			args += fmt.Sprint(n)
		}
	}
	if l := o.Lossless; l != nil {
		args += fmt.Sprintf(" predictor=%d point=%d", l.Predictor, l.PointTransform)
	}
	return args
}

// encodeAll encodes a complete picture.
//
// Parameters: samples holds 16-bit little-endian samples; o are the options.
func encodeAll(samples []byte, o EncodeOptions) ([]byte, error) {
	var file bytes.Buffer
	e, err := NewEncoder(&file, o)
	if err != nil {
		return nil, err
	}
	row := o.Width * o.Components
	wide := make([]uint16, len(samples)/2)
	narrow := make([]byte, len(wide))
	for i := range wide {
		wide[i] = binary.LittleEndian.Uint16(samples[2*i:])
		narrow[i] = byte(wide[i])
	}
	if o.Precision > 8 {
		err = e.WriteRows16(wide, row, o.Height)
	} else {
		err = e.WriteRows(narrow, row, o.Height)
	}
	if err != nil {
		return nil, err
	}
	err = e.Close()
	return file.Bytes(), err
}

// encodeCases returns the options for the comparison with the C library.
func encodeCases() []EncodeOptions {
	var cases []EncodeOptions
	colors := []struct{ in, out ColorSpace }{
		{ColorGray, 0}, {ColorRGB, 0}, {ColorYCbCr, 0}, {ColorCMYK, 0}, {ColorYCCK, 0},
		{ColorRGB, ColorRGB}, {ColorRGB, ColorGray}, {ColorYCbCr, ColorGray}, {ColorCMYK, ColorYCCK},
	}
	base := func(in ColorSpace, width, height int) EncodeOptions {
		return EncodeOptions{Width: width, Height: height, InputColor: in, Components: in.components(), Precision: 8}
	}
	modes := []func(o *EncodeOptions){
		func(o *EncodeOptions) {},
		func(o *EncodeOptions) { o.Optimize = true },
		func(o *EncodeOptions) { o.Progressive = true },
		func(o *EncodeOptions) { o.Arithmetic = true },
		func(o *EncodeOptions) { o.Arithmetic, o.Progressive = true, true },
		func(o *EncodeOptions) { o.Precision = 12 },
		func(o *EncodeOptions) { o.Precision, o.Progressive, o.Quality = 12, true, 97 },
		func(o *EncodeOptions) { o.Precision, o.Arithmetic = 12, true },
	}
	for _, c := range colors {
		for m, mode := range modes {
			o := base(c.in, 97-m, 53+m)
			o.ColorSpace = c.out
			mode(&o)
			cases = append(cases, o)
			o.RestartInterval = 3
			cases = append(cases, o)
		}
	}
	for q := 1; q <= 100; q += 9 {
		for dct := range DCTFloat + 1 {
			for _, bits := range []int{8, 12} {
				o := base(ColorRGB, 80, 40)
				o.Quality, o.DCT, o.Precision, o.WideQuantTables = q, dct, bits, q%2 == 0
				cases = append(cases, o)
			}
		}
	}
	samplings := [][][2]int{
		{{1, 1}}, {{2, 1}}, {{1, 2}}, {{4, 1}}, {{4, 2}}, {{1, 4}}, {{4, 4}}, {{2, 4}}, {{3, 1}}, {{3, 3}},
		{{2, 2}, {2, 1}, {1, 2}}, {{1, 1}, {2, 2}, {1, 1}}, {{4, 2}, {1, 1}, {2, 1}}, {{3, 2}, {1, 2}, {1, 1}},
	}
	for _, s := range samplings {
		for size := range 4 {
			for _, mode := range modes[:3] {
				o := base(ColorRGB, 33+size*7, 30+size*5)
				o.Sampling, o.RestartRows = s, size
				mode(&o)
				cases = append(cases, o)
			}
		}
	}
	for _, numbers := range [][]int{{0, 0, 0}, {1, 0, 1}, {1}} {
		o := base(ColorRGB, 40, 30)
		o.TableNumbers = numbers
		cases = append(cases, o)
	}
	for i := 1; i < 20; i++ {
		o := base(ColorRGB, i, 20-i)
		cases = append(cases, o)
		o.Progressive = true
		cases = append(cases, o)
	}
	for predictor := 1; predictor <= 7; predictor++ {
		for bits := 2; bits <= 16; bits++ {
			for _, in := range []ColorSpace{ColorGray, ColorRGB, ColorCMYK} {
				o := base(in, 50, 31)
				o.Precision = bits
				o.Lossless = &LosslessOptions{predictor, bits % 3 * (bits / 8)}
				o.RestartRows = bits % 4
				cases = append(cases, o)
			}
		}
	}
	return cases
}

// TestEncodeReference compares the files of the encoder with the files of the C library.
func TestEncodeReference(t *testing.T) {
	referenceProgram(t)
	for _, o := range encodeCases() {
		args := referenceArgs(o)
		t.Run(strings.ReplaceAll(args, " ", ","), func(t *testing.T) {
			t.Parallel()
			samples := testSamples(o.Width, o.Height, o.Components, o.Precision)
			want, wantErr := runReference(t, samples, args)
			got, err := encodeAll(samples, o)
			if err != nil || wantErr != nil {
				if err == nil || wantErr == nil {
					t.Fatalf("error %v, want %v", err, wantErr)
				}
				t.Logf("error %v, C library: %v", err, wantErr)
				return
			}
			for i := range want {
				if i >= len(got) || got[i] != want[i] {
					t.Fatalf("byte %d of %d (want %d) is different", i, len(got), len(want))
				}
			}
			if len(got) != len(want) {
				t.Fatalf("%d bytes, want %d", len(got), len(want))
			}
		})
	}
}
