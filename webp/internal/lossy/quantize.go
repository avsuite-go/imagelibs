package lossy

import (
	"math"

	"github.com/avsuite-go/imagelibs/webp/internal/cmath"
)

const (
	maxLevel     = 2047 // The maximum quantized value.
	quantizerFix = 17   // The number of binary digits after the point for reciprocals of quantizers.
)

// zigzag has the order of the coefficients in the file.
var zigzag = [16]uint8{0, 1, 4, 8, 5, 2, 3, 6, 9, 12, 13, 10, 7, 11, 14, 15}

// matrix has the quantizers of the 16 coefficients of a block.
type matrix struct {
	q          [16]uint32 // The quantizers.
	reciprocal [16]uint32
	bias       [16]uint32 // The value to add before the division.
	zeroLimit  [16]uint32 // The largest coefficient that becomes 0.
	sharpen    [16]uint32 // The value to add to each coefficient, to make the picture sharper.
}

// Each kind of block uses different constants for the rounding.
const (
	matrixLuma = iota
	matrixDC
	matrixChroma
)

// set calculates the matrix from its quantizers, and returns the average quantizer.
//
// Parameters:
//   - dc, ac: the quantizers for the first and for the other coefficients.
//   - kind: matrixLuma, matrixDC or matrixChroma.
func (m *matrix) set(dc, ac uint32, kind int) int {
	biases := [...][2]uint32{matrixLuma: {96, 110}, matrixDC: {96, 108}, matrixChroma: {110, 115}}[kind]
	sharpening := [16]uint32{0, 30, 60, 90, 30, 60, 90, 90, 60, 90, 90, 90, 90, 90, 90, 90}
	sum := 0
	for i := range 16 {
		q, bias := ac, biases[1]
		if i == 0 {
			q, bias = dc, biases[0]
		}
		m.q[i] = q
		m.reciprocal[i] = 1 << quantizerFix / q
		m.bias[i] = bias << (quantizerFix - 8)
		m.zeroLimit[i] = (1<<quantizerFix - 1 - m.bias[i]) / m.reciprocal[i]
		m.sharpen[i] = 0
		if kind == matrixLuma {
			m.sharpen[i] = sharpening[i] * q >> 11
		}
		sum += int(q)
	}
	return (sum + 8) >> 4
}

// divide returns a coefficient divided by its quantizer.
//
// Parameters:
//   - v: the absolute value of the coefficient.
//   - reciprocal, bias: the values from the matrix.
func divide(v, reciprocal, bias uint32) uint32 { return (v*reciprocal + bias) >> quantizerFix }

// quantize divides the coefficients of a block, and tells if a result is not 0.
//
// Parameters:
//   - in: the coefficients. They receive the values that the decoder calculates from the results.
//   - out: receives the results, in the order of the file.
func (m *matrix) quantize(in, out *block) bool {
	var all int32
	for n := range out {
		j := zigzag[n] & 15
		v := int32(in[j])
		sign := v >> 31
		magnitude := uint32(v^sign-sign) + m.sharpen[j]
		if magnitude <= m.zeroLimit[j] {
			in[j], out[n] = 0, 0
			continue
		}
		level := int32(min(divide(magnitude, m.reciprocal[j], m.bias[j]), maxLevel))
		all |= level
		level = level ^ sign - sign
		in[j] = int16(level * int32(m.q[j]))
		out[n] = int16(level)
	}
	return all != 0
}

// segment has the parameters for a group of macroblocks that are similar.
type segment struct {
	luma, dc, chroma matrix
	complexity       int // How much compression these blocks tolerate, from -127 to 127. Lower values tolerate less.
	filterability    int // How much filtering these blocks tolerate, from 0 to 255.
	quantizer        int // The index of the quantizers, from 0 to 127.
	filterStrength   int
	maxEdge          int   // The highest edge between blocks that have only DC values.
	minError         int64 // The smallest error for which maxEdge changes.
	intra4Penalty    int64 // The cost of 4x4 blocks if the encoder looks only at the error.

	// These are the values of a bit, compared to the error, for different decisions.
	lambda16, lambda4, lambdaColor, lambdaMode, lambdaTrellis16, lambdaTrellis4 int64
	lambdaTexture                                                               int64 // The value of the texture.
}

