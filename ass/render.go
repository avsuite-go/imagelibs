// Ported from libass 0.17.5: ass_render.c and ass_render_api.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>

package ass

import (
	"cmp"
	"math"
	"slices"

	"github.com/avsuite-go/imagelibs/ass/internal/fixed"
	"github.com/avsuite-go/imagelibs/ass/internal/outline"
	"github.com/avsuite-go/imagelibs/ass/internal/raster"
)

// Config has the properties of the video.
type Config struct {
	Width, Height int // The size of the frame.

	// The size of the video before a change of its size. The renderer uses it for the
	// width of the blur, and for the width of the edges if the script does not scale them.
	// It can be 0.
	StorageWidth, StorageHeight int

	// The width of a pixel divided by its height. If it is 0, the renderer calculates it
	// from the size of the frame and the storage size.
	PixelAspect float64

	Simple bool // Use one glyph for each character, without the functions of the fonts.
}

// Renderer draws the events of a track. Do not use a Renderer in two goroutines at
// the same time.
type Renderer struct {
	Config
	track  *Track
	engine Engine
	now    int64

	aspect                     float64 // The width of a pixel divided by its height.
	screenScaleX, screenScaleY float64 // The size of one unit of the script in pixels.
	blurScaleX, blurScaleY     float64
	borderScaleX, borderScaleY float64

	fonts      map[FontRequest]*font
	shapes     cache[shapeKey, *shape]
	bitmaps    cache[bitmapKey, *numbered]
	layers     cache[string, *layers]
	rasterizer raster.Rasterizer
	count      uint64       // The number of bitmaps.
	places     map[int]area // The place of each event in the last frame.
}

// NewRenderer returns a renderer.
//
// Parameters:
//   - track: the script. You can add events later. If its field PlayResX or PlayResY is
//     0, the function selects a value.
//   - engine: finds the fonts and arranges the text.
//   - config: the properties of the video.
func NewRenderer(track *Track, engine Engine, config Config) *Renderer {
	const megabyte = 1 << 20
	track.setResolution()
	r := &Renderer{
		Config: config, track: track, engine: engine,
		fonts:   map[FontRequest]*font{},
		shapes:  newCache[shapeKey, *shape](10000),
		bitmaps: newCache[bitmapKey, *numbered](128 * megabyte),
		layers:  newCache[string, *layers](64 * megabyte),
		places:  map[int]area{},
	}
	width, height := r.layoutSize()
	r.aspect = config.PixelAspect
	hasLayout := track.LayoutResX > 0 && track.LayoutResY > 0
	if r.aspect == 0 || hasLayout {
		r.aspect = 1
		if config.Width != 0 && config.Height != 0 && (hasLayout || config.StorageWidth != 0 && config.StorageHeight != 0) {
			r.aspect = float64(config.Width) / float64(config.Height) / (float64(width) / float64(height))
		}
	}
	r.screenScaleX = float64(config.Width) / float64(track.PlayResX)
	r.screenScaleY = float64(config.Height) / float64(track.PlayResY)
	r.blurScaleX = float64(config.Width) / float64(width)
	r.blurScaleY = float64(config.Height) / float64(height)
	r.borderScaleX, r.borderScaleY = r.blurScaleX, r.blurScaleY
	if track.ScaledBorders {
		r.borderScaleX, r.borderScaleY = r.screenScaleX, r.screenScaleY
	}
	return r
}

// layoutSize returns the size of the video that the script was made for.
func (r *Renderer) layoutSize() (width, height int) {
	t := r.track
	aspect := r.PixelAspect
	switch {
	case t.LayoutResX > 0 && t.LayoutResY > 0:
		return t.LayoutResX, t.LayoutResY
	case r.StorageWidth > 0 && r.StorageHeight > 0:
		return r.StorageWidth, r.StorageHeight
	case aspect <= 0 || aspect == 1 || r.Width == 0 || r.Height == 0:
		return t.PlayResX, t.PlayResY
	case aspect > 1:
		return max(1, int(math.Round(float64(t.PlayResY*r.Width/r.Height)/aspect))), t.PlayResY
	}
	return t.PlayResX, max(1, int(math.Round(float64(t.PlayResX*r.Height/r.Width)*aspect)))
}

