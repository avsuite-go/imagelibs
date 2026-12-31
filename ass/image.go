// Ported from libass 0.17.5: ass_render.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>

package ass

import (
	"math"

	"github.com/avsuite-go/imagelibs/ass/internal/outline"
	"github.com/avsuite-go/imagelibs/ass/internal/raster"
)

// Image is a part of a picture. It has only one color. Do not change the pixels,
// because more than one image can use them.
type Image struct {
	X, Y          int // The position of the first pixel in the frame.
	Width, Height int
	Stride        int    // The distance between two rows in Pix.
	Pix           []byte // One byte for each pixel: 0 is empty, and 255 is fully covered.
	Color         Color
}

// newImage returns a part of a bitmap.
//
// Parameters:
//   - b: the bitmap.
//   - r: the part, relative to the bitmap.
//   - x, y: the position of the bitmap in the frame.
//   - color: the color.
func newImage(b *raster.Bitmap, r area, x, y int, color Color) Image {
	return Image{
		X: x + r.left, Y: y + r.top, Width: r.right - r.left, Height: r.bottom - r.top,
		Stride: b.Width, Pix: b.Pix[r.top*b.Width+r.left:], Color: color,
	}
}

// area is a rectangle.
type area struct{ left, top, right, bottom int }

// intersect returns the area that two rectangles have in common.
func (a area) intersect(b area) area {
	return area{max(a.left, b.left), max(a.top, b.top), min(a.right, b.right), min(a.bottom, b.bottom)}
}

// isEmpty tells if the rectangle has no pixels.
func (a area) isEmpty() bool { return a.left >= a.right || a.top >= a.bottom }

// overlaps tells if two rectangles have pixels in common.
func (a area) overlaps(b area) bool { return !a.intersect(b).isEmpty() }

// move returns the rectangle at another position.
func (a area) move(x, y int) area { return area{a.left + x, a.top + y, a.right + x, a.bottom + y} }

// split divides a rectangle into the parts that are outside of another one.
//
// Parameters:
//   - hole: the other rectangle.
func (a area) split(hole area) [4]area {
	left, right := max(hole.left, a.left), min(hole.right, a.right)
	return [4]area{
		{a.left, a.top, min(hole.left, a.right), a.bottom},
		{left, a.top, right, min(hole.top, a.bottom)},
		{left, max(hole.bottom, a.top), right, a.bottom},
		{max(hole.right, a.left), a.top, a.right, a.bottom},
	}
}

// painter collects the images of an event.
type painter struct {
	frame       area
	clip        area
	inverseClip bool
	images      []Image
}

// paint adds a bitmap.
//
// Parameters:
//   - b: the bitmap, or nil.
//   - x, y: the position of the run in the frame.
//   - left, right: the colors at the two sides of the border.
//   - border: the horizontal position in the frame where the color changes.
func (p *painter) paint(b *raster.Bitmap, x, y int, left, right Color, border int) {
	if b == nil {
		return
	}
	x, y = x+b.Left, y+b.Top
	full := area{0, 0, b.Width, b.Height}
	visible := full.intersect(p.frame.move(-x, -y))
	clip := p.clip.move(-x, -y)
	parts := [4]area{visible.intersect(clip)}
	if p.inverseClip {
		parts = full.split(clip)
	}
	for _, r := range parts {
		if r = r.intersect(visible); r.isEmpty() {
			continue
		}
		middle := min(max(border-x, r.left), r.right)
		if middle > r.left {
			p.images = append(p.images, newImage(b, area{r.left, r.top, middle, r.bottom}, x, y, left))
		}
		if middle < r.right {
			p.images = append(p.images, newImage(b, area{middle, r.top, r.right, r.bottom}, x, y, right))
		}
	}
}

// paintAll adds the pictures of all runs. The shadows are below the edges, and the
// edges are below the letters.
func (c *context) paintAll() []Image {
	const everywhere = 1000000 // The border is at the right side of all pictures.
	p := &painter{
		frame: area{0, 0, c.Width, c.Height}, clip: area{int(c.clip[0]), int(c.clip[1]), int(c.clip[2]), int(c.clip[3])},
		inverseClip: c.inverseClip,
	}
	if c.borderStyle != borderBackground {
		for _, r := range c.combined {
			p.paint(r.shadow, int(r.x), int(r.y), r.colors[3], 0, everywhere)
		}
	}
	for _, r := range c.combined {
		if r.karaoke != karaokeOutline || r.border > 0 {
			p.paint(r.edge, int(r.x), int(r.y), r.colors[2], 0, everywhere)
		}
	}
	for _, r := range c.combined {
		color, border := r.colors[0], everywhere
		switch r.karaoke {
		case karaokeSweep:
			border = int(r.border)
		case karaokeFill, karaokeOutline:
			if r.border <= 0 {
				color = r.colors[1]
			}
		}
		p.paint(r.letters, int(r.x), int(r.y), color, r.colors[1], border)
	}
	return c.clipImages(p.images)
}

// clipImages removes the parts of images that a drawing hides.
func (c *context) clipImages(images []Image) []Image {
	v := &c.vectorClip
	if v.text == "" {
		return images
	}
	s := c.shape(shapeKey{kind: shapeDrawing, drawing: v.text})
	if s == nil {
		return images
	}
	unit := drawingScale(v.scale)
	m := &outline.Matrix{{c.screenScaleX * unit, 0, 0}, {0, c.screenScaleY * unit, 0}, {0, 0, 1}}
	key, position, ok := quantize(m, s, &anchor{})
	if !ok {
		return images
	}
	var mask raster.Bitmap
	if b := c.bitmap(key); b != nil {
		mask = *b.Bitmap
		mask.Left += int(position.X)
		mask.Top += int(position.Y)
	}
	result := images[:0]
	for _, i := range images {
		old := area{i.X, i.Y, i.X + i.Width, i.Y + i.Height}
		r := area{mask.Left, mask.Top, mask.Left + mask.Width, mask.Top + mask.Height}.intersect(old)
		if v.inverse {
			if r.isEmpty() {
				result = append(result, i)
				continue
			}
			r = old
		} else if r.isEmpty() {
			continue
		}
		changed := raster.NewBitmap(r.left, r.top, r.right-r.left, r.bottom-r.top)
		for y := range changed.Height {
			copy(changed.Pix[y*changed.Width:][:changed.Width], i.Pix[(r.top-i.Y+y)*i.Stride+r.left-i.X:])
		}
		invert := byte(0)
		if v.inverse {
			invert = math.MaxUint8
		}
		changed.Overlap(&mask, func(row, other []byte) {
			for x, v := range other {
				row[x] = byte((int(row[x])*int(v^invert) + 255) >> 8)
			}
		})
		result = append(result, newImage(changed, area{0, 0, changed.Width, changed.Height}, r.left, r.top, i.Color))
	}
	return result
}
