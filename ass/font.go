// Ported from libass 0.17.5: ass_cache.c and ass_font.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>

package ass

import (
	"slices"

	"github.com/avsuite-go/imagelibs/ass/internal/outline"
)

// maxFaces is the largest number of fonts that replace each other.
const maxFaces = 10

// firstRotated is the first character that is upright in vertical text.
const firstRotated = 0x02F1

// font is the result of a request. It has more than one face if the first one does
// not have all characters.
type font struct {
	request FontRequest
	faces   []Face
}

// openFont returns the font for a request, or nil.
func (r *Renderer) openFont(request FontRequest) *font {
	f, ok := r.fonts[request]
	if !ok {
		f = &font{request: request}
		if f.addFace(r.engine, 0) < 0 {
			f = nil
		}
		r.fonts[request] = f
	}
	return f
}

// addFace adds a face that has a character. It returns the index of the face, or -1
// if there is no such face.
//
// Parameters:
//   - engine: finds the face.
//   - char: the character, or 0.
func (f *font) addFace(engine Engine, char rune) int {
	if len(f.faces) == maxFaces {
		return -1
	}
	face := engine.Select(f.request, char)
	if face == nil {
		return -1
	}
	if i := slices.Index(f.faces, face); i >= 0 {
		return i
	}
	f.faces = append(f.faces, face)
	return len(f.faces) - 1
}

// find returns the face and the glyph for a character. The glyph is 0 if no font has
// the character.
//
// Parameters:
//   - engine: finds more faces.
//   - char: the character.
func (f *font) find(engine Engine, char rune) (face, index int) {
	const firstPrintable = 0x20
	if char < firstPrintable {
		return 0, 0
	}
	for i, face := range f.faces {
		if index := face.Index(char, false); index != 0 {
			return i, index
		}
	}
	face = f.addFace(engine, char)
	if face < 0 {
		return 0, 0
	}
	return face, f.faces[face].Index(char, true)
}

// shape is an outline and its dimensions. An edge has two outlines: the outer side
// and the inner side.
type shape struct {
	outlines [2]*outline.Outline
	bounds   outline.Rect
	advance  int32
	ascent   int32
	descent  int32
}

// shapeKey identifies a shape. Only the fields for its kind have a value.
type shapeKey struct {
	kind shapeKind

	// These fields are for shapeGlyph.
	font                 *font
	face, index          int
	rotated              bool
	underline, strikeOut bool

	drawing string // This field is for shapeDrawing.

	// These fields are for shapeEdge. The scale makes the error of the edge small enough.
	inner          *shape
	scaleX, scaleY int // The exponents of powers of 2.
	border         outline.Vector
}

// shapeKind is the type of a shape.
type shapeKind uint8

const (
	shapeGlyph shapeKind = iota
	shapeDrawing
	shapeEdge
	shapeBox // A square with a width of one pixel.
)

// shape returns the shape for a key, or nil if there is no such shape.
func (r *Renderer) shape(key shapeKey) *shape {
	return r.shapes.get(key, func() (*shape, int) {
		s := key.build()
		if s == nil {
			return nil, 1
		}
		s.bounds = outline.EmptyRect
		for i, o := range s.outlines {
			if o == nil {
				s.outlines[i] = &outline.Outline{}
			}
			s.bounds.Union(s.outlines[i].Bounds())
		}
		if s.bounds.MinX > s.bounds.MaxX || s.bounds.MinY > s.bounds.MaxY {
			s.bounds = outline.Rect{}
		}
		return s, 1
	})
}

// build makes the shape. It returns nil if the shape has an error.
func (k *shapeKey) build() *shape {
	const strokePrecision = 16 // The unit of the border, and the permitted error of the edge.
	switch k.kind {
	case shapeGlyph:
		return k.buildGlyph()
	case shapeDrawing:
		o, bounds, ok := parseDrawing(k.drawing)
		if !ok {
			return nil
		}
		return &shape{outlines: [2]*outline.Outline{o}, advance: bounds.MaxX - bounds.MinX, ascent: bounds.MaxY - bounds.MinY}
	case shapeEdge:
		inner := k.inner.outlines[0]
		if k.border == (outline.Vector{}) || len(inner.Points) == 0 {
			return &shape{}
		}
		scaled, ok := inner.Scale(k.scaleX, k.scaleY)
		if !ok {
			return nil
		}
		edge, ok := scaled.Stroke(k.border.X*strokePrecision, k.border.Y*strokePrecision, strokePrecision)
		if !ok {
			return nil
		}
		return &shape{outlines: edge}
	}
	o := &outline.Outline{}
	o.AddRect(0, 0, 64, 64)
	return &shape{outlines: [2]*outline.Outline{o}}
}

// buildGlyph makes the shape of a glyph and its lines.
func (k *shapeKey) buildGlyph() *shape {
	face := k.font.faces[k.face]
	info, request := face.Info(), &k.font.request
	const (
		minSlant        = 55  // A request with less slant accepts an upright font.
		minWeightChange = 150 // A smaller difference of the weight has no effect.
	)
	g, ok := face.Glyph(k.index, !info.Bold && int32(request.Weight) > int32(info.Weight)+minWeightChange,
		!info.Italic && int32(request.Slant) > minSlant)
	if !ok {
		return nil
	}
	s := &shape{advance: g.Advance, ascent: info.Ascent, descent: info.Descent}
	if k.rotated {
		s.advance = g.LinearAdvance
	}
	o := &outline.Outline{}
	for _, contour := range g.Contours {
		if !o.AddContour(contour) {
			return nil
		}
	}
	if k.rotated && len(o.Points) > 0 {
		descent := info.TypographicDescent
		if !o.Rotate90(outline.Vector{X: g.Height + descent, Y: -descent}) {
			return nil
		}
	}
	if s.advance > 0 {
		for _, line := range [...]struct {
			visible bool
			Decoration
		}{{k.underline, info.Underline}, {k.strikeOut, info.StrikeOut}} {
			if !line.visible || line.Thickness <= 0 {
				continue
			}
			// The line must have the same direction as the glyph.
			first := -line.Position - line.Thickness>>1
			last := first + line.Thickness
			if !g.Clockwise {
				first, last = last, first
			}
			o.AddRect(0, first, s.advance, last)
		}
	}
	s.outlines[0] = o
	return s
}
