package lossless

import "math"

// costModel has the estimated number of bits for each symbol.
type costModel struct {
	costs [numChannels][]uint32
}

// newCostModel makes a model from the symbols of a first attempt.
//
// Parameters:
//   - tokens: the tokens of the first attempt, with distances in pixels.
//   - width: the width of the picture.
//   - cacheBits: the logarithm of the size of the color cache, or 0.
func newCostModel(tokens []token, width, cacheBits int) *costModel {
	h := newHistograms(1, cacheBits)[0]
	for _, t := range tokens {
		if t.kind == copyToken {
			t.value = uint32(distanceCode(width, int(t.value)))
		}
		h.add(t)
	}
	m := new(costModel)
	for c, counts := range h.counts {
		m.costs[c] = symbolCosts(counts)
	}
	return m
}

// symbolCosts returns the number of bits for each symbol. The result is 0 if there is only one symbol.
//
// Parameters:
//   - counts: the number of times that each symbol occurs.
func symbolCosts(counts []uint32) []uint32 {
	costs := make([]uint32, len(counts))
	sum, nonzeros := uint32(0), 0
	for _, count := range counts {
		if count > 0 {
			sum += count
			nonzeros++
		}
	}
	if nonzeros > 1 {
		total := fastLog2(sum)
		for i, count := range counts {
			costs[i] = total - fastLog2(count)
		}
	}
	return costs
}

// literal returns the cost of a pixel.
//
// Parameters:
//   - color: the pixel.
func (m *costModel) literal(color uint32) int64 {
	return int64(m.costs[alphaChannel][color>>24]) + int64(m.costs[redChannel][color>>16&0xff]) +
		int64(m.costs[greenChannel][color>>8&0xff]) + int64(m.costs[blueChannel][color&0xff])
}

// single returns the cost of a pixel as a literal or as an index in the color cache.
//
// Parameters:
//   - cache: the color cache. The function adds the pixel.
//   - color: the pixel.
func (m *costModel) single(cache *colorCache, color uint32) int64 {
	// The percentages make single pixels more attractive than copies. They come from tests of libwebp.
	if index, found := cache.use(color); found {
		return divRound(int64(m.costs[greenChannel][firstCacheCode+index])*68, 100)
	}
	return divRound(m.literal(color)*82, 100)
}

// length returns the cost of the length of a copy.
//
// Parameters:
//   - n: the length.
func (m *costModel) length(n int) int64 {
	p := prefixOf(n)
	return int64(m.costs[greenChannel][firstLengthCode+int(p.code)]) + int64(p.extraBits)<<precisionBits
}

// distance returns the cost of a distance.
//
// Parameters:
//   - code: the result of distanceCode.
func (m *costModel) distance(code int) int64 {
	p := prefixOf(code)
	return int64(m.costs[distanceChannel][p.code]) + int64(p.extraBits)<<precisionBits
}

// costInterval is a range of pixels that a copy from the same start can reach for the same cost.
type costInterval struct {
	cost           int64
	start, end     int
	source         int // The position where the copy starts.
	previous, next *costInterval
}

// pathFinder calculates the cheapest tokens from the start of the picture to each pixel.
//
// A copy from one position gives a cost for up to 4095 pixels. To compare them one by one is slow, so the object keeps
// the best costs as a list of intervals. The intervals do not overlap, and their order is the order of their start.
type pathFinder struct {
	costs   []int64  // The lowest cost up to and including each pixel.
	lengths []uint16 // The length of the last token of that path.

	lengthCosts []int64        // The cost of each length minus 1.
	lengthSteps []costInterval // The ranges of lengths with the same cost.

	first *costInterval
	count int
	free  *costInterval // Intervals that the object can use again.
}

