package webp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/avsuite-go/imagelibs/webp/internal/cmath"
	"github.com/avsuite-go/imagelibs/webp/internal/yuv"
)

// AnimationOptions controls the structure of a new animation. The zero value is good for most animations. A player that
// must go to a position in the animation is faster with key frames, which do not depend on other frames.
type AnimationOptions struct {
	Animation
	MinimizeSize bool // Try more methods for each frame, and use no key frames. This is slow.
	AllowMixed   bool // Select lossless or lossy compression for each frame.
	// These are the minimum and the maximum number of frames between two key frames. If the maximum is 0, only the first
	// frame is a key frame. If it is 1, all frames are key frames.
	MinKeyDistance, MaxKeyDistance int
}

// keyDistances returns the distances between key frames in the permitted range.
func (o *AnimationOptions) keyDistances() (low, high int) {
	const maxCandidates = 30 // The maximum number of frames to compare for the selection of a key frame.
	low, high = o.MinKeyDistance, o.MaxKeyDistance
	if o.MinimizeSize || high <= 0 {
		return math.MaxInt - 1, math.MaxInt
	}
	if high == 1 {
		return 0, 0
	}
	// If low is more than a half of high, there is at most one key frame that is not final.
	if limit := high/2 + 1; low >= high {
		low = high - 1
	} else if low < limit && limit < high {
		low = limit
	}
	return max(low, high-maxCandidates), high
}

// AnimationEncoder makes an animation from complete pictures. It stores only the areas that change.
//
// Origin: src/mux/anim_encode.c. The files are equal.
type AnimationEncoder struct {
	o                              AnimationOptions
	minKeyDistance, maxKeyDistance int
	mux                            Mux

	last         EncodeOptions // The options of the last frame.
	previousArea area          // The area of the last frame.
	current      *canvas       // The picture to add.
	work         *canvas       // A copy of current. The encoder changes pixels in it to make the file smaller.
	workChanged  bool          // The pixels in work and current are different.
	previous     *canvas
	disposed     *canvas // The canvas previous without the pixels of the last frame.

	frames       []animationFrame // The frames that are not in mux. The last one can change until the next frame.
	numFinal     int              // The number of frames at the start of the slice that cannot change.
	keyFrame     int              // The index of the possible next key frame, or -1.
	bestPenalty  int              // The difference of the size if keyFrame is a key frame.
	sinceKey     int              // The number of frames after the last key frame.
	isUndecided  bool             // It is not known if the last frame is a key frame.
	first, clock int              // The timestamps of the first and the last picture.
	numPictures  int
	numWritten   int  // The number of frames in mux.
	hasEnd       bool // The caller called SetEnd.
}

// animationFrame has the two versions of a frame.
type animationFrame struct {
	isKey    bool  // Use the version key.
	sub, key Frame // A frame with the changes, and a key frame.
}

// selected returns the version that is in use.
func (f *animationFrame) selected() *Frame {
	if f.isKey {
		return &f.key
	}
	return &f.sub
}

// noPenalty is larger than all differences between the sizes of frames.
const noPenalty = math.MaxInt

// NewAnimationEncoder starts an animation.
//
// Parameters:
//   - width, height: the size of all pictures.
//   - o: the options, or nil.
func NewAnimationEncoder(width, height int, o *AnimationOptions) (*AnimationEncoder, error) {
	e := &AnimationEncoder{keyFrame: -1, bestPenalty: noPenalty, workChanged: true}
	if o != nil {
		e.o = *o
	}
	if width < 1 || height < 1 {
		return nil, fmt.Errorf("%w: the canvas size %dx%d", ErrInvalidArgument, width, height)
	}
	if err := errors.Join(e.mux.SetCanvasSize(width, height), e.mux.SetAnimation(e.o.Animation)); err != nil {
		return nil, err
	}
	e.minKeyDistance, e.maxKeyDistance = e.o.keyDistances()
	for _, c := range []**canvas{&e.current, &e.work, &e.previous, &e.disposed} {
		*c = &canvas{width: width, height: height, pix: make([]byte, 4*width*height)}
	}
	return e, nil
}