// setMatrices calculates the quantizers and the lambda values of all segments.
func (e *encoder) setMatrices() {
	at := func(table *[128]uint32, i, limit int) uint32 { return table[max(0, min(i, limit))] }
	textureScale := 0
	if e.o.Method >= 4 {
		textureScale = e.o.SpatialNoiseShaping
	}
	for i := range e.numSegments {
		s := &e.segments[i]
		q := s.quantizer
		q4 := s.luma.set(at(&dcQuantizers, q, 127), at(&acQuantizers, q, 127), matrixLuma)
		q16 := s.dc.set(2*at(&dcQuantizers, q, 127), at(&acQuantizers2, q, 127), matrixDC)
		qColor := s.chroma.set(at(&dcQuantizers, q+e.chromaDC, 117), at(&acQuantizers, q+e.chromaAC, 127), matrixChroma)

		s.lambda4 = int64(max(3*q4*q4>>7, 1))
		s.lambda16 = int64(max(3*q16*q16, 1))
		s.lambdaColor = int64(max(3*qColor*qColor>>6, 1))
		s.lambdaMode = int64(max(q4*q4>>7, 1))
		s.lambdaTrellis4 = int64(max(7*q4*q4>>3, 1))
		s.lambdaTrellis16 = int64(max(q16*q16>>2, 1))
		s.lambdaTexture = int64(max(textureScale*q4>>5, 1))
		s.minError = 20 * int64(s.luma.q[0])
		s.maxEdge = 0
		s.intra4Penalty = 1000 * int64(q4*q4)
	}
}

// compressionFor converts a quality to the compression of the coefficients. The size of a file is approximately
// proportional to the third power of the quantizer.
//
// Parameters:
//   - quality: the quality from 0 to 1.
func (e *encoder) compressionFor(quality float64) float64 {
	if e.o.EmulateJPEGSize {
		// The exponent decreases from 0.9 to 0.4 for complex pictures. These numbers come from tests with libjpeg.
		low, high, lowExponent, highExponent := 0.30, 0.85, 0.9, 0.4
		slope := (highExponent - lowExponent) / (high - low)
		complexity := float64(e.complexity) / 255
		exponent := lowExponent + float64(slope*(complexity-low))
		if complexity > high {
			exponent = highExponent
		} else if complexity < low {
			exponent = lowExponent
		}
		return cmath.Pow(quality, exponent)
	}
	linear := 2*quality - 1
	if quality < 0.75 {
		linear = quality * (2. / 3)
	}
	return cmath.Pow(linear, 1/3.)
}

// setSegments calculates all parameters of the segments.
//
// Parameters:
//   - quality: the quality from 0 to 100.
func (e *encoder) setSegments(quality float32) {
	strength := e.o.SpatialNoiseShaping
	amplitude := 0.9 * float64(strength) / 100 / 128
	base := e.compressionFor(float64(quality) / 100)
	for i := range e.numSegments {
		s := &e.segments[i]
		c := cmath.Pow(base, 1-float64(amplitude*float64(s.complexity)))
		s.quantizer = max(0, min(int(127*(1-c)), 127))
	}
	e.baseQuantizer = e.segments[0].quantizer
	for i := e.numSegments; i < maxSegments; i++ {
		e.segments[i].quantizer = e.baseQuantizer
	}

	// Pictures with complex colors tolerate a larger quantizer for the colors.
	const minAC, maxAC, middle, lowest, highest = -4, 6, 64, 30, 100
	ac := (e.colorComplexity - middle) * (maxAC - minAC) / (highest - lowest)
	e.chromaAC = max(minAC, min(ac*strength/100, maxAC))
	e.chromaDC = max(-15, min(-4*strength/100, 15))

	e.setFilterStrengths()
	if e.numSegments > 1 {
		e.mergeSegments()
	}
	e.setMatrices()
}

