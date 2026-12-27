package yuv

import (
	"sync"

	"github.com/avsuite-go/imagelibs/webp/internal/cmath"
)

const (
	fixBits = 16 // The number of digits after the point in the factors of the conversion.
	half    = 1 << (fixBits - 1)
)

// Options controls the conversion from RGB.
type Options struct {
	Dithering float32 // The amount of noise that hides steps in smooth areas, from 0 to 1.
	Sharp     bool    // Use a slow method that keeps edges between colors sharp.
}

// clip limits a value to the range of a byte.
//
// Parameters:
//   - v: the value.
func clip(v int) byte { return byte(max(0, min(v, 255))) }

// toY returns the luma of a color.
//
// Parameters:
//   - r, g, b: the color.
//   - rounding: the value to add before the division.
func toY(r, g, b, rounding int) byte {
	return byte((16839*r + 33059*g + 6420*b + rounding + 16<<fixBits) >> fixBits)
}

// toU returns the value U of a color.
//
// Parameters:
//   - r, g, b: the sums of the colors of 4 pixels.
//   - rounding: the value to add before the division.
func toU(r, g, b, rounding int) byte {
	return clip((-9719*r - 19081*g + 28800*b + rounding + 128<<(fixBits+2)) >> (fixBits + 2))
}

// toV returns the value V of a color.
//
// Parameters:
//   - r, g, b, rounding: see toU.
func toV(r, g, b, rounding int) byte {
	return clip((28800*r - 24116*g - 4684*b + rounding + 128<<(fixBits+2)) >> (fixBits + 2))
}

// rounder returns the values to add before a division.
type rounder interface {
	// next returns a value.
	//
	// Parameters:
	//   - bits: the logarithm of the divisor.
	next(bits int) int
}

// nearest rounds to the nearest number.
type nearest struct{}

// next returns half of the divisor.
//
// Parameters:
//   - bits: see rounder.
func (nearest) next(bits int) int { return 1 << (bits - 1) }

// noise makes random numbers (subtractive generator of D. Knuth).
type noise struct {
	table         [55]int32
	first, second int
	amplitude     int // The maximum is 256.
}

// noiseTable has the start values of the random numbers.
var noiseTable = [55]int32{
	0x0de15230, 0x03b31886, 0x775faccb, 0x1c88626a, 0x68385c55, 0x14b3b828, 0x4a85fef8, 0x49ddb84b, 0x64fcf397,
	0x5c550289, 0x4a290000, 0x0d7ec1da, 0x5940b7ab, 0x5492577d, 0x4e19ca72, 0x38d38c69, 0x0c01ee65, 0x32a1755f,
	0x5437f652, 0x5abb2c32, 0x0faa57b1, 0x73f533e7, 0x685feeda, 0x7563cce2, 0x6e990e83, 0x4730a7ed, 0x4fc0d9c6,
	0x496b153c, 0x4f1403fa, 0x541afb0c, 0x73990b32, 0x26d7cb1c, 0x6fcc3706, 0x2cbb77d8, 0x75762f2a, 0x6425ccdd,
	0x24b35461, 0x0a7d8715, 0x220414a8, 0x141ebf67, 0x56b41583, 0x73e502e3, 0x44cab16f, 0x28264d42, 0x73baaefb,
	0x0a50ebed, 0x1d6ab6fb, 0x0d3ad40b, 0x35db3b68, 0x2b081e83, 0x77ce6b95, 0x5181e5f0, 0x78853bbc, 0x009f9494,
	0x27e5ed3c,
}

// newNoise makes a generator.
//
// Parameters:
//   - amplitude: from 0 to 1.
func newNoise(amplitude float32) *noise {
	return &noise{table: noiseTable, second: 31, amplitude: int(256 * min(amplitude, 1))}
}

// next returns a random number.
//
// Parameters:
//   - bits: see rounder.
func (n *noise) next(bits int) int {
	// The numbers have 31 bits.
	v := (n.table[n.first] - n.table[n.second]) & 0x7fffffff
	n.table[n.first] = v
	n.first = (n.first + 1) % len(n.table)
	n.second = (n.second + 1) % len(n.table)
	centered := int(v << 1 >> (32 - bits))
	return centered*n.amplitude>>8 + 1<<(bits-1)
}

const (
	linearBits = 12 // The number of bits of a linear value.
	tableBits  = 7  // The number of bits between two elements of gammaTables.toGamma.
)

// gammaTables converts colors to linear values, which are correct for averages.
type gammaTables struct {
	toLinear [256]uint32
	toGamma  [1<<(linearBits-tableBits) + 1]int
}

// gamma makes the tables.
var gamma = sync.OnceValue(func() *gammaTables {
	t := new(gammaTables)
	// These variables prevent exact constants, which give different results from C.
	exponent, norm, limit := 0.80, 255.0, float64(1<<linearBits-1)
	norm = 1 / norm
	scale := (1 << tableBits) / limit
	for v := range t.toLinear {
		t.toLinear[v] = uint32(float64(cmath.Pow(norm*float64(v), exponent)*limit) + 0.5)
	}
	for v := range t.toGamma {
		t.toGamma[v] = int(float64(255*cmath.Pow(scale*float64(v), 1/exponent)) + 0.5)
	}
	return t
})