// SetChunk stores metadata, such as "EXIF", "ICCP" or "XMP ".
//
// Parameters:
//   - name, data: see Mux.SetChunk.
func (e *AnimationEncoder) SetChunk(name string, data []byte) error {
	return e.mux.SetChunk(name, data)
}

// Add adds a picture. If the picture is similar to the one before it, the encoder only increases the duration of the last
// frame.
//
// Parameters:
//   - pixels: the pixels, with the bytes R, G, B and A.
//   - stride: the number of bytes from one row to the next.
//   - timestamp: the time in milliseconds when the picture appears. It must not decrease.
//   - o: the options, or nil for lossless compression.
func (e *AnimationEncoder) Add(pixels []byte, stride, timestamp int, o *EncodeOptions) error {
	if err := checkPlane(pixels, stride, 4*e.current.width, e.current.height); err != nil {
		return err
	}
	if o == nil {
		o = NewEncodeOptions()
		o.Lossless = true
	}
	if err := o.validate(); err != nil {
		return err
	}
	if err := e.setTime(timestamp); err != nil {
		return err
	}
	row := 4 * e.current.width
	for y := range e.current.height {
		copy(e.current.pix[y*row:][:row], pixels[y*stride:])
	}
	e.workChanged = true
	if err := e.addFrame(o); err != nil {
		return err
	}
	e.clock = timestamp
	e.numPictures++
	return e.flush()
}

// AddYUV adds a picture with planes. The encoder converts it to pixels, which causes a small loss.
//
// Parameters:
//   - p: the picture.
//   - timestamp, o: see Add.
func (e *AnimationEncoder) AddYUV(p *Planes, timestamp int, o *EncodeOptions) error {
	if p.Width != e.current.width || p.Height != e.current.height {
		return fmt.Errorf("%w: the picture does not have the size of the canvas", ErrInvalidArgument)
	}
	if err := p.check(); err != nil {
		return err
	}
	pixels := make([]byte, 0, 4*p.Width*p.Height)
	for _, color := range (*yuv.Picture)(p).ToARGB() {
		pixels = append(pixels, byte(color>>16), byte(color>>8), byte(color), byte(color>>24))
	}
	return e.Add(pixels, 4*p.Width, timestamp, o)
}

// SetEnd sets the end of the last picture. Without it, this picture has the average duration of the others.
//
// Parameters:
//   - timestamp: the time in milliseconds.
func (e *AnimationEncoder) SetEnd(timestamp int) error {
	if err := e.setTime(timestamp); err != nil {
		return err
	}
	e.hasEnd, e.clock = true, timestamp
	return nil
}

// Assemble returns the file. Do not add pictures after this. If all pictures are similar, the file has no animation.
func (e *AnimationEncoder) Assemble() ([]byte, error) {
	if e.numPictures == 0 {
		return nil, fmt.Errorf("%w: the animation has no pictures", ErrInvalidArgument)
	}
	if !e.hasEnd && e.numPictures > 1 && len(e.frames) > 0 {
		if err := e.extend((e.clock - e.first) / (e.numPictures - 1)); err != nil {
			return nil, err
		}
	}
	e.numFinal = len(e.frames)
	if err := e.flush(); err != nil {
		return nil, err
	}
	file, err := e.mux.Assemble()
	if err != nil || e.numWritten != 1 {
		return file, err
	}
	picture, err := e.assemblePicture(file)
	if err != nil || picture != nil && len(picture) < len(file) {
		return picture, err
	}
	return file, nil
}

