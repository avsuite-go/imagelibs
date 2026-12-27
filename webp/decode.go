package webp

import (
	"fmt"
	"image"

	"github.com/kolesa-team/go-webp/v2/decoder"
)

// DecodeOptions changes how the decoder makes the pixels. The zero value gives the complete picture.
type DecodeOptions struct {
	// Crop is the part of the picture to decode. An empty rectangle is the complete picture. The decoder moves an odd
	// X or Y of a lossy picture to the even number before it.
	Crop image.Rectangle
	// ScaledWidth and ScaledHeight are the size of the result. The decoder does not change the size if one is 0.
	ScaledWidth, ScaledHeight int
	NoFilter                  bool // Do not remove the edges between blocks. This is faster, but has less quality.
	NoFancyUpsampling         bool // Repeat the color samples and do not interpolate them.
	Flip                      bool // Start with the bottom row.
	Threads                   bool // Use more than one goroutine.
	Dithering                 int  // The strength of the dithering of the colors, from 0 to 100.
	AlphaDithering            int  // The strength of the dithering of the alpha values, from 0 to 100.
}

// Planes is a picture with separate planes for brightness, colors and alpha. The planes U and V have half the width and
// half the height, rounded up.
type Planes struct {
	Width, Height              int
	Y, U, V                    []byte
	A                          []byte // The alpha values, or nil for a picture without them.
	YStride, UVStride, AStride int    // The number of bytes from one row to the next.
}

// size returns the size of the decoded picture.
//
// Parameters:
//   - f: the features of the file.
func (o *DecodeOptions) size(f Features) (width, height int) {
	switch {
	case o == nil:
		return f.Width, f.Height
	case o.ScaledWidth > 0 && o.ScaledHeight > 0:
		return o.ScaledWidth, o.ScaledHeight
	case !o.Crop.Empty():
		return o.Crop.Dx(), o.Crop.Dy()
	}
	return f.Width, f.Height
}

// open makes a decoder with these options.
//
// Parameters:
//   - data: the file, or a compressed image.
func (o *DecodeOptions) open(data []byte) (*decoder.Decoder, error) {
	options := &decoder.Options{}
	if o != nil {
		options = &decoder.Options{
			BypassFiltering: o.NoFilter, NoFancyUpsampling: o.NoFancyUpsampling, UseThreads: o.Threads, Flip: o.Flip,
			DitheringStrength: o.Dithering, AlphaDitheringStrength: o.AlphaDithering,
			Scale: image.Rect(0, 0, max(o.ScaledWidth, 0), max(o.ScaledHeight, 0)),
		}
		if !o.Crop.Empty() {
			// The decoder expects the size of the area in Max.
			options.Crop = image.Rectangle{Min: o.Crop.Min, Max: o.Crop.Size()}
		}
	}
	d, err := decoder.NewDecoderBytes(data, options)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidData, err)
	}
	return d, nil
}

// DecodedSize returns the size of the picture that DecodeRGBA makes.
//
// Parameters:
//   - data: the file.
//   - o: the options, or nil.
func DecodedSize(data []byte, o *DecodeOptions) (width, height int, err error) {
	f, err := GetFeatures(data)
	if err != nil {
		return 0, 0, err
	}
	width, height = o.size(f)
	return width, height, nil
}

// DecodeRGBA decodes a picture. Each pixel has the bytes R, G, B and A. The color values do not depend on the alpha
// value. Use AnimationDecoder for an animation.
//
// Parameters:
//   - data: the file, or a compressed image.
//   - dst: receives the pixels. DecodedSize gives the necessary size.
//   - stride: the number of bytes from one row to the next, at least 4 for each pixel.
//   - o: the options, or nil.
func DecodeRGBA(data, dst []byte, stride int, o *DecodeOptions) error {
	return decodeRGBA(data, dst, stride, o, &image.NRGBA{})
}

// decodeRGBA is DecodeRGBA with a buffer that more than one call can use.
//
// Parameters:
//   - data, dst, stride, o: see DecodeRGBA.
//   - buffer: the memory for a picture whose rows are not contiguous in dst.
func decodeRGBA(data, dst []byte, stride int, o *DecodeOptions, buffer *image.NRGBA) error {
	width, height, err := DecodedSize(data, o)
	if err != nil {
		return err
	}
	rowSize := 4 * width
	if stride < rowSize || len(dst) < stride*(height-1)+rowSize {
		return fmt.Errorf("%w: the destination is too small for %dx%d pixels", ErrInvalidArgument, width, height)
	}
	isContiguous := stride == rowSize
	if isContiguous {
		// The decoder writes to this memory, because the capacity is sufficient.
		buffer = &image.NRGBA{Pix: dst[: 0 : stride*height]}
	}
	d, err := o.open(data)
	if err != nil {
		return err
	}
	if _, err := d.DecodeInto(buffer); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidData, err)
	}
	if !isContiguous {
		for y := range height {
			copy(dst[y*stride:][:rowSize], buffer.Pix[y*buffer.Stride:])
		}
	}
	return nil
}

// DecodeYUV decodes a lossy picture to its planes, without a conversion of the colors. The samples have the range of
// BT.601 for video. A lossless picture has no such planes, and gives an error.
//
// Parameters:
//   - data: the file, or a compressed image.
//   - o: the options, or nil. The size must not change.
func DecodeYUV(data []byte, o *DecodeOptions) (*Planes, error) {
	f, err := GetFeatures(data)
	if err != nil {
		return nil, err
	}
	d, err := o.open(data)
	if err != nil {
		return nil, err
	}
	if !f.HasAlpha {
		picture, err := d.DecodeYCbCr()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidData, err)
		}
		return newPlanes(picture), nil
	}
	picture, err := d.DecodeNYCbCrA()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidData, err)
	}
	planes := newPlanes(&picture.YCbCr)
	planes.A, planes.AStride = picture.A, picture.AStride
	return planes, nil
}

// newPlanes changes a picture of the package image to Planes. It does not copy the samples.
//
// Parameters:
//   - picture: the picture.
func newPlanes(picture *image.YCbCr) *Planes {
	return &Planes{
		Width: picture.Rect.Dx(), Height: picture.Rect.Dy(), Y: picture.Y, U: picture.Cb, V: picture.Cr,
		YStride: picture.YStride, UVStride: picture.CStride,
	}
}