// setFilterStrengths calculates the strength of the filter from the quantizers.
func (e *encoder) setFilterStrengths() {
	for i := range e.segments {
		s := &e.segments[i]
		step := int(acQuantizers[max(0, min(s.quantizer, 127))] >> 2)
		strength := filterStrengthFor(e.sharpness, step) * 5 * e.o.FilterStrength / (256 + s.filterability)
		if strength < 2 {
			strength = 0 // So little filtering is not visible.
		}
		s.filterStrength = min(strength, 63)
	}
	e.filterLevel = e.segments[0].filterStrength
	e.sharpness = e.o.FilterSharpness
}

// mergeSegments removes segments that have the same parameters.
func (e *encoder) mergeSegments() {
	var indices [maxSegments]uint8
	count := 1
	for i := 1; i < e.numSegments; i++ {
		s := &e.segments[i]
		same := 0
		for same < count &&
			(e.segments[same].quantizer != s.quantizer || e.segments[same].filterStrength != s.filterStrength) {
			same++
		}
		indices[i] = uint8(same)
		if same == count {
			e.segments[count] = *s
			count++
		}
	}
	if count == e.numSegments {
		return
	}
	for i := range e.blocks {
		e.blocks[i].segment = indices[e.blocks[i].segment]
	}
	for i := count; i < e.numSegments; i++ {
		e.segments[i] = e.segments[count-1]
	}
	e.numSegments = count
}

// maxScore is larger than the score of each possible result. Two of them can be added.
const maxScore = 0x7fffffffffffff

// errorScale is the factor for errors in a score. The factor for bits is a lambda value.
const errorScale = 256

// trellisNode is a possible value for a coefficient.
type trellisNode struct {
	previous uint8 // The best value of the coefficient before it.
	level    int16
}

// trellisState has the score of the best sequence that ends with a node.
type trellisState struct {
	score int64
	costs *levelCosts // The costs for the next coefficient.
}

// trellisWeights has the importance of an error in each coefficient.
var trellisWeights = [16]int32{30, 27, 19, 11, 27, 24, 17, 10, 19, 17, 12, 8, 11, 10, 8, 6}

// quantizeTrellis finds the best combination of error and size for a block, and tells if a result is not 0. For each
// coefficient, it tries the usual result and the next higher value.
//
// Parameters:
//   - in, out: see matrix.quantize.
//   - m: the quantizers.
//   - kind: the kind of the block. For kindLumaAC, the first coefficient does not change.
//   - context: the context for the first coefficient.
//   - lambda: the value of a bit.
func (p *statistics) quantizeTrellis(in, out *block, m *matrix, kind, context int, lambda int64) bool {
	const choices = 2
	var nodes [16][choices]trellisNode
	var current, previous [choices]trellisState
	first := firstCoefficient(kind)

	// Find the last coefficient that is important.
	last := first - 1
	limit := int32(m.q[1] * m.q[1] / 4)
	for n := 15; n >= first; n-- {
		if v := int32(in[zigzag[n]]); v*v > limit {
			last = n
			break
		}
	}
	last = min(last+1, 15)

	probability := p.probabilities.node(kind, int(bands[first]), context)[0]
	bestScore := int64(bitCost(false, probability)) * lambda // The score of a block without values.
	bestEnd, bestChoice, bestPrevious := -1, 0, uint8(0)
	start := int64(0)
	if context == 0 {
		start = int64(bitCost(true, probability)) * lambda
	}
	for i := range current {
		current[i] = trellisState{start, p.costs[kind][first][context]}
	}

	for n := first; n <= last; n++ {
		j := zigzag[n]
		magnitude := uint32(abs(int32(in[j]))) + m.sharpen[j]
		level0 := min(divide(magnitude, m.reciprocal[j], 0), maxLevel)
		maximum := min(divide(magnitude, m.reciprocal[j], 0x80<<(quantizerFix-8)), maxLevel)
		previous, current = current, previous
		for i := range choices {
			level := level0 + uint32(i)
			next := min(level, 2)
			current[i].costs = p.costs[kind][n+1][next]
			if level > maximum {
				current[i].score = maxScore
				continue
			}
			score := previous[0].score + int64(previous[0].costs.of(level))*lambda
			best := uint8(0)
			if s := previous[1].score + int64(previous[1].costs.of(level))*lambda; s < score {
				score, best = s, 1
			}
			// The error decreases, compared to the value 0.
			newError := int32(magnitude - level*m.q[j])
			score += errorScale * int64(trellisWeights[j]*(newError*newError-int32(magnitude*magnitude)))
			nodes[n][i] = trellisNode{best, int16(level)}
			current[i].score = score

			if level != 0 && score < bestScore {
				if n < 15 {
					score += int64(bitCost(false, p.probabilities.node(kind, int(bands[n+1]), int(next))[0])) * lambda
				}
				if score < bestScore {
					bestScore, bestEnd, bestChoice, bestPrevious = score, n, i, best
				}
			}
		}
	}

	// Follow the best sequence from its end.
	signs := *in
	clear(in[first:])
	clear(out[first:])
	if bestEnd < 0 {
		return false
	}
	nodes[bestEnd][bestChoice].previous = bestPrevious
	var all int16
	choice := uint8(bestChoice)
	for n := bestEnd; n >= first; n-- {
		node, j := nodes[n][choice], zigzag[n]
		all |= node.level
		if signs[j] < 0 {
			node.level = -node.level
		}
		out[n] = node.level
		in[j] = node.level * int16(m.q[j])
		choice = node.previous
	}
	return all != 0
}

