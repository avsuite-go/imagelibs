package yuv

import (
	"sync"

	"github.com/avsuite-go/imagelibs/webp/internal/cmath"
)

// These constants are for the sharp conversion.
const (
	sharpShift  = 2                     // The number of additional bits for the colors.
	sharpMax    = 1<<(8+sharpShift) - 1 // The maximum of a color.
	inverseStep = 7                     // The number of bits between two elements of sharpTables.toGamma.
)

// sharpTables converts colors to linear values with 16 bits. The curve is the curve of BT.709.
type sharpTables struct {
	toLinear [sharpMax + 1]uint32
	toGamma  [1<<(16-inverseStep) + 2]uint32
}

// sharpGamma makes the tables.
var sharpGamma = sync.OnceValue(func() *sharpTables {
	t := new(sharpTables)
	// These variables prevent exact constants, which give different results from C.
	a, limit, slope, exponent, one := 0.09929682680944, 0.018053968510807, 4.5, 0.45, 1.0
	exponent = one / exponent
	inverse, scale := one/(one+a), float64(1<<16)
	for v := range t.toLinear {
		g := float64(float64(v) / (sharpMax + 1))
		value := g / slope
		if g > limit*slope {
			value = cmath.Pow(float64(inverse*(g+a)), exponent)
		}
		t.toLinear[v] = uint32(float64(value*scale) + 0.5)
	}
	last := len(t.toGamma) - 1
	for v := range last {
		g := float64(v) / float64(last-1)
		value := slope * g
		if g > limit {
			value = float64((one+a)*cmath.Pow(g, one/exponent)) - a
		}
		t.toGamma[v] = uint32(float64(scale*value)+0.5) >> (16 - 8 - sharpShift)
	}
	t.toGamma[last] = t.toGamma[last-1]
	return t
})

// gamma converts a linear value to a color.
//
// Parameters:
//   - v: the value.
func (t *sharpTables) gamma(v uint32) uint32 {
	n, x := v>>inverseStep, v&(1<<inverseStep-1)
	low, high := t.toGamma[n], t.toGamma[n+1]
	return low + ((high-low)*x+1<<(inverseStep-1))>>inverseStep
}

// luminance returns the brightness of a color.
//
// Parameters:
//   - r, g, b: the color.
func luminance(r, g, b int64) int32 { return int32((13933*r + 46871*g + 4732*b + half) >> fixBits) }

// colorRow has the values for R, then for G, then for B.
type colorRow[T uint16 | int16] []T

// channels returns the values of the three channels.
func (r colorRow[T]) channels() (red, green, blue []T) {
	n := len(r) / 3
	return r[:n], r[n:][:n], r[2*n:][:n]
}

// brightness calculates the brightness of each pixel from linear values.
//
// Parameters:
//   - src: the colors.
//   - dst: receives the result.
func (t *sharpTables) brightness(src colorRow[uint16], dst []uint16) {
	red, green, blue := src.channels()
	for i := range dst {
		v := luminance(int64(t.toLinear[red[i]]), int64(t.toLinear[green[i]]), int64(t.toLinear[blue[i]]))
		dst[i] = uint16(t.gamma(uint32(v)))
	}
}

// differences calculates the average color of each 2x2 pixels, minus its brightness.
//
// Parameters:
//   - top, bottom: the two rows of pixels.
//   - dst: receives the result.
func (t *sharpTables) differences(top, bottom colorRow[uint16], dst colorRow[int16]) {
	average := func(a, b []uint16, i int) int32 {
		return int32(t.gamma((t.toLinear[a[2*i]] + t.toLinear[a[2*i+1]] + t.toLinear[b[2*i]] + t.toLinear[b[2*i+1]] + 2) >> 2))
	}
	topRed, topGreen, topBlue := top.channels()
	bottomRed, bottomGreen, bottomBlue := bottom.channels()
	dstRed, dstGreen, dstBlue := dst.channels()
	for i := range dstRed {
		r, g, b := average(topRed, bottomRed, i), average(topGreen, bottomGreen, i), average(topBlue, bottomBlue, i)
		w := luminance(int64(r), int64(g), int64(b))
		dstRed[i], dstGreen[i], dstBlue[i] = int16(r-w), int16(g-w), int16(b-w)
	}
}

// sharpConverter improves the planes until the decoder gives almost the same picture. The width and the height are even.
// Each plane has a target and the current value.
type sharpConverter struct {
	*sharpTables
	width, height       int
	targetY, bestY      []uint16
	targetC, bestC      []int16 // See sharpTables.differences.
	top, bottom         colorRow[uint16]
	brightnesses        []uint16
	resultingDifference colorRow[int16]
}

// colors returns a row of differences.
//
// Parameters:
//   - plane: targetC or bestC.
//   - y: the row.
func (c *sharpConverter) colors(plane []int16, y int) colorRow[int16] {
	n := c.width / 2 * 3
	return plane[y*n:][:n]
}

// rows returns two rows of brightness.
//
// Parameters:
//   - plane: targetY or bestY.
//   - y: the number of the first row, divided by 2.
func (c *sharpConverter) rows(plane []uint16, y int) []uint16 { return plane[2*y*c.width:][:2*c.width] }

