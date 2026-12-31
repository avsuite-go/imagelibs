package jxl

import (
	"bytes"
	"encoding/binary"
	"image"
	"io"
	"math"

	"github.com/avsuite-go/imagelibs/jxl/internal/enc"
	"github.com/avsuite-go/imagelibs/jxl/internal/exif"
	"github.com/avsuite-go/imagelibs/jxl/internal/jxl"
)

// EncodeOptions describes the images to encode, and controls the compression.
type EncodeOptions struct {
	// Width and Height are the dimensions of all frames.
	Width, Height int
	// Format is the format of the pixels of all frames.
	Format PixelFormat
	// BitsPerSample is the number of bits that Uint8 and Uint16 samples use. The largest value is thus
	// 2^BitsPerSample - 1. With 0, the samples use all bits of their type.
	BitsPerSample int
	// Premultiplied tells that the color samples are already multiplied by alpha.
	Premultiplied bool
	// Color is the color space of the samples. Lossy compression can use a profile only if it consists of a matrix and
	// curves, or of one gray curve.
	Color ColorSpace
	// Distance is the largest difference that the encoder tries to permit. At 1, most persons see no difference.
	// The useful range is from 0.1 to 25, and 0 is lossless. DistanceFromQuality calculates it from a quality.
	Distance float32
	// Effort is from 1 (fastest) to 10 (smallest file), as in libjxl. With 0, the effort is 7.
	Effort int
	// Animation is the time base of an animation, or nil for a picture.
	Animation *Animation
	// Orientation is the orientation of the samples, from 1 to 8 as in Exif. With 0, the encoder uses the orientation in
	// the Exif data, or 1 if there is none.
	Orientation int
	// Exif is the Exif data in TIFF format, or nil.
	Exif []byte
	// XMP is the XMP data, or nil.
	XMP []byte
}

// Image is one image or frame to encode.
type Image struct {
	// Pixels contains the samples in the format of EncodeOptions.
	Pixels []byte
	// Stride is the number of bytes from the start of one row to the start of the next.
	Stride int
	// Duration is the time to show the frame, in ticks of the animation. A decoder does not show a frame with a duration
	// of 0, unless it is the last one.
	Duration uint32
}

// DistanceFromQuality converts a quality to a value for EncodeOptions.Distance. The result is the same as that of
// libjxl.
//
// Parameters:
//   - quality: a value from 0 to 100, with a scale similar to that of JPEG encoders. 100 is lossless.
func DistanceFromQuality(quality float32) float32 {
	switch {
	case quality >= 100:
		return 0
	case quality >= 30:
		return 0.1 + (100-quality)*0.09
	}
	return 53.0/3000*quality*quality - 23.0/20*quality + 25
}

// Encode compresses one picture.
//
// Parameters:
//   - w: the output.
//   - img: the picture.
//   - options: the description of the picture. The field Animation must be nil.
func Encode(w io.Writer, img Image, options EncodeOptions) error {
	encoder, err := NewEncoder(w, options)
	if err != nil {
		return err
	}
	if err := encoder.WriteFrame(img); err != nil {
		return err
	}
	return encoder.Close()
}

// Encoder writes a JPEG XL file frame by frame.
type Encoder struct {
	w       io.Writer
	options EncodeOptions
	// template has all fields of the images to encode other than the samples.
	template enc.Image
	// previous is the last frame that WriteFrame got. Only the part of a frame that is different from it is encoded.
	previous *enc.Image
	// pending is the frame that waits for the next call, because a frame contains a mark if it is the last one.
	pending *pendingFrame
	started bool
}

// pendingFrame is a frame or a part of it, with its position in the image.
type pendingFrame struct {
	image   *enc.Image
	options enc.FrameOpts
}