// quantizeDC divides the first coefficient of a block. It returns half of the error.
//
// Parameters:
//   - v: the coefficient. It receives the value that the decoder calculates.
func (m *matrix) quantizeDC(v *int16) int8 {
	sign := int32(*v) >> 31
	magnitude := int32(*v) ^ sign - sign
	result := int32(0)
	if uint32(magnitude) > m.zeroLimit[0] {
		result = int32(divide(uint32(magnitude), m.reciprocal[0], m.bias[0]) * m.q[0])
	}
	*v = int16(result ^ sign - sign)
	return int8(((magnitude - result) ^ sign - sign) >> 1)
}

// colorErrors has errors of the average colors, for the planes U and V.
type colorErrors [2][2]int8

// diffuse moves the errors of the average colors to the blocks to the right and below. This prevents areas with a wrong
// color.
//
// Parameters:
//   - m: the quantizers.
//   - blocks: the coefficients of the 8 color blocks of a macroblock.
//   - top, left: the errors of the macroblocks above and to the left.
//
// It returns 3 errors for each plane.
func (m *matrix) diffuse(blocks *[8]block, top, left *colorErrors) (errors [2][3]int8) {
	for plane := range errors {
		c := blocks[4*plane:][:4]
		top, left := top[plane], left[plane]
		// add changes the first coefficient of a block. The next blocks receive 15/16 of the error.
		add := func(n int, above, before int8) int8 {
			c[n][0] += int16((7*int32(above) + 8*int32(before)) >> 3)
			return m.quantizeDC(&c[n][0])
		}
		e0 := add(0, top[0], left[0])
		e1 := add(1, top[1], e0)
		e2 := add(2, e0, left[1])
		errors[plane] = [3]int8{e1, e2, add(3, e1, e2)}
	}
	return errors
}

// isFlat tells if blocks have only few values other than 0. The first coefficient of each block does not count.
//
// Parameters:
//   - blocks: the blocks.
//   - limit: the maximum number of values.
func isFlat(blocks []block, limit int) bool {
	count := 0
	for i := range blocks {
		for _, v := range blocks[i][1:] {
			if v != 0 {
				count++
				if count > limit {
					return false
				}
			}
		}
	}
	return true
}

// signalToNoise returns the PSNR in decibels.
//
// Parameters:
//   - sum: the sum of the squared errors.
//   - size: the number of samples.
func signalToNoise(sum, size int64) float64 {
	if sum <= 0 || size <= 0 {
		return 99
	}
	return 10 * cmath.Log(255*255*float64(size)/float64(sum)) / math.Ln10
}
