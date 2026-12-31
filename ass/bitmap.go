// Ported from libass 0.17.5: ass_bitmap.c and ass_render.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>
// Copyright (C) 2011-2014 Yu Zhuohuang <yuzhuohuang@qq.com>

package ass

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/imagelibs/ass/internal/cmath"
	"github.com/avsuite-go/imagelibs/ass/internal/fixed"
	"github.com/avsuite-go/imagelibs/ass/internal/outline"
	"github.com/avsuite-go/imagelibs/ass/internal/raster"
)

// parts tells which parts of the letters are visible. The values are bits.
type parts uint8

const (
	partBox          parts = 1 << iota // The edge is a box.
	partEdge                           // There is an edge.
	partShadow                         // There is a shadow.
	partEdgeInside                     // The edge is also behind the letters.
	partShadowInside                   // The shadow is also behind the letters.
	partInside       = partEdgeInside | partShadowInside
)

// parts returns the visible parts of a glyph.
func (g *glyph) parts() (p parts) {
	letters := g.colors[0].Transparency()
	if g.borderStyle == borderBox {
		p |= partBox | partEdgeInside
	}
	if g.borderX != 0 || g.borderY != 0 {
		p |= partEdge
		if letters == 0 && g.colors[1].Transparency() == 0 && g.fade == 0 {
			p |= partEdgeInside
		}
	}
	if g.shadowX != 0 || g.shadowY != 0 {
		switch kind := g.karaoke.kind; {
		case kind == karaokeSweep || kind == karaokeOutline || letters != 0xFF || p&partBox != 0:
			p |= partShadow | partShadowInside
		case p&partEdge != 0:
			p |= partShadow
		}
	}
	return p
}

// bitmap returns the bitmap for a key, or nil if it is empty.
func (r *Renderer) bitmap(key bitmapKey) *numbered {
	return r.bitmaps.get(key, func() (*numbered, int) {
		m := key.matrix()
		change := (*outline.Outline).Transform
		if key.z != (outline.Vector{}) {
			change = (*outline.Outline).Project
		}
		var changed [2]*outline.Outline
		size := 0
		for i, o := range key.shape.outlines {
			var ok bool
			if changed[i], ok = change(o, m); !ok {
				changed[i] = &outline.Outline{}
			}
			const pointSize = 8
			size += pointSize*len(o.Points) + len(o.Segments)
		}
		const overhead = 300 // The approximate size of the data for an entry of the cache.
		b := r.rasterizer.Draw(changed[0], changed[1])
		if b == nil {
			return nil, size + overhead
		}
		r.count++
		return &numbered{b, r.count}, size + overhead + len(b.Pix)
	})
}

// numbered is a bitmap with a unique number.
type numbered struct {
	*raster.Bitmap
	number uint64
}

// placed is a bitmap with its position.
type placed struct {
	bitmap   *numbered // It can be nil.
	position outline.Vector
}

// drawing has the bitmaps of a glyph.
type drawing struct{ letters, edge placed }

// draw finds the bitmaps for a glyph.
//
// Parameters:
//   - g: the glyph.
//   - p: its visible parts.
//   - a: the rounding error of the run.
//   - left: receives the smallest horizontal coordinate if a color moves through the
//     glyph.
func (c *context) draw(g *glyph, p parts, a *anchor, left *int32) (d drawing) {
	if g.shape == nil || g.char == '\n' || g.skip {
		return d
	}
	placing := c.rotation(g)
	t := &g.transform
	full := apply(placing, t.scaleX, t.scaleY, 0, t.offsetY)
	if g.karaoke.kind == karaokeSweep {
		*left = g.shape.outlines[0].MinProjectedX(full, *left)
	}
	centered := *full
	key, position, ok := quantize(&centered, g.shape, a)
	if !ok {
		return d
	}
	d.letters = placed{c.bitmap(key), position}

	var edge *shape
	var m *outline.Matrix
	switch {
	case p&partBox != 0:
		if p&(partEdge|partShadow) == 0 {
			return d
		}
		edge, m = c.shape(shapeKey{kind: shapeBox}), c.boxMatrix(g, placing)
	case p&partEdge != 0:
		edgeKey, ok := c.edgeKey(g, &centered)
		if !ok {
			return d
		}
		if edgeKey.border == (outline.Vector{}) {
			d.edge = d.letters // The edge is too small.
			return d
		}
		edge, m = c.shape(edgeKey), full
		for i := range m {
			m[i][0] = math.Ldexp(m[i][0], -edgeKey.scaleX)
			m[i][1] = math.Ldexp(m[i][1], -edgeKey.scaleY)
		}
	}
	if edge == nil {
		return d
	}
	if key, position, ok = quantize(m, edge, a); ok {
		d.edge = placed{c.bitmap(key), position}
	}
	return d
}