// NewEncoder makes an encoder.
//
// Parameters:
//   - w: the output. The encoder writes complete frames to it.
//   - options: the description of the images.
func NewEncoder(w io.Writer, options EncodeOptions) (*Encoder, error) {
	if options.Width < 1 || options.Height < 1 || options.Width > 1<<30 || options.Height > 1<<30 {
		return nil, optionError("dimensions %dx%d", options.Width, options.Height)
	}
	if options.Format.Channels < 1 || options.Format.Channels > 4 || options.Format.Type > Float32 {
		return nil, optionError("pixel format %+v", options.Format)
	}
	if options.Effort == 0 {
		options.Effort = 7
	}
	if options.Effort < 1 || options.Effort > 10 {
		return nil, optionError("effort %d", options.Effort)
	}
	if !(options.Distance >= 0 && options.Distance <= 25) {
		return nil, optionError("distance %v", options.Distance)
	}
	if a := options.Animation; a != nil && (a.TicksNumerator < 1 || a.TicksNumerator > 1<<30 ||
		a.TicksDenominator < 1 || a.TicksDenominator > 1<<10) {
		return nil, optionError("%d/%d ticks per second", a.TicksNumerator, a.TicksDenominator)
	}
	if options.Orientation == 0 {
		options.Orientation = max(1, exif.Orientation(options.Exif))
	}
	if options.Orientation < 1 || options.Orientation > 8 {
		return nil, optionError("orientation %d", options.Orientation)
	}
	typeBits := 8 * options.Format.Type.Size()
	float := options.Format.Type >= Float16
	switch {
	case options.BitsPerSample == 0:
		options.BitsPerSample = typeBits
	case options.BitsPerSample < 0 || options.BitsPerSample > typeBits || float && options.BitsPerSample != typeBits:
		return nil, optionError("%d bits per sample", options.BitsPerSample)
	}
	e := &Encoder{w: w, options: options, template: enc.Image{
		BitDepth:    options.BitsPerSample,
		Float:       float,
		Grey:        options.Format.gray(),
		Alpha:       options.Format.alpha(),
		Orientation: options.Orientation,
		// Only the alpha channel has a field for this.
		Premultiplied: options.Premultiplied && options.Format.alpha(),
	}}
	return e, e.setColor()
}

// setColor examines the color space and stores it in the template.
func (e *Encoder) setColor() error {
	space, im := e.options.Color, &e.template
	var encoding *jxl.ColourEncoding
	if icc := space.ICC; icc != nil {
		if len(icc) < 132 || binary.BigEndian.Uint32(icc) != uint32(len(icc)) || string(icc[36:40]) != "acsp" {
			return optionError("the ICC profile is damaged")
		}
		if kind := string(icc[16:20]); im.Grey && kind != "GRAY" || !im.Grey && kind != "RGB " {
			return optionError("an ICC profile for %q does not agree with %d channels", kind, e.options.Format.Channels)
		}
		// Many profiles have a short equivalent in the file format. The file has this only if a decoder can make the same profile
		// from it, or if the calculations for a file with loss cannot use the profile.
		encoding = jxl.EncodingFromICC(icc)
		if encoding == nil || !space.Short && !bytes.Equal(jxl.SynthesizeICC(encoding), icc) {
			im.ICC = icc
			if encoding != nil && e.options.Distance > 0 && im.CheckColor() != nil {
				im.ICC = nil
			}
		}
	} else if space.Encoding != nil {
		if encoding = space.Encoding.header(im.Grey); encoding == nil {
			return optionError("color space %+v", *space.Encoding)
		}
	} else if space.Primaries != 0 || space.Transfer != 0 {
		primaries, transfer := space.Primaries, space.Transfer
		if primaries == 0 {
			primaries = 1
		}
		if transfer == 0 {
			transfer = 13
		}
		if encoding = jxl.EncodingFromCICP(primaries, transfer, 0, 1); encoding == nil {
			return optionError("color primaries %d with transfer characteristics %d", primaries, transfer)
		}
		if im.Grey {
			encoding.ColourSpace = jxl.CSGrey
		}
	}
	if encoding != nil && im.ICC == nil && !encoding.IsSRGB() {
		im.Colour = encoding
	}
	if e.options.Distance > 0 {
		if err := im.CheckColor(); err != nil {
			return optionError("%v", err)
		}
	}
	return nil
}

