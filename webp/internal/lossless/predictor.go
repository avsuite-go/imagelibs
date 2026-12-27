package lossless

import (
	"math"
	"slices"
)

const (
	numPredictors  = 14
	fastPredictor  = 11 // The predictor for the fastest method.
	leftPredictor  = 1
	abovePredictor = 2

	minimumTileBits = 2
	maximumTileBits = 9
)

// average returns the average of each channel, rounded down.
//
// Parameters:
//   - a, b: the pixels.
func average(a, b uint32) uint32 { return (a^b)&0xfefefefe>>1 + a&b }

// absolute returns the absolute value.
//
// Parameters:
//   - v: the number.
func absolute(v int) int { return max(v, -v) }

// nearerDistance returns how much nearer c is to b than to a, for one channel.
//
// Parameters:
//   - a, b, c: the pixels.
//   - shift: the position of the channel.
func nearerDistance(a, b, c uint32, shift int) int {
	z := int(c >> shift & 0xff)
	return absolute(int(b>>shift&0xff)-z) - absolute(int(a>>shift&0xff)-z)
}

// selectNearest returns the pixel a or b for which the difference of the other one and c is smaller.
//
// Parameters:
//   - a, b, c: the pixels.
func selectNearest(a, b, c uint32) uint32 {
	if nearerDistance(a, b, c, 24)+nearerDistance(a, b, c, 16)+nearerDistance(a, b, c, 8)+nearerDistance(a, b, c, 0) <= 0 {
		return a
	}
	return b
}

// clampByte limits a value to the range of a byte.
//
// Parameters:
//   - v: the value.
func clampByte(v int) uint32 { return uint32(min(max(v, 0), 255)) }

// clampedGradient returns a + b - c for each channel.
//
// Parameters:
//   - a, b, c: the pixels.
func clampedGradient(a, b, c uint32) uint32 {
	result := uint32(0)
	for shift := 0; shift < 32; shift += 8 {
		result |= clampByte(int(a>>shift&0xff)+int(b>>shift&0xff)-int(c>>shift&0xff)) << shift
	}
	return result
}

// clampedHalfGradient returns the average of a and b, plus half of its difference from c, for each channel.
//
// Parameters:
//   - a, b, c: the pixels.
func clampedHalfGradient(a, b, c uint32) uint32 {
	middle, result := average(a, b), uint32(0)
	for shift := 0; shift < 32; shift += 8 {
		m := int(middle >> shift & 0xff)
		result |= clampByte(m+(m-int(c>>shift&0xff))/2) << shift
	}
	return result
}

// predict returns the prediction for a pixel.
//
// Parameters:
//   - mode: the number of the predictor.
//   - left, aboveLeft, above, aboveRight: the pixels near it.
func predict(mode int, left, aboveLeft, above, aboveRight uint32) uint32 {
	switch mode {
	case leftPredictor:
		return left
	case abovePredictor:
		return above
	case 3:
		return aboveRight
	case 4:
		return aboveLeft
	case 5:
		return average(average(left, aboveRight), above)
	case 6:
		return average(left, aboveLeft)
	case 7:
		return average(left, above)
	case 8:
		return average(aboveLeft, above)
	case 9:
		return average(above, aboveRight)
	case 10:
		return average(average(left, aboveLeft), average(above, aboveRight))
	case 11:
		return selectNearest(above, left, aboveLeft)
	case 12:
		return clampedGradient(left, above, aboveLeft)
	case 13:
		return clampedHalfGradient(left, above, aboveLeft)
	}
	return black
}

