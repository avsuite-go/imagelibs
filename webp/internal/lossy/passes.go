package lossy

import "math"

const (
	// maxFirstPartition is the maximum size of the first partition, which has the modes. The value permits 2 KiB for the
	// other data. Its unit is 1/2048 of a byte.
	maxFirstPartition = (firstPartitionLimit - 2048) << 11
	// headerSize is the size of the headers of the file and of the picture.
	headerSize = 12 + 8 + frameHeaderSize
	// goodStep is a change of the quality that is so small that the search can stop.
	goodStep = 0.4
)

// qualitySearch finds the quality for a given size or signal-to-noise ratio.
type qualitySearch struct {
	isActive, bySize bool
	hasPrevious      bool
	step             float32 // The last change of the quality.
	quality, before  float32
	lowest, highest  float32
	value, previous  float64 // The results for quality and before.
	target           float64
}

// newQualitySearch starts a search.
//
// Parameters:
//   - o: the options.
func newQualitySearch(o *Options) *qualitySearch {
	s := &qualitySearch{
		isActive: o.TargetSize > 0 || o.TargetPSNR > 0, bySize: o.TargetSize > 0, step: 10,
		lowest: float32(o.MinQuality), highest: float32(o.MaxQuality), target: 40,
	}
	if s.bySize {
		s.target = float64(o.TargetSize)
	} else if o.TargetPSNR > 0 {
		s.target = float64(o.TargetPSNR)
	}
	s.quality = max(s.lowest, min(o.Quality, s.highest))
	s.before = s.quality
	return s
}

// isDone tells if a better quality is not necessary.
func (s *qualitySearch) isDone() bool { return math.Abs(float64(s.step)) <= goodStep }

// next selects the quality for the next pass (secant method).
func (s *qualitySearch) next() {
	step := float32(0)
	switch {
	case !s.hasPrevious:
		step = s.step
		if s.value > s.target {
			step = -step
		}
		s.hasPrevious = true
	case s.value != s.previous:
		slope := (s.target - s.value) / (s.previous - s.value)
		step = float32(slope * float64(s.before-s.quality))
	}
	s.step = max(-30, min(step, 30))
	s.before, s.previous = s.quality, s.value
	s.quality = max(s.lowest, min(s.quality+s.step, s.highest))
}

// startPass calculates all parameters that depend on the quality.
//
// Parameters:
//   - quality: the quality.
func (e *encoder) startPass(quality float32) {
	e.setSegments(max(0, min(quality, 100)))
	e.setSegmentProbabilities()
	e.stats.updateCosts()
	e.numSkipped = 0
}

// setSegmentProbabilities calculates the probabilities of the segments, and the cost to store the segments.
func (e *encoder) setSegmentProbabilities() {
	e.storeSegments, e.segmentCost = false, 0
	if e.numSegments == 1 {
		return
	}
	var counts [maxSegments]int
	for i := range e.blocks {
		counts[e.blocks[i].segment]++
	}
	// The three decisions are the nodes of a tree.
	decisions := [3][2]int{{counts[0] + counts[1], counts[2] + counts[3]}, {counts[0], counts[1]}, {counts[2], counts[3]}}
	for i, d := range decisions {
		p := uint8(255)
		if total := d[0] + d[1]; total > 0 {
			p = uint8((255*d[0] + total/2) / total)
		}
		e.segmentProbabilities[i] = p
		e.storeSegments = e.storeSegments || p != 255
		e.segmentCost += d[0]*bitCost(false, p) + d[1]*bitCost(true, p)
	}
	if !e.storeSegments {
		for i := range e.blocks {
			e.blocks[i].segment = 0
		}
	}
}

// finishSkipProbability calculates the probability of macroblocks with coefficients. It returns the cost to store the
// flags.
func (e *encoder) finishSkipProbability() int {
	total, skipped := len(e.blocks), e.numSkipped
	e.skipProbability = uint8((total - skipped) * 255 / total)
	e.useSkip = e.skipProbability < 250
	if !e.useSkip {
		return 256
	}
	return 256 + skipped*bitCost(true, e.skipProbability) + (total-skipped)*bitCost(false, e.skipProbability) + 8*256
}

// addCoefficients records the coefficients of a macroblock.
//
// Parameters:
//   - c: the cursor at the macroblock.
//   - r: the result for the macroblock.
func (e *encoder) addCoefficients(c *cursor, r *candidate) {
	c.loadContexts()
	add := func(b *block, kind, top, left int) {
		v := b2i(e.recorder.addBlock(b, kind, int(c.top[top]+c.left[left])))
		c.top[top], c.left[left] = v, v
	}
	kind := kindLuma
	if c.block().is16 {
		add(&r.dc, kindDC, contextDC, contextDC)
		kind = kindLumaAC
	}
	for n := range r.luma {
		add(&r.luma[n], kind, n&3, n>>2)
	}
	for n := range r.color.levels {
		top, left := colorContexts(n)
		add(&r.color.levels[n], kindChroma, top, left)
	}
	c.saveContexts()
}

// reduceHeader decreases the space for the modes of 4x4 blocks if the first partition is too large.
//
// Parameters:
//   - cost: the cost of all modes.
//
// It returns true if the encoder must repeat the pass.
func (e *encoder) reduceHeader(cost int64) bool {
	if e.maxHeader4 == 0 || cost <= maxFirstPartition {
		return false
	}
	e.maxHeader4 >>= 1
	return true
}

