// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/base/ftobjs.c, src/base/ftglyph.c and src/smooth/ftsmooth.c of FreeType 2.14.3.

package freetype

import (
	"errors"

	"github.com/avsuite-go/imagelibs/freetype/internal/autofit"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
	"github.com/avsuite-go/imagelibs/freetype/internal/outline"
	"github.com/avsuite-go/imagelibs/freetype/internal/raster"
	"github.com/avsuite-go/imagelibs/freetype/internal/stroke"
)

// ErrTooLarge tells that the picture of a glyph is too large.
var ErrTooLarge = errors.New("freetype: the picture of the glyph is too large")

type (
	// Metrics has the properties of a glyph.
	Metrics = font.Metrics
	// Bitmap is the picture of a glyph.
	Bitmap = font.Bitmap
	// Outline is the shape of a glyph.
	Outline = outline.Outline
	// Box is a rectangle that contains an outline.
	Box = outline.Box
	// Sink receives the lines and the curves of an outline.
	Sink = outline.Sink
)

// These flags are the properties of an outline.
const (
	FlagEvenOdd     = outline.FlagEvenOdd
	FlagReverseFill = outline.FlagReverseFill
	FlagOverlap     = outline.FlagOverlap
)

// Target is the type of picture that the hints are for.
type Target int

const (
	TargetNormal Target = iota // gray levels, with hints in the two directions
	TargetLight                // gray levels, with hints that change only the vertical direction
	TargetMono                 // only black and white
)

// hinterTarget has the values of Target for the automatic hinter.
var hinterTarget = [...]autofit.Target{TargetNormal: autofit.Normal, TargetLight: autofit.Light, TargetMono: autofit.Mono}

// LoadOptions tells how to load a glyph. The zero value uses the hints of the font.
type LoadOptions struct {
	Unscaled      bool // keep font units
	NoHinting     bool // do not move the points of the outline
	NoAutoHint    bool // do not use the automatic hinter
	ForceAutoHint bool // use the automatic hinter also if the font has hints
	NoBitmap      bool // do not use the pictures in the font
	Target        Target
}

// Glyph is a glyph at one size. It is independent of the font.
type Glyph struct {
	font.Glyph
	Advance Vector // the distance to the next glyph
	ppem    [2]int64
}

// Transform changes the outline and the advance.
//
// Parameters:
//   - m: the matrix.
//   - delta: the distance after the matrix.
func (g *Glyph) Transform(m Matrix, delta Vector) {
	g.Outline.Transform(&m)
	g.Outline.Translate(delta)
	g.Advance = g.Advance.Transform(&m)
}

// Clone returns an independent copy.
func (g *Glyph) Clone() *Glyph {
	c := *g
	c.Outline = *g.Outline.Clone()
	return &c
}

// Embolden makes the outline thicker. It does not change the metrics.
//
// Parameters:
//   - strength: the distance that the width and the height increase, in 1/64 pixel.
func (g *Glyph) Embolden(strength int64) error { return g.Outline.Embolden(strength) }

// StrokeBorder replaces the outline with one edge of a line that follows the outline. The line has round corners.
//
// Parameters:
//   - radius: half of the width of the line, in 1/64 pixel.
//   - inside: use the edge in the black area, and not the edge outside this area.
func (g *Glyph) StrokeBorder(radius int64, inside bool) error {
	if g.Bitmap != nil {
		return ErrGlyph
	}
	o, err := stroke.Border(&g.Outline, radius, inside)
	if err == nil {
		g.Outline = o
	}
	return err
}

// Render draws the glyph. If the font has a picture for the glyph, the result is this picture.
//
// Parameters:
//   - limit: report an error if the picture is much larger than the size of the font.
func (g *Glyph) Render(limit bool) (*Bitmap, error) {
	if g.Bitmap != nil {
		return g.Bitmap, nil
	}
	o := g.Outline.Clone()
	box := o.ControlBox()
	left, bottom := box.XMin>>6, box.YMin>>6
	right, top := (box.XMax+63)>>6, (box.YMax+63)>>6
	width, height := right-left, top-bottom
	const maxPosition = 0x1000000
	if width >= 0x10000 || height >= 0x10000 || min(left, bottom) < -maxPosition || max(right, top) >= maxPosition ||
		limit && (width > 10*g.ppem[0] || height > 10*g.ppem[1]) {
		return nil, ErrTooLarge
	}
	b := &Bitmap{Left: int(left), Top: int(top), Width: int(width), Height: int(height), Levels: 256}
	if width == 0 || height == 0 {
		return b, nil
	}
	b.Pix = make([]byte, width*height)
	o.Translate(fixed.Vector{X: -left << 6, Y: -bottom << 6})
	render := raster.Render
	if o.Flags&outline.FlagOverlap != 0 {
		if width*4 > 0x7FFF {
			return nil, ErrTooLarge
		}
		render = raster.RenderOverlap
	}
	if err := render(o, b.Pix, b.Width, b.Height, b.Width); err != nil {
		return nil, err
	}
	return b, nil
}