// convertSharp converts a picture with the slow method.
//
// Parameters:
//   - pixels, stride: see FromRGBA.
func (p *Picture) convertSharp(pixels []byte, stride int) {
	width, height := (p.Width+1)&^1, (p.Height+1)&^1
	c := &sharpConverter{
		sharpTables: sharpGamma(), width: width, height: height,
		targetY: make([]uint16, width*height), bestY: make([]uint16, width*height),
		targetC: make([]int16, width/2*3*height/2), bestC: make([]int16, width/2*3*height/2),
		top: make([]uint16, 3*width), bottom: make([]uint16, 3*width), brightnesses: make([]uint16, 2*width),
		resultingDifference: make([]int16, width/2*3),
	}
	c.load(p, pixels, stride)
	previous := ^uint64(0)
	for i := range 4 {
		difference := c.improve()
		if i > 0 && (difference < uint64(3*width*height) || difference > previous) {
			break
		}
		previous = difference
	}
	c.store(p)
}

// load calculates the targets from the picture.
//
// Parameters:
//   - p: the size of the picture.
//   - pixels, stride: see FromRGBA.
func (c *sharpConverter) load(p *Picture, pixels []byte, stride int) {
	loadRow := func(dst colorRow[uint16], y int) {
		src := pixels[min(y, p.Height-1)*stride:]
		red, green, blue := dst.channels()
		for x := range red {
			pixel := src[4*min(x, p.Width-1):][:4]
			red[x], green[x] = uint16(pixel[0])<<sharpShift, uint16(pixel[1])<<sharpShift
			blue[x] = uint16(pixel[2]) << sharpShift
		}
	}
	for y := range c.height / 2 {
		target, best := c.rows(c.targetY, y), c.rows(c.bestY, y)
		for i, row := range []colorRow[uint16]{c.top, c.bottom} {
			loadRow(row, 2*y+i)
			red, green, blue := row.channels()
			for x := range red {
				best[i*c.width+x] = uint16(luminance(int64(red[x]), int64(green[x]), int64(blue[x])))
			}
			c.brightness(row, target[i*c.width:][:c.width])
		}
		c.differences(c.top, c.bottom, c.colors(c.targetC, y))
	}
	copy(c.bestC, c.targetC)
}

// improve calculates the picture of the decoder and changes the planes to correct the differences. It returns the sum of
// the differences.
func (c *sharpConverter) improve() (sum uint64) {
	previous := c.colors(c.bestC, 0)
	for y := range c.height / 2 {
		current, next := c.colors(c.bestC, y), c.colors(c.bestC, min(y+1, c.height/2-1))
		best := c.rows(c.bestY, y)
		c.interpolate(best[:c.width], current, previous, c.top)
		c.interpolate(best[c.width:], current, next, c.bottom)
		// The C version also uses the changed row for the next row.
		previous = current

		c.brightness(c.top, c.brightnesses[:c.width])
		c.brightness(c.bottom, c.brightnesses[c.width:])
		c.differences(c.top, c.bottom, c.resultingDifference)
		for i, target := range c.rows(c.targetY, y) {
			d := int(target) - int(c.brightnesses[i])
			best[i] = uint16(max(0, min(int(best[i])+d, sharpMax)))
			sum += uint64(max(d, -d))
		}
		for i, target := range c.colors(c.targetC, y) {
			current[i] += target - c.resultingDifference[i]
		}
	}
	return sum
}

// interpolate calculates one row of the picture of the decoder.
//
// Parameters:
//   - brightness: the row of the plane Y.
//   - near, far: the nearest row of the colors and the row on the other side.
//   - out: receives the colors.
func (c *sharpConverter) interpolate(brightness []uint16, near, far colorRow[int16], out colorRow[uint16]) {
	clipped := func(w uint16, d int) uint16 { return uint16(max(0, min(int(w)+d, sharpMax))) }
	n, last := c.width/2, c.width-1
	for channel := range 3 {
		a, b := near[channel*n:][:n], far[channel*n:][:n]
		dst := out[channel*c.width:][:c.width]
		dst[0] = clipped(brightness[0], (3*int(a[0])+int(b[0])+2)>>2)
		for i := range n - 1 {
			a0, a1, b0, b1 := int(a[i]), int(a[i+1]), int(b[i]), int(b[i+1])
			dst[2*i+1] = clipped(brightness[2*i+1], (9*a0+3*a1+3*b0+b1+8)>>4)
			dst[2*i+2] = clipped(brightness[2*i+2], (9*a1+3*a0+3*b1+b0+8)>>4)
		}
		dst[last] = clipped(brightness[last], (3*int(a[n-1])+int(b[n-1])+2)>>2)
	}
}

// store converts the result to the planes of a picture.
//
// Parameters:
//   - p: the picture.
func (c *sharpConverter) store(p *Picture) {
	const shift = fixBits + sharpShift
	for y := range p.Height {
		red, green, blue := c.colors(c.bestC, y/2).channels()
		dst := p.Y[y*p.YStride:][:p.Width]
		for x, w := range c.bestY[y*c.width:][:p.Width] {
			r, g, b := int(red[x/2])+int(w), int(green[x/2])+int(w), int(blue[x/2])+int(w)
			dst[x] = clip((16839*r + 33059*g + 6420*b + 16<<shift + 1<<(shift-1)) >> shift)
		}
	}
	for y := range c.height / 2 {
		red, green, blue := c.colors(c.bestC, y).channels()
		dstU, dstV := p.U[y*p.UVStride:], p.V[y*p.UVStride:]
		for x := range red {
			// The factors for the colors are also correct with 2 additional bits instead of a sum of 4 pixels.
			r, g, b := int(red[x]), int(green[x]), int(blue[x])
			dstU[x] = toU(r, g, b, 1<<(shift-1))
			dstV[x] = toV(r, g, b, 1<<(shift-1))
		}
	}
}
