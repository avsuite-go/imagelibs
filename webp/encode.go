package webp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/avsuite-go/imagelibs/webp/internal/alpha"
	"github.com/avsuite-go/imagelibs/webp/internal/lossless"
	"github.com/avsuite-go/imagelibs/webp/internal/lossy"
	"github.com/avsuite-go/imagelibs/webp/internal/yuv"
)

// maxDimension is the maximum width and height of a compressed picture.
const maxDimension = 16383

// ErrTooLarge tells that a compressed picture is too large for the format. A higher value for PartitionLimit or a lower
// quality can help.
var ErrTooLarge = lossy.ErrTooLarge

// AlphaFiltering selects how to prepare the alpha values for the compression.
type AlphaFiltering = alpha.Filtering

// These are the values of AlphaFiltering.
const (
	AlphaFilterNone = alpha.FilterNone
	AlphaFilterFast = alpha.FilterFast // Estimate the best filter.
	AlphaFilterBest = alpha.FilterBest // Try all filters. This is slow.
)

// EncodeOptions controls the compression. NewEncodeOptions gives the usual values. The fields have the same meaning as
// in the structure WebPConfig of libwebp.
type EncodeOptions struct {
	Lossless bool // Keep the pixels exact.
	// Quality is from 0 to 100. For a lossless picture, it is the effort: 0 is the fastest and 100 gives the smallest
	// file.
	Quality float32
	Method  int  // The effort, from 0 for the fastest method to 6 for the smallest file.
	Exact   bool // Keep the colors of fully transparent pixels. If not, these pixels can get a different color.
	Threads bool // Use more than one goroutine. The file is the same.

	// NearLossless permits changes of a lossless picture that are difficult to see. The value 100 permits no change,
	// and 0 permits the largest changes.
	NearLossless int

	// The other fields are only for lossy pictures.

	TargetSize int     // The size of the file in bytes, or 0. The encoder then changes the quality in each pass.
	TargetPSNR float32 // The signal-to-noise ratio in decibels, or 0. TargetSize is more important.
	Passes     int     // The maximum number of passes, from 1 to 10.
	// These are the limits of the quality in the passes, from 0 to 100.
	MinQuality, MaxQuality int

	Segments            int  // The maximum number of groups of blocks with a different quality, from 1 to 4.
	SpatialNoiseShaping int  // How much the quality depends on the contents, from 0 to 100.
	SmoothSegments      bool // Give the same quality to a block as to its neighbors.
	FilterStrength      int  // The strength of the filter that hides the edges of the blocks, from 0 to 100.
	FilterSharpness     int  // From 0 for the sharpest filter to 7.
	SimpleFilter        bool // Use a filter that is faster and that does not change the colors.
	AutoFilter          bool // Find the best strength of the filter. This is slow.

	// These are for the conversion from RGB. SharpYUV is more important than Dithering.

	Dithering bool // Hide steps in smooth areas with noise.
	SharpYUV  bool // Keep edges between colors sharp. This is slow.

	AlphaUncompressed bool // Do not compress the alpha values.
	AlphaFiltering    AlphaFiltering
	AlphaQuality      int // From 0 to 100. The value 100 keeps the alpha values exact.

	Partitions      int  // The logarithm of the number of partitions for the decoder, from 0 to 3.
	PartitionLimit  int  // How much to decrease the first partition, which has a maximum size, from 0 to 100.
	EmulateJPEGSize bool // Make a file with approximately the size of a JPEG file with the same quality.
	LowMemory       bool // Use less memory. The file is larger.
}

// NewEncodeOptions returns the default options of libwebp.
func NewEncodeOptions() *EncodeOptions {
	return &EncodeOptions{
		Quality: 75, Method: 4, NearLossless: 100, Passes: 1, MaxQuality: 100, Segments: 4, SpatialNoiseShaping: 50,
		FilterStrength: 60, AlphaFiltering: AlphaFilterFast, AlphaQuality: 100,
	}
}

// Preset is a kind of picture.
type Preset int

// These are the values of Preset.
const (
	PresetDefault Preset = iota
	PresetPicture        // A portrait or a photo from inside a building.
	PresetPhoto          // A photo with natural light.
	PresetDrawing        // A drawing with lines and a high contrast.
	PresetIcon           // A small picture with many colors.
	PresetText
)