// encodeTokens compresses all macroblocks and keeps their coefficients. When the probabilities are known, it writes the
// file. It improves the probabilities during a pass.
func (e *encoder) encodeTokens() {
	interval := max(len(e.blocks)>>3, 96) // The number of macroblocks before the probabilities change.
	search := newQualitySearch(&e.o)
	e.recorder.keep = true
	for remaining := e.o.Passes - 1; ; remaining-- {
		isLast := search.isDone() || remaining == 0 || e.maxHeader4 == 0
		c := newCursor(e)
		e.startPass(search.quality)
		if isLast {
			clear(e.stats.counts[:])
			e.resetFilterStatistics()
		}
		e.recorder.tokens = e.recorder.tokens[:0]
		header, distortion, count := int64(0), int64(0), interval
		for {
			c.load()
			count--
			if count < 0 {
				e.stats.improve()
				e.stats.updateCosts()
				count = interval
			}
			c.compress(&e.result, e.effort)
			e.addCoefficients(c, &e.result)
			header += e.result.header
			distortion += e.result.distortion
			if isLast {
				c.tryFilters()
			}
			c.saveEdges()
			if !c.next() {
				break
			}
		}
		header += int64(e.segmentCost)
		if search.bySize {
			size := int64(e.stats.improve()) + int64(e.recorder.size())
			search.value = float64((size+header+1024)>>11 + headerSize)
		} else {
			search.value = signalToNoise(distortion, int64(len(e.blocks))*384)
		}
		if e.reduceHeader(header) {
			remaining++
			continue
		}
		if isLast {
			break
		}
		if search.isActive {
			search.next()
		}
	}
	if !search.bySize {
		e.stats.improve()
	}
	e.recorder.write(e.partitions[0])
}

// encodeDirect compresses all macroblocks after a separate pass for the probabilities. This needs less memory, and
// permits more than one partition.
func (e *encoder) encodeDirect() {
	e.measure()
	c := newCursor(e)
	e.recorder.keep = true
	e.resetFilterStatistics()
	for {
		c.load()
		c.compress(&e.result, e.effort)
		if !c.block().skip || !e.useSkip {
			e.addCoefficients(c, &e.result)
			e.recorder.write(e.partitions[c.y%len(e.partitions)])
		} else {
			c.skipContexts()
		}
		c.tryFilters()
		c.saveEdges()
		if !c.next() {
			break
		}
	}
}

// measure finds the probabilities, and the quality for a given size. It does not write coefficients.
func (e *encoder) measure() {
	search := newQualitySearch(&e.o)
	level := effortError
	if e.o.Method >= 3 || search.isActive {
		level = effortScore
	}
	// The fast methods look only at the start of the picture.
	numBlocks := len(e.blocks)
	if !search.isActive && (e.o.Method == 0 || e.o.Method == 3) {
		switch {
		case e.o.Method == 3 && numBlocks > 200:
			numBlocks >>= 1
		case e.o.Method == 3:
			numBlocks = 100
		case numBlocks > 200:
			numBlocks >>= 2
		default:
			numBlocks = 50
		}
	}
	for remaining := e.o.Passes - 1; ; remaining-- {
		isLast := search.isDone() || remaining == 0 || e.maxHeader4 == 0
		header := e.measurePass(search, level, numBlocks)
		if header == 0 {
			return // libwebp keeps the default probabilities in this case.
		}
		if e.reduceHeader(header) {
			remaining++
			continue
		}
		if isLast {
			break
		}
		if search.isActive {
			search.next()
			if search.isDone() {
				break
			}
		}
	}
	if !search.bySize {
		e.finishSkipProbability()
		e.stats.improve()
	}
	e.stats.updateCosts()
}

// measurePass compresses macroblocks and counts the decisions. It returns the cost of the modes.
//
// Parameters:
//   - search: the quality. It receives the result.
//   - level: the amount of work.
//   - numBlocks: the maximum number of macroblocks.
func (e *encoder) measurePass(search *qualitySearch, level effort, numBlocks int) int64 {
	c := newCursor(e)
	e.startPass(search.quality)
	rate, header, distortion := int64(0), int64(0), int64(0)
	for n := range numBlocks {
		c.load()
		c.compress(&e.result, level)
		if c.block().skip {
			e.numSkipped++
		}
		e.addCoefficients(c, &e.result)
		rate += e.result.rate
		header += e.result.header
		distortion += e.result.distortion
		c.saveEdges()
		if n+1 == numBlocks || !c.next() {
			break
		}
	}
	size := rate + header
	header += int64(e.segmentCost)
	if search.bySize {
		size += int64(e.finishSkipProbability()) + int64(e.stats.improve())
		search.value = float64((size+header+1024)>>11 + headerSize)
	} else {
		search.value = signalToNoise(distortion, int64(numBlocks)*384)
	}
	return header
}

// resetFilterStatistics removes the results of the filter.
func (e *encoder) resetFilterStatistics() {
	if e.filterStatistics != nil {
		*e.filterStatistics = filterStatistics{}
	}
}