// toScreenX converts a horizontal position of the script to pixels. The unit of the
// result is the width of a square pixel.
func (r *Renderer) toScreenX(x float64) float64 {
	return x * float64(r.Width) / r.aspect / float64(r.track.PlayResX)
}

// toScreenY converts a vertical position of the script to pixels.
func (r *Renderer) toScreenY(y float64) float64 {
	return y * float64(r.Height) / float64(r.track.PlayResY)
}

// picture has the images of an event.
type picture struct {
	event  int
	images []Image
	place  area
	fixed  bool // The event does not move away from other events.
	down   bool // The event moves down if there is no space.
}

// Render returns the images for a time. The first image is the lowest one.
//
// Parameters:
//   - now: the time in milliseconds.
func (r *Renderer) Render(now int64) []Image {
	if r.Width == 0 && r.Height == 0 {
		return nil
	}
	r.now = now
	r.layers.startFrame()
	r.bitmaps.startFrame()
	r.shapes.startFrame()
	var pictures []*picture
	for i := range r.track.Events {
		if e := &r.track.Events[i]; e.Start <= now && now < e.Start+e.Duration {
			if p := r.renderEvent(e); p != nil {
				p.event = i
				pictures = append(pictures, p)
			}
		}
	}
	event := func(p *picture) *Event { return &r.track.Events[p.event] }
	slices.SortStableFunc(pictures, func(a, b *picture) int {
		return cmp.Or(cmp.Compare(event(a).Layer, event(b).Layer), cmp.Compare(event(a).Order, event(b).Order))
	})
	var images []Image
	for start, end := 0, 0; start < len(pictures); start = end {
		for end < len(pictures) && event(pictures[end]).Layer == event(pictures[start]).Layer {
			end++
		}
		r.separate(pictures[start:end])
	}
	for _, p := range pictures {
		for _, i := range p.images {
			if i.Color.Transparency() != 0xFF && i.Width > 0 && i.Height > 0 {
				images = append(images, i)
			}
		}
	}
	return images
}

// renderEvent draws an event. It returns nil if there is nothing to draw.
//
// Parameters:
//   - event: the event.
func (r *Renderer) renderEvent(event *Event) *picture {
	if event.Style >= len(r.track.Styles) {
		return nil
	}
	c := r.newContext(event)
	if !c.readText() || len(c.glyphs) == 0 {
		return nil
	}
	c.splitStyles()
	c.arrange()
	c.addShapes()
	c.placeInOneLine()

	first := func(a, b int32) float64 { return float64(cmp.Or(a, b)) }
	marginLeft := c.toScreenX(first(event.MarginL, c.style.MarginL))
	marginRight := first(event.MarginR, c.style.MarginR)
	space := c.toScreenX(float64(r.track.PlayResX)-marginRight) - marginLeft
	c.wrap(space)
	c.placeKaraoke()
	c.reorder()
	c.placeInOrder()
	c.alignLines(space)
	bounds := c.bounds()
	c.shearBaseline()
	x, y := c.position(&bounds, marginLeft, first(event.MarginV, c.style.MarginV))
	c.finishClip()
	c.setOrigins(&bounds, x, y)
	c.combine(x, y)

	p := &picture{images: c.paintAll(), fixed: c.fixedPlace, down: c.alignment.vertical() != AlignBottom}
	p.place.top = int(y - c.lines[0].ascent - float64(c.borders.top))
	p.place.bottom = p.place.top + int(c.height+float64(c.borders.bottom)+float64(c.borders.top))
	p.place.left = int(float64((x+bounds.left)*c.aspect) - float64(c.borders.x) + 0.5)
	p.place.right = p.place.left + int(float64((bounds.right-bounds.left)*c.aspect)+float64(2*c.borders.x)+0.5)
	if c.borderStyle == borderBackground {
		c.addBackground(p)
	}
	return p
}