// boxMatrix returns the transformation for the box of a glyph.
//
// Parameters:
//   - g: the glyph.
//   - placing: the transformation for the position and the rotation.
func (c *context) boxMatrix(g *glyph, placing *outline.Matrix) *outline.Matrix {
	const pixel = 64
	// The original program uses the scale two times for the size of the box.
	scaleX, scaleY := g.scaleX*g.enlargement, g.scaleY*g.enlargement
	borderX := max(64*g.borderX*c.borderScaleX/c.aspect*scaleX, pixel)
	borderY := max(64*g.borderY*c.borderScaleY*scaleY, pixel)
	width := float64(float64(g.gap+g.advance.X) * scaleX)
	height := float64(float64(g.ascent+g.descent) * scaleY)
	return apply(placing, (width+float64(2*borderX))/pixel, (height+float64(2*borderY))/pixel,
		-borderX, -borderY-float64(g.ascent))
}

// edgeKey returns the key for the edge of a glyph. It returns false if the edge is
// too large.
//
// Parameters:
//   - g: the glyph.
//   - m: the transformation after the function quantize.
func (c *context) edgeKey(g *glyph, m *outline.Matrix) (key shapeKey, ok bool) {
	const strokePrecision = 16
	t := &g.transform
	borderX := 64 * c.borderScaleX * g.borderX / t.scaleX / c.aspect
	borderY := 64 * c.borderScaleY * g.borderY / t.scaleY
	b := newBox(&g.shape.bounds, borderX+boxMargin, borderY+boxMargin)

	// Find the largest change of the size, because it also applies to the error of the edge.
	xx, xy := math.Abs(m[0][0]), math.Abs(m[0][1])
	yx, yy := math.Abs(m[1][0]), math.Abs(m[1][1])
	zx, zy := math.Abs(m[2][0]), math.Abs(m[2][1])
	nearest := m[2][2] - float64(zx*b.width) - float64(zy*b.height)
	w := 1 / max(nearest, m[2][2]/maxDepthRatio)
	limitX := float64(xx*b.width) + float64(xy*b.height)
	limitY := float64(yx*b.width) + float64(yy*b.height)
	ratio := max(limitX, limitY) * w
	w *= strokePrecision / positionPrecision
	key = shapeKey{kind: shapeEdge, inner: g.shape}
	_, key.scaleX = math.Frexp(w * (max(xx, yx) + float64(zx*ratio)))
	_, key.scaleY = math.Frexp(w * (max(xy, yy) + float64(zy*ratio)))
	borderX, borderY = math.Ldexp(borderX, key.scaleX), math.Ldexp(borderY, key.scaleY)
	if !(borderX < outline.Max && borderY < outline.Max) {
		return key, false
	}
	key.border = outline.Vector{
		X: int32(fixed.Round(borderX / strokePrecision)), Y: int32(fixed.Round(borderY / strokePrecision)),
	}
	return key, true
}

// filter has the effects for the bitmap of a run.
type filter struct {
	parts        parts
	boxBlur      int32
	blurX, blurY int32          // The numbers of steps for the radius.
	shadow       outline.Vector // In 1/64 pixel.
}

// blurPrecision is the permitted error of the blur, relative to the range of the
// values.
const blurPrecision = 1.0 / 256

// blurScale converts a radius in pixels for the logarithmic scale of the steps.
const blurScale = 64 * blurPrecision / positionPrecision