// SetPreset changes the options for lossy pictures to values that are good for a kind of picture.
//
// Parameters:
//   - p: the kind.
func (o *EncodeOptions) SetPreset(p Preset) error {
	settings := [...]struct {
		noiseShaping, strength, sharpness, segments int
		dithering                                   bool
	}{
		PresetDefault: {50, 60, 0, 4, false},
		PresetPicture: {80, 35, 4, 4, false},
		PresetPhoto:   {80, 30, 3, 4, true},
		PresetDrawing: {25, 10, 6, 4, false},
		PresetIcon:    {0, 0, 0, 4, false},
		PresetText:    {0, 0, 0, 2, false},
	}
	if p < 0 || int(p) >= len(settings) {
		return fmt.Errorf("%w: the preset %d does not exist", ErrInvalidArgument, p)
	}
	s := &settings[p]
	o.SpatialNoiseShaping, o.FilterStrength, o.FilterSharpness = s.noiseShaping, s.strength, s.sharpness
	o.Segments, o.Dithering = s.segments, s.dithering
	return nil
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
	for _, v := range [...]struct {
		name      string
		value     float64
		low, high float64
	}{
		{"Quality", float64(o.Quality), 0, 100},
		{"Method", float64(o.Method), 0, 6},
		{"NearLossless", float64(o.NearLossless), 0, 100},
		{"TargetSize", float64(o.TargetSize), 0, math.MaxInt32},
		{"TargetPSNR", float64(o.TargetPSNR), 0, math.MaxFloat32},
		{"Passes", float64(o.Passes), 1, 10},
		{"MinQuality", float64(o.MinQuality), 0, float64(o.MaxQuality)},
		{"MaxQuality", float64(o.MaxQuality), 0, 100},
		{"Segments", float64(o.Segments), 1, 4},
		{"SpatialNoiseShaping", float64(o.SpatialNoiseShaping), 0, 100},
		{"FilterStrength", float64(o.FilterStrength), 0, 100},
		{"FilterSharpness", float64(o.FilterSharpness), 0, 7},
		{"AlphaFiltering", float64(o.AlphaFiltering), 0, float64(AlphaFilterBest)},
		{"AlphaQuality", float64(o.AlphaQuality), 0, 100},
		{"Partitions", float64(o.Partitions), 0, 3},
		{"PartitionLimit", float64(o.PartitionLimit), 0, 100},
	} {
		if !(v.value >= v.low && v.value <= v.high) { // This condition also finds NaN.
			return fmt.Errorf("%w: the value %v for %s is not from %v to %v", ErrInvalidArgument, v.value, v.name, v.low, v.high)
		}
	}
	return nil
}

// checkSize finds a size that the format does not permit.
//
// Parameters:
//   - width, height: the size.
func checkSize(width, height int) error {
	if width < 1 || width > maxDimension || height < 1 || height > maxDimension {
		return fmt.Errorf("%w: the size %dx%d is not from 1 to %d", ErrInvalidArgument, width, height, maxDimension)
	}
	return nil
}

// checkPlane finds a plane that is too small.
//
// Parameters:
//   - plane: the plane.
//   - stride: the number of bytes from one row to the next.
//   - width, height: the size in bytes.
func checkPlane(plane []byte, stride, width, height int) error {
	if stride < width || len(plane) < stride*(height-1)+width {
		return fmt.Errorf("%w: there are not enough bytes for %d rows with %d bytes", ErrInvalidArgument, height, width)
	}
	return nil
}

// check finds planes that are too small.
func (p *Planes) check() error {
	width, height := (p.Width+1)/2, (p.Height+1)/2
	err := errors.Join(checkPlane(p.Y, p.YStride, p.Width, p.Height), checkPlane(p.U, p.UVStride, width, height),
		checkPlane(p.V, p.UVStride, width, height))
	if p.A != nil {
		err = errors.Join(err, checkPlane(p.A, p.AStride, p.Width, p.Height))
	}
	return err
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
	if err := errors.Join(o.validate(), checkSize(width, height)); err != nil {
		return nil, err
	}
	if err := checkPlane(pixels, stride, 4*width, height); err != nil {
		return nil, err
	}
	if o.Lossless {
		return encodeLossless(newPicture(pixels, width, height, stride), o)
	}
	conversion := yuv.Options{Sharp: o.SharpYUV}
	if o.Dithering && !o.SharpYUV {
		square := o.Quality / 100 * (o.Quality / 100)
		conversion.Dithering = 1 - float32(0.5*square*square) // A high quality needs less noise.
	}
	return encodeLossy(yuv.FromRGBA(pixels, width, height, stride, conversion), o)
}

