// Ported from libass 0.17.5: ass_render.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>

package ass

import (
	"math"

	"github.com/avsuite-go/imagelibs/ass/internal/fixed"
	"github.com/avsuite-go/imagelibs/ass/internal/outline"
)

// The renderer rounds the transformation of each glyph, thus the cache can use one
// bitmap for glyphs with almost equal transformations. The rounding depends on the
// size of the glyph: the error in the picture is always similar.

const (
	positionPrecision = 8.0 // The approximate error of a point in 1/64 pixel.
	maxDepthRatio     = 16  // The limit for the change of the size by the perspective.
	subpixelBits      = 3   // The position has 8 steps in one pixel.
	subpixels         = 1 << subpixelBits
)

// box has the center and half of the size of a rectangle around an outline.
type box struct{ x, y, width, height float64 }

// newBox returns the box for a rectangle. The margin is the additional distance to
// all sides.
func newBox(r *outline.Rect, marginX, marginY float64) box {
	return box{
		float64(r.MinX+r.MaxX) / 2, float64(r.MinY+r.MaxY) / 2,
		float64(float64(r.MaxX-r.MinX)/2) + marginX, float64(float64(r.MaxY-r.MinY)/2) + marginY,
	}
}

// boxMargin is the margin of the boxes in 1/64 pixel. It prevents a division by 0.
const boxMargin = 64

// bitmapKey identifies the bitmap of a shape. All fields of the transformation are
// numbers of steps.
type bitmapKey struct {
	shape   *shape
	offset  outline.Vector // The position in a pixel.
	x, y, z outline.Vector // The rows of the matrix without the last column.
}

// largest returns the largest sum of a row, which controls the steps of the row z.
func (k *bitmapKey) largest() float64 {
	sum := func(v outline.Vector) int32 { return max(v.X, -v.X) + max(v.Y, -v.Y) }
	return float64(max(sum(k.x), sum(k.y)))
}

// steps converts two numbers to numbers of steps. It returns false if they are too
// large.
func steps(x, y float64) (v outline.Vector, ok bool) {
	const limit = 1000000
	if !(math.Abs(x) < limit && math.Abs(y) < limit) {
		return v, false
	}
	return outline.Vector{X: int32(fixed.Round(x)), Y: int32(fixed.Round(y))}, true
}

// anchor is the rounding error of the first glyph of a run. The other glyphs have
// the same error, thus the distances between them stay correct.
type anchor struct {
	x, y float64
	set  bool
}

// quantize rounds a transformation.
//
// Parameters:
//   - m: the transformation. The function moves the origins of its input and output
//     to the center of the shape.
//   - s: the shape.
//   - a: the rounding error of the run.
//
// Results: the key for the bitmap and its position in pixels. The result is false if
// the shape is not visible or too large.
func quantize(m *outline.Matrix, s *shape, a *anchor) (key bitmapKey, position outline.Vector, ok bool) {
	b := newBox(&s.bounds, boxMargin, boxMargin)
	for i := range m {
		m[i][2] += float64(m[i][0]*b.x) + float64(m[i][1]*b.y)
	}
	if m[2][2] <= 0 {
		return key, position, false
	}
	w := 1 / m[2][2]
	center := [2]float64{m[0][2] * w, m[1][2] * w}
	for i := range center {
		for j := range center {
			m[i][j] -= float64(m[2][j] * center[i])
		}
		center[i] /= 64 >> subpixelBits
	}
	if a.set {
		center[0] -= a.x
		center[1] -= a.y
	}
	at, ok := steps(center[0], center[1])
	if !ok {
		return key, position, false
	}

	// The nearest point of the shape has the largest error.
	nearest := m[2][2] - float64(math.Abs(m[2][0])*b.width) - float64(math.Abs(m[2][1])*b.height)
	w = 1 / positionPrecision / max(nearest, m[2][2]/maxDepthRatio)
	x, y := b.width*w, b.height*w
	key.shape = s
	var okX, okY, okZ bool
	key.x, okX = steps(m[0][0]*x, m[0][1]*y)
	key.y, okY = steps(m[1][0]*x, m[1][1]*y)
	w = positionPrecision * key.largest()
	key.z, okZ = steps(m[2][0]*(x*w), m[2][1]*(y*w))
	if !okX || !okY || !okZ {
		return key, position, false
	}
	if !a.set {
		*a = anchor{center[0] - float64(at.X), center[1] - float64(at.Y), true}
	}
	key.offset = outline.Vector{X: at.X & (subpixels - 1), Y: at.Y & (subpixels - 1)}
	return key, outline.Vector{X: at.X >> subpixelBits, Y: at.Y >> subpixelBits}, true
}