// subtractPrediction calculates pixels minus their predictions. All pixels must have neighbors to the left and above.
//
// Parameters:
//   - mode: the number of the predictor.
//   - current: the row, from the pixel to the left of the first one.
//   - above: the row above it, from the same column. It has one more pixel at the end.
//   - dst: receives the differences.
func subtractPrediction(mode int, current, above, dst []uint32) {
	current, above = current[:len(dst)+1], above[:len(dst)+2]
	// The simple predictors have their own loops, which are faster than the function predict.
	switch mode {
	case 0:
		for i := range dst {
			dst[i] = subPixels(current[i+1], black)
		}
	case 1:
		for i := range dst {
			dst[i] = subPixels(current[i+1], current[i])
		}
	case 2:
		for i := range dst {
			dst[i] = subPixels(current[i+1], above[i+1])
		}
	case 3:
		for i := range dst {
			dst[i] = subPixels(current[i+1], above[i+2])
		}
	case 4:
		for i := range dst {
			dst[i] = subPixels(current[i+1], above[i])
		}
	case 5:
		for i := range dst {
			dst[i] = subPixels(current[i+1], average(average(current[i], above[i+2]), above[i+1]))
		}
	case 6:
		for i := range dst {
			dst[i] = subPixels(current[i+1], average(current[i], above[i]))
		}
	case 7:
		for i := range dst {
			dst[i] = subPixels(current[i+1], average(current[i], above[i+1]))
		}
	case 8:
		for i := range dst {
			dst[i] = subPixels(current[i+1], average(above[i], above[i+1]))
		}
	case 9:
		for i := range dst {
			dst[i] = subPixels(current[i+1], average(above[i+1], above[i+2]))
		}
	case 10:
		for i := range dst {
			dst[i] = subPixels(current[i+1], average(average(current[i], above[i]), average(above[i+1], above[i+2])))
		}
	default:
		for i := range dst {
			dst[i] = subPixels(current[i+1], predict(mode, current[i], above[i], above[i+1], above[i+2]))
		}
	}
}

// predictor replaces the pixels of a picture with their differences from a prediction.
type predictor struct {
	pixels        []uint32
	width, height int
	maximumStep   int  // The maximum quantization, a power of 2. The value 1 keeps the pixels exact.
	isExact       bool // Keep the colors of transparent pixels.
	noGreen       bool // The picture has the result of subtractGreen.

	// current and above are copies of two rows. The last element is the first pixel of the next row.
	current, above []uint32
	// contrast has the largest difference of each pixel from its neighbors, for the quantization.
	contrast, nextContrast []uint8
}

// loadRow copies a row. The row above becomes the previous row.
//
// Parameters:
//   - y: the number of the row.
//   - start, end: the columns. The end can be the width plus 1.
func (p *predictor) loadRow(y, start, end int) {
	p.above, p.current = p.current, p.above
	from := y*p.width + start
	copy(p.current[start:end], p.pixels[from:min(y*p.width+end, len(p.pixels))])
}

// differences calculates the differences for a part of the current row.
//
// Parameters:
//   - mode: the number of the predictor.
//   - y: the number of the row.
//   - start: the first column.
//   - dst: receives the differences.
func (p *predictor) differences(mode, y, start int, dst []uint32) {
	if !p.isExact && (p.maximumStep > 1 || slices.ContainsFunc(p.current[start:start+len(dst)], isTransparent)) {
		p.changeAndSubtract(mode, y, start, dst)
		return
	}
	// The first row and the first column always use the same predictors.
	if start == 0 {
		first := uint32(black)
		if y > 0 {
			first = p.above[0]
		}
		dst[0] = subPixels(p.current[0], first)
		dst = dst[1:]
		start = 1
	}
	if y == 0 {
		mode = leftPredictor
	}
	subtractPrediction(mode, p.current[start-1:], p.above[start-1:], dst)
}

// isTransparent tells if a pixel is fully transparent.
//
// Parameters:
//   - color: the pixel.
func isTransparent(color uint32) bool { return color&alphaMask == 0 }

