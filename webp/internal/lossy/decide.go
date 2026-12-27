package lossy

// score compares the possible results for a macroblock or for a part of it.
type score struct {
	distortion int64 // The error of the pixels.
	texture    int64 // The error of the frequencies.
	header     int64 // The cost of the modes.
	rate       int64 // The cost of the coefficients.
	total      int64
	hasValues  bool // A coefficient is not 0.
}

// setTotal calculates the total.
//
// Parameters:
//   - lambda: the value of a bit.
func (s *score) setTotal(lambda int64) {
	s.total = (s.rate+s.header)*lambda + errorScale*(s.distortion+s.texture)
}

// add adds the score of a different part of the macroblock.
//
// Parameters:
//   - o: the score.
func (s *score) add(o *score) {
	s.distortion += o.distortion
	s.texture += o.texture
	s.header += o.header
	s.rate += o.rate
	s.total += o.total
	s.hasValues = s.hasValues || o.hasValues
}

// colorCandidate is a possible result for the colors of a macroblock.
type colorCandidate struct {
	score
	levels [8]block
	errors [2][3]int8 // See matrix.diffuse.
}

// candidate is a possible result for a macroblock.
type candidate struct {
	score
	mode16 int       // The mode if the macroblock has one mode.
	modes4 [16]uint8 // The modes if it has 16 modes.
	dc     block     // The coefficients for the average colors, if the macroblock has one mode.
	luma   [16]block
	color  colorCandidate
}

// These are the costs of the modes for 16x16 pixels and for the colors.
var (
	modeCosts16    = [numModes16]int64{663, 919, 872, 919}
	modeCostsColor = [numModes16]int64{302, 984, 439, 642}
)

