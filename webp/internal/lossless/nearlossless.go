package lossless

import "slices"

// stepBits converts the quality of a nearly lossless picture to a number of bits to remove.
//
// Parameters:
//   - quality: from 0 for the largest loss to 100 for no loss.
func stepBits(quality int) int { return 5 - quality/20 }

// roundPixel rounds all channels of a pixel to a multiple of a power of 2, or to 255.
//
// Parameters:
//   - color: the pixel.
//   - bits: the number of bits to remove.
func roundPixel(color uint32, bits int) uint32 {
	mask := uint32(1)<<bits - 1
	result := uint32(0)
	for shift := 0; shift < 32; shift += 8 {
		v := color >> shift & 0xff
		// If both values are equally near, select the one that is an even multiple.
		v += mask>>1 + v>>bits&1
		if v > 0xff {
			v = 0xff
		} else {
			v &^= mask
		}
		result |= v << shift
	}
	return result
}

// roundPixels removes small differences between pixels, but not in smooth areas, where the change is visible.
//
// Parameters:
//   - p: the picture. The function does not change it.
//   - quality: from 0 for the largest loss to 99.
func roundPixels(p *Picture, quality int) *Picture {
	const minimumSize = 64 // Do not change small icons.
	result := &Picture{p.Width, p.Height, slices.Clone(p.Pix)}
	if p.Width < minimumSize && p.Height < minimumSize || p.Height < 3 {
		return result
	}
	above, current := make([]uint32, p.Width), make([]uint32, p.Width)
	for bits := stepBits(quality); bits > 0; bits-- {
		copy(current, result.row(0))
		for y := 1; y < p.Height-1; y++ {
			above, current = current, above
			row, below := result.row(y), result.row(y+1)
			copy(current, row)
			for x := 1; x < p.Width-1; x++ {
				color := current[x]
				limit := uint8(1 << bits)
				isSmooth := maximumDifference(color, current[x-1]) < limit && maximumDifference(color, current[x+1]) < limit &&
					maximumDifference(color, above[x]) < limit && maximumDifference(color, below[x]) < limit
				if !isSmooth {
					row[x] = roundPixel(color, bits)
				}
			}
		}
	}
	return result
}