// changeAndSubtract is differences with changes of the picture, which make the result smaller: it quantizes the
// differences, and sets the colors of transparent pixels.
//
// Parameters: see differences.
func (p *predictor) changeAndSubtract(mode, y, start int, dst []uint32) {
	for i := range dst {
		x := start + i
		var prediction uint32
		switch {
		case y == 0 && x == 0:
			prediction = black
		case y == 0:
			prediction = p.current[x-1]
		case x == 0:
			prediction = p.above[0]
		default:
			prediction = predict(mode, p.current[x-1], p.above[x-1], p.above[x], p.above[x+1])
		}
		difference := subPixels(p.current[x], prediction)
		if p.maximumStep > 1 && mode != 0 && y > 0 && y < p.height-1 && x > 0 && x < p.width-1 {
			difference = quantizeDifference(p.current[x], prediction, p.maximumStep, int(p.contrast[x]), p.noGreen)
			p.current[x] = addPixels(prediction, difference)
		}
		if isTransparent(p.current[x]) {
			// The colors are not visible. A difference of 0 is the best one for the compression.
			difference &= alphaMask
			p.current[x] = prediction &^ alphaMask
			if x == 0 && y != 0 {
				p.above[p.width] = p.current[0]
			}
		}
		dst[i] = difference
	}
}

// loadContrast calculates the contrast for a row that is not the first or the last one.
//
// Parameters:
//   - dst: receives the values.
//   - y: the number of the row.
//   - start, end: the columns. The function does not calculate a value for the first and the last one.
func (p *predictor) loadContrast(dst []uint8, y, start, end int) {
	at := func(x, y int) uint32 {
		color := p.pixels[y*p.width+x]
		if p.noGreen {
			return addGreen(color)
		}
		return color
	}
	if end-start <= 2 {
		return
	}
	left, color := at(start, y), at(start+1, y)
	for x := start + 1; x < end-1; x++ {
		right := at(x+1, y)
		dst[x] = max(maximumDifference(color, at(x, y-1)), maximumDifference(color, at(x, y+1)),
			maximumDifference(color, left), maximumDifference(color, right))
		left, color = color, right
	}
}

// maximumDifference returns the largest difference of the channels.
//
// Parameters:
//   - a, b: the pixels.
func maximumDifference(a, b uint32) uint8 {
	result := 0
	for shift := 0; shift < 32; shift += 8 {
		result = max(result, absolute(int(a>>shift&0xff)-int(b>>shift&0xff)))
	}
	return uint8(result)
}

// quantizeDifference returns an approximate difference of a pixel from its prediction.
//
// Parameters:
//   - color, prediction: the pixels.
//   - step: the maximum quantization.
//   - contrast: the largest difference of the pixel from its neighbors. The quantization is smaller than this value.
//   - noGreen: the pixels have the result of subtractGreen.
func quantizeDifference(color, prediction uint32, step, contrast int, noGreen bool) uint32 {
	if contrast <= 2 {
		return subPixels(color, prediction)
	}
	for step >= contrast {
		step >>= 1
	}
	alpha := uint8(color>>24) - uint8(prediction>>24)
	if a := color >> 24; a != 0 && a != 0xff {
		alpha = quantizeChannel(uint8(a), uint8(prediction>>24), 0xff, step)
	}
	green := quantizeChannel(uint8(color>>8), uint8(prediction>>8), 0xff, step)
	// The decoder adds green to red and blue. Correct their values, so that they do not have the error of green also.
	newGreen, greenError := uint8(0), uint8(0)
	if noGreen {
		newGreen = uint8(prediction>>8) + green
		greenError = newGreen - uint8(color>>8)
	}
	red := quantizeChannel(uint8(color>>16)-greenError, uint8(prediction>>16), 0xff-newGreen, step)
	blue := quantizeChannel(uint8(color)-greenError, uint8(prediction), 0xff-newGreen, step)
	return uint32(alpha)<<24 | uint32(red)<<16 | uint32(green)<<8 | uint32(blue)
}

