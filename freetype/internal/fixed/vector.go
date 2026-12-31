// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/base/ftcalc.c, src/base/fttrigon.c and src/base/ftoutln.c of FreeType 2.14.3.

package fixed

import "errors"

// ErrMatrix tells that a matrix has no inverse.
var ErrMatrix = errors.New("the matrix has no inverse")

// Vector is a point or a distance.
type Vector struct{ X, Y int64 }

// Add returns the sum of v and w.
func (v Vector) Add(w Vector) Vector { return Vector{v.X + w.X, v.Y + w.Y} }

// Sub returns the difference of v and w.
func (v Vector) Sub(w Vector) Vector { return Vector{v.X - w.X, v.Y - w.Y} }

// Transform returns the product of the matrix m and v.
func (v Vector) Transform(m *Matrix) Vector {
	return Vector{Mul(v.X, m.XX) + Mul(v.Y, m.XY), Mul(v.X, m.YX) + Mul(v.Y, m.YY)}
}

// TransformScaled returns the product of the matrix m and v, divided by scaling.
func (v Vector) TransformScaled(m *Matrix, scaling int64) Vector {
	s := One * scaling
	return Vector{
		MulDiv(v.X, m.XX, s) + MulDiv(v.Y, m.XY, s),
		MulDiv(v.X, m.YX, s) + MulDiv(v.Y, m.YY, s),
	}
}

// Normalize returns the unit vector in the direction of v, with 16.16 coordinates, and the length of v.
func (v Vector) Normalize() (Vector, uint32) {
	x, y := uint32(Abs(int64(int32(v.X)))), uint32(Abs(int64(int32(v.Y))))
	sx, sy := int64(1), int64(1)
	if int32(v.X) < 0 {
		sx = -1
	}
	if int32(v.Y) < 0 {
		sy = -1
	}
	switch {
	case x == 0 && y == 0:
		return v, 0
	case x == 0:
		return Vector{v.X, sy * One}, y
	case y == 0:
		return Vector{sx * One, v.Y}, x
	}

	estimate := func() uint32 {
		if x > y {
			return x + y>>1
		}
		return y + x>>1
	}
	l := estimate()
	shift := 31 - MSB(l)
	if l >= 0xAAAAAAAA>>shift {
		shift--
	}
	shift -= 15
	if shift > 0 {
		x <<= shift
		y <<= shift
		l = estimate()
	} else {
		x >>= -shift
		y >>= -shift
		l >>= -shift
	}

	// Find the inverse of the length with Newton's method.
	b := One - int32(l)
	ix, iy := int32(x), int32(y)
	var ux, uy uint32
	for {
		ux = uint32(ix + (ix*b)>>16)
		uy = uint32(iy + (iy*b)>>16)
		z := -int32(ux*ux+uy*uy) / 0x200
		z = z * ((One + b) >> 8) / One
		b += z
		if z <= 0 {
			break
		}
	}
	l = uint32(One + int32(ux*x+uy*y)/One)
	if shift > 0 {
		l = (l + 1<<(shift-1)) >> shift
	} else {
		l <<= -shift
	}
	return Vector{sx * int64(ux), sy * int64(uy)}, l
}

// Matrix is a linear transformation with 16.16 coefficients.
type Matrix struct{ XX, XY, YX, YY int64 }

// Identity is the matrix that changes nothing.
var Identity = Matrix{XX: One, YY: One}

// Mul returns the product of m and b.
func (m Matrix) Mul(b Matrix) Matrix {
	return Matrix{
		XX: Mul(m.XX, b.XX) + Mul(m.XY, b.YX),
		XY: Mul(m.XX, b.XY) + Mul(m.XY, b.YY),
		YX: Mul(m.YX, b.XX) + Mul(m.YY, b.YX),
		YY: Mul(m.YX, b.XY) + Mul(m.YY, b.YY),
	}
}

// MulScaled returns the product of m and b, divided by scaling.
func (m Matrix) MulScaled(b Matrix, scaling int64) Matrix {
	s := One * scaling
	return Matrix{
		XX: MulDiv(m.XX, b.XX, s) + MulDiv(m.XY, b.YX, s),
		XY: MulDiv(m.XX, b.XY, s) + MulDiv(m.XY, b.YY, s),
		YX: MulDiv(m.YX, b.XX, s) + MulDiv(m.YY, b.YX, s),
		YY: MulDiv(m.YX, b.XY, s) + MulDiv(m.YY, b.YY, s),
	}
}

// Invert returns the inverse of m.
func (m Matrix) Invert() (Matrix, error) {
	delta := Mul(m.XX, m.YY) - Mul(m.XY, m.YX)
	if delta == 0 {
		return m, ErrMatrix
	}
	return Matrix{
		XX: Div(m.YY, delta),
		XY: -Div(m.XY, delta),
		YX: -Div(m.YX, delta),
		YY: Div(m.XX, delta),
	}, nil
}

// Valid tells if the matrix is not almost degenerate.
func (m Matrix) Valid() bool {
	val := Abs(m.XX) | Abs(m.XY) | Abs(m.YX) | Abs(m.YY)
	if val == 0 || val > 0x7FFFFFFF {
		return false
	}
	shift := max(MSB(uint32(val))-12, 0)
	xx, xy, yx, yy := m.XX>>shift, m.XY>>shift, m.YX>>shift, m.YY>>shift
	return 32*Abs(xx*yy-xy*yx) > xx*xx+xy*xy+yx*yx+yy*yy
}