// newPathFinder makes an object for a picture.
//
// Parameters:
//   - size: the number of pixels.
//   - m: the costs of the symbols.
func newPathFinder(size int, m *costModel) *pathFinder {
	f := &pathFinder{costs: make([]int64, size), lengths: make([]uint16, size)}
	for i := range f.costs {
		f.costs[i] = math.MaxInt64
	}
	f.lengthCosts = make([]int64, min(size, maximumLength))
	for i := range f.lengthCosts {
		// libwebp uses the cost of length i for length i+1. This is not exact, but the files must be equal.
		cost := m.length(i)
		f.lengthCosts[i] = cost
		if last := len(f.lengthSteps) - 1; last >= 0 && f.lengthSteps[last].cost == cost {
			f.lengthSteps[last].end = i + 1
		} else {
			f.lengthSteps = append(f.lengthSteps, costInterval{cost: cost, start: i, end: i + 1})
		}
	}
	return f
}

// offer keeps a path to a pixel if it is cheaper.
//
// Parameters:
//   - i: the position of the pixel.
//   - length: the length of the last token.
//   - cost: the cost of the path.
func (f *pathFinder) offer(i, length int, cost int64) {
	if f.costs[i] > cost {
		f.costs[i], f.lengths[i] = cost, uint16(length)
	}
}

// connect makes one interval the next one of another.
//
// Parameters:
//   - previous, next: the intervals. One of them can be nil.
func (f *pathFinder) connect(previous, next *costInterval) {
	if previous != nil {
		previous.next = next
	} else {
		f.first = next
	}
	if next != nil {
		next.previous = previous
	}
}

// remove deletes an interval.
//
// Parameters:
//   - v: the interval.
func (f *pathFinder) remove(v *costInterval) {
	f.connect(v.previous, v.next)
	v.next, f.free = f.free, v
	f.count--
}

// insert adds an interval that does not overlap with others.
//
// Parameters:
//   - hint: an interval that is near, or nil.
//   - v: the interval. The function ignores an empty interval.
func (f *pathFinder) insert(hint *costInterval, v costInterval) {
	const maximumCount = 500 // Prevents a long list.
	if v.start >= v.end {
		return
	}
	if f.count >= maximumCount {
		for i := v.start; i < v.end; i++ {
			f.offer(i, i-v.source+1, v.cost)
		}
		return
	}
	added := f.free
	if added != nil {
		f.free = added.next
	} else {
		added = new(costInterval)
	}
	*added = v

	previous := hint
	if previous == nil {
		previous = f.first
	}
	for previous != nil && added.start < previous.start {
		previous = previous.previous
	}
	for previous != nil && previous.next != nil && previous.next.start < added.start {
		previous = previous.next
	}
	if previous != nil {
		f.connect(added, previous.next)
	} else {
		f.connect(added, f.first)
	}
	f.connect(previous, added)
	f.count++
}

// apply uses the intervals to calculate the cost of a pixel.
//
// Parameters:
//   - i: the position of the pixel.
//   - removeOld: remove the intervals that end before the pixel.
func (f *pathFinder) apply(i int, removeOld bool) {
	var next *costInterval
	for v := f.first; v != nil && v.start <= i; v = next {
		next = v.next
		if v.end > i {
			f.offer(i, i-v.source+1, v.cost)
		} else if removeOld {
			f.remove(v)
		}
	}
}

// addCopy adds the paths that end with a copy.
//
// Parameters:
//   - cost: the cost up to the copy, and of its distance.
//   - source: the position where the copy starts.
//   - length: the maximum length of the copy.
func (f *pathFinder) addCopy(cost int64, source, length int) {
	const minimumForIntervals = 10 // A direct comparison is faster for a shorter copy.
	if length < minimumForIntervals {
		for i := range length {
			f.offer(source+i, i+1, cost+f.lengthCosts[i])
		}
		return
	}
	v := f.first
	for _, step := range f.lengthSteps {
		if step.start >= length {
			break
		}
		added := costInterval{
			cost: cost + step.cost, start: source + step.start, end: source + min(step.end, length), source: source,
		}
		v = f.addStep(v, added)
	}
}