// Simplify returns a picture that needs less space, because its transparent areas have only one color. It is the same as
// WebPCleanupTransparentArea in libwebp. The encoder does this itself for a lossy picture, but not for an animation.
//
// The function does not change p. The result can use the same memory.
func (p *Planes) Simplify() (*Planes, error) {
	if err := errors.Join(checkSize(p.Width, p.Height), p.check()); err != nil {
		return nil, err
	}
	return (*Planes)((*yuv.Picture)(p).Simplify()), nil
}

// EncodeYUV compresses a picture with the planes Y, U, V and A, and returns the file. The size is from 1 to 16383. For a
// lossy picture, there is no conversion.
//
// Parameters:
//   - p: the picture. The function does not change it.
//   - o: the options.
func EncodeYUV(p *Planes, o *EncodeOptions) ([]byte, error) {
	if err := errors.Join(o.validate(), checkSize(p.Width, p.Height)); err != nil {
		return nil, err
	}
	if err := p.check(); err != nil {
		return nil, err
	}
	picture := (*yuv.Picture)(p)
	if o.Lossless {
		return encodeLossless(&lossless.Picture{Width: p.Width, Height: p.Height, Pix: picture.ToARGB()}, o)
	}
	return encodeLossy(picture, o)
}

// encodeLossless makes a file that keeps the pixels exact.
//
// Parameters:
//   - picture: the picture. The function changes it.
//   - o: the options.
func encodeLossless(picture *lossless.Picture, o *EncodeOptions) ([]byte, error) {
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

// encodeLossy makes a file with the format VP8.
//
// Parameters:
//   - picture: the picture.
//   - o: the options.
func encodeLossy(picture *yuv.Picture, o *EncodeOptions) ([]byte, error) {
	if !o.Exact {
		picture = picture.Simplify()
	}
	file := startFile()
	finishAlpha := func() []byte { return nil }
	if picture.HasTransparency() {
		header := make([]byte, vp8xChunkSize)
		binary.LittleEndian.PutUint32(header, uint32(FlagAlpha))
		putLE24(header[4:], picture.Width-1)
		putLE24(header[7:], picture.Height-1)
		file = appendChunk(file, tagVP8X, header)
		finishAlpha = startAlpha(picture, o)
	}
	image, err := lossy.Encode(picture, lossy.Options{
		Quality: o.Quality, TargetSize: o.TargetSize, TargetPSNR: o.TargetPSNR, Method: o.Method, Segments: o.Segments,
		SpatialNoiseShaping: o.SpatialNoiseShaping, FilterStrength: o.FilterStrength, FilterSharpness: o.FilterSharpness,
		SimpleFilter: o.SimpleFilter, AutoFilter: o.AutoFilter, Passes: o.Passes, MinQuality: o.MinQuality,
		MaxQuality: o.MaxQuality, SmoothSegments: o.SmoothSegments, Partitions: o.Partitions,
		PartitionLimit: o.PartitionLimit, EmulateJPEGSize: o.EmulateJPEGSize, LowMemory: o.LowMemory, Threads: o.Threads,
	})
	if values := finishAlpha(); values != nil {
		file = appendChunk(file, tagALPH, values)
	}
	if err != nil {
		return nil, err
	}
	return finishFile(appendChunk(file, tagVP8, image))
}

// startAlpha compresses the alpha values. With threads, this occurs in a goroutine. It returns a function that waits for
// the result.
//
// Parameters:
//   - picture: the picture.
//   - o: the options.
func startAlpha(picture *yuv.Picture, o *EncodeOptions) (finish func() []byte) {
	finish = sync.OnceValue(func() []byte {
		return alpha.Encode(picture.A, picture.AStride, picture.Width, picture.Height, alpha.Options{
			Quality: o.AlphaQuality, Uncompressed: o.AlphaUncompressed, Filtering: o.AlphaFiltering, Method: o.Method,
		})
	})
	if o.Threads {
		go finish()
	}
	return finish
}

// newPicture converts the bytes of a picture to the format of the lossless encoder.
//
// Parameters:
//   - pixels, width, height, stride: see EncodeRGBA.
func newPicture(pixels []byte, width, height, stride int) *lossless.Picture {
	p := &lossless.Picture{Width: width, Height: height, Pix: make([]uint32, width*height)}
	for y := range height {
		src := pixels[y*stride:][:4*width]
		for x := range p.Pix[y*width:][:width] {
			b := src[4*x:][:4]
			p.Pix[y*width+x] = uint32(b[3])<<24 | uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
		}
	}
	return p
}
