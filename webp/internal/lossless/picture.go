package lossless

import "math/bits"

// Picture is an input picture. Each pixel has the values alpha, red, green and blue, from the highest byte to the lowest.
type Picture struct {
	Width, Height int
	Pix           []uint32 // The rows, without space between them.
}

// row returns the pixels of a row.
//
// Parameters:
//   - y: the number of the row.
func (p *Picture) row(y int) []uint32 { return p.Pix[y*p.Width:][:p.Width] }

const (
	black     = 0xff000000
	alphaMask = 0xff000000
)

// addPixels adds the channels of two pixels, modulo 256.
//
// Parameters:
//   - a, b: the pixels.
func addPixels(a, b uint32) uint32 {
	alphaGreen := a&0xff00ff00 + b&0xff00ff00
	redBlue := a&0x00ff00ff + b&0x00ff00ff
	return alphaGreen&0xff00ff00 | redBlue&0x00ff00ff
}

// subPixels subtracts the channels of two pixels, modulo 256.
//
// Parameters:
//   - a, b: the pixels.
func subPixels(a, b uint32) uint32 {
	alphaGreen := 0x00ff00ff + a&0xff00ff00 - b&0xff00ff00
	redBlue := 0xff00ff00 + a&0x00ff00ff - b&0x00ff00ff
	return alphaGreen&0xff00ff00 | redBlue&0x00ff00ff
}

// subtractGreen subtracts the green value from the red value and the blue value.
//
// Parameters:
//   - pixels: the pixels to change.
func subtractGreen(pixels []uint32) {
	for i, p := range pixels {
		green := p >> 8 & 0xff
		pixels[i] = subPixels(p, green<<16|green)
	}
}

// addGreen is the reverse of subtractGreen for one pixel.
//
// Parameters:
//   - p: the pixel.
func addGreen(p uint32) uint32 {
	green := p >> 8 & 0xff
	return addPixels(p, green<<16|green)
}

// tiles returns the number of squares that cover a length.
//
// Parameters:
//   - size: the number of pixels.
//   - bits: the logarithm of the size of a square.
func tiles(size, bits int) int { return (size + 1<<bits - 1) >> bits }

// floorLog2 returns the integer part of the logarithm.
//
// Parameters:
//   - v: the number, more than 0.
func floorLog2(v int) int { return bits.Len(uint(v)) - 1 }

// hashMultiplier gives a good distribution of the colors in a table.
const hashMultiplier = 0x1e35a7bd

// colorCache keeps colors that occurred recently. The zero value is a cache that is off.
type colorCache struct {
	colors []uint32
	shift  uint
}

// newColorCache makes a cache.
//
// Parameters:
//   - bits: the logarithm of the number of colors, or 0 for a cache that is off.
func newColorCache(bits int) colorCache {
	if bits == 0 {
		return colorCache{}
	}
	return colorCache{colors: make([]uint32, 1<<bits), shift: uint(32 - bits)}
}

// use finds a color. If the cache does not contain it, the function adds it and returns false.
//
// Parameters:
//   - color: the color.
func (c *colorCache) use(color uint32) (index int, found bool) {
	if c.colors == nil {
		return 0, false
	}
	key := color * hashMultiplier >> c.shift
	if c.colors[key] == color {
		return int(key), true
	}
	c.colors[key] = color
	return 0, false
}

// insertAll adds colors.
//
// Parameters:
//   - colors: the colors.
func (c *colorCache) insertAll(colors []uint32) {
	if c.colors == nil {
		return
	}
	for _, color := range colors {
		c.colors[color*hashMultiplier>>c.shift] = color
	}
}