// addStep adds an interval that can overlap with others. For each pixel, only the lowest cost remains.
//
// Parameters:
//   - v: the first interval that can overlap.
//   - added: the new interval.
//
// It returns the first interval that can overlap with a later one.
func (f *pathFinder) addStep(v *costInterval, added costInterval) *costInterval {
	var next *costInterval
	for ; v != nil && v.start < added.end; v = next {
		next = v.next
		switch {
		case added.start >= v.end:
			continue
		case added.cost >= v.cost:
			// Keep the old interval, and use only the part of the new one before it.
			before := added
			before.end = v.start
			added.start = v.end
			f.insert(v, before)
			if added.start >= added.end {
				return v
			}
		case added.start <= v.start && v.end <= added.end:
			f.remove(v)
		case added.start <= v.start:
			v.start = added.end
			f.insert(v, added)
			return v
		case added.end < v.end:
			// The new interval divides the old one.
			after := *v
			after.start = added.end
			v.end = added.start
			f.insert(v, after)
			v = v.next
			f.insert(v, added)
			return v
		default:
			v.end = added.start
		}
	}
	f.insert(v, added)
	return v
}

// optimizeTokens calculates the cheapest tokens for a picture.
//
// Parameters:
//   - dst: the memory for the tokens.
//   - pixels: the picture.
//   - width: its width.
//   - cacheBits: the logarithm of the size of the color cache, or 0.
//   - matches: the best match for each pixel.
//   - tokens: the tokens of a first attempt, which give the costs of the symbols.
func optimizeTokens(dst []token, pixels []uint32, width, cacheBits int, matches []match, tokens []token) []token {
	lengths := cheapestPath(pixels, width, cacheBits, matches, newCostModel(tokens, width, cacheBits))

	// Follow the path from the last pixel to the first one, and move the lengths to the end of the memory.
	first := len(lengths)
	for i := len(lengths) - 1; i >= 0; {
		length := lengths[i]
		first--
		lengths[first] = length
		i -= int(length)
	}

	dst = dst[:0]
	cache := newColorCache(cacheBits)
	position := 0
	for _, length := range lengths[first:] {
		if length == 1 {
			dst = append(dst, singleToken(&cache, pixels[position]))
		} else {
			cache.insertAll(pixels[position:][:length])
			dst = append(dst, token{copyToken, length, uint32(matches[position].distance())})
		}
		position += int(length)
	}
	return dst
}

// singleToken makes the token for one pixel.
//
// Parameters:
//   - cache: the color cache. The function adds the pixel.
//   - color: the pixel.
func singleToken(cache *colorCache, color uint32) token {
	if index, found := cache.use(color); found {
		return token{cacheToken, 1, uint32(index)}
	}
	return token{literalToken, 1, color}
}

// cheapestPath calculates the length of the last token of the cheapest path to each pixel.
//
// Parameters:
//   - pixels, width, cacheBits, matches: see optimizeTokens.
//   - m: the costs of the symbols.
func cheapestPath(pixels []uint32, width, cacheBits int, matches []match, m *costModel) []uint16 {
	f := newPathFinder(len(pixels), m)
	cache := newColorCache(cacheBits)
	f.offer(0, 1, m.single(&cache, pixels[0]))

	previous := newMatch(maximumWindow+1, 0) // No match has this distance.
	distanceCost := int64(0)
	isFirstRepeat := false
	reach := 0 // The last pixel that the copies with this distance can get to.
	for i := 1; i < len(pixels); i++ {
		best := matches[i]
		distance, length := best.distance(), best.length()
		cost := f.costs[i-1]
		f.offer(i, 1, cost+m.single(&cache, pixels[i]))
		switch {
		case length < 2:
		case distance != previous.distance():
			distanceCost = m.distance(distanceCode(width, distance))
			isFirstRepeat = true
			f.addCopy(cost+distanceCost, i, length)
		default:
			// The copy continues the copy of the previous pixel. It is useful only if it gets farther, which is
			// possible if the previous one had the maximum length.
			if isFirstRepeat {
				reach = i - 1 + previous.length() - 1
				isFirstRepeat = false
			}
			if i+length-1 > reach {
				// Start the next copy at the last pixel that has the same distance.
				j := i
				for j <= reach && matches[j+1].distance() == distance {
					j++
				}
				f.apply(j-1, false)
				f.apply(j, false)
				f.addCopy(f.costs[j-1]+distanceCost, j, matches[j].length())
				reach = j + matches[j].length() - 1
			}
		}
		f.apply(i, true)
		previous = best
	}
	return f.lengths
}
