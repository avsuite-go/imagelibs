package lossless

import "slices"

const (
	maxPaletteSize = 256
	colorTableBits = 10
)

// colorTable finds the index of a color in a palette.
type colorTable struct {
	colors [1 << colorTableBits]uint32
	index  [1 << colorTableBits]int16 // The index in the palette plus 1, or 0 for an entry that is not used.
}

// slot returns the entry of a color, or the free entry where the color must go.
//
// Parameters:
//   - color: the color.
func (t *colorTable) slot(color uint32) uint32 {
	key := color * hashMultiplier >> (32 - colorTableBits)
	for t.index[key] != 0 && t.colors[key] != color {
		key = (key + 1) % uint32(len(t.colors))
	}
	return key
}

// newColorTable makes the table for a palette.
//
// Parameters:
//   - palette: the colors.
func newColorTable(palette []uint32) *colorTable {
	t := new(colorTable)
	for i, color := range palette {
		key := t.slot(color)
		t.colors[key], t.index[key] = color, int16(i+1)
	}
	return t
}

// paletteOf returns all colors of a picture in increasing order, or nil if the picture has too many colors.
//
// Parameters:
//   - p: the picture.
func paletteOf(p *Picture) []uint32 {
	t := new(colorTable)
	palette := make([]uint32, 0, maxPaletteSize)
	previous := ^p.Pix[0]
	for _, color := range p.Pix {
		if color == previous {
			continue
		}
		previous = color
		key := t.slot(color)
		if t.index[key] != 0 {
			continue
		}
		if len(palette) == maxPaletteSize {
			return nil
		}
		palette = append(palette, color)
		t.colors[key], t.index[key] = color, int16(len(palette))
	}
	slices.Sort(palette)
	return palette
}

// mapToPalette replaces each pixel with its index in a palette, and packs small indexes in one pixel.
//
// Parameters:
//   - p: the picture.
//   - palette: the colors.
//   - dst: the memory for the result. The function makes it larger if necessary.
//
// It returns the packed pixels and the number of them in one row.
func mapToPalette(p *Picture, palette, dst []uint32) (packed []uint32, width int) {
	packBits := 0 // The logarithm of the number of indexes in one pixel.
	switch {
	case len(palette) <= 2:
		packBits = 3
	case len(palette) <= 4:
		packBits = 2
	case len(palette) <= 16:
		packBits = 1
	}
	t := newColorTable(palette)
	width = tiles(p.Width, packBits)
	dst = slices.Grow(dst[:0], width*p.Height)[:width*p.Height]
	mask, indexBits := 1<<packBits-1, 8>>packBits
	previous, index := palette[0], uint32(0)
	for y := range p.Height {
		row := dst[y*width:][:width]
		pixel := uint32(black)
		for x, color := range p.row(y) {
			if color != previous {
				previous, index = color, uint32(t.index[t.slot(color)]-1)
			}
			if x&mask == 0 {
				pixel = black
			}
			pixel |= index << (8 + indexBits*(x&mask))
			row[x>>packBits] = pixel
		}
	}
	return dst, width
}

// paletteOrder selects the order of the colors in a palette.
type paletteOrder int

const (
	noPalette       paletteOrder = iota
	increasingOrder              // The order of the values.
	smallDeltas                  // Each color is near to the color before it.
	neighborOrder                // Colors that touch in the picture are near.
)

// sort returns the colors of a palette in the selected order.
//
// Parameters:
//   - p: the picture.
//   - palette: the colors in increasing order.
func (o paletteOrder) sort(p *Picture, palette []uint32) []uint32 {
	switch {
	case o == neighborOrder && len(palette) > 1:
		return sortByNeighbors(p, palette)
	case o == increasingOrder:
		if palette[0] == 0 && len(palette) > 17 {
			return append(slices.Clone(palette[1:]), 0) // The file does not contain a 0 at the end.
		}
		return slices.Clone(palette)
	}
	return sortByDelta(palette)
}

// componentDistance returns the distance of a channel, modulo 256.
//
// Parameters:
//   - difference: the difference of two pixels.
//   - shift: the position of the channel.
func componentDistance(difference uint32, shift int) uint32 {
	v := difference >> shift & 0xff
	return min(v, 256-v)
}

// colorDistance returns a number that shows how many bits the difference of two colors needs.
//
// Parameters:
//   - a, b: the colors.
func colorDistance(a, b uint32) uint32 {
	const colorWeight = 9 // The weight of a color channel relative to alpha.
	d := subPixels(a, b)
	return colorWeight*(componentDistance(d, 0)+componentDistance(d, 8)+componentDistance(d, 16)) + componentDistance(d, 24)
}