// quantizeChannel rounds the difference of one channel to a multiple of a step, modulo 256.
//
// Parameters:
//   - value, prediction: the values of the channel.
//   - boundary: the maximum value. The result must not go past it to 0.
//   - step: the quantization, a power of 2.
func quantizeChannel(value, prediction, boundary uint8, step int) uint8 {
	difference := int(value - prediction)
	limit := int(boundary - prediction)
	lower := difference &^ (step - 1)
	upper := lower + step
	bias := 0 // If both are equally near, select the one that is nearer to the prediction.
	if int(boundary-value) < limit {
		bias = 1
	}
	if difference-lower < upper-difference+bias {
		if difference > limit && lower <= limit {
			return uint8(lower + step>>1)
		}
		return uint8(lower)
	}
	if difference <= limit && upper > limit {
		return uint8(lower + step>>1)
	}
	return uint8(upper)
}

// pixelHistogram has the distributions of the channels alpha, red, green and blue.
type pixelHistogram [4][256]uint32

// add counts pixels.
//
// Parameters:
//   - pixels: the pixels.
func (h *pixelHistogram) add(pixels []uint32) {
	for _, p := range pixels {
		h[0][p>>24]++
		h[1][p>>16&0xff]++
		h[2][p>>8&0xff]++
		h[3][p&0xff]++
	}
}

// addAll adds the counts of a different histogram.
//
// Parameters:
//   - other: the histogram.
func (h *pixelHistogram) addAll(other *pixelHistogram) {
	for channel := range h {
		addCounts(h[channel][:], other[channel][:])
	}
}

// smallValueBias returns a negative cost for a distribution with many values near 0.
//
// Parameters:
//   - counts: the distribution of a channel.
//   - zeroWeight: the weight of the value 0.
//   - weight: the weight of the values 1 and 255, in percent. The next values have less weight.
func smallValueBias(counts *[256]uint32, zeroWeight, weight uint64) int64 {
	total := zeroWeight * uint64(counts[0]) << precisionBits
	weight <<= precisionBits
	for i := 1; i < 16; i++ {
		total += divRoundUnsigned(weight*uint64(counts[i]+counts[256-i]), 100)
		weight = divRoundUnsigned(6*weight, 10)
	}
	return -divRound(int64(total), 10)
}

// predictorLevel finds the best predictors for one size of the tiles.
type predictorLevel struct {
	bits      int
	columns   int
	modes     []uint32                      // The predictor of each tile, as the pixels of a picture.
	perMode   [numPredictors]pixelHistogram // The differences of the current tile for each predictor.
	total     pixelHistogram                // The differences of all completed tiles.
	modeCount [numPredictors]uint32
}

// modeAt returns the predictor of a completed tile, or -1 for a tile outside the picture.
//
// Parameters:
//   - x, y: the position of the tile.
func (l *predictorLevel) modeAt(x, y int) int {
	if x < 0 || y < 0 {
		return -1
	}
	return int(l.modes[y*l.columns+x] >> 8 & 0xff)
}

// completeTile selects the best predictor for the current tile.
//
// Parameters:
//   - x, y: the position of the tile.
func (l *predictorLevel) completeTile(x, y int) {
	const neighborBonus = 15 << precisionBits // For the predictor of a tile to the left or above.
	left, above := l.modeAt(x-1, y), l.modeAt(x, y-1)
	best, bestCost := 0, int64(math.MaxInt64)
	for mode := range numPredictors {
		cost := int64(0)
		for channel := range l.total {
			counts := &l.perMode[mode][channel]
			cost += smallValueBias(counts, 1, 94) + int64(combinedShannonEntropy(counts, &l.total[channel]))
		}
		if mode == left {
			cost -= neighborBonus
		}
		if mode == above {
			cost -= neighborBonus
		}
		if cost < bestCost {
			best, bestCost = mode, cost
		}
	}
	l.total.addAll(&l.perMode[best])
	l.modes[y*l.columns+x] = black | uint32(best)<<8
	l.modeCount[best]++
}