// assemblePicture makes a file without animation from an animation with one frame. It returns nil if the file has no
// animation.
//
// Parameters:
//   - file: the file with the animation.
func (e *AnimationEncoder) assemblePicture(file []byte) ([]byte, error) {
	m, err := ReadMux(file)
	if err != nil || m.images[0].header == nil {
		return nil, err
	}
	frame, err := m.Frame(0)
	if err != nil {
		return nil, err
	}
	clear(e.work.pix)
	at := e.work.offset(frame.X, frame.Y)
	if err := DecodeRGBA(frame.Data, e.work.pix[at:], 4*e.work.width, nil); err != nil {
		return nil, err
	}
	all := area{0, 0, e.work.width, e.work.height}
	image, err := e.work.encode(&all, &e.last)
	if err != nil {
		return nil, err
	}
	if e.o.AllowMixed {
		other := e.last
		other.Lossless = !other.Lossless
		result, err := e.work.encode(&all, &other)
		if err != nil {
			return nil, err
		}
		if len(result) < len(image) {
			image = result
		}
	}
	if err := m.SetImage(image); err != nil {
		return nil, err
	}
	return m.Assemble()
}

// setTime ends the last picture.
//
// Parameters:
//   - timestamp: the time.
func (e *AnimationEncoder) setTime(timestamp int) error {
	if e.numPictures == 0 {
		e.first = timestamp
		return nil
	}
	duration := timestamp - e.clock
	if duration < 0 || duration >= maxDuration {
		return fmt.Errorf("%w: the timestamp %d after %d", ErrInvalidArgument, timestamp, e.clock)
	}
	return e.extend(duration)
}

// extend increases the duration of the last frame.
//
// Parameters:
//   - duration: the additional time.
func (e *AnimationEncoder) extend(duration int) error {
	last := &e.frames[len(e.frames)-1]
	if total := last.sub.Duration + duration; total < maxDuration {
		last.sub.Duration, last.key.Duration = total, total
		return nil
	}
	// The format does not permit such a long duration. Add an empty frame, which shows the same picture. The files are
	// the same as in libwebp.
	o := NewEncodeOptions()
	o.Lossless = e.last.Lossless || e.o.AllowMixed
	data := []byte("RIFF\x14\x00\x00\x00WEBPVP8L\x08\x00\x00\x00/\x00\x00\x00\x10\x88\x88\x08")
	if !o.Lossless {
		data = []byte("RIFF\x40\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x10\x00\x00\x00\x00\x00\x00\x00\x00\x00" +
			"ALPH\x02\x00\x00\x00\x00\x00VP8 \x18\x00\x00\x00\x30\x01\x00\x9d\x01\x2a\x01\x00\x01\x00\x02\x00" +
			"\x34\x25\xa4\x00\x03\x70\x00\xfe\xfb\xfd\x50\x00")
	}
	e.numFinal = len(e.frames)
	e.frames = append(e.frames, animationFrame{sub: Frame{Duration: duration, Blend: BlendAlpha, Data: data}})
	e.sinceKey++
	e.isUndecided = false
	e.previousArea = area{0, 0, 1, 1}
	return nil
}

// flush moves the frames that cannot change to the file.
func (e *AnimationEncoder) flush() error {
	for i := range e.numFinal {
		if err := e.mux.AddFrame(*e.frames[i].selected()); err != nil {
			return err
		}
		e.numWritten++
	}
	if e.keyFrame >= 0 {
		e.keyFrame -= e.numFinal
	}
	e.frames = append(e.frames[:0], e.frames[e.numFinal:]...)
	e.numFinal = 0
	return nil
}

