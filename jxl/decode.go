package jxl

import (
	"encoding/binary"
	"io"
	"math"

	"github.com/avsuite-go/imagelibs/jxl/internal/brotli"
	"github.com/avsuite-go/imagelibs/jxl/internal/jxl"
)

// Info describes a JPEG XL file.
type Info struct {
	// Width and Height are the dimensions in pixels, after the rotation that Orientation tells.
	Width, Height int
	// BitsPerSample is the number of bits of a color sample in the original image.
	BitsPerSample int
	// ExponentBits is the number of exponent bits if the original samples are floating point numbers, or 0.
	ExponentBits int
	// Gray tells that the image has no color.
	Gray bool
	// Alpha tells that the image has an alpha channel.
	Alpha bool
	// Premultiplied tells that the color samples are already multiplied by alpha.
	Premultiplied bool
	// Lossless tells that the colors are stored in the original color space. This is so for lossless files and for
	// JPEG files in a JPEG XL container, but also for some other files.
	Lossless bool
	// JPEG tells that RestoreJPEG can get the original JPEG file.
	JPEG bool
	// Orientation is the orientation in the file, from 1 to 8 as in Exif. The decoder applies it unless
	// DecodeOptions.KeepOrientation is set.
	Orientation int
	// Color is the color space of the samples that Frame.Read gives.
	Color ColorSpace
	// IntensityTarget is the luminance of the brightest pixel in candela per square meter. It is 255 if the file has no
	// information about it.
	IntensityTarget float32
	// Animation is the time base, or nil for a picture.
	Animation *Animation
	// ExtraChannels describes all channels other than the color channels, with the alpha channel.
	ExtraChannels []ExtraChannel
	// Exif is the Exif data in TIFF format, or nil. Its orientation is not applicable: use the field Orientation.
	Exif []byte
	// XMP is the XMP data, or nil.
	XMP []byte
}

// ChannelType tells what an extra channel contains.
type ChannelType uint8

// The numbers are those of the file format.
const (
	AlphaChannel         ChannelType = jxl.ECAlpha
	DepthChannel         ChannelType = jxl.ECDepth
	SpotColorChannel     ChannelType = jxl.ECSpotColour
	SelectionMaskChannel ChannelType = jxl.ECSelectionMask
	BlackChannel         ChannelType = jxl.ECBlack
	CFAChannel           ChannelType = jxl.ECCFA
	ThermalChannel       ChannelType = jxl.ECThermal
	UnknownChannel       ChannelType = jxl.ECNonOptional
	OptionalChannel      ChannelType = jxl.ECOptional
)

// ExtraChannel describes a channel that is not a color channel.
type ExtraChannel struct {
	Type ChannelType
	Name string
	// BitsPerSample and ExponentBits are the same as in Info.
	BitsPerSample, ExponentBits int
}

// DecodeOptions controls a decoder.
type DecodeOptions struct {
	// SRGB converts the colors to sRGB. Without it, the samples are in the color space of the original image.
	SRGB bool
	// Linear changes the effect of SRGB for lossy images without PQ or HLG: the samples are then linear. libjxl gives
	// such samples for a lossy image with an ICC profile.
	Linear bool
	// KeepOrientation gives the samples as they are in the file, without a rotation.
	KeepOrientation bool
	// MaxPixels is the largest area of an image to decode. With 0, the limit is 2^28 pixels.
	MaxPixels uint64
}

// ReadInfo describes a JPEG XL file without decoding its pixels.
//
// Parameters:
//   - data: the file, or at least its start with all headers and metadata.
func ReadInfo(data []byte) (*Info, error) {
	decoder, err := NewDecoder(data, DecodeOptions{})
	if err != nil {
		return nil, err
	}
	return decoder.Info(), nil
}

// Decoder gives the frames of a JPEG XL file.
type Decoder struct {
	decoder     *jxl.Decoder
	info        *Info
	orientation int
}

// NewDecoder reads the headers of a JPEG XL file.
//
// Parameters:
//   - data: the complete file. The decoder uses it until the last call of Next, and does not change it.
//   - options: the zero value is applicable to most images.
func NewDecoder(data []byte, options DecodeOptions) (d *Decoder, err error) {
	defer recoverInvalid(&err)
	limit := options.MaxPixels
	if limit == 0 {
		limit = jxl.DefaultMaxPixels
	}
	decoder, err := jxl.NewDecoderLimit(data, limit)
	if err != nil {
		return nil, err
	}
	decoder.ForceSRGB, decoder.Linear = options.SRGB, options.Linear
	d = &Decoder{decoder: decoder, orientation: int(decoder.Header.Orientation)}
	if options.KeepOrientation {
		d.orientation = 1
	}
	d.info, err = d.readInfo()
	return d, err
}