const (
	trigScale    = 0xDBD95B16
	trigSafeMSB  = 29
	trigMaxIters = 23

	// AnglePi is the angle of 180 degrees. Angles have the format 16.16 and the unit degree.
	AnglePi = 180 << 16
	// AnglePi2 is the angle of 90 degrees.
	AnglePi2 = 90 << 16
	anglePi4 = 45 << 16
)

var arctan = [trigMaxIters - 1]int64{
	1740967, 919879, 466945, 234379, 117304, 58666, 29335,
	14668, 7334, 3667, 1833, 917, 458, 229, 115,
	57, 29, 14, 7, 4, 2, 1,
}

// prenormalize scales v so that its highest bit is at a fixed position. It returns the shift to the left.
func prenormalize(v Vector) (Vector, int) {
	shift := trigSafeMSB - MSB(uint32(Abs(v.X)|Abs(v.Y)))
	if shift >= 0 {
		return Vector{v.X << shift, v.Y << shift}, shift
	}
	return Vector{v.X >> -shift, v.Y >> -shift}, shift
}

// polarize changes v to polar coordinates with the CORDIC algorithm. It returns the scaled length and the angle.
func polarize(v Vector) (length, angle int64) {
	x, y := v.X, v.Y
	switch {
	case y > x && y > -x:
		angle = AnglePi2
		x, y = y, -x
	case y > x:
		angle = -AnglePi
		if y > 0 {
			angle = AnglePi
		}
		x, y = -x, -y
	case y < -x:
		angle = -AnglePi2
		x, y = -y, x
	}
	for i := 1; i < trigMaxIters; i++ {
		b := int64(1) << (i - 1)
		dx, dy := (y+b)>>i, (x+b)>>i
		if y > 0 {
			x, y = x+dx, y-dy
			angle += arctan[i-1]
		} else {
			x, y = x-dx, y+dy
			angle -= arctan[i-1]
		}
	}
	if angle >= 0 {
		angle = PadRound(angle, 16)
	} else {
		angle = -PadRound(-angle, 16)
	}
	return x, angle
}

// rotate turns v by an angle with the CORDIC algorithm. The result has a scale, the same as for polarize.
func rotate(v Vector, angle int64) Vector {
	x, y := v.X, v.Y
	for ; angle < -anglePi4; angle += AnglePi2 {
		x, y = y, -x
	}
	for ; angle > anglePi4; angle -= AnglePi2 {
		x, y = -y, x
	}
	for i := 1; i < trigMaxIters; i++ {
		b := int64(1) << (i - 1)
		dx, dy := (y+b)>>i, (x+b)>>i
		if angle < 0 {
			x, y = x+dx, y-dy
			angle += arctan[i-1]
		} else {
			x, y = x-dx, y+dy
			angle -= arctan[i-1]
		}
	}
	return Vector{x, y}
}

// removeScale removes the scale of the CORDIC algorithm from a coordinate.
func removeScale(v int64) int64 {
	if v < 0 {
		return -removeScale(-v)
	}
	return int64((uint64(v)*trigScale + 0x40000000) >> 32)
}

// Unit returns the vector with the length 1 and an angle. The coordinates have the format 16.16.
func Unit(angle int64) Vector {
	v := rotate(Vector{X: trigScale >> 8}, angle)
	return Vector{(v.X + 0x80) >> 8, (v.Y + 0x80) >> 8}
}

// Tan returns the tangent of an angle in the format 16.16.
func Tan(angle int64) int64 {
	v := rotate(Vector{X: 1 << 24}, angle)
	return Div(v.Y, v.X)
}

// Polar returns the vector with a length and an angle.
func Polar(length, angle int64) Vector {
	v := Vector{X: length}
	if angle == 0 || length == 0 {
		return v
	}
	v, shift := prenormalize(v)
	v = rotate(v, angle)
	restore := func(c int64) int64 {
		c = removeScale(c)
		if shift <= 0 {
			return c << -shift
		}
		half := int64(1) << (shift - 1)
		if c < 0 {
			half--
		}
		return (c + half) >> shift
	}
	return Vector{restore(v.X), restore(v.Y)}
}

// AngleDifference returns the angle from a to b. The result is larger than -180 degrees, and not larger than 180 degrees.
func AngleDifference(a, b int64) int64 {
	d := b - a
	for d <= -AnglePi {
		d += 2 * AnglePi
	}
	for d > AnglePi {
		d -= 2 * AnglePi
	}
	return d
}

// Length returns the length of v.
func (v Vector) Length() int64 {
	if v.X == 0 {
		return Abs(v.Y)
	}
	if v.Y == 0 {
		return Abs(v.X)
	}
	n, shift := prenormalize(v)
	x, _ := polarize(n)
	x = removeScale(x)
	if shift > 0 {
		return (x + 1<<(shift-1)) >> shift
	}
	return int64(uint32(x) << -shift)
}

// Atan2 returns the angle of the vector v.
func (v Vector) Atan2() int64 {
	if v.X == 0 && v.Y == 0 {
		return 0
	}
	n, _ := prenormalize(v)
	_, angle := polarize(n)
	return angle
}
