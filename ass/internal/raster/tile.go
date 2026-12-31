// Ported from libass 0.17.5: c_rasterizer.c.
// Copyright (C) 2014-2016 Vabishchevich Nikolay <vabnick@gmail.com>

package raster

// The rasterizer divides the picture into tiles. The unit of the distances in these
// functions is 1/1024 pixel, and the values have 16 bits.

const (
	tileOrder = 4
	tileSize  = 1 << tileOrder
	one       = 1 << (14 - tileOrder) // The length of a pixel.
)

// tile is the picture of one tile.
type tile struct {
	pix    []byte
	stride int
}

// row returns a row of the tile.
func (t tile) row(y int) *[tileSize]byte { return (*[tileSize]byte)(t.pix[y*t.stride:]) }

// clamp limits a value to the range from 0 to limit.
func clamp(v, limit int16) int16 { return min(max(v, 0), limit) }

// rescale converts the numbers a and b of a line.
//
// Parameters:
//   - v: the number.
//   - scale: the scale of the line.
func rescale(v, scale int32) int16 {
	const shift = 46 + tileOrder
	return int16((int64(v)*int64(scale) + 1<<(shift-1)) >> shift)
}

// rescaleC converts the number c of a line. See rescale.
func rescaleC(c int64, scale int32) int16 {
	return int16((int64(int32(c>>(7+tileOrder)))*int64(scale) + 1<<44) >> 45)
}

// abs returns the absolute value.
func abs(v int16) int16 { return max(v, -v) }

// slope is a line in the units of a tile.
type slope struct {
	a, b, c    int16
	absA, absB int16
	columns    [tileSize]int16 // The product of a and each column.
}

// newSlope converts a line.
//
// Parameters:
//   - l: the line.
//   - scale: its scale. A negative one gives the area on the other side of the line.
func newSlope(l *line, c int64, scale int32) (s slope) {
	s.a, s.b, s.c = rescale(l.factors[0], scale), rescale(l.factors[1], scale), rescaleC(c, scale)
	s.absA, s.absB = abs(s.a), abs(s.b)
	for x := range s.columns {
		s.columns[x] = s.a * int16(x)
	}
	return s
}

// softness returns the half of the distance in which a pixel at the line changes
// from empty to full.
func softness(a, b int16) int16 { return (min(a, b) + 2) >> 2 }

// fillHalf fills the side of a line. No other line is in the tile.
//
// Parameters:
//   - t: the tile.
//   - l: the line.
//   - c: the number c of the line, relative to the tile.
//   - scale: see newSlope.
func (t tile) fillHalf(l *line, c int64, scale int32) {
	s := newSlope(l, c, scale)
	cc := s.c + one/2 - int16((int32(s.a)+int32(s.b))>>1)
	delta := softness(s.absA, s.absB)
	for y := range tileSize {
		row := t.row(y)
		for x, v := range s.columns {
			sum := clamp(cc-v+delta, one) + clamp(cc-v-delta, one)
			row[x] = byte(min(sum>>(7-tileOrder), 255))
		}
		cc -= s.b
	}
}

// coverage has a signed area for each pixel of a tile. The value 256 is a full pixel.
type coverage [tileSize][tileSize]int16

// addPart adds the area between the left side and a line, in a part of a row.
//
// Parameters:
//   - row: the row.
//   - s: the line.
//   - c: the number c of the line, relative to the row.
//   - up, down: the start and the end of the part in 1/64 pixel.
func addPart(row *[tileSize]int16, s *slope, c, up, down int16) {
	size := down - up
	w := int32(min(one+size<<(8-tileOrder)-s.absA, one) << (2*tileOrder - 5))
	slant := int32(softness(s.absA, int16(int32(s.absB)*int32(size)>>6)))
	base := int32(int16(int32(s.b) * int32(up+down) >> 7))
	offset1 := size - int16((base+slant)*w>>16)
	offset2 := size - int16((base-slant)*w>>16)
	size *= 2
	for x, v := range s.columns {
		position := int16((int32(c) - int32(v)) * w >> 16)
		row[x] += clamp(position+offset1, size) + clamp(position+offset2, size)
	}
}

// addLine adds the area between the left side of the tile and a line.
//
// Parameters:
//   - l: the line.
//   - deltas: gets the change of the area of each row at the ends of the line.
func (area *coverage) addLine(l *line, deltas *[tileSize + 2]int16) {
	const pixel = 64
	upDelta, downDelta := int16(0), int16(0)
	if l.flags&flagDown != 0 {
		upDelta, downDelta = 4, 4
	}
	if l.min[0] == 0 && l.flags&exactMin(horizontal) != 0 {
		downDelta ^= 4
	}
	if l.flags&flagDiagonal != 0 {
		upDelta, downDelta = downDelta, upDelta
	}
	first, last := int(l.min[1]>>6), int(l.max[1]>>6)
	up, down := int16(l.min[1]&(pixel-1)), int16(l.max[1]&(pixel-1))
	deltas[first+1] -= upDelta * up
	deltas[first] -= upDelta * (pixel - up)
	deltas[last+1] += downDelta * down
	deltas[last] += downDelta * (pixel - down)
	if l.min[1] == l.max[1] {
		return
	}

	s := newSlope(l, l.c, l.scale)
	c := s.c - s.a>>1 - s.b*int16(first)
	if up != 0 {
		if first == last {
			addPart(&area[first], &s, c, up, down)
			return
		}
		addPart(&area[first], &s, c, up, pixel)
		first++
		c -= s.b
	}
	base, slant := one/2-s.b>>1, softness(s.absA, s.absB)
	for y := first; y < last; y++ {
		row := &area[y]
		for x, v := range s.columns {
			d := c - v + base
			row[x] += (clamp(d+slant, one) + clamp(d-slant, one)) >> (7 - tileOrder)
		}
		c -= s.b
	}
	if down != 0 {
		addPart(&area[last], &s, c, 0, down)
	}
}

// fillLines fills the tile inside of an outline.
//
// Parameters:
//   - t: the tile.
//   - lines: the lines of the outline in the tile.
//   - winding: the winding number at the first corner.
func (t tile) fillLines(lines []line, winding int) {
	var area coverage
	var deltas [tileSize + 2]int16
	for i := range lines {
		area.addLine(&lines[i], &deltas)
	}
	current := 256 * int16(int8(winding))
	for y := range tileSize {
		current += deltas[y]
		row := t.row(y)
		for x, v := range area[y] {
			row[x] = byte(min(abs(v+current), 255))
		}
	}
}

// merge keeps the larger value of two tiles for each pixel.
func (t tile) merge(o tile) {
	for y := range tileSize {
		row, other := t.row(y), o.row(y)
		for x, v := range other {
			row[x] = max(row[x], v)
		}
	}
}