// blurSteps rounds a radius.
//
// Parameters:
//   - radius: the radius in pixels.
//
// Results: the number of steps, and the bits that have no effect on the position of
// a shadow with this radius.
func blurSteps(radius float64) (count, mask int32) {
	radius = float64(radius * blurScale)
	_, exponent := math.Frexp((1 + radius) * (positionPrecision / 2))
	return int32(fixed.Round(math.Log1p(radius) / blurPrecision)), int32(uint32(1)<<exponent - 1)
}

// blurVariance returns the square of the radius for a number of steps.
func blurVariance(count int32) float64 {
	radius := math.Expm1(blurPrecision*float64(count)) / blurScale
	return radius * radius
}

// newFilter returns the effects for a glyph.
//
// Parameters:
//   - g: the glyph.
//   - p: its visible parts.
func (c *context) newFilter(g *glyph, p parts) filter {
	f := filter{parts: p, boxBlur: g.boxBlur}
	// A transparent edge with this radius reaches the lowest visible value.
	radius := 2 / math.Sqrt(cmath.Log(256))
	var maskX, maskY int32
	f.blurX, maskX = blurSteps(g.blur * (c.blurScaleX * radius))
	f.blurY, maskY = blurSteps(g.blur * (c.blurScaleY * radius))
	if p&partShadow != 0 {
		f.shadow.X = (fixed.D6(g.shadowX*c.borderScaleX) + maskX>>1) &^ maskX
		f.shadow.Y = (fixed.D6(g.shadowY*c.borderScaleY) + maskY>>1) &^ maskY
	}
	return f
}

// combined is the picture of a run.
type combined struct {
	filter   filter
	colors   [4]Color
	karaoke  karaokeKind
	border   int32 // The horizontal position where the color changes.
	left     int32 // The smallest horizontal coordinate in 1/64 pixel.
	x, y     int32
	drawings []drawing
	*layers
}

// layers has the bitmaps of a run. A bitmap is nil if it is empty.
type layers struct{ letters, edge, shadow *raster.Bitmap }

// combine draws all runs.
//
// Parameters:
//   - x, y: the position of the text in pixels.
func (c *context) combine(x, y float64) {
	x = float64(x * c.aspect)
	var run *combined
	var a anchor
	for i := range c.glyphs {
		g := &c.glyphs[i]
		if g.startsRun {
			run = nil
		}
		if g.skip {
			continue
		}
		for ; g != nil; g = g.next {
			p := g.parts()
			if run == nil {
				run = &combined{
					filter: c.newFilter(g, p), colors: g.colors, karaoke: g.karaoke.kind, border: g.karaoke.duration,
					left: outline.Max, x: math.MaxInt32, y: math.MaxInt32,
				}
				for j := range run.colors {
					run.colors[j].fade(g.fade)
				}
				c.combined = append(c.combined, run)
			}
			g.position.X = fixed.D6(x + float64(fixed.FromD6(g.position.X)*c.aspect))
			g.position.Y += fixed.D6(y)
			if len(run.drawings) == 0 {
				a = anchor{}
			}
			d := c.draw(g, p, &a, &run.left)
			if d.letters.bitmap == nil && d.edge.bitmap == nil {
				continue
			}
			if d.letters.bitmap == nil {
				d.letters.position = d.edge.position
			}
			if d.edge.bitmap == nil {
				d.edge.position = d.letters.position
			}
			run.drawings = append(run.drawings, d)
			run.x, run.y = min(run.x, d.letters.position.X), min(run.y, d.letters.position.Y)
		}
	}
	for _, run := range c.combined {
		if len(run.drawings) == 0 {
			run.layers = &layers{}
			continue
		}
		if run.karaoke == karaokeSweep {
			run.border = int32(math.Round(fixed.FromD6(run.left) + float64(fixed.FromD6(run.border)*c.aspect)))
		}
		for i := range run.drawings {
			for _, p := range [...]*outline.Vector{&run.drawings[i].letters.position, &run.drawings[i].edge.position} {
				p.X -= run.x
				p.Y -= run.y
			}
		}
		run.layers = c.layers.get(run.key(), run.build)
	}
}