// addFrame compresses the current picture, if it is different from the last one.
//
// Parameters:
//   - o: the options.
func (e *AnimationEncoder) addFrame(o *EncodeOptions) error {
	e.last = *o
	e.updateWork()
	position := len(e.frames)
	var frame animationFrame
	if e.numPictures == 0 {
		key, err := e.compress(o, true)
		if err != nil {
			return err
		}
		frame = animationFrame{isKey: true, key: *key}
	} else {
		sub, err := e.compress(o, false)
		if err != nil || sub == nil {
			return err
		}
		frame.sub = *sub
		e.sinceKey++
		if e.sinceKey <= e.minKeyDistance {
			e.numFinal, e.isUndecided = position, false
		} else {
			subArea := e.previousArea
			key, err := e.compress(o, true)
			if err != nil {
				return err
			}
			frame.key = *key
			e.selectKeyFrame(&frame, position, subArea)
		}
	}
	e.frames = append(e.frames, frame)
	e.previous, e.current = e.current, e.previous
	return nil
}

// selectKeyFrame decides if a new frame is a better key frame than the frames before it.
//
// Parameters:
//   - frame: the new frame.
//   - position: its index.
//   - subArea: the area of the version that is not a key frame.
func (e *AnimationEncoder) selectKeyFrame(frame *animationFrame, position int, subArea area) {
	penalty := len(frame.key.Data) - len(frame.sub.Data)
	e.isUndecided = penalty <= e.bestPenalty
	if e.isUndecided {
		if e.keyFrame >= 0 {
			e.frames[e.keyFrame].isKey = false
		}
		frame.isKey = true
		e.keyFrame, e.bestPenalty, e.numFinal = position, penalty, position
	}
	if e.sinceKey >= e.maxKeyDistance {
		e.numFinal, e.sinceKey, e.keyFrame, e.bestPenalty = position, 0, -1, noPenalty
	}
	if !e.isUndecided {
		e.previousArea = subArea
	}
}

// updateWork copies the current picture to the canvas work if the two are different.
func (e *AnimationEncoder) updateWork() {
	if e.workChanged {
		copy(e.work.pix, e.current.pix)
		e.workChanged = false
	}
}

// frameAreas has the areas that change, for one disposal of the frame before.
type frameAreas struct {
	before          *canvas // The canvas before the new frame.
	dispose         Dispose
	lossless, lossy area // For lossy compression, small changes do not count.
}

// compress finds the smallest version of the current picture. It returns nil if the picture did not change.
//
// Parameters:
//   - o: the options.
//   - isKey: make a key frame.
func (e *AnimationEncoder) compress(o *EncodeOptions, isKey bool) (*Frame, error) {
	isFirst := e.numPictures == 0
	useAll := isKey && !isFirst
	maxDifference := maxDifferenceFor(o.Quality)
	keep := e.findAreas(e.previous, DisposeNone, useAll, isFirst, maxDifference)
	if (o.Lossless || e.o.AllowMixed) && keep.lossless.isEmpty() || (!o.Lossless || e.o.AllowMixed) && keep.lossy.isEmpty() {
		return nil, nil
	}
	attempts := []*frameAreas{keep}
	if !isKey && !e.isUndecided {
		copy(e.disposed.pix, e.previous.pix)
		e.disposed.clearArea(&e.previousArea)
		background := e.findAreas(e.disposed, DisposeBackground, useAll, true, maxDifference)
		switch {
		case e.o.MinimizeSize:
			attempts = append(attempts, background)
		case o.Lossless && background.lossless.size() < keep.lossless.size(),
			!o.Lossless && background.lossy.size() < keep.lossy.size():
			attempts[0] = background
		}
	}

	// If two results have the same size, a lossless one is better.
	var best, bestLossy *frameResult
	for _, a := range attempts {
		lossless, lossy, err := e.compressAreas(a, o, isKey, maxDifference)
		if err != nil {
			return nil, err
		}
		best, bestLossy = best.smaller(lossless), bestLossy.smaller(lossy)
	}
	best = best.smaller(bestLossy)
	if !isKey {
		e.frames[len(e.frames)-1].setDispose(best.dispose, e.isUndecided)
	}
	e.previousArea = best.area
	return &best.Frame, nil
}