// cost estimates the size of the picture with the predictors of this level.
func (l *predictorLevel) cost() int64 {
	total := shannonEntropy(l.modeCount[:])
	for channel := range l.total {
		total += shannonEntropy(l.total[channel][:])
	}
	return int64(total)
}

// maximumDirectBits is the maximum size of a tile that gets its counts directly from the pixels. For a larger tile, it
// is faster to add the histograms of the smaller tiles.
const maximumDirectBits = 4

// examineTile calculates the differences of a tile for all predictors.
//
// Parameters:
//   - tileX, tileY: the position of the tile in the first level.
//   - levels: receive the differences. The function changes only the first levels.
func (p *predictor) examineTile(tileX, tileY int, levels []*predictorLevel) {
	bits := levels[0].bits
	startX, startY := tileX<<bits, tileY<<bits
	endX, endY := min(startX+1<<bits, p.width), min(startY+1<<bits, p.height)
	direct := 1
	for direct < len(levels) && levels[direct].bits <= maximumDirectBits {
		direct++
	}
	// The predictors also use one column at each side of the tile.
	left, right := max(startX-1, 0), min(endX+1, p.width)
	var memory [1 << maximumTileBits]uint32
	differences := memory[:endX-startX]
	for mode := range numPredictors {
		if startY > 0 {
			p.loadRow(startY-1, left, endX+1)
		}
		for y := startY; y < endY; y++ {
			p.loadRow(y, left, endX+1)
			if p.maximumStep > 1 && y > 0 && y < p.height-1 {
				p.loadContrast(p.contrast, y, left, right)
			}
			p.differences(mode, y, startX, differences)
			for _, l := range levels[:direct] {
				l.perMode[mode].add(differences)
			}
		}
	}
}

// selectPredictors finds the best size of the tiles, and the best predictor for each tile.
//
// Parameters:
//   - minimumBits, maximumBits: the logarithms of the sizes to try.
//
// It returns the predictors as the pixels of a picture, and the logarithm of the size.
func (p *predictor) selectPredictors(minimumBits, maximumBits int) (modes []uint32, bits int) {
	var levels []*predictorLevel
	for bits := minimumBits; bits <= maximumBits; bits++ {
		columns := tiles(p.width, bits)
		levels = append(levels, &predictorLevel{bits: bits, columns: columns, modes: make([]uint32, columns*tiles(p.height, bits))})
	}
	last := len(levels) - 1
	for y := range tiles(p.height, levels[last].bits) {
		for x := range levels[last].columns {
			p.examineLevel(levels, last, x, y)
		}
	}

	best, bestCost := levels[0], int64(math.MaxInt64)
	for _, l := range levels {
		if cost := l.cost(); cost < bestCost {
			best, bestCost = l, cost
		}
	}
	return shrinkTiles(best.modes, p.width, p.height, best.bits)
}

// examineLevel examines one tile of a level, after the smaller tiles that it contains.
//
// Parameters:
//   - levels: all levels.
//   - n: the index of the level.
//   - x, y: the position of the tile.
func (p *predictor) examineLevel(levels []*predictorLevel, n, x, y int) {
	l := levels[n]
	if n == 0 {
		p.examineTile(x, y, levels)
	} else {
		part := levels[n-1]
		for partY := 2 * y; partY < min(2*y+2, tiles(p.height, part.bits)); partY++ {
			for partX := 2 * x; partX < min(2*x+2, part.columns); partX++ {
				p.examineLevel(levels, n-1, partX, partY)
			}
		}
	}
	l.completeTile(x, y)
	if n+1 < len(levels) && levels[n+1].bits > maximumDirectBits {
		for mode := range l.perMode {
			levels[n+1].perMode[mode].addAll(&l.perMode[mode])
		}
	}
	clear(l.perMode[:])
}