// textBounds is the area of the text in pixels, relative to its position.
type textBounds struct{ left, top, right, bottom float64 }

// bounds returns the area of the text.
func (c *context) bounds() textBounds {
	const far = 32000
	b := textBounds{left: far, right: -far, top: -c.lines[0].ascent}
	b.bottom = b.top + c.height
	for i := range c.glyphs {
		if g := &c.glyphs[i]; !g.skip {
			left := fixed.FromD6(g.position.X)
			b.left, b.right = min(b.left, left), max(b.right, left+fixed.FromD6(g.clusterAdvance.X))
		}
	}
	return b
}

// anchor returns the point of the text that the position of the event refers to.
//
// Parameters:
//   - alignment: selects the point.
func (b *textBounds) anchor(alignment Alignment) (x, y float64) {
	switch alignment.horizontal() {
	case AlignLeft:
		x = b.left
	case AlignCenter:
		x = (b.right + b.left) / 2
	case AlignRight:
		x = b.right
	}
	switch alignment.vertical() {
	case AlignTop:
		y = b.top
	case AlignMiddle:
		y = (b.bottom + b.top) / 2
	case AlignBottom:
		y = b.bottom
	}
	return x, y
}

// position returns the position of the text in pixels.
//
// Parameters:
//   - bounds: the area of the text.
//   - left: the space at the left side in pixels.
//   - margin: the space above or below the text, in the coordinate system of the
//     script.
func (c *context) position(bounds *textBounds, left, margin float64) (x, y float64) {
	isPlaced := c.motion&motionPlaced != 0
	if isPlaced {
		anchorX, anchorY := bounds.anchor(c.alignment)
		x, y = c.toScreenX(c.positionX)-anchorX, c.toScreenY(c.positionY)-anchorY
	}
	switch {
	case c.motion&motionHorizontal != 0 && c.reverse:
		x = c.toScreenX(c.shift) - (bounds.right - bounds.left)
	case c.motion&motionHorizontal != 0:
		x = c.toScreenX(float64(c.track.PlayResX) - c.shift)
	case !isPlaced:
		x = left
	}
	switch vertical := c.alignment.vertical(); {
	case c.motion&motionVertical != 0 && c.reverse:
		y = c.toScreenY(float64(c.scrollY0)+c.shift) - bounds.bottom
	case c.motion&motionVertical != 0:
		y = c.toScreenY(float64(c.scrollY1)-c.shift) - bounds.top
	case isPlaced:
	case vertical == AlignTop:
		y = c.toScreenY(margin) + c.lines[0].ascent
	case vertical == AlignMiddle:
		y = c.toScreenY(float64(c.track.PlayResY)/2) - float64((bounds.bottom+bounds.top)/2)
	default:
		y = c.toScreenY(float64(c.track.PlayResY)-margin) - c.height + c.lines[0].ascent
	}
	return x, y
}

// finishClip converts the visible area to pixels.
func (c *context) finishClip() {
	x := func(v int32) int32 {
		return int32(math.Round(float64(v) * float64(c.Width) / float64(c.track.PlayResX)))
	}
	y := func(v int32) int32 { return int32(math.Round(c.toScreenY(float64(v)))) }
	c.clip = [4]int32{
		max(x(c.clip[0]), 0), max(y(c.clip[1]), 0), min(x(c.clip[2]), int32(c.Width)), min(y(c.clip[3]), int32(c.Height)),
	}
	if c.motion&motionVertical != 0 {
		c.clip[1], c.clip[3] = max(c.clip[1], y(c.scrollY0)), min(c.clip[3], y(c.scrollY1))
	}
}

