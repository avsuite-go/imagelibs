package enc

import (
	"math"

	"github.com/avsuite-go/imagelibs/jxl/internal/jxl"
)

// linearizer converts the samples of one channel to linear light.
type linearizer interface {
	// row converts the samples of one row and repeats the last sample to fill dst.
	//
	// Parameters:
	//   - dst: the linear values, at least as many as in src.
	//   - src: the samples as they are in Image.Chans.
	row(dst []float32, src []int32)
}

// newLinearizers returns the converters for the color channels of an image.
//
// Parameters:
//   - im: the image. Its samples are integers or the bits of floating point numbers.
//   - model: the color space of the samples, or nil for sRGB.
func newLinearizers(im *Image, model *jxl.ColourModel) [3]linearizer {
	curves := [3]func(float64) float64{srgbToLinear, srgbToLinear, srgbToLinear}
	if model != nil {
		curves = model.Curves
	}
	// All channels use the same curve if there is no model, and a gray image has only one channel.
	count := 3
	if model == nil || im.Grey {
		count = 1
	}
	var result [3]linearizer
	for c := range count {
		if im.Float {
			result[c] = newFloatLinearizer(curves[c], im.BitDepth == 16)
		} else {
			result[c] = newIntegerLinearizer(curves[c], im.BitDepth)
		}
	}
	for c := count; c < 3; c++ {
		result[c] = result[0]
	}
	return result
}

// srgbToLinear is the sRGB transfer function for encoded values that are not negative.
func srgbToLinear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// fillTable returns the values of f for 0, 1/last, 2/last and so on, to 1.
func fillTable(f func(float64) float64, last int) []float32 {
	const chunk = 4096
	table := make([]float32, last+1)
	parallel(last/chunk+1, func(i int) {
		for v := i * chunk; v < min((i+1)*chunk, last+1); v++ {
			table[v] = float32(f(float64(v) / float64(last)))
		}
	})
	return table
}

// repeatLast sets all elements of row from index n to the element before them.
func repeatLast(row []float32, n int) {
	for x := n; x < len(row); x++ {
		row[x] = row[n-1]
	}
}

// integerLinearizer has one table entry for each possible sample.
type integerLinearizer struct {
	table []float32
	mask  int32
}

func newIntegerLinearizer(curve func(float64) float64, bits int) *integerLinearizer {
	last := 1<<bits - 1
	return &integerLinearizer{fillTable(curve, last), int32(last)}
}

func (l *integerLinearizer) row(dst []float32, src []int32) {
	table := l.table
	for x, v := range src {
		dst[x] = table[v&l.mask]
	}
	repeatLast(dst, len(src))
}

// floatLinearizer interpolates in a table for samples from 0 to 1, and calculates the curve for the others.
type floatLinearizer struct {
	curve func(float64) float64
	table []float32
	half  bool
}

// floatTableSize is the number of intervals in the table of a floatLinearizer. The error of the interpolation is less
// than the precision of the encoder for all curves that JPEG XL knows.
const floatTableSize = 1 << 16

func newFloatLinearizer(curve func(float64) float64, half bool) *floatLinearizer {
	return &floatLinearizer{curve, fillTable(curve, floatTableSize), half}
}

func (l *floatLinearizer) row(dst []float32, src []int32) {
	for x, bits := range src {
		v := math.Float32frombits(uint32(bits))
		if l.half {
			v = jxl.HalfToFloat(uint16(bits))
		}
		dst[x] = l.at(v)
	}
	repeatLast(dst, len(src))
}

// at returns the linear value of one sample. Negative values, which occur for colors outside the gamut, use the curve
// of the positive value. NaN becomes 0.
func (l *floatLinearizer) at(v float32) float32 {
	switch {
	case v >= 0 && v < 1:
		p := v * floatTableSize
		i := int(p)
		a := l.table[i]
		return a + (l.table[i+1]-a)*(p-float32(i))
	case v >= 1:
		return float32(l.curve(float64(min(v, math.MaxFloat32))))
	case v < 0:
		return -l.at(-v)
	}
	return 0
}