// apply replaces the pixels with their differences.
//
// Parameters:
//   - modes: the predictor of each tile, or nil for the fastest method.
//   - bits: the logarithm of the size of the tiles.
func (p *predictor) apply(modes []uint32, bits int) {
	columns := tiles(p.width, bits)
	for y := range p.height {
		p.loadRow(y, 0, p.width+1)
		row := p.pixels[y*p.width:][:p.width]
		if p.maximumStep > 1 {
			// Calculate the contrast of the next row now, because it needs the pixels of this row.
			p.contrast, p.nextContrast = p.nextContrast, p.contrast
			if y+2 < p.height {
				p.loadContrast(p.nextContrast, y+1, 0, p.width)
			}
		}
		for x := 0; x < p.width; x += 1 << bits {
			mode := int(modes[(y>>bits)*columns+x>>bits] >> 8 & 0xff)
			p.differences(mode, y, x, row[x:min(x+1<<bits, p.width)])
		}
	}
}

// predictorOptions controls applyPredictors.
type predictorOptions struct {
	minimumBits, maximumBits int  // The logarithms of the sizes of tiles to try.
	isFast                   bool // Use only one predictor.
	maximumStep              int
	isExact, noGreen         bool
}

// applyPredictors replaces the pixels of a picture with their differences from a prediction.
//
// Parameters:
//   - pixels: the picture.
//   - width, height: its size.
//   - o: the options.
//
// It returns the predictors as the pixels of a picture, and the logarithm of the size of the tiles.
func applyPredictors(pixels []uint32, width, height int, o predictorOptions) (modes []uint32, bits int) {
	p := &predictor{
		pixels: pixels, width: width, height: height, maximumStep: o.maximumStep, isExact: o.isExact, noGreen: o.noGreen,
		current: make([]uint32, width+1), above: make([]uint32, width+1),
	}
	if o.isFast {
		// This method keeps the picture exact.
		p.isExact, p.maximumStep = true, 1
		modes = make([]uint32, tiles(width, o.maximumBits)*tiles(height, o.maximumBits))
		for i := range modes {
			modes[i] = black | fastPredictor<<8
		}
		p.apply(modes, o.maximumBits)
		return modes, o.maximumBits
	}
	if o.maximumStep > 1 {
		p.contrast, p.nextContrast = make([]uint8, width), make([]uint8, width)
	}
	modes, bits = p.selectPredictors(o.minimumBits, o.maximumBits)
	p.apply(modes, bits)
	return modes, bits
}

// shrinkTiles finds out if larger tiles can contain the same values.
//
// Parameters:
//   - values: the value of each tile. The function can change them.
//   - width, height: the size of the picture.
//   - bits: the logarithm of the size of the tiles.
//
// It returns the values of the larger tiles and the logarithm of their size.
func shrinkTiles(values []uint32, width, height, bits int) ([]uint32, int) {
	columns, rows := tiles(width, bits), tiles(height, bits)
	row := func(y int) []uint32 { return values[y*columns:][:columns] }

	best := bits
	for best < maximumTileBits {
		size := 1 << (best - bits)
		isEqual := true
		for y := 0; isEqual && y+size < rows; y += 2 * size {
			isEqual = slices.Equal(row(y), row(y+size))
		}
		if !isEqual {
			break
		}
		best++
	}
	for ; best > bits; best-- {
		size := 1 << (best - bits)
		isEqual := true
		for y := 0; isEqual && y < rows; y++ {
			for x, v := range row(y) {
				if v != row(y)[x&^(size-1)] {
					isEqual = false
					break
				}
			}
		}
		if isEqual {
			break
		}
	}
	if best == bits {
		return values[:columns*rows], bits
	}
	size, newColumns, newRows := 1<<(best-bits), tiles(width, best), tiles(height, best)
	for y := range newRows {
		for x := range newColumns {
			values[y*newColumns+x] = values[size*(y*columns+x)]
		}
	}
	return values[:newColumns*newRows], best
}