// sum converts a sum of 4 linear values to a sum of 4 colors.
//
// Parameters:
//   - v: the sum.
func (t *gammaTables) sum(v uint32) uint16 {
	const step = 1 << (tableBits + 2)
	n, x := int(v/step), int(v%step)
	y := t.toGamma[n+1]*x + t.toGamma[n]*(step-x)
	return uint16((y + 1<<(tableBits-1)) >> tableBits)
}

// average returns the sums of the colors of 2x2 pixels. If the pixels are only in part transparent, the pixels with a high
// alpha value are more important.
//
// Parameters:
//   - top, bottom: the two pixels in each row, as RGBA.
//   - useAlpha: use the alpha values.
func (t *gammaTables) average(top, bottom *[8]byte, useAlpha bool) (r, g, b int) {
	var sums [3]uint32
	alpha := uint32(top[3]) + uint32(top[7]) + uint32(bottom[3]) + uint32(bottom[7])
	if useAlpha && alpha != 0 && alpha != 4*255 {
		inverse := uint32(1<<19) / alpha
		for i := range sums {
			sum := uint32(top[3])*t.toLinear[top[i]] + uint32(top[7])*t.toLinear[top[4+i]] +
				uint32(bottom[3])*t.toLinear[bottom[i]] + uint32(bottom[7])*t.toLinear[bottom[4+i]]
			sums[i] = sum * inverse >> (19 - 2)
		}
	} else {
		for i := range sums {
			sums[i] = t.toLinear[top[i]] + t.toLinear[top[4+i]] + t.toLinear[bottom[i]] + t.toLinear[bottom[4+i]]
		}
	}
	return int(t.sum(sums[0])), int(t.sum(sums[1])), int(t.sum(sums[2]))
}

// FromRGBA converts a picture. The result has alpha values only if a pixel is not opaque.
//
// Parameters:
//   - pixels: the pixels, with the bytes R, G, B and A.
//   - width, height: the size.
//   - stride: the number of bytes from one row to the next.
//   - o: the options.
func FromRGBA(pixels []byte, width, height, stride int, o Options) *Picture {
	alpha := make([]byte, width*height)
	isOpaque := true
	for y := range height {
		src := pixels[y*stride:][:4*width]
		for x := range width {
			alpha[y*width+x] = src[4*x+3]
			isOpaque = isOpaque && src[4*x+3] == 0xff
		}
	}
	p := newPicture(width, height, false)
	if !isOpaque {
		p.A, p.AStride = alpha, width
	}
	if o.Sharp && width >= 4 && height >= 4 {
		p.convertSharp(pixels, stride)
		return p
	}
	var rounding rounder = nearest{}
	if o.Dithering > 0 {
		rounding = newNoise(o.Dithering)
	}
	for y := 0; y < height; y += 2 {
		top := pixels[y*stride:][:4*width]
		bottom := top
		p.convertLuma(y, top, rounding)
		if y+1 < height {
			bottom = pixels[(y+1)*stride:][:4*width]
			p.convertLuma(y+1, bottom, rounding)
		}
		p.convertChroma(y/2, top, bottom, rounding)
	}
	return p
}

// convertLuma converts a row of the plane Y.
//
// Parameters:
//   - y: the row.
//   - src: the pixels.
//   - rounding: the rounding method.
func (p *Picture) convertLuma(y int, src []byte, rounding rounder) {
	dst := p.Y[y*p.YStride:][:p.Width]
	for x := range dst {
		c := src[4*x:][:4]
		dst[x] = toY(int(c[0]), int(c[1]), int(c[2]), rounding.next(fixBits))
	}
}

// convertChroma converts a row of the planes U and V.
//
// Parameters:
//   - y: the row.
//   - top, bottom: the two rows of pixels.
//   - rounding: the rounding method.
func (p *Picture) convertChroma(y int, top, bottom []byte, rounding rounder) {
	t := gamma()
	dstU, dstV := p.U[y*p.UVStride:], p.V[y*p.UVStride:]
	for x := range (p.Width + 1) / 2 {
		var a, b *[8]byte
		if 8*x+8 <= len(top) {
			a, b = (*[8]byte)(top[8*x:]), (*[8]byte)(bottom[8*x:])
		} else { // Use the last pixel two times.
			a, b = new([8]byte), new([8]byte)
			copy(a[copy(a[:], top[8*x:]):], top[8*x:])
			copy(b[copy(b[:], bottom[8*x:]):], bottom[8*x:])
		}
		red, green, blue := t.average(a, b, p.A != nil)
		dstU[x] = toU(red, green, blue, rounding.next(fixBits+2))
		dstV[x] = toV(red, green, blue, rounding.next(fixBits+2))
	}
}