// setOrigins calculates the position of each glyph relative to the center of the
// rotation.
//
// Parameters:
//   - bounds: the area of the text.
//   - x, y: the position of the text.
func (c *context) setOrigins(bounds *textBounds, x, y float64) {
	var centerX, centerY float64
	if c.hasOrigin {
		centerX, centerY = c.toScreenX(c.originX), c.toScreenY(c.originY)
	} else {
		anchorX, anchorY := bounds.anchor(c.alignment)
		centerX, centerY = x+anchorX, y+anchorY
	}
	for i := range c.glyphs {
		for g := &c.glyphs[i]; g != nil; g = g.next {
			g.origin = outline.Vector{
				X: g.position.X + fixed.D6(x-centerX+float64(g.shadowX*c.borderScaleX/c.aspect)),
				Y: g.position.Y + fixed.D6(y-centerY+float64(g.shadowY*c.borderScaleY)),
			}
		}
	}
}

// addBackground adds one box behind all lines.
//
// Parameters:
//   - p: the picture of the event.
func (c *context) addBackground(p *picture) {
	margin := func(shadow, scale float64) int { return int(math.Round(max(shadow, 0) * scale)) }
	x, y := margin(c.shadowX, c.borderScaleX), margin(c.shadowY, c.borderScaleY)
	r := area{p.place.left - x, p.place.top - y, p.place.right + x, p.place.bottom + y}.intersect(area{0, 0, c.Width, c.Height})
	if r.isEmpty() {
		return
	}
	b := raster.NewBitmap(r.left, r.top, r.right-r.left, r.bottom-r.top)
	for i := range b.Pix {
		b.Pix[i] = math.MaxUint8
	}
	color := c.colors[3]
	color.fade(c.fade)
	p.images = slices.Insert(p.images, 0, newImage(b, area{0, 0, b.Width, b.Height}, r.left, r.top, color))
}

// separate moves the events of a layer so that they do not overlap. An event that
// was visible in the last frame keeps its place.
//
// Parameters:
//   - pictures: the events in their order.
func (r *Renderer) separate(pictures []*picture) {
	var used []area
	add := func(a area) {
		used = append(used, a)
		slices.SortStableFunc(used, func(a, b area) int { return cmp.Compare(a.top, b.top) })
	}
	canMove := func(p *picture) bool {
		return !p.fixed && p.place.bottom != p.place.top && p.place.right != p.place.left
	}
	kept := map[*picture]bool{}
	for _, p := range pictures {
		place, ok := r.places[p.event]
		if !canMove(p) || !ok {
			continue
		}
		if place.bottom-place.top != p.place.bottom-p.place.top || slices.ContainsFunc(used, place.overlaps) {
			continue
		}
		kept[p] = true
		used = append(used, place)
		p.moveDown(place.top-p.place.top, r.Height)
	}
	slices.SortStableFunc(used, func(a, b area) int { return cmp.Compare(a.top, b.top) })
	for _, p := range pictures {
		if !canMove(p) || kept[p] {
			continue
		}
		shift := 0
		for i := range used {
			other := used[i]
			if !p.down {
				other = used[len(used)-1-i]
			}
			if !p.place.move(0, shift).overlaps(other) {
				continue
			}
			if p.down {
				shift = other.bottom - p.place.top
			} else {
				shift = other.top - p.place.bottom
			}
		}
		add(p.place.move(0, shift))
		p.moveDown(shift, r.Height)
		r.places[p.event] = p.place
	}
}

// moveDown moves the event and removes the parts outside of the frame.
//
// Parameters:
//   - distance: the distance in pixels. It is negative if the event moves up.
//   - height: the height of the frame.
func (p *picture) moveDown(distance, height int) {
	if distance == 0 {
		return
	}
	p.place = p.place.move(0, distance)
	for n := range p.images {
		i := &p.images[n]
		i.Y += distance
		if hidden := min(max(-i.Y, 0), i.Height); hidden > 0 {
			i.Height -= hidden
			i.Pix = i.Pix[min(hidden*i.Stride, len(i.Pix)):]
			i.Y += hidden
		}
		i.Height = max(min(i.Height, height-i.Y), 0)
	}
}