// setDispose sets the disposal of a frame.
//
// Parameters:
//   - d: the disposal.
//   - both: change the two versions. If not, change only the version in use.
func (f *animationFrame) setDispose(d Dispose, both bool) {
	if both {
		f.sub.Dispose, f.key.Dispose = d, d
	} else {
		f.selected().Dispose = d
	}
}

// findAreas finds the areas that change.
//
// Parameters:
//   - before: the canvas before the new frame.
//   - dispose: the disposal that gives this canvas.
//   - useAll: use the complete canvas.
//   - needsPixel: the areas must have at least one pixel.
//   - maxDifference: see canvas.shrink.
func (e *AnimationEncoder) findAreas(before *canvas, dispose Dispose, useAll, needsPixel bool, maxDifference int) *frameAreas {
	find := func(start area, maxDifference int) area {
		if !useAll {
			e.work.shrink(&start, before, maxDifference)
		}
		if start.isEmpty() {
			if !needsPixel {
				return area{}
			}
			start = area{0, 0, 1, 1}
		}
		start.alignPosition()
		return start
	}
	a := &frameAreas{before: before, dispose: dispose}
	a.lossless = find(area{0, 0, e.work.width, e.work.height}, 0)
	a.lossy = find(a.lossless, maxDifference)
	return a
}

// frameResult is a possible version of a frame.
type frameResult struct {
	Frame
	area    area
	dispose Dispose // The disposal of the frame before it.
}

// smaller returns the result with less data. One of them can be nil.
//
// Parameters:
//   - other: the other result. It must have less data, not the same amount.
func (r *frameResult) smaller(other *frameResult) *frameResult {
	if r == nil || other != nil && len(other.Data) < len(r.Data) {
		return other
	}
	return r
}

// compressAreas compresses the current picture with lossless and with lossy compression, if they are possible.
//
// Parameters:
//   - a: the areas.
//   - o: the options.
//   - isKey: make a key frame.
//   - maxDifference: see canvas.shrink.
func (e *AnimationEncoder) compressAreas(a *frameAreas, o *EncodeOptions, isKey bool, maxDifference int) (
	lossless, lossy *frameResult, err error) {
	e.updateWork()
	blendLossless := !isKey && e.work.canBlend(a.before, &a.lossless, 0)
	blendLossy := !isKey && e.work.canBlend(a.before, &a.lossy, maxDifference)
	tryLossless, tryLossy := o.Lossless, !o.Lossless
	if e.o.AllowMixed {
		tryLossless, tryLossy = true, true
		if !e.o.MinimizeSize {
			// Lossless compression is good for few colors, and lossy compression for many colors.
			const minLossy, maxLossless = 31, 194
			numColors := e.work.countColors(&a.lossless, maxLossless)
			tryLossless, tryLossy = numColors < maxLossless, numColors >= minLossy
		}
	}
	run := func(area area, isLossless, useBlend bool) (*frameResult, error) {
		options := *o
		options.Lossless = isLossless
		blend := BlendNone
		if useBlend {
			blend = BlendAlpha
			if !isLossless { // The filter causes visible blocks in the final picture.
				options.AutoFilter, options.FilterStrength = false, 0
			}
		}
		data, err := e.work.encode(&area, &options)
		return &frameResult{Frame{X: area.x, Y: area.y, Blend: blend, Data: data}, area, a.dispose}, err
	}
	if tryLossless {
		if blendLossless {
			e.workChanged = e.work.removeEqual(a.before, &a.lossless)
		}
		if lossless, err = run(a.lossless, true, blendLossless); err != nil {
			return nil, nil, err
		}
	}
	if tryLossy {
		e.updateWork()
		if blendLossy {
			e.work.removeSimilarBlocks(a.before, &a.lossy, maxDifference)
		}
		e.workChanged = true
		if lossy, err = run(a.lossy, false, blendLossy); err != nil {
			return nil, nil, err
		}
	}
	return lossless, lossy, nil
}

