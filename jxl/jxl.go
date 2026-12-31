// Package jxl decodes and encodes JPEG XL images. It is written in Go and needs no C library.
//
// ReadInfo describes a file. NewDecoder gives the frames of a picture or an animation one after the other, and
// Frame.Read copies the samples to a byte slice of the caller. NewEncoder writes frames, and Encode writes one picture.
//
//	decoder, err := jxl.NewDecoder(data, jxl.DecodeOptions{})
//	...
//	frame, err := decoder.Next()
//	...
//	stride := 4 * decoder.Info().Width
//	pixels := make([]byte, stride*decoder.Info().Height)
//	err = frame.Read(pixels, stride, jxl.PixelFormat{Channels: 4, Type: jxl.Uint8})
package jxl

import (
	"errors"
	"fmt"

	"github.com/avsuite-go/imagelibs/jxl/internal/jxl"
	"github.com/avsuite-go/imagelibs/jxl/internal/par"
)

var (
	// ErrFormat tells that the data is not a JPEG XL file.
	ErrFormat = jxl.ErrNotJXL
	// ErrInvalid tells that a JPEG XL file is damaged.
	ErrInvalid = jxl.ErrInvalid
	// ErrUnsupported tells that a file is correct, but larger than the limit or with a function that is not available.
	ErrUnsupported = jxl.ErrUnsupported
	// ErrOption tells that an argument is not correct.
	ErrOption = errors.New("jxl: incorrect option")
)

// optionError returns an ErrOption with an explanation.
func optionError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrOption, fmt.Sprintf(format, args...))
}

// recoverInvalid changes a panic, which damaged data can cause, to an ErrInvalid. Call it with defer.
//
// Parameters:
//   - err: the result of the function that has the defer statement.
func recoverInvalid(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("%w: %v", ErrInvalid, r)
	}
}

// SampleType is the type of a sample in a byte slice. Samples with more than one byte are little-endian.
type SampleType uint8

const (
	// Uint8 has values from 0 to 255.
	Uint8 SampleType = iota
	// Uint16 has values from 0 to 65535.
	Uint16
	// Float16 is IEEE half precision. The nominal range is from 0 to 1.
	Float16
	// Float32 is IEEE single precision. The nominal range is from 0 to 1.
	Float32
)

// Size returns the number of bytes of one sample.
func (t SampleType) Size() int {
	switch t {
	case Uint8:
		return 1
	case Uint16, Float16:
		return 2
	}
	return 4
}

// PixelFormat describes pixels in a byte slice. The samples of a pixel are adjacent.
type PixelFormat struct {
	// Channels is 1 for gray, 2 for gray and alpha, 3 for RGB, and 4 for RGB and alpha.
	Channels int
	// Type is the type of all samples.
	Type SampleType
}

// PixelSize returns the number of bytes of one pixel.
func (f PixelFormat) PixelSize() int { return f.Channels * f.Type.Size() }

// gray tells if the format has no color.
func (f PixelFormat) gray() bool { return f.Channels <= 2 }

// alpha tells if the format has an alpha channel.
func (f PixelFormat) alpha() bool { return f.Channels&1 == 0 }

// check makes sure that a byte slice can hold an image of this format.
//
// Parameters:
//   - size: the length of the slice.
//   - stride: the number of bytes from one row to the next.
//   - width, height: the dimensions of the image.
func (f PixelFormat) check(size, stride, width, height int) error {
	if f.Channels < 1 || f.Channels > 4 || f.Type > Float32 {
		return optionError("pixel format %+v", f)
	}
	row := width * f.PixelSize()
	if stride < row {
		return optionError("a stride of %d bytes is too small for a row of %d bytes", stride, row)
	}
	// This division prevents an overflow of the product.
	if size < row || (size-row)/stride < height-1 {
		return optionError("%d bytes are too few for %d rows of %d bytes", size, height, stride)
	}
	return nil
}

// ColorSpace describes the colors of samples. The zero value is sRGB.
type ColorSpace struct {
	// ICC is a profile that describes the color space. It has priority over the other fields.
	ICC []byte
	// Short makes the encoder write numbers instead of the profile if they can describe almost the same color space, as
	// libjxl does. The file is then smaller, and decoders can give the numbers.
	Short bool
	// Encoding describes the color space with numbers. It has priority over the code points. A decoder does not set it.
	Encoding *Encoding
	// Primaries is the code point for the color primaries in ITU-T H.273: 1 (sRGB and BT.709), 9 (BT.2020),
	// 11 (DCI-P3) or 12 (Display P3).
	Primaries uint8
	// Transfer is the code point for the transfer characteristics in ITU-T H.273: 1 (BT.709), 4 (gamma 2.2),
	// 5 (gamma 2.8), 8 (linear), 13 (sRGB), 16 (PQ), 17 (DCI) or 18 (HLG).
	Transfer uint8
}

// Encoding describes a color space with numbers.
type Encoding struct {
	// White is the chromaticity of the white point.
	White [2]float64
	// Red, Green and Blue are the chromaticities of the primaries. They have no function for gray images.
	Red, Green, Blue [2]float64
	// Transfer is the code point for the transfer characteristics, as in ColorSpace. It is 0 if Gamma is not 0, and
	// 2 if the transfer characteristics are not known.
	Transfer uint8
	// Gamma is the exponent that changes linear light to samples, for example 0.45455. It is 0 for other functions.
	Gamma float64
	// Intent is the rendering intent.
	Intent Intent
}

// Intent is a rendering intent. The numbers are those of ICC profiles.
type Intent uint8

const (
	Perceptual Intent = iota
	Relative
	Saturation
	Absolute
)

// Animation describes the time base of an animation.
type Animation struct {
	// TicksNumerator and TicksDenominator are the number of ticks per second. The unit of durations is one tick.
	TicksNumerator, TicksDenominator uint32
	// Loops is the number of times to show the animation, or 0 for no limit.
	Loops uint32
}

// SetMaxThreads sets the maximum number of goroutines that calculate at the same time, for all decoders and encoders of
// the program. The results do not depend on it.
//
// Parameters:
//   - n: the maximum. With 0, the maximum is GOMAXPROCS.
//
// It returns the previous maximum.
func SetMaxThreads(n int) int { return par.SetLimit(n) }