// b2i converts a flag to 0 or 1.
//
// Parameters:
//   - b: the flag.
func b2i(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// encode16 compresses 16x16 pixels with one mode.
//
// Parameters:
//   - r: receives the coefficients.
//   - dst: receives the pixels of the decoder.
//   - mode: the mode.
//
// It returns if the DC block and if another block has values.
func (c *cursor) encode16(r *candidate, dst []byte, mode int) (dcHasValues, acHasValues bool) {
	s := c.segment()
	src, ref := c.input[planeY:], c.predictions[predictions16[mode]:]
	var coefficients [16]block
	for n, offset := range lumaBlocks {
		forwardTransform(src[offset:], ref[offset:], &coefficients[n])
	}
	var dc block
	forwardTransformDC(&coefficients, &dc)
	dcHasValues = s.dc.quantize(&dc, &r.dc)
	if c.useTrellis {
		c.loadContexts()
	}
	for n := range coefficients {
		in, out := &coefficients[n], &r.luma[n]
		in[0], out[0] = 0, 0
		hasValues := false
		if c.useTrellis {
			top, left := &c.top[n&3], &c.left[n>>2]
			hasValues = c.e.stats.quantizeTrellis(in, out, &s.luma, kindLumaAC, int(*top+*left), s.lambdaTrellis16)
			*top = b2i(hasValues)
			*left = *top
		} else {
			hasValues = s.luma.quantize(in, out)
		}
		acHasValues = acHasValues || hasValues
	}
	inverseTransformDC(&dc, &coefficients)
	for n, offset := range lumaBlocks {
		inverseTransform(ref[offset:], &coefficients[n], dst[offset:])
	}
	return dcHasValues, acHasValues
}

// encode4 compresses the current 4x4 block, and tells if it has values.
//
// Parameters:
//   - out: receives the coefficients.
//   - dst: receives the pixels of the decoder.
//   - mode: the mode.
func (c *cursor) encode4(out *block, dst []byte, mode int) (hasValues bool) {
	s, ref := c.segment(), c.predictions[predictions4[mode]:]
	var coefficients block
	forwardTransform(c.input[lumaBlocks[c.block4]:], ref, &coefficients)
	if c.useTrellis {
		context := int(c.top[c.block4&3] + c.left[c.block4>>2])
		hasValues = c.e.stats.quantizeTrellis(&coefficients, out, &s.luma, kindLuma, context, s.lambdaTrellis4)
	} else {
		hasValues = s.luma.quantize(&coefficients, out)
	}
	inverseTransform(ref, &coefficients, dst)
	return hasValues
}

// encodeColor compresses the colors, and tells if they have values.
//
// Parameters:
//   - r: receives the coefficients and the errors.
//   - dst: receives the pixels of the decoder.
//   - mode: the mode.
func (c *cursor) encodeColor(r *colorCandidate, dst []byte, mode int) (hasValues bool) {
	m := &c.segment().chroma
	src, ref := c.input[planeU:], c.predictions[predictions8[mode]:]
	var coefficients [8]block
	for n, offset := range colorBlocks {
		forwardTransform(src[offset:], ref[offset:], &coefficients[n])
	}
	if c.e.topErrors != nil {
		r.errors = m.diffuse(&coefficients, &c.e.topErrors[c.x], &c.leftErrors)
	}
	for n, offset := range colorBlocks {
		if m.quantize(&coefficients[n], &r.levels[n]) {
			hasValues = true
		}
		inverseTransform(ref[offset:], &coefficients[n], dst[offset:])
	}
	return hasValues
}

// saveErrors keeps the errors of the average colors for the macroblocks to the right and below.
//
// Parameters:
//   - errors: the errors of the selected result.
func (c *cursor) saveErrors(errors *[2][3]int8) {
	if c.e.topErrors == nil {
		return
	}
	for plane, e := range errors {
		right := int8(3 * int(e[2]) >> 2)
		c.leftErrors[plane] = [2]int8{e[0], right}
		c.e.topErrors[c.x][plane] = [2]int8{e[1], e[2] - right}
	}
}

// cost16 returns the cost of the coefficients of 16x16 pixels with one mode.
//
// Parameters:
//   - r: the coefficients.
func (c *cursor) cost16(r *candidate) int64 {
	c.loadContexts()
	cost, _ := c.e.stats.blockCost(&r.dc, kindDC, int(c.top[contextDC]+c.left[contextDC]))
	for n := range r.luma {
		cost += c.addCost(&r.luma[n], kindLumaAC, n&3, n>>2)
	}
	return int64(cost)
}

// addCost returns the cost of a block, and changes the state for the next blocks.
//
// Parameters:
//   - b: the block.
//   - kind: its kind.
//   - top, left: the elements of the contexts.
func (c *cursor) addCost(b *block, kind, top, left int) int {
	cost, hasValues := c.e.stats.blockCost(b, kind, int(c.top[top]+c.left[left]))
	c.top[top] = b2i(hasValues)
	c.left[left] = c.top[top]
	return cost
}

// colorContexts returns the elements of the contexts for a color block.
//
// Parameters:
//   - n: the number of the block.
func colorContexts(n int) (top, left int) { return 4 + n&4>>1 + n&1, 4 + n&4>>1 + n&2>>1 }

// costColor returns the cost of the coefficients of the colors.
//
// Parameters:
//   - r: the coefficients.
func (c *cursor) costColor(r *colorCandidate) int64 {
	c.loadContexts()
	cost := 0
	for n := range r.levels {
		top, left := colorContexts(n)
		cost += c.addCost(&r.levels[n], kindChroma, top, left)
	}
	return int64(cost)
}

// swap makes the pixels in the second buffer the output.
func (c *cursor) swap() { c.output, c.spare = c.spare, c.output }

// pick16 finds the best mode for 16x16 pixels.
//
// Parameters:
//   - r: receives the result.
func (c *cursor) pick16(r *candidate) {
	s := c.segment()
	src := c.input[planeY:]
	sourceTextures := textures(src)
	flat := isOneColor(src)
	current, best := &c.other16, r
	for mode := range numModes16 {
		dst := c.spare[planeY:]
		dcHasValues, acHasValues := c.encode16(current, dst, mode)
		current.mode16 = mode
		current.hasValues = dcHasValues || acHasValues
		current.distortion = squaredError(src, dst, 16, 16)
		current.texture = 0
		for i, t := range textures(dst) {
			current.texture += textureError(t, sourceTextures[i])
		}
		current.texture = (s.lambdaTexture*current.texture + 128) >> 8
		current.header = modeCosts16[mode]
		current.rate = c.cost16(current)
		if flat = flat && !acHasValues; flat { // An error is easy to see in an area with one color.
			current.distortion *= 2
			current.texture *= 2
		}
		current.setTotal(s.lambda16)
		if mode == 0 || current.total < best.total {
			current, best = best, current
			c.swap()
		}
	}
	if best != r {
		*r = *best
	}
	r.setTotal(s.lambdaMode)
	c.setMode16(r.mode16)

	// Only the average colors remain, so the edges of the blocks are visible. The filter must remove them.
	if r.hasValues && isFlat(r.luma[:], 0) && r.distortion > s.minError {
		for _, n := range [...]int{1, 2, 4} {
			s.maxEdge = max(s.maxEdge, int(abs(int32(r.dc[n]))))
		}
	}
}

// modeCosts returns the costs of the modes for the current 4x4 block. They depend on the modes of the neighbors.
//
// Parameters:
//   - modes: the modes of the 4x4 blocks before the current one.
func (c *cursor) modeCosts(modes *[16]uint8) *[numModes4]uint16 {
	n, i := c.block4, c.modeIndex()
	var left, top uint8
	if n&3 == 0 {
		left = c.e.modes[i+n>>2*c.e.modeStride-1]
	} else {
		left = modes[n-1]
	}
	if n < 4 {
		top = c.e.modes[i-c.e.modeStride+n]
	} else {
		top = modes[n-4]
	}
	return &modeCosts4[top][left]
}

// pick4 finds the best mode for each 4x4 block. It changes the result only if this is better than one mode for 16x16
// pixels.
//
// Parameters:
//   - r: the result of pick16.
func (c *cursor) pick4(r *candidate) {
	if c.e.maxHeader4 == 0 {
		return
	}
	s := c.segment()
	const flatPenalty = 140
	luma := &c.other16.luma
	sum := score{header: 211} // The cost of the bit for 4x4 blocks.
	sum.setTotal(s.lambdaMode)
	headers := int64(0)
	c.start4()
	for {
		offset := lumaBlocks[c.block4]
		src, final := c.input[offset:], c.spare[offset:]
		dst, bestPixels := c.predictions[scratch4:], final // The buffers for the current and for the best result.
		costs := c.modeCosts(&r.modes4)
		sourceTexture := texture(src)
		var best score
		bestMode := -1
		c.predict4()
		for mode := range numModes4 {
			var levels block
			var current score
			current.hasValues = c.encode4(&levels, dst, mode)
			current.distortion = squaredError4(src, dst)
			current.texture = (s.lambdaTexture*textureError(texture(dst), sourceTexture) + 128) >> 8
			current.header = int64(costs[mode])
			if mode > 0 && isFlat([]block{levels}, 3) {
				current.rate = flatPenalty // Complex modes are not good for an area with one color.
			}
			current.setTotal(s.lambda4)
			if bestMode >= 0 && current.total >= best.total {
				continue
			}
			rate, _ := c.e.stats.blockCost(&levels, kindLuma, int(c.top[c.block4&3]+c.left[c.block4>>2]))
			current.rate += int64(rate)
			current.setTotal(s.lambda4)
			if bestMode < 0 || current.total < best.total {
				best, bestMode = current, mode
				dst, bestPixels = bestPixels, dst
				luma[c.block4] = levels
			}
		}
		best.setTotal(s.lambdaMode)
		sum.add(&best)
		headers += best.header
		if sum.total >= r.total || headers > int64(c.e.maxHeader4) {
			return
		}
		if &bestPixels[0] != &final[0] {
			copyArea(final, bestPixels, 4, 4)
		}
		r.modes4[c.block4] = uint8(bestMode)
		c.top[c.block4&3] = b2i(best.hasValues)
		c.left[c.block4>>2] = c.top[c.block4&3]
		if !c.next4(c.spare[planeY:]) {
			break
		}
	}
	r.score = sum
	r.luma = *luma
	c.setModes4(&r.modes4)
	c.swap()
}

// pickColor finds the best mode for the colors.
//
// Parameters:
//   - r: the result, which receives the colors.
func (c *cursor) pickColor(r *candidate) {
	const flatPenalty = 8 * 140
	s := c.segment()
	src := c.input[planeU:]
	dst, bestPixels := c.spare[planeU:], c.output[planeU:]
	current, best := &c.colorAttempts[0], &c.colorAttempts[1]
	bestMode := 0
	for mode := range numModes16 {
		current.score = score{hasValues: c.encodeColor(current, dst, mode)}
		current.distortion = squaredError(src, dst, 16, 8)
		current.header = modeCostsColor[mode]
		current.rate = c.costColor(current)
		if mode > 0 && isFlat(current.levels[:], 2) {
			current.rate += flatPenalty
		}
		current.setTotal(s.lambdaColor)
		if mode == 0 || current.total < best.total {
			bestMode = mode
			current, best = best, current
			dst, bestPixels = bestPixels, dst
		}
	}
	c.block().colorMode = uint8(bestMode)
	r.add(&best.score)
	r.color = *best
	if &bestPixels[0] != &c.output[planeU] {
		copyArea(c.output[planeU:], bestPixels, 16, 8)
	}
	c.saveErrors(&r.color.errors)
}

// encodeSelected compresses the macroblock again with the selected modes.
//
// Parameters:
//   - r: receives the coefficients.
func (c *cursor) encodeSelected(r *candidate) {
	if c.block().is16 {
		dcHasValues, acHasValues := c.encode16(r, c.output[planeY:], int(c.e.modes[c.modeIndex()]))
		r.hasValues = dcHasValues || acHasValues
	} else {
		r.hasValues = false
		c.start4()
		for {
			n := c.block4
			mode := int(c.e.modes[c.modeIndex()+n&3+n>>2*c.e.modeStride])
			c.predict4()
			if c.encode4(&r.luma[n], c.output[lumaBlocks[n]:], mode) {
				r.hasValues = true
			}
			if !c.next4(c.output[planeY:]) {
				break
			}
		}
	}
	c.encodeSelectedColor(r)
}

// encodeSelectedColor compresses the colors with the selected mode.
//
// Parameters:
//   - r: receives the coefficients.
func (c *cursor) encodeSelectedColor(r *candidate) {
	if c.encodeColor(&r.color, c.output[planeU:], int(c.block().colorMode)) {
		r.hasValues = true
	}
}

// refine selects modes from the error of the predictions only, which is fast. The factors are approximate.
//
// Parameters:
//   - r: receives the coefficients.
//   - tryAll: compare one mode for 16x16 pixels with modes for the 4x4 blocks. If not, keep the kind.
//   - refineColor: also select the mode for the colors.
func (c *cursor) refine(r *candidate, tryAll, refineColor bool) {
	is16 := tryAll || c.block().is16
	best := int64(maxScore)
	headerLimit := int64(maxScore)
	if tryAll {
		headerLimit = c.e.maxHeader
	}
	if is16 {
		src, bestMode := c.input[planeY:], 0
		for mode, offset := range predictions16 {
			if mode > 0 && modeCosts16[mode] > headerLimit {
				continue
			}
			current := squaredError(src, c.predictions[offset:], 16, 16)*errorScale + modeCosts16[mode]*106
			if current < best {
				best, bestMode = current, mode
			}
		}
		if (c.x == 0 || c.y == 0) && isOneColor(src) { // This prevents a pattern that starts at the edge.
			tryAll = false
			bestMode = modeV
			if c.x == 0 {
				bestMode = modeDC
			}
		}
		c.setMode16(bestMode)
	}

	hasValues := false
	if tryAll || !is16 {
		hasValues, is16 = c.refine4(r, best, headerLimit)
	}
	if is16 {
		dcHasValues, acHasValues := c.encode16(r, c.output[planeY:], int(c.e.modes[c.modeIndex()]))
		hasValues = dcHasValues || acHasValues
	} else {
		c.setModes4(&r.modes4)
		c.swap()
	}
	r.hasValues = hasValues

	if refineColor {
		best, src := int64(maxScore), c.input[planeU:]
		for mode, offset := range predictions8 {
			current := squaredError(src, c.predictions[offset:], 16, 8)*errorScale + modeCostsColor[mode]*120
			if current < best {
				best = current
				c.block().colorMode = uint8(mode)
			}
		}
	}
	c.encodeSelectedColor(r)
}

// refine4 selects the modes of the 4x4 blocks for the method refine.
//
// Parameters:
//   - r: receives the modes and the coefficients.
//   - limit: the score of one mode for 16x16 pixels.
//   - headerLimit: the maximum cost of the modes.
//
// It returns if a block has values, and if one mode for 16x16 pixels is better.
func (c *cursor) refine4(r *candidate, limit, headerLimit int64) (hasValues, is16 bool) {
	total, headers := c.segment().intra4Penalty, int64(0)
	c.start4()
	for {
		offset := lumaBlocks[c.block4]
		src, costs := c.input[offset:], c.modeCosts(&r.modes4)
		best, bestMode := int64(maxScore), 0
		c.predict4()
		for mode, offset := range predictions4 {
			current := squaredError4(src, c.predictions[offset:])*errorScale + int64(costs[mode])*11
			if current < best {
				best, bestMode = current, mode
			}
		}
		headers += int64(costs[bestMode])
		r.modes4[c.block4] = uint8(bestMode)
		total += best
		if total >= limit || headers > headerLimit {
			return false, true
		}
		if c.encode4(&r.luma[c.block4], c.spare[offset:], bestMode) {
			hasValues = true
		}
		if !c.next4(c.spare[planeY:]) {
			return hasValues, false
		}
	}
}

// effort is the amount of work to find the best result for a macroblock.
type effort int

const (
	effortError       effort = iota // Look only at the error.
	effortScore                     // Look at the error and at the size.
	effortTrellis                   // Also improve the coefficients of the best result.
	effortTrellisFull               // Improve the coefficients of all results.
)

// compress finds the best result for the current macroblock.
//
// Parameters:
//   - r: receives the result.
//   - e: the amount of work.
func (c *cursor) compress(r *candidate, e effort) {
	r.score = score{total: maxScore}
	c.predict()
	method := c.e.o.Method
	if e == effortError {
		c.useTrellis = false
		c.refine(r, method >= 2, method >= 1)
	} else {
		c.useTrellis = e == effortTrellisFull
		c.pick16(r)
		if method >= 2 {
			c.pick4(r)
		}
		c.pickColor(r)
		if e == effortTrellis {
			c.useTrellis = true
			c.encodeSelected(r)
		}
	}
	c.block().skip = !r.hasValues
}