// maxDifferenceFor returns the largest difference of a channel that is not visible, for lossy compression.
//
// Parameters:
//   - quality: the quality.
func maxDifferenceFor(quality float32) int {
	v := cmath.Pow(float64(quality)/100, 0.5)
	return int(float64(31*(1-v)) + v + 0.5)
}

// area is a part of a canvas.
type area struct{ x, y, width, height int }

// isEmpty tells if the area has no pixels.
func (a *area) isEmpty() bool { return a.width == 0 || a.height == 0 }

// size returns the number of pixels.
func (a *area) size() int { return a.width * a.height }

// alignPosition makes the position even, because the format needs this.
func (a *area) alignPosition() {
	a.width += a.x & 1
	a.height += a.y & 1
	a.x &^= 1
	a.y &^= 1
}

// canvas is a complete picture of an animation.
type canvas struct {
	width, height int
	pix           []byte // The pixels as RGBA, without space between the rows.
}

// offset returns the position of a pixel.
//
// Parameters:
//   - x, y: the pixel.
func (c *canvas) offset(x, y int) int { return 4 * (y*c.width + x) }

// row returns the pixels of an area in one row.
//
// Parameters:
//   - a: the area.
//   - y: the number of the row in the area.
func (c *canvas) row(a *area, y int) []byte { return c.pix[c.offset(a.x, a.y+y):][:4*a.width] }

// clearArea makes the pixels of an area transparent.
//
// Parameters:
//   - a: the area.
func (c *canvas) clearArea(a *area) {
	for y := range a.height {
		clear(c.row(a, y))
	}
}

// encode compresses an area.
//
// Parameters:
//   - a: the area.
//   - o: the options.
func (c *canvas) encode(a *area, o *EncodeOptions) ([]byte, error) {
	file, err := EncodeRGBA(c.pix[c.offset(a.x, a.y):], a.width, a.height, 4*c.width, o)
	if o.Lossless && !o.Exact {
		// libwebp makes this change in the canvas, and it can have an effect on the next compression of the same canvas.
		for y := range a.height {
			for row := c.row(a, y); len(row) > 0; row = row[4:] {
				if row[3] == 0 {
					clear(row[:4])
				}
			}
		}
	}
	return file, err
}

// isSimilar compares two pixels.
//
// Parameters:
//   - src, dst: the pixels. The alpha values must be equal.
//   - maxDifference: the largest difference of the other channels, or 0 for equal pixels. The difference can be larger if
//     the pixels are transparent.
func isSimilar(src, dst []byte, maxDifference int) bool {
	p, q := binary.LittleEndian.Uint32(src), binary.LittleEndian.Uint32(dst)
	if p == q {
		return true
	}
	if maxDifference == 0 || src[3] != dst[3] {
		return false
	}
	for i := range 3 {
		d := int(src[i]) - int(dst[i])
		if max(d, -d)*int(dst[3]) > maxDifference*255 {
			return false
		}
	}
	return true
}

// shrink makes an area smaller until all its edges have pixels that are different from another canvas.
//
// Parameters:
//   - a: the area.
//   - other: the other canvas.
//   - maxDifference: see isSimilar.
func (c *canvas) shrink(a *area, other *canvas, maxDifference int) {
	// isSame compares the pixels of a smaller area.
	isSame := func(b area) bool {
		for y := range b.height {
			p, q := other.row(&b, y), c.row(&b, y)
			for x := 0; x < len(p); x += 4 {
				if !isSimilar(p[x:x+4], q[x:x+4], maxDifference) {
					return false
				}
			}
		}
		return true
	}
	for a.width > 0 && isSame(area{a.x, a.y, 1, a.height}) {
		a.x++
		a.width--
	}
	for a.width > 0 && isSame(area{a.x + a.width - 1, a.y, 1, a.height}) {
		a.width--
	}
	for a.width > 0 && a.height > 0 && isSame(area{a.x, a.y, a.width, 1}) {
		a.y++
		a.height--
	}
	for a.width > 0 && a.height > 0 && isSame(area{a.x, a.y + a.height - 1, a.width, 1}) {
		a.height--
	}
}

