package webp

import (
	"fmt"

	"github.com/avsuite-go/imagelibs/webp/internal/lossless"
)

// maxDimension is the maximum width and height of a compressed picture.
const maxDimension = 16383

// EncodeOptions controls the compression. NewEncodeOptions gives the usual values. The fields have the same meaning as
// in the structure WebPConfig of libwebp.
type EncodeOptions struct {
	Lossless bool // Keep the pixels exact. This version of the package accepts only true.
	// Quality is from 0 to 100. For a lossless picture, it is the effort: 0 is the fastest and 100 gives the smallest
	// file.
	Quality float32
	Method  int // The effort, from 0 for the fastest method to 6 for the smallest file.
	// NearLossless permits changes of a lossless picture that are difficult to see. The value 100 permits no change,
	// and 0 permits the largest changes.
	NearLossless int
	Exact        bool // Keep the colors of fully transparent pixels. If not, these pixels become black.
	Threads      bool // Use more than one goroutine. The file is the same.
}

// NewEncodeOptions returns the default options of libwebp.
func NewEncodeOptions() *EncodeOptions {
	return &EncodeOptions{Quality: 75, Method: 4, NearLossless: 100}
}

// SetLosslessLevel selects lossless compression, and sets Quality and Method to a good combination.
//
// Parameters:
//   - level: from 0 for the fastest compression to 9 for the smallest file.
func (o *EncodeOptions) SetLosslessLevel(level int) error {
	levels := [...]struct {
		method  int
		quality float32
	}{{0, 0}, {1, 20}, {2, 25}, {3, 30}, {3, 50}, {4, 50}, {4, 75}, {4, 90}, {5, 90}, {6, 100}}
	if level < 0 || level >= len(levels) {
		return fmt.Errorf("%w: the level %d is not from 0 to 9", ErrInvalidArgument, level)
	}
	o.Lossless, o.Method, o.Quality = true, levels[level].method, levels[level].quality
	return nil
}

// validate finds values that are out of their range.
func (o *EncodeOptions) validate() error {
	switch {
	case !(o.Quality >= 0 && o.Quality <= 100): // This condition also finds NaN.
		return fmt.Errorf("%w: the quality %v is not from 0 to 100", ErrInvalidArgument, o.Quality)
	case o.Method < 0 || o.Method > 6:
		return fmt.Errorf("%w: the method %d is not from 0 to 6", ErrInvalidArgument, o.Method)
	case o.NearLossless < 0 || o.NearLossless > 100:
		return fmt.Errorf("%w: the value %d for NearLossless is not from 0 to 100", ErrInvalidArgument, o.NearLossless)
	case !o.Lossless:
		return fmt.Errorf("%w: this version cannot make lossy pictures", ErrInvalidArgument)
	}
	return nil
}

// EncodeRGBA compresses a picture and returns the file. Each pixel has the bytes R, G, B and A. The color values must not
// depend on the alpha value.
//
// Parameters:
//   - pixels: the pixels.
//   - width, height: the size, from 1 to 16383.
//   - stride: the number of bytes from one row to the next, at least 4 for each pixel.
//   - o: the options.
func EncodeRGBA(pixels []byte, width, height, stride int, o *EncodeOptions) ([]byte, error) {
	if err := o.validate(); err != nil {
		return nil, err
	}
	picture, err := newPicture(pixels, width, height, stride)
	if err != nil {
		return nil, err
	}
	if !o.Exact {
		for i, color := range picture.Pix {
			if color>>24 == 0 {
				picture.Pix[i] = 0
			}
		}
	}
	image := lossless.Encode(picture, lossless.Options{
		Quality: o.Quality, Method: o.Method, NearLossless: o.NearLossless, Exact: o.Exact, Threads: o.Threads,
	})
	return finishFile(appendChunk(startFile(), tagVP8L, image))
}

// newPicture converts the bytes of a picture to the format of the encoder.
//
// Parameters:
//   - pixels, width, height, stride: see EncodeRGBA.
func newPicture(pixels []byte, width, height, stride int) (*lossless.Picture, error) {
	if width < 1 || width > maxDimension || height < 1 || height > maxDimension {
		return nil, fmt.Errorf("%w: the size %dx%d is not from 1 to %d", ErrInvalidArgument, width, height, maxDimension)
	}
	if stride < 4*width || len(pixels) < stride*(height-1)+4*width {
		return nil, fmt.Errorf("%w: there are not enough bytes for %dx%d pixels", ErrInvalidArgument, width, height)
	}
	p := &lossless.Picture{Width: width, Height: height, Pix: make([]uint32, width*height)}
	for y := range height {
		src := pixels[y*stride:][:4*width]
		for x := range p.Pix[y*width:][:width] {
			b := src[4*x:][:4]
			p.Pix[y*width+x] = uint32(b[3])<<24 | uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
		}
	}
	return p, nil
}