// header returns the color space in the form of the file format, or nil if this is not possible.
//
// Parameters:
//   - isGray: true if there are no primaries.
func (e *Encoding) header(isGray bool) *jxl.ColourEncoding {
	const largest = 1.5 // The file format cannot store much larger numbers.
	transfer := e.Transfer
	if e.Gamma != 0 {
		transfer = 4 // One of the code points for a power function. The exponent replaces its exponent.
	}
	c := jxl.EncodingFromCICP(1, transfer, 0, 1)
	if c == nil || !(e.Gamma >= 0 && e.Gamma <= 1) || e.Intent > Absolute || !(e.White[0] > 0 && e.White[1] > 0) {
		return nil
	}
	if e.Gamma != 0 {
		c.Gamma = e.Gamma
	}
	for _, point := range [][2]float64{e.White, e.Red, e.Green, e.Blue} {
		if !(math.Abs(point[0]) <= largest && math.Abs(point[1]) <= largest) {
			return nil
		}
	}
	c.RenderingIntent = uint32(e.Intent)
	c.SetWhite(e.White)
	if isGray {
		c.ColourSpace = jxl.CSGrey
		return c
	}
	// The primaries must be the corners of a triangle.
	red, green := [2]float64{e.Red[0] - e.Blue[0], e.Red[1] - e.Blue[1]}, [2]float64{e.Green[0] - e.Blue[0], e.Green[1] - e.Blue[1]}
	if math.Abs(red[0]*green[1]-red[1]*green[0]) < 1e-6 {
		return nil
	}
	c.SetPrimaries([3][2]float64{e.Red, e.Green, e.Blue})
	return c
}

// WriteFrame adds a frame. The encoder can keep it until the next call, but it does not use the pixels after it returns.
//
// Parameters:
//   - img: the frame. All frames cover the full image.
func (e *Encoder) WriteFrame(img Image) error {
	if e.options.Animation == nil && e.pending != nil {
		return optionError("more than one frame without the field Animation")
	}
	if e.w == nil {
		return optionError("a frame after Close")
	}
	if err := e.options.Format.check(len(img.Pixels), img.Stride, e.options.Width, e.options.Height); err != nil {
		return err
	}
	planar := e.planar(img)
	next := &pendingFrame{image: planar}
	if a := e.options.Animation; a != nil {
		next.options.Anim = &enc.Anim{TpsNum: a.TicksNumerator, TpsDen: a.TicksDenominator, Loops: a.Loops}
		next.options.Duration = img.Duration
		if e.previous != nil {
			changed := changedArea(e.previous, planar)
			if changed != image.Rect(0, 0, planar.W, planar.H) {
				next.image = crop(planar, changed)
				next.options.Crop, next.options.CropX0, next.options.CropY0 = true, changed.Min.X, changed.Min.Y
			}
		}
		e.previous = planar
	}
	if e.pending != nil {
		if err := e.flush(false); err != nil {
			return err
		}
	}
	e.pending = next
	return nil
}

// Close writes the last frame. It does not close the output.
func (e *Encoder) Close() error {
	if e.w == nil {
		return nil
	}
	if e.pending == nil {
		return optionError("there is no frame")
	}
	err := e.flush(true)
	e.w, e.previous = nil, nil
	return err
}

// flush encodes and writes the pending frame.
//
// Parameters:
//   - last: true if no more frames come.
func (e *Encoder) flush(last bool) error {
	frame := e.pending
	e.pending = nil
	frame.options.NotLast = !last
	frame.options.NoImageHeader = e.started
	var data []byte
	var err error
	if distance := e.options.Distance; distance > 0 {
		data, err = enc.EncodeVarDCT(frame.image, enc.LossyOptions{
			// The lossy encoder has the same scale for the effort as libjxl, but its best level is 7.
			Effort: min(e.options.Effort, 7), Distance: distance,
			EPFIters: -1, Sharpness: -1, LibAQ: true, Frame: frame.options,
		})
	} else {
		data, err = enc.EncodeLossless(frame.image, enc.Options{
			Effort: losslessEffort[e.options.Effort],
			// An animation needs the samples again to compare them with the next frame.
			Consume: e.options.Animation == nil, FrameOpts: frame.options,
		})
	}
	if err != nil {
		return err
	}
	if !e.started {
		data = e.container(data, last)
		e.started = true
	}
	_, err = e.w.Write(data)
	return err
}