// canBlend tells if a frame that is mixed with the canvas before it can give this canvas. This is not possible if a
// transparent pixel changes.
//
// Parameters:
//   - before: the canvas before the frame.
//   - a: the area of the frame.
//   - maxDifference: see isSimilar.
func (c *canvas) canBlend(before *canvas, a *area, maxDifference int) bool {
	for y := range a.height {
		p, q := before.row(a, y), c.row(a, y)
		for x := 0; x < len(p); x += 4 {
			if q[x+3] != 0xff && !isSimilar(p[x:x+4], q[x:x+4], maxDifference) {
				return false
			}
		}
	}
	return true
}

// countColors returns the number of different colors.
//
// Parameters:
//   - a: the area.
//   - limit: stop after this number.
func (c *canvas) countColors(a *area, limit int) int {
	colors := make(map[uint32]struct{}, limit)
	last := uint32(0)
	for y := range a.height {
		for row := c.row(a, y); len(row) > 0; row = row[4:] {
			color := binary.LittleEndian.Uint32(row)
			if color == last && len(colors) > 0 {
				continue
			}
			last = color
			colors[color] = struct{}{}
			if len(colors) >= limit {
				return limit
			}
		}
	}
	return len(colors)
}

// removeEqual makes the pixels transparent that did not change. It returns true if it changed a pixel.
//
// Parameters:
//   - before: the canvas before the frame.
//   - a: the area.
func (c *canvas) removeEqual(before *canvas, a *area) (changed bool) {
	for y := range a.height {
		p, q := before.row(a, y), c.row(a, y)
		for x := 0; x < len(p); x += 4 {
			color := binary.LittleEndian.Uint32(q[x:])
			if color != 0 && color == binary.LittleEndian.Uint32(p[x:]) {
				clear(q[x : x+4])
				changed = true
			}
		}
	}
	return changed
}

// removeSimilarBlocks makes blocks with 8x8 pixels transparent if they did not change much. They get their average
// color, which needs little space.
//
// Parameters:
//   - before: the canvas before the frame.
//   - a: the area.
//   - maxDifference: see isSimilar.
func (c *canvas) removeSimilarBlocks(before *canvas, a *area, maxDifference int) {
	const size = 8
	for y := (a.y + size) &^ (size - 1); y < (a.y+a.height)&^(size-1); y += size {
		for x := (a.x + size) &^ (size - 1); x < (a.x+a.width)&^(size-1); x += size {
			block := area{x, y, size, size}
			color, ok := c.averageOfSimilar(before, &block, maxDifference)
			if !ok {
				continue
			}
			for j := range size {
				for row := c.row(&block, j); len(row) > 0; row = row[4:] {
					copy(row, color[:])
				}
			}
		}
	}
}

// averageOfSimilar returns the average color of a block before the frame, with the alpha value 0. The second result is
// false if a pixel changed much or is not opaque.
//
// Parameters:
//   - before: the canvas before the frame.
//   - block: the block.
//   - maxDifference: see isSimilar.
func (c *canvas) averageOfSimilar(before *canvas, block *area, maxDifference int) (color [4]byte, ok bool) {
	var sums [3]int
	for y := range block.height {
		p, q := before.row(block, y), c.row(block, y)
		for x := 0; x < len(p); x += 4 {
			if p[x+3] != 0xff || !isSimilar(p[x:x+4], q[x:x+4], maxDifference) {
				return color, false
			}
			for i := range sums {
				sums[i] += int(p[x+i])
			}
		}
	}
	for i, sum := range sums {
		color[i] = byte(sum / block.size())
	}
	return color, true
}