// Info returns the description of the file. Do not change it.
func (d *Decoder) Info() *Info { return d.info }

// readInfo collects the information of the headers and of the metadata boxes.
func (d *Decoder) readInfo() (*Info, error) {
	h := d.decoder.Header
	info := &Info{
		Width: int(h.Size.Width), Height: int(h.Size.Height),
		BitsPerSample: int(h.BitDepth.BitsPerSample), ExponentBits: int(h.BitDepth.ExpBits),
		Gray: h.IsGrey(), Lossless: !h.XYBEncoded, Orientation: int(h.Orientation),
		Color: d.colorSpace(), IntensityTarget: h.ToneMapping.IntensityTarget,
	}
	if d.orientation > 4 {
		info.Width, info.Height = info.Height, info.Width
	}
	if a := h.AlphaChannel(); a >= 0 {
		info.Alpha, info.Premultiplied = true, h.ExtraChannels[a].AlphaAssociated
	}
	if h.HaveAnimation {
		info.Animation = &Animation{h.Animation.TpsNumerator, h.Animation.TpsDenominator, h.Animation.NumLoops}
	}
	for _, c := range h.ExtraChannels {
		info.ExtraChannels = append(info.ExtraChannels, ExtraChannel{
			ChannelType(c.Type), c.Name, int(c.BitDepth.BitsPerSample), int(c.BitDepth.ExpBits),
		})
	}
	boxes, err := readMetadata(d.decoder.Container.Boxes)
	if err != nil {
		return nil, err
	}
	info.Exif, info.XMP, info.JPEG = boxes.exif, boxes.xmp, boxes.jpeg != nil
	return info, nil
}

// colorSpace returns the color space of the decoded samples.
func (d *Decoder) colorSpace() ColorSpace {
	space := ColorSpace{ICC: d.decoder.OutputICC()}
	if primaries, transfer, ok := d.decoder.Header.Colour.CICP(); ok && space.ICC != nil {
		space.Primaries, space.Transfer = primaries, transfer
	}
	return space
}

// Encoding describes the color space of the decoded samples, or returns nil if only an ICC profile describes it.
func (d *Decoder) Encoding() *Encoding {
	c := d.decoder.OutputColour()
	if c == nil {
		return nil
	}
	primaries := c.PrimariesXY()
	e := &Encoding{
		White: c.WhiteXY(), Red: primaries[0], Green: primaries[1], Blue: primaries[2], Intent: Intent(c.RenderingIntent),
	}
	if c.TransferFunction == jxl.TFGamma {
		e.Gamma = c.Gamma
	} else {
		// JPEG XL uses the code points of H.273.
		e.Transfer = uint8(c.TransferFunction)
	}
	return e
}

// Profile returns an ICC profile for the decoded samples, or nil if there is none. If the file does not contain one, the
// result is identical to the profile that libjxl makes. Info.Color.ICC is similar, but is nil for sRGB.
func (d *Decoder) Profile() []byte {
	if c := d.decoder.OutputColour(); c != nil {
		return jxl.SynthesizeICC(c)
	}
	return d.info.Color.ICC
}

// metadata holds the contents of the boxes that are not the image.
type metadata struct {
	exif, xmp, jpeg []byte
}

// The largest sizes of the boxes after decompression. A small file can thus not use all memory.
const (
	maxMetadata   = 1 << 24
	maxJPEGHeader = 1 << 28
)

// readMetadata decompresses the metadata boxes of a file.
//
// Parameters:
//   - boxes: all boxes other than the image.
func readMetadata(boxes []jxl.Box) (metadata, error) {
	var m metadata
	for _, box := range boxes {
		kind, payload := box.Type, box.Data
		// A box of the type brob contains the type and the compressed contents of a different box.
		if kind == "brob" && len(payload) >= 4 {
			kind, payload = string(payload[:4]), payload[4:]
			if kind != "Exif" && kind != "xml " {
				continue
			}
			var err error
			if payload, err = brotli.Decode(payload, maxMetadata); err != nil {
				return m, err
			}
		}
		switch kind {
		case "Exif":
			// The first four bytes are the position of the TIFF header after them.
			if len(payload) < 4 {
				continue
			}
			if offset := uint64(binary.BigEndian.Uint32(payload)); 4+offset <= uint64(len(payload)) {
				m.exif = payload[4+offset:]
			}
		case "xml ":
			m.xmp = payload
		case "jbrd":
			m.jpeg = payload
		}
	}
	return m, nil
}

// Frame is one decoded frame. It covers the full image: the decoder has already combined it with the frames before it.
type Frame struct {
	// Name is the name of the frame. Most frames have none.
	Name string
	// Duration is the time to show the frame, in ticks of Info.Animation. It is 0 for a picture.
	Duration uint32

	frame *jxl.Frame
	info  *Info
	alpha *jxl.Plane
}