// losslessEffort converts the scale of libjxl to that of the lossless encoder, which has six levels. Its level 4 makes
// files with the size of those from level 7 of libjxl.
var losslessEffort = [...]int{1: 1, 2: 2, 3: 3, 4: 4, 5: 4, 6: 4, 7: 4, 8: 5, 9: 6, 10: 6}

// container puts the first part of the codestream into a container, if the file needs one.
//
// Parameters:
//   - codestream: the first part.
//   - complete: true if there are no more parts.
func (e *Encoder) container(codestream []byte, complete bool) []byte {
	// Files with more than 12 bits per sample need a decoder of level 10, and the container tells so.
	level := 5
	if e.options.BitsPerSample > 12 {
		level = 10
	}
	if level == 5 && e.options.Exif == nil && e.options.XMP == nil {
		return codestream
	}
	out := bytes.NewBuffer(enc.ContainerStart(level, nil, e.options.Exif, e.options.XMP))
	header := make([]byte, 8, 16)
	copy(header[4:], "jxlc")
	switch size := uint64(len(codestream)) + 8; {
	case !complete:
		// The size 0 tells that the box continues to the end of the file.
	case size <= math.MaxUint32:
		binary.BigEndian.PutUint32(header, uint32(size))
	default:
		// The size 1 tells that a size with 64 bits follows.
		binary.BigEndian.PutUint32(header, 1)
		header = binary.BigEndian.AppendUint64(header, size+8)
	}
	out.Write(header)
	out.Write(codestream)
	return out.Bytes()
}

// planar converts the pixels to the input of the encoder, which has a separate slice for each channel. Floating point
// samples keep their bits.
func (e *Encoder) planar(img Image) *enc.Image {
	im := e.template
	im.W, im.H = e.options.Width, e.options.Height
	format := e.options.Format
	im.Chans = make([][]int32, format.Channels)
	for c := range im.Chans {
		im.Chans[c] = make([]int32, im.W*im.H)
	}
	size, pixel := format.Type.Size(), format.PixelSize()
	limit := int32(1)<<min(e.options.BitsPerSample, 30) - 1
	jxl.ParallelRows(im.H, func(first, end int) {
		for y := first; y < end; y++ {
			row := img.Pixels[y*img.Stride:][:im.W*pixel]
			for c, channel := range im.Chans {
				dst := channel[y*im.W:][:im.W]
				src := row[c*size:]
				switch size {
				case 1:
					for x := range dst {
						dst[x] = min(int32(src[x*pixel]), limit)
					}
				case 2:
					for x := range dst {
						dst[x] = min(int32(binary.LittleEndian.Uint16(src[x*pixel:])), limit)
					}
				default:
					for x := range dst {
						dst[x] = int32(binary.LittleEndian.Uint32(src[x*pixel:]))
					}
				}
			}
		}
	})
	return &im
}

// changedArea returns the smallest rectangle that contains all pixels that are different in two frames. If the frames
// are equal, it returns the first pixel, because a frame cannot be empty.
//
// Parameters:
//   - before, after: frames with the same dimensions and channels.
func changedArea(before, after *enc.Image) image.Rectangle {
	var area image.Rectangle
	for c, channel := range after.Chans {
		old := before.Chans[c]
		for y := range after.H {
			a, b := old[y*after.W:][:after.W], channel[y*after.W:][:after.W]
			left := 0
			for left < after.W && a[left] == b[left] {
				left++
			}
			if left == after.W {
				continue
			}
			right := after.W
			for a[right-1] == b[right-1] {
				right--
			}
			area = area.Union(image.Rect(left, y, right, y+1))
		}
	}
	if area.Empty() {
		return image.Rect(0, 0, 1, 1)
	}
	return area
}

// crop returns a copy of a part of an image.
//
// Parameters:
//   - im: the image.
//   - area: the part, which must be in the image.
func crop(im *enc.Image, area image.Rectangle) *enc.Image {
	part := *im
	part.W, part.H = area.Dx(), area.Dy()
	part.Chans = make([][]int32, len(im.Chans))
	for c, channel := range im.Chans {
		samples := make([]int32, 0, part.W*part.H)
		for y := area.Min.Y; y < area.Max.Y; y++ {
			samples = append(samples, channel[y*im.W+area.Min.X:][:part.W]...)
		}
		part.Chans[c] = samples
	}
	return &part
}
