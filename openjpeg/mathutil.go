// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/opj_intmath.h

package openjpeg

import (
	"image"
	"math/bits"
)

// ceilDiv divides and rounds up.
//
// Parameters:
//   - a: the dividend, zero or more.
//   - b: the divisor, more than zero.
func ceilDiv(a, b int) int { return int((int64(a) + int64(b) - 1) / int64(b)) }

// ceilDivPow2 divides by a power of two and rounds up.
//
// Parameters:
//   - a: the dividend.
//   - n: the exponent of the divisor.
func ceilDivPow2(a, n int) int { return int((int64(a) + int64(1)<<uint(n) - 1) >> uint(n)) }

// floorLog2 gives the position of the most significant bit.
//
// Parameters:
//   - v: the value. The result is 0 for values less than 2.
func floorLog2(v int) int {
	if v < 2 {
		return 0
	}
	return bits.Len64(uint64(v)) - 1
}

// clamp limits a value to a range.
//
// Parameters:
//   - v: the value.
//   - lo, hi: the smallest and the largest result.
func clamp(v, lo, hi int32) int32 { return min(max(v, lo), hi) }

// rect is a half-open rectangle: x1 and y1 are not part of it.
type rect struct{ x0, y0, x1, y1 int }

// width gives the number of columns.
func (r rect) width() int { return r.x1 - r.x0 }

// height gives the number of rows.
func (r rect) height() int { return r.y1 - r.y0 }

// empty tells if the rectangle has no samples.
func (r rect) empty() bool { return r.x1 <= r.x0 || r.y1 <= r.y0 }

// intersect gives the common part of two rectangles.
//
// Parameters:
//   - o: the other rectangle.
func (r rect) intersect(o rect) rect {
	return rect{max(r.x0, o.x0), max(r.y0, o.y0), min(r.x1, o.x1), min(r.y1, o.y1)}
}

// contains tells if o is fully in the rectangle.
//
// Parameters:
//   - o: the other rectangle.
func (r rect) contains(o rect) bool {
	return o.x0 >= r.x0 && o.y0 >= r.y0 && o.x1 <= r.x1 && o.y1 <= r.y1
}

// ceilDiv divides all coordinates and rounds them up.
//
// Parameters:
//   - dx, dy: the horizontal and the vertical divisor.
func (r rect) ceilDiv(dx, dy int) rect {
	return rect{ceilDiv(r.x0, dx), ceilDiv(r.y0, dy), ceilDiv(r.x1, dx), ceilDiv(r.y1, dy)}
}

// ceilDivPow2 divides all coordinates by a power of two and rounds them up.
//
// Parameters:
//   - n: the exponent of the divisor.
func (r rect) ceilDivPow2(n int) rect {
	return rect{ceilDivPow2(r.x0, n), ceilDivPow2(r.y0, n), ceilDivPow2(r.x1, n), ceilDivPow2(r.y1, n)}
}

// image gives the rectangle as a type of the standard library.
func (r rect) image() image.Rectangle { return image.Rect(r.x0, r.y0, r.x1, r.y1) }