// Next decodes the next frame.
//
// It returns the error io.EOF after the last frame.
func (d *Decoder) Next() (frame *Frame, err error) {
	defer recoverInvalid(&err)
	if d.decoder.Done() {
		return nil, io.EOF
	}
	decoded, err := d.decoder.NextFrame()
	if err != nil {
		return nil, err
	}
	if decoded == nil {
		return nil, io.EOF
	}
	if d.orientation > 1 {
		decoded.Orient(d.orientation)
	}
	frame = &Frame{Name: decoded.Name, Duration: decoded.Duration, frame: decoded, info: d.info}
	if a := d.decoder.Header.AlphaChannel(); a >= 0 {
		frame.alpha = decoded.EC[a]
	}
	return frame, nil
}

// Read copies the frame to a byte slice.
//
// A gray image can fill a color format. A format without alpha ignores the alpha channel, and a format with alpha gets
// opaque pixels if the image has no alpha channel. Integer formats clip values below 0 and above 1.
//
// Parameters:
//   - dst: the pixels. The bytes between two rows do not change.
//   - stride: the number of bytes from the start of one row to the start of the next.
//   - format: the format of the pixels.
func (f *Frame) Read(dst []byte, stride int, format PixelFormat) error {
	width, height := f.info.Width, f.info.Height
	if err := format.check(len(dst), stride, width, height); err != nil {
		return err
	}
	if format.gray() && !f.info.Gray {
		return optionError("a color image does not fit a gray format")
	}
	write := sampleWriters[format.Type]
	size, pixel := format.Type.Size(), format.PixelSize()
	jxl.ParallelRows(height, func(first, end int) {
		scratch := make([]float32, 3*width)
		for y := first; y < end; y++ {
			row := dst[y*stride:][:width*pixel]
			var alpha []float32
			if format.alpha() && f.alpha != nil {
				alpha = f.alpha.Row(y)
			}
			if format.Type == Uint8 && !format.gray() {
				// This path is faster, because it uses one table for the transfer function and the conversion.
				f.frame.RGB8Row(y, scratch, alpha, row, pixel)
				continue
			}
			var colors [3][]float32
			colors[0], colors[1], colors[2] = f.frame.RGBRow(y, scratch)
			count := 3
			if format.gray() {
				count = 1
			}
			for c, samples := range colors[:count] {
				write(row[c*size:], pixel, samples[:width])
			}
			if format.alpha() {
				if alpha == nil {
					alpha = scratch[:width]
					for x := range alpha {
						alpha[x] = 1
					}
				}
				write(row[count*size:], pixel, alpha)
			}
		}
	})
	return nil
}

// ReadExtraChannel copies one extra channel as floating point numbers with a nominal range from 0 to 1.
//
// Parameters:
//   - dst: the samples, with no space between the rows.
//   - index: the index in Info.ExtraChannels.
func (f *Frame) ReadExtraChannel(dst []float32, index int) error {
	if index < 0 || index >= len(f.frame.EC) {
		return optionError("there is no extra channel %d", index)
	}
	samples := f.frame.EC[index].Pix
	if len(dst) < len(samples) {
		return optionError("%d elements are too few for %d samples", len(dst), len(samples))
	}
	copy(dst, samples)
	return nil
}

// sampleWriters contains one function for each SampleType. The function converts the samples of one channel in one row.
//
// Parameters of the functions:
//   - dst: the row, from the first sample of the channel.
//   - step: the number of bytes from one sample of the channel to the next.
//   - samples: the values, one for each pixel.
var sampleWriters = [...]func(dst []byte, step int, samples []float32){
	Uint8: func(dst []byte, step int, samples []float32) {
		for x, v := range samples {
			dst[x*step] = uint8(quantize(v, 255))
		}
	},
	Uint16: func(dst []byte, step int, samples []float32) {
		for x, v := range samples {
			binary.LittleEndian.PutUint16(dst[x*step:], uint16(quantize(v, 65535)))
		}
	},
	Float16: func(dst []byte, step int, samples []float32) {
		for x, v := range samples {
			binary.LittleEndian.PutUint16(dst[x*step:], jxl.FloatToHalf(v))
		}
	},
	Float32: func(dst []byte, step int, samples []float32) {
		for x, v := range samples {
			binary.LittleEndian.PutUint32(dst[x*step:], math.Float32bits(v))
		}
	},
}

// quantize converts a sample to the nearest integer from 0 to last. NaN becomes 0. Between two integers, the result is the even
// one, as in libjxl. This occurs for samples with 9 to 15 bits.
func quantize(v, last float32) uint32 {
	switch {
	case !(v > 0):
		return 0
	case v >= 1:
		return uint32(last)
	}
	return uint32(math.RoundToEven(float64(v * last)))
}
