package lossless

// colorFactors tells how much of a channel to subtract from a different one. The value 32 is the complete channel.
type colorFactors struct{ greenToRed, greenToBlue, redToBlue int8 }

// pixel returns the factors as the pixel that the file contains.
func (f colorFactors) pixel() uint32 {
	return black | uint32(uint8(f.redToBlue))<<16 | uint32(uint8(f.greenToBlue))<<8 | uint32(uint8(f.greenToRed))
}

// factorsFrom is the reverse of pixel.
//
// Parameters:
//   - pixel: the pixel.
func factorsFrom(pixel uint32) colorFactors {
	return colorFactors{greenToRed: int8(pixel), greenToBlue: int8(pixel >> 8), redToBlue: int8(pixel >> 16)}
}

// scaled returns a part of a channel.
//
// Parameters:
//   - factor: the factor.
//   - value: the value of the channel. It has a sign, because it is usually a difference.
func scaled(factor, value int8) int { return int(factor) * int(value) >> 5 }

// red returns the new red value of a pixel.
//
// Parameters:
//   - color: the pixel.
func (f colorFactors) red(color uint32) uint8 {
	return uint8(int(color>>16) - scaled(f.greenToRed, int8(color>>8)))
}

// blue returns the new blue value of a pixel.
//
// Parameters:
//   - color: the pixel.
func (f colorFactors) blue(color uint32) uint8 {
	return uint8(int(color) - scaled(f.greenToBlue, int8(color>>8)) - scaled(f.redToBlue, int8(color>>16)))
}

// colorTile finds the best factors for one tile.
type colorTile struct {
	pixels        []uint32 // The picture, from the first pixel of the tile.
	stride        int
	width, height int
	left, above   colorFactors // The factors of the tiles near it.
	quality       int
}

// neighborBonus is the reduction of the cost if a factor is 0, or the same as the factor of a tile near it.
const neighborBonus = 3 << precisionBits

// bonus returns the reduction of the cost for a factor.
//
// Parameters:
//   - factor: the factor.
//   - left, above: the factors of the tiles near it.
func bonus(factor, left, above int8) (total int64) {
	for _, other := range [...]int8{left, above, 0} {
		if factor == other {
			total += neighborBonus
		}
	}
	return total
}

// channelCost estimates the size of a channel.
//
// Parameters:
//   - counts: the distribution of the tile.
//   - total: the distribution of all completed tiles.
func channelCost(counts, total *[256]uint32) int64 {
	return int64(combinedShannonEntropy(counts, total)) + smallValueBias(counts, 3, 240)
}

// redCost estimates the size of the red channel.
//
// Parameters:
//   - f: the factors to try.
//   - total: the distribution of all completed tiles.
func (t *colorTile) redCost(f colorFactors, total *[256]uint32) int64 {
	var counts [256]uint32
	for y := range t.height {
		for _, color := range t.pixels[y*t.stride:][:t.width] {
			counts[f.red(color)]++
		}
	}
	return channelCost(&counts, total) - bonus(f.greenToRed, t.left.greenToRed, t.above.greenToRed)
}

// blueCost estimates the size of the blue channel.
//
// Parameters:
//   - f: the factors to try.
//   - total: the distribution of all completed tiles.
func (t *colorTile) blueCost(f colorFactors, total *[256]uint32) int64 {
	var counts [256]uint32
	for y := range t.height {
		for _, color := range t.pixels[y*t.stride:][:t.width] {
			counts[f.blue(color)]++
		}
	}
	return channelCost(&counts, total) - bonus(f.greenToBlue, t.left.greenToBlue, t.above.greenToBlue) -
		bonus(f.redToBlue, t.left.redToBlue, t.above.redToBlue)
}

// bestFactors tries many factors and returns the best ones.
//
// Parameters:
//   - red, blue: the distributions of all completed tiles.
func (t *colorTile) bestFactors(red, blue *[256]uint32) (best colorFactors) {
	bestCost := t.redCost(best, red)
	for i := range 4 + 7*t.quality>>8 {
		step := int8(32 >> i)
		for _, offset := range [...]int8{-step, step} {
			candidate := best // The first offset can change it.
			candidate.greenToRed += offset
			if cost := t.redCost(candidate, red); cost < bestCost {
				best, bestCost = candidate, cost
			}
		}
	}

	directions := [...][2]int8{{0, -1}, {0, 1}, {-1, 0}, {1, 0}, {-1, -1}, {-1, 1}, {1, -1}, {1, 1}}
	steps := []int8{16, 16, 8, 4, 2, 2, 2}
	switch {
	case t.quality < 25:
		steps = steps[:1]
	case t.quality <= 50:
		steps = steps[:4]
	}
	bestCost = t.blueCost(best, blue)
	for _, step := range steps {
		for _, d := range directions {
			candidate := best
			candidate.greenToBlue += d[0] * step
			candidate.redToBlue += d[1] * step
			if cost := t.blueCost(candidate, blue); cost < bestCost {
				best, bestCost = candidate, cost
			}
		}
		if step == 2 && best.greenToBlue == 0 && best.redToBlue == 0 {
			break // The next steps are the same.
		}
	}
	return best
}

// applyCrossColor subtracts a part of the green channel from red and blue, and a part of red from blue.
//
// Parameters:
//   - pixels: the picture to change.
//   - width, height: its size.
//   - bits: the logarithm of the size of the tiles.
//   - quality: the effort, from 0 to 100.
//
// It returns the factors as the pixels of a picture, and the logarithm of the size of the tiles.
func applyCrossColor(pixels []uint32, width, height, bits, quality int) ([]uint32, int) {
	size, columns, rows := 1<<bits, tiles(width, bits), tiles(height, bits)
	factors := make([]uint32, columns*rows)
	var red, blue [256]uint32
	var left, above colorFactors
	for tileY := range rows {
		for tileX := range columns {
			if tileY > 0 {
				above = factorsFrom(factors[(tileY-1)*columns+tileX])
			}
			x, y := tileX*size, tileY*size
			t := colorTile{
				pixels: pixels[y*width+x:], stride: width, width: min(size, width-x), height: min(size, height-y),
				left: left, above: above, quality: quality,
			}
			// The last tile of a row is also the tile to the left of the first one in the next row.
			left = t.bestFactors(&red, &blue)
			factors[tileY*columns+tileX] = left.pixel()
			for row := range t.height {
				line := t.pixels[row*width:][:t.width]
				for i, color := range line {
					line[i] = color&0xff00ff00 | uint32(left.red(color))<<16 | uint32(left.blue(color))
				}
			}
			for row := range t.height {
				start := (y+row)*width + x
				for i := start; i < start+t.width; i++ {
					if color := pixels[i]; !isRepeated(pixels, width, i) {
						red[color>>16&0xff]++
						blue[color&0xff]++
					}
				}
			}
		}
	}
	return shrinkTiles(factors, width, height, bits)
}

// isRepeated tells if a copy of earlier pixels probably contains a pixel. The tokens do not have the color of such a
// pixel.
//
// Parameters:
//   - pixels: the picture.
//   - width: its width.
//   - i: the position of the pixel.
func isRepeated(pixels []uint32, width, i int) bool {
	color := pixels[i]
	if i >= 2 && color == pixels[i-2] && color == pixels[i-1] {
		return true
	}
	return i >= width+2 && pixels[i-2] == pixels[i-width-2] && pixels[i-1] == pixels[i-width-1] && color == pixels[i-width]
}