// key returns a text that identifies the layers.
func (r *combined) key() string {
	f := &r.filter
	key := []byte{byte(f.parts), byte(f.boxBlur)}
	add := func(values ...int32) {
		for _, v := range values {
			key = binary.LittleEndian.AppendUint32(key, uint32(v))
		}
	}
	add(f.blurX, f.blurY, f.shadow.X, f.shadow.Y)
	for i := range r.drawings {
		for _, p := range [...]*placed{&r.drawings[i].letters, &r.drawings[i].edge} {
			number := uint64(0)
			if p.bitmap != nil {
				number = p.bitmap.number
			}
			key = binary.LittleEndian.AppendUint64(key, number)
			add(p.position.X, p.position.Y)
		}
	}
	return string(key)
}

// build makes the layers. It also returns their size.
func (r *combined) build() (*layers, int) {
	f := &r.filter
	l := &layers{
		letters: r.merge(func(d *drawing) *placed { return &d.letters }),
		edge:    r.merge(func(d *drawing) *placed { return &d.edge }),
	}
	if f.parts&partEdge == 0 || f.parts&partBox != 0 {
		f.blur(l.letters) // Without an edge, the letters are not sharp.
	}
	f.blur(l.edge)
	if f.parts&partInside == 0 {
		cutOut(l.edge, l.letters)
	}
	if f.parts&partShadow != 0 {
		switch {
		case f.parts&partEdge != 0:
			l.shadow = l.edge.Clone()
			if f.parts&partInside == partEdgeInside {
				cutOut(l.shadow, l.letters)
			}
		case f.parts&partBox != 0:
			l.shadow, l.edge = l.edge, nil
		default:
			l.shadow = l.letters.Clone()
		}
		if l.shadow != nil {
			l.shadow.Left += int(f.shadow.X >> 6)
			l.shadow.Top += int(f.shadow.Y >> 6)
			l.shadow.Shift(int(f.shadow.X&63), int(f.shadow.Y&63))
		}
	}
	if f.parts&partInside == partShadowInside {
		cutOut(l.edge, l.letters)
	}
	const overhead = 200
	size := overhead * (1 + len(r.drawings))
	for _, b := range [...]*raster.Bitmap{l.letters, l.edge, l.shadow} {
		if b != nil {
			size += len(b.Pix)
		}
	}
	return l, size
}

// cutOut removes the letters from an edge or a shadow. Each bitmap can be nil.
func cutOut(edge, letters *raster.Bitmap) {
	if edge != nil && letters != nil {
		edge.CutOut(letters)
	}
}

// blur makes a bitmap less sharp. The bitmap can be nil.
func (f *filter) blur(b *raster.Bitmap) {
	if b == nil {
		return
	}
	const smallest = 0.001
	if x, y := blurVariance(f.blurX), blurVariance(f.blurY); x > smallest || y > smallest {
		b.GaussianBlur(x, y)
	}
	b.BoxBlur(int(f.boxBlur))
}

// margin returns the space that the box blur needs at each side. After some passes,
// the values at the edge are too small to become visible.
func (f *filter) margin() int {
	switch {
	case f.boxBlur <= 3:
		return int(f.boxBlur)
	case f.boxBlur <= 7:
		return 4
	}
	return 5
}

// merge puts the bitmaps of all glyphs into one new bitmap. The result is nil if
// there is no bitmap.
//
// Parameters:
//   - part: returns the letters or the edge of a glyph.
func (r *combined) merge(part func(*drawing) *placed) *raster.Bitmap {
	bounds, count := outline.EmptyRect, 0
	var bitmaps []raster.Bitmap
	for i := range r.drawings {
		if p := part(&r.drawings[i]); p.bitmap != nil {
			b := *p.bitmap.Bitmap
			b.Left += int(p.position.X)
			b.Top += int(p.position.Y)
			bitmaps = append(bitmaps, b)
			bounds.Union(b.Bounds())
			count++
		}
	}
	margin := r.filter.margin()
	switch {
	case count == 0:
		return nil
	case count == 1 && margin == 0:
		return bitmaps[0].Clone()
	}
	width, height := int(bounds.MaxX-bounds.MinX)+2*margin, int(bounds.MaxY-bounds.MinY)+2*margin
	if int64(width)*int64(height) > raster.MaxSize {
		return nil
	}
	result := raster.NewBitmap(int(bounds.MinX)-margin, int(bounds.MinY)-margin, width, height)
	for i := range bitmaps {
		result.Add(&bitmaps[i])
	}
	return result
}
