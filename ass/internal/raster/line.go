// Ported from libass 0.17.5: ass_rasterizer.c.
// Copyright (C) 2014-2016 Vabishchevich Nikolay <vabnick@gmail.com>

package raster

import (
	"math/bits"

	"github.com/avsuite-go/imagelibs/ass/internal/outline"
)

// axis is a direction of the picture.
type axis int

const (
	horizontal axis = 0
	vertical   axis = 1
)

// flags describes a line.
type flags uint8

const (
	flagDown     flags = 1 // The line goes down.
	flagDiagonal flags = 2 // The line goes from the top left to the bottom right, or back.
)

// exactMin tells that the line really reaches its smallest coordinate. This is not
// true after a cut in the other direction.
func exactMin(a axis) flags { return 4 << (2 * a) }

// exactMax tells that the line really reaches its largest coordinate.
func exactMax(a axis) flags { return 8 << (2 * a) }

// line is a part of the edge of a shape. The points of the line obey the equation
// a·x + b·y = c. The arrays have the values for the two directions.
type line struct {
	factors  [2]int32 // The numbers a and b. The larger one has 30 bits.
	c        int64
	scale    int32 // 2^61 divided by the larger number of a and b.
	flags    flags
	min, max [2]int32
}

// newLine converts a line. It returns false if the line is only a point.
//
// Parameters:
//   - from, to: the two ends.
func newLine(from, to outline.Vector) (l line, ok bool) {
	x, y := to.X-from.X, to.Y-from.Y
	if x == 0 && y == 0 {
		return l, false
	}
	l.flags = exactMin(horizontal) | exactMax(horizontal) | exactMin(vertical) | exactMax(vertical)
	if x < 0 {
		l.flags ^= flagDiagonal
	}
	if y >= 0 {
		l.flags ^= flagDown | flagDiagonal
	}
	l.min = [2]int32{min(from.X, to.X), min(from.Y, to.Y)}
	l.max = [2]int32{max(from.X, to.X), max(from.Y, to.Y)}

	largest := uint32(max(x, -x, y, -y))
	shift := bits.LeadingZeros32(largest) - 1
	l.factors = [2]int32{y << shift, -x << shift}
	l.c = (int64(y)*int64(from.X) - int64(x)*int64(from.Y)) << shift
	// Two steps of an approximation replace a division.
	largest <<= shift + 1
	square := uint32(uint64(largest) * uint64(largest) >> 32)
	l.scale = int32(uint32(0x53333333*uint64(square)>>32) + 0x8810624D - uint32(0xBBC6A7EF*uint64(largest)>>32))
	return l, true
}

// moveOrigin moves the coordinates of a line.
//
// Parameters:
//   - a: the direction.
//   - distance: the new position of the origin.
func (l *line) moveOrigin(a axis, distance int32) {
	l.min[a] -= distance
	l.max[a] -= distance
	l.c -= int64(l.factors[a]) * int64(distance)
}

// keepAfter moves the origin to a cut. The line is after the cut.
//
// Parameters:
//   - a: the direction.
//   - at: the position of the cut.
func (l *line) keepAfter(a axis, at int32) {
	l.moveOrigin(a, at)
	l.min[a] = max(l.min[a], 0)
	if test := exactMin(a) | flagDiagonal; l.min[a] == 0 && l.flags&test == test {
		l.flags &^= exactMin(1 - a)
	}
}

// cut divides the line. It keeps the part before the cut and returns the other part.
//
// Parameters:
//   - a: the direction.
//   - at: the position of the cut.
func (l *line) cut(a axis, at int32) line {
	after := *l
	after.moveOrigin(a, at)
	after.min[a] = 0
	l.max[a] = at
	l.flags &^= exactMin(1 - a)
	after.flags &^= exactMax(1 - a)
	if l.flags&flagDiagonal != 0 {
		l.flags, after.flags = after.flags, l.flags
	}
	l.flags |= exactMax(a)
	after.flags |= exactMin(a)
	return after
}

// distance returns the value c - a·x - b·y for a point. The sign tells on which side
// of the line the point is.
//
// Parameters:
//   - a: the first direction.
//   - at: the coordinate in this direction.
//   - other: the coordinate in the other direction.
func (l *line) distance(a axis, at, other int32) int64 {
	return l.c - int64(l.factors[a])*int64(at) - int64(l.factors[1-a])*int64(other)
}

// isAfter tells if the line is fully after a position.
//
// Parameters:
//   - a: the direction.
//   - at: the position.
func (l *line) isAfter(a axis, at int32) bool {
	if l.flags&exactMin(a) != 0 {
		return l.min[a] >= at
	}
	other := l.max[1-a]
	if l.flags&flagDiagonal != 0 {
		other = l.min[1-a]
	}
	d := l.distance(a, at, other)
	return d == 0 || (d > 0) == (l.factors[a] >= 0)
}

// isBefore tells if the line is fully before a position.
//
// Parameters:
//   - a: the direction.
//   - at: the position.
func (l *line) isBefore(a axis, at int32) bool {
	if l.flags&exactMax(a) != 0 {
		return l.max[a] <= at
	}
	other := l.min[1-a]
	if l.flags&flagDiagonal != 0 {
		other = l.max[1-a]
	}
	d := l.distance(a, at, other)
	return d == 0 || (d > 0) == (l.factors[a] <= 0)
}

// group has a value for each of the two outlines that a picture can have.
type group [2]int

// sum returns the sum of the two values.
func (g group) sum() int { return g[0] + g[1] }

// split divides the lines of an area into those before and after a position.
//
// Parameters:
//   - lines: the lines. The lines of the second outline are after those of the first.
//   - counts: the number of lines of each outline.
//   - winding: the winding number of each outline at the first corner of the area.
//   - a: the direction.
//   - at: the position.
//   - before, after: the two lists get the lines. One of them can have the memory of
//     the parameter lines.
//
// Results: the two lists and the number of their lines for each outline, and the
// winding numbers at the first corner of the area after the position.
func split(lines []line, counts, winding group, a axis, at int32, before, after []line) (
	first, second []line, firstCounts, secondCounts, secondWinding group,
) {
	for i := range lines {
		l := lines[i]
		g := 0
		if i >= counts[0] {
			g = 1
		}
		delta := 0
		if l.min[1-a] == 0 && l.flags&exactMin(1-a) != 0 {
			delta = -1
			if l.factors[a] < 0 {
				delta = 1
			}
		}
		switch {
		case l.isBefore(a, at):
			winding[g] += delta
			if l.min[a] >= at {
				continue
			}
			l.max[a] = min(l.max[a], at)
			before = append(before, l)
			firstCounts[g]++
		case l.isAfter(a, at):
			l.keepAfter(a, at)
			after = append(after, l)
			secondCounts[g]++
		default:
			if l.flags&flagDiagonal != 0 {
				winding[g] += delta
			}
			second := l.cut(a, at)
			before, after = append(before, l), append(after, second)
			firstCounts[g]++
			secondCounts[g]++
		}
	}
	return before, after, firstCounts, secondCounts, winding
}