// isMonotonic tells if each color channel only increases or only decreases, as in a gray scale. A different order does
// not make such a palette smaller.
//
// Parameters:
//   - palette: the colors.
func isMonotonic(palette []uint32) bool {
	previous := uint32(0)
	var increases, decreases [3]bool
	for _, color := range palette {
		d := subPixels(color, previous)
		for channel := range 3 {
			v := d >> (8 * channel) & 0xff
			increases[channel] = increases[channel] || v != 0 && v < 0x80
			decreases[channel] = decreases[channel] || v >= 0x80
		}
		previous = color
	}
	for channel := range 3 {
		if increases[channel] && decreases[channel] {
			return false
		}
	}
	return true
}

// sortByDelta always selects the nearest color as the next one.
//
// Parameters:
//   - palette: the colors in increasing order.
func sortByDelta(palette []uint32) []uint32 {
	result := slices.Clone(palette)
	if isMonotonic(palette) {
		return result
	}
	rest := result
	if len(rest) > 17 && rest[0] == 0 {
		// The file does not contain a 0 at the end.
		last := len(rest) - 1
		rest[0], rest[last] = rest[last], rest[0]
		rest = rest[:last]
	}
	previous := uint32(0)
	for ; len(rest) > 0; rest = rest[1:] {
		best, bestDistance := 0, ^uint32(0)
		for i, color := range rest {
			if d := colorDistance(color, previous); d < bestDistance {
				best, bestDistance = i, d
			}
		}
		rest[0], rest[best] = rest[best], rest[0]
		previous = rest[0]
	}
	return result
}

// neighborMatrix has the number of times that two colors of a palette touch.
type neighborMatrix struct {
	size   int
	counts []uint32
}

// row returns the numbers of one color.
//
// Parameters:
//   - i: the index of the color.
func (m *neighborMatrix) row(i int) []uint32 { return m.counts[i*m.size:][:m.size] }

// add counts a contact.
//
// Parameters:
//   - a, b: the indexes of the colors.
func (m *neighborMatrix) add(a, b uint32) {
	if a != b {
		m.counts[int(a)*m.size+int(b)]++
		m.counts[int(b)*m.size+int(a)]++
	}
}

// newNeighborMatrix examines a picture.
//
// Parameters:
//   - p: the picture.
//   - palette: its colors.
func newNeighborMatrix(p *Picture, palette []uint32) *neighborMatrix {
	m := &neighborMatrix{size: len(palette), counts: make([]uint32, len(palette)*len(palette))}
	t := newColorTable(palette)
	above, current := make([]uint32, p.Width), make([]uint32, p.Width)
	for y := range p.Height {
		for x, color := range p.row(y) {
			index := uint32(t.index[t.slot(color)] - 1)
			current[x] = index
			if x > 0 {
				m.add(index, current[x-1])
			}
			if y > 0 {
				m.add(index, above[x])
			}
		}
		above, current = current, above
	}
	return m
}

// indexOfMaximum returns the index of the first maximum.
//
// Parameters:
//   - values: the numbers.
func indexOfMaximum(values []uint32) int {
	best := 0
	for i, v := range values {
		if v > values[best] {
			best = i
		}
	}
	return best
}

// sortByNeighbors uses the modified method of Zeng, from "A Survey on Palette Reordering Methods for Improving the
// Compression of Color-Indexed Images" by A. J. Pinho and A. J. R. Neves.
//
// Parameters:
//   - p: the picture.
//   - palette: at least 2 colors in increasing order.
func sortByNeighbors(p *Picture, palette []uint32) []uint32 {
	m := newNeighborMatrix(p, palette)
	sums := make([]uint32, m.size)
	for i := range sums {
		for _, v := range m.row(i) {
			sums[i] += v
		}
	}
	// Start with the color that has the most contacts, and the color that touches it most.
	first := indexOfMaximum(sums)
	order := []int{first, indexOfMaximum(m.row(first))}

	// contacts has the colors that are not in the list yet, and the number of their contacts with the list.
	type contact struct {
		index int
		sum   uint32
	}
	var contacts []contact
	best := 0
	for i := range m.size {
		if i == order[0] || i == order[1] {
			continue
		}
		contacts = append(contacts, contact{i, m.row(i)[order[0]] + m.row(i)[order[1]]})
		if contacts[len(contacts)-1].sum > contacts[best].sum {
			best = len(contacts) - 1
		}
	}
	for len(contacts) > 0 {
		// Add the best color at the end that has more of its contacts.
		next := contacts[best].index
		delta := int32(0)
		for i, other := range order {
			delta += int32(len(order)-1-2*i) * int32(m.row(next)[other])
		}
		if delta > 0 {
			order = slices.Insert(order, 0, next)
		} else {
			order = append(order, next)
		}
		last := len(contacts) - 1
		contacts[best] = contacts[last]
		contacts = contacts[:last]
		best = 0
		for i := range contacts {
			contacts[i].sum += m.row(next)[contacts[i].index]
			if contacts[i].sum > contacts[best].sum {
				best = i
			}
		}
	}
	result := make([]uint32, len(palette))
	for i, index := range order {
		result[i] = palette[index]
	}
	return result
}