// matrix returns the rounded transformation.
func (k *bitmapKey) matrix() *outline.Matrix {
	b := newBox(&k.shape.bounds, boxMargin, boxMargin)
	x, y := positionPrecision/b.width, positionPrecision/b.height
	scale := 1 / positionPrecision / k.largest()
	m := &outline.Matrix{
		{float64(k.x.X) * x, float64(k.x.Y) * y, 0},
		{float64(k.y.X) * x, float64(k.y.Y) * y, 0},
		{float64(k.z.X) * x * scale, float64(k.z.Y) * y * scale, 0},
	}
	m[2][2] = min(1+float64(math.Abs(m[2][0])*b.width)+float64(math.Abs(m[2][1])*b.height), maxDepthRatio)
	center := [2]float64{float64(k.offset.X * (64 >> subpixelBits)), float64(k.offset.Y * (64 >> subpixelBits))}
	for i := range center {
		for j := range m[i] {
			m[i][j] += float64(m[2][j] * center[i])
		}
	}
	for i := range m {
		m[i][2] -= float64(m[i][0]*b.x) + float64(m[i][1]*b.y)
	}
	return m
}

// rotation returns the transformation for the rotation, the shear and the position
// of a glyph. The letters are 20000 units in front of the eye.
func (c *context) rotation(g *glyph) *outline.Matrix {
	const distance = 20000
	degree := math.Pi // The compiler must round this value before the division, as in C.
	degree /= 180
	radians := func(degrees float64) float64 { return degree * degrees }
	sinX, cosX := -math.Sin(radians(g.rotateX)), math.Cos(radians(g.rotateX))
	sinY, cosY := math.Sin(radians(g.rotateY)), math.Cos(radians(g.rotateY))
	sinZ, cosZ := -math.Sin(radians(g.rotateZ)), math.Cos(radians(g.rotateZ))

	shearX := g.shearX * g.scaleX / g.scaleY
	shearY := g.shearY * g.scaleY / g.scaleX
	inX := [3]float64{1, shearX, float64(g.origin.X) + float64(float64(g.ascent)*shearX)}
	inY := [3]float64{shearY, 1, float64(g.origin.Y)}

	eye := float64(distance * c.blurScaleY)
	scaleX := eye * c.aspect
	offsetX := float64(g.position.X) - float64(float64(g.origin.X)*c.aspect)
	offsetY := float64(g.position.Y - g.origin.Y)
	m := &outline.Matrix{}
	for i := range 3 {
		x := float64(inX[i]*cosZ) - float64(inY[i]*sinZ)
		y := float64(inX[i]*sinZ) + float64(inY[i]*cosZ)
		y, z := y*cosX, y*sinX
		x, z = float64(x*cosY)-float64(z*sinY), float64(x*sinY)+float64(z*cosY)
		if i == 2 {
			z += eye
		}
		m[0][i] = float64(z*offsetX) + float64(x*scaleX)
		m[1][i] = float64(z*offsetY) + float64(y*eye)
		m[2][i] = z
	}
	return m
}

// apply adds a change of the coordinates before a transformation.
//
// Parameters:
//   - m: the transformation.
//   - scaleX, scaleY: the change of the size.
//   - x, y: the distance after the change of the size.
func apply(m *outline.Matrix, scaleX, scaleY, x, y float64) *outline.Matrix {
	r := &outline.Matrix{}
	for i := range m {
		r[i][0] = m[i][0] * scaleX
		r[i][1] = m[i][1] * scaleY
		r[i][2] = float64(m[i][0]*x) + float64(m[i][1]*y) + m[i][2]
	}
	return r
}
