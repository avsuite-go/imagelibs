package lossless

import (
	"math"
	"slices"
)

const (
	numLengthCodes   = 24
	numDistanceCodes = 40
	firstLengthCode  = 256
	firstCacheCode   = firstLengthCode + numLengthCodes
)

// channel is one of the distributions of a histogram. Each one has its own Huffman code. The order is the same as in
// the file.
type channel int

const (
	greenChannel channel = iota // The green values, the lengths of copies and the indexes in the cache.
	redChannel
	blueChannel
	alphaChannel
	distanceChannel
	numChannels
)

// numGreenCodes returns the number of symbols for the green channel.
//
// Parameters:
//   - cacheBits: the logarithm of the size of the color cache, or 0.
func numGreenCodes(cacheBits int) int {
	if cacheBits == 0 {
		return firstCacheCode
	}
	return firstCacheCode + 1<<cacheBits
}

// histogram has the number of times that each symbol of a part of the picture occurs.
type histogram struct {
	counts [numChannels][]uint32

	// The remaining fields are only correct after analyze or a call of merge.
	costs  [numChannels]uint64 // The estimated number of bits for each channel.
	cost   uint64              // The sum of costs.
	single [numChannels]uint16 // The only symbol of a channel, or nonTrivial.
	used   [numChannels]bool   // False if the channel has no symbols.
	bin    int                 // The group of histograms with similar costs.
}

// newHistograms makes empty histograms.
//
// Parameters:
//   - n: the number of histograms.
//   - cacheBits: the logarithm of the size of the color cache, or 0.
func newHistograms(n, cacheBits int) []*histogram {
	green := numGreenCodes(cacheBits)
	lengths := [numChannels]int{green, 256, 256, 256, numDistanceCodes}
	size := 0
	for _, length := range lengths {
		size += length
	}
	memory := make([]uint32, n*size)
	histograms := make([]histogram, n)
	result := make([]*histogram, n)
	for i := range histograms {
		h := &histograms[i]
		for c, length := range lengths {
			h.counts[c], memory = memory[:length:length], memory[length:]
		}
		result[i] = h
	}
	return result
}

// clear removes all symbols.
func (h *histogram) clear() {
	for _, c := range h.counts {
		clear(c)
	}
	h.used = [numChannels]bool{}
}

// addLiteral counts a pixel.
//
// Parameters:
//   - color: the pixel.
func (h *histogram) addLiteral(color uint32) {
	h.counts[alphaChannel][color>>24]++
	h.counts[redChannel][color>>16&0xff]++
	h.counts[greenChannel][color>>8&0xff]++
	h.counts[blueChannel][color&0xff]++
}

// add counts a token.
//
// Parameters:
//   - t: the token.
func (h *histogram) add(t token) {
	switch t.kind {
	case literalToken:
		h.addLiteral(t.value)
	case cacheToken:
		h.counts[greenChannel][firstCacheCode+int(t.value)]++
	case copyToken:
		h.counts[greenChannel][firstLengthCode+int(prefixOf(int(t.length)).code)]++
		h.counts[distanceChannel][prefixOf(int(t.value)).code]++
	}
}

// histogramOf counts all tokens of a picture.
//
// Parameters:
//   - tokens: the tokens.
//   - cacheBits: the logarithm of the size of the color cache, or 0.
func histogramOf(tokens []token, cacheBits int) *histogram {
	h := newHistograms(1, cacheBits)[0]
	for _, t := range tokens {
		h.add(t)
	}
	return h
}

// extraBits returns the number of extra bits for lengths or distances.
//
// Parameters:
//   - counts: the number of times that each prefix code occurs.
func extraBits(counts []uint32) uint64 {
	total := uint32(0)
	for code := 4; code < len(counts); code++ {
		total += uint32(code/2-1) * counts[code]
	}
	return uint64(total) << precisionBits
}

// estimate returns the approximate number of bits for all symbols and their codes.
func (h *histogram) estimate() uint64 {
	total := extraBits(h.counts[greenChannel][firstLengthCode:firstCacheCode]) + extraBits(h.counts[distanceChannel])
	for _, counts := range h.counts {
		s := statsOf(counts)
		total += s.symbolBits() + s.codeBits()
	}
	return total
}

// analyze calculates the costs. They do not include the extra bits, because these do not change if histograms merge.
func (h *histogram) analyze() {
	h.cost = 0
	for c, counts := range h.counts {
		s := statsOf(counts)
		h.used[c] = s.nonzeros > 0
		h.single[c] = nonTrivial
		if s.nonzeros == 1 {
			h.single[c] = uint16(s.nonzeroCode)
		}
		h.costs[c] = s.symbolBits() + s.codeBits()
		h.cost += h.costs[c]
	}
}

// isEmpty tells if the histogram has no symbols.
func (h *histogram) isEmpty() bool { return h.used == [numChannels]bool{} }

// mergedCosts returns the costs of the sum of two histograms.
//
// Parameters:
//   - a, b: the histograms.
//   - limit: the maximum for the sum of the costs.
//
// It returns false if the costs are not less than the limit.
func mergedCosts(a, b *histogram, limit int64) (costs [numChannels]uint64, total uint64, ok bool) {
	if limit <= 0 {
		return costs, 0, false
	}
	for c := range costs {
		switch {
		case !b.used[c] || a.used[c] && a.single[c] != nonTrivial && a.single[c] == b.single[c]:
			costs[c] = b.costs[c]
			if a.used[c] {
				costs[c] = a.costs[c]
			}
		case !a.used[c]:
			costs[c] = b.costs[c]
		default:
			s := statsOfSum(a.counts[c], b.counts[c])
			costs[c] = s.symbolBits() + s.codeBits()
		}
		total += costs[c]
		if total >= uint64(limit) {
			return costs, 0, false
		}
	}
	return costs, total, true
}

// merge adds a histogram to h. It does not change the costs.
//
// Parameters:
//   - other: the histogram to add.
func (h *histogram) merge(other *histogram) {
	for c, counts := range other.counts {
		if other.used[c] {
			addCounts(h.counts[c], counts)
		}
		if h.single[c] != other.single[c] {
			h.single[c] = nonTrivial
		}
		h.used[c] = h.used[c] || other.used[c]
	}
}

// addCounts adds the counts of a distribution to a different one.
//
// Parameters:
//   - dst: receives the sum.
//   - src: the counts to add.
func addCounts(dst, src []uint32) {
	dst = dst[:len(src)]
	for i, v := range src {
		dst[i] += v
	}
}

// saturatedAdd adds a cost to a limit, and prevents an overflow.
//
// Parameters:
//   - limit: the limit.
//   - cost: the cost.
func saturatedAdd(limit int64, cost uint64) int64 {
	if limit < 0 || int64(cost) <= math.MaxInt64-limit {
		return limit + int64(cost)
	}
	return math.MaxInt64
}

// removeAt removes a histogram and puts the last one in its place.
//
// Parameters:
//   - set: the histograms.
//   - i: the index.
func removeAt(set []*histogram, i int) []*histogram {
	last := len(set) - 1
	set[i] = set[last]
	return set[:last]
}

// numPartitions is the number of groups for the cost of one channel.
const numPartitions = 4

// assignBins puts histograms with similar costs in the same group.
//
// Parameters:
//   - set: the histograms.
//   - isFast: use only the green channel.
func assignBins(set []*histogram, isFast bool) {
	channels := []channel{greenChannel, redChannel, blueChannel}
	if isFast {
		channels = channels[:1]
	}
	for _, h := range set {
		h.bin = 0
	}
	for _, c := range channels {
		low, high := uint64(math.MaxUint64), uint64(0)
		for _, h := range set {
			low, high = min(low, h.costs[c]), max(high, h.costs[c])
		}
		for _, h := range set {
			h.bin *= numPartitions
			if high > low {
				h.bin += int(float64((numPartitions-1e-6)*float64(h.costs[c]-low)) / float64(high-low))
			}
		}
	}
}

// mergeBins merges histograms of the same group.
//
// Parameters:
//   - set: the histograms.
//   - minimumGain: the necessary reduction of the cost, in percent.
//   - isFast: merge all histograms of each group.
func mergeBins(set []*histogram, minimumGain int64, isFast bool) []*histogram {
	const maximumFailures = 32
	var bins [numPartitions * numPartitions * numPartitions]struct {
		first    int // The index of the histogram for the sum, plus 1.
		failures int
	}
	for i := 0; i < len(set); {
		h := set[i]
		bin := &bins[h.bin]
		if bin.first == 0 {
			bin.first = i + 1
			i++
			continue
		}
		first := set[bin.first-1]
		if isFast {
			first.merge(h)
			set = removeAt(set, i)
			continue
		}
		limit := saturatedAdd(-divRound(int64(h.cost)*minimumGain, 100), h.cost+first.cost)
		costs, total, ok := mergedCosts(first, h, limit)
		// For some pictures, the merged histograms are rarely better than two simple histograms. Merge them anyway
		// after many failures, because the headers would become too large.
		switch {
		case !ok:
			i++
		case isMergeSimple(first, h) || !first.isSimple() && !h.isSimple() || bin.failures >= maximumFailures:
			first.merge(h)
			first.costs, first.cost = costs, total
			set = removeAt(set, i)
		default:
			bin.failures++
			i++
		}
	}
	if isFast {
		for _, h := range set {
			h.analyze()
		}
	}
	return set
}

// isSimple tells if the red, blue and alpha channels have only one symbol each. Such pixels need few bits.
func (h *histogram) isSimple() bool {
	return h.single[redChannel] != nonTrivial && h.single[blueChannel] != nonTrivial && h.single[alphaChannel] != nonTrivial
}

// isMergeSimple tells if the sum of two histograms is simple.
//
// Parameters:
//   - a, b: the histograms.
func isMergeSimple(a, b *histogram) bool {
	return a.isSimple() && a.single[redChannel] == b.single[redChannel] &&
		a.single[blueChannel] == b.single[blueChannel] && a.single[alphaChannel] == b.single[alphaChannel]
}

// histogramPair is a possible merge of two histograms.
type histogramPair struct {
	a, b  int // The indexes, with a < b.
	gain  int64
	total uint64
	costs [numChannels]uint64
}

// update calculates the costs of the pair. The gain is negative for a good pair.
//
// Parameters:
//   - set: the histograms.
//   - limit: the maximum gain.
//
// It returns false if the gain is not less than the limit.
func (p *histogramPair) update(set []*histogram, limit int64) bool {
	a, b := set[p.a], set[p.b]
	separate := a.cost + b.cost
	costs, total, ok := mergedCosts(a, b, saturatedAdd(limit, separate))
	if ok {
		p.costs, p.total, p.gain = costs, total, int64(total)-int64(separate)
	}
	return ok
}

// replace changes an index and keeps the order of the two indexes.
//
// Parameters:
//   - old, replacement: the indexes.
func (p *histogramPair) replace(old, replacement int) {
	if p.a == old {
		p.a = replacement
	}
	if p.b == old {
		p.b = replacement
	}
	if p.a > p.b {
		p.a, p.b = p.b, p.a
	}
}

// has tells if the pair contains a histogram.
//
// Parameters:
//   - i: the index.
func (p *histogramPair) has(i int) bool { return p.a == i || p.b == i }

// pairQueue is a list of pairs. The first pair is the best one. The others have no order.
type pairQueue []histogramPair

// push adds a pair if its gain is less than a limit.
//
// Parameters:
//   - set: the histograms.
//   - a, b: the indexes.
//   - limit: the maximum gain.
//
// It returns the gain, or 0 if the function did not add the pair.
func (q *pairQueue) push(set []*histogram, a, b int, limit int64) int64 {
	p := histogramPair{a: min(a, b), b: max(a, b)}
	if !p.update(set, limit) {
		return 0
	}
	*q = append(*q, p)
	q.updateBest(len(*q) - 1)
	return p.gain
}

// updateBest moves a pair to the front if it is better than the best one.
//
// Parameters:
//   - i: the index of the pair.
func (q pairQueue) updateBest(i int) {
	if q[i].gain < q[0].gain {
		q[0], q[i] = q[i], q[0]
	}
}

// remove deletes a pair and puts the last one in its place.
//
// Parameters:
//   - i: the index of the pair.
func (q *pairQueue) remove(i int) {
	last := len(*q) - 1
	(*q)[i] = (*q)[last]
	*q = (*q)[:last]
}

// mergeBest merges the histograms of the best pair.
//
// Parameters:
//   - set: the histograms.
//
// It returns the histograms and the indexes of the pair.
func (q pairQueue) mergeBest(set []*histogram) (result []*histogram, a, b int) {
	p := &q[0]
	set[p.a].merge(set[p.b])
	set[p.a].costs, set[p.a].cost = p.costs, p.total
	return removeAt(set, p.b), p.a, p.b
}

// mergeGreedy always merges the best pair of all pairs, until no merge reduces the cost.
//
// Parameters:
//   - set: the histograms.
func mergeGreedy(set []*histogram) []*histogram {
	var queue pairQueue
	for i := range set {
		for j := i + 1; j < len(set); j++ {
			queue.push(set, i, j, 0)
		}
	}
	for len(queue) > 0 {
		var a, b int
		set, a, b = queue.mergeBest(set)
		for i := 0; i < len(queue); {
			p := &queue[i]
			if p.has(a) || p.has(b) {
				queue.remove(i)
				continue
			}
			p.replace(len(set), b)
			queue.updateBest(i)
			i++
		}
		for i := range set {
			if i != a {
				queue.push(set, a, i, 0)
			}
		}
	}
	return set
}

// mergeRandom merges good pairs from a small random selection. This is faster than mergeGreedy for many histograms.
//
// Parameters:
//   - set: the histograms.
//   - target: stop if there are fewer histograms.
func mergeRandom(set []*histogram, target int) []*histogram {
	const queueSize = 9
	queue := make(pairQueue, 0, queueSize)
	random := uint64(1)
	maximumFailures := len(set) / 2
	for iteration, failures := len(set), 1; iteration > 0 && len(set) >= target && failures < maximumFailures; iteration-- {
		best := int64(0)
		if len(queue) > 0 {
			best = queue[0].gain
		}
		n := uint32(len(set))
		for range n / 2 {
			if n < 2 {
				break
			}
			random = random * 48271 % math.MaxInt32
			selected := uint32(random) % ((n - 1) * n)
			a, b := selected/(n-1), selected%(n-1)
			if b >= a {
				b++
			}
			if gain := queue.push(set, int(a), int(b), best); gain < 0 {
				best = gain
				if len(queue) == queueSize {
					break
				}
			}
		}
		failures++
		if len(queue) == 0 {
			continue
		}

		var a, b int
		set, a, b = queue.mergeBest(set)
		for i := 0; i < len(queue); {
			p := &queue[i]
			hasFirst, hasSecond := p.a == a || p.a == b, p.b == a || p.b == b
			if hasFirst && hasSecond {
				queue.remove(i)
				continue
			}
			p.replace(b, a)
			p.replace(len(set), b) // The last histogram is now at the place of b.
			if (hasFirst || hasSecond) && !p.update(set, 0) {
				queue.remove(i)
				continue
			}
			queue.updateBest(i)
			i++
		}
		failures = 1
	}
	return set
}

// selectHistograms calculates the tiles of a picture that use the same histogram, and these histograms.
//
// Parameters:
//   - tokens: the tokens of the picture.
//   - width, height: the size of the picture.
//   - bits: the logarithm of the size of a tile.
//   - cacheBits: the logarithm of the size of the color cache, or 0.
//   - quality: the effort, from 0 to 100.
//   - isFast: use a simple method.
//
// It returns the histograms, and the index of the histogram for each tile.
func selectHistograms(tokens []token, width, height, bits, cacheBits, quality int, isFast bool) (set []*histogram, symbols []uint32) {
	const maximumGreedy = 100 // The maximum number of histograms for mergeGreedy.
	columns := tiles(width, bits)
	numTiles := columns * tiles(height, bits)
	perTile := newHistograms(numTiles, cacheBits)
	x, y := 0, 0
	for _, t := range tokens {
		perTile[(y>>bits)*columns+x>>bits].add(t)
		for x += int(t.length); x >= width; x -= width {
			y++
		}
	}

	merged := newHistograms(numTiles, cacheBits)
	for _, h := range perTile {
		h.analyze()
		if h.isEmpty() {
			continue // A copy from a different tile contains all pixels.
		}
		dst := merged[len(set)]
		counts := dst.counts
		*dst = *h
		dst.counts = counts
		for c := range counts {
			copy(counts[c], h.counts[c])
		}
		set = append(set, dst)
	}

	numBins := numPartitions * numPartitions * numPartitions
	if isFast {
		numBins = numPartitions
	}
	useBins := len(set) > numBins*2 && quality < 100
	if useBins {
		assignBins(set, isFast)
		set = mergeBins(set, minimumGain(numTiles, quality), isFast)
	}
	if !isFast || !useBins {
		target := 1 + int(divRound(int64(quality*quality*quality*(maximumGreedy-1)), 100*100*100))
		set = mergeRandom(set, target)
		if len(set) <= target {
			set = mergeGreedy(set)
		}
	}
	symbols = nearestHistograms(perTile, set)
	return set, symbols
}

// minimumGain returns the necessary reduction of the cost for mergeBins, in percent.
//
// Parameters:
//   - numTiles: the number of tiles.
//   - quality: the effort, from 0 to 100.
func minimumGain(numTiles, quality int) int64 {
	gain := int64(16)
	if quality < 90 {
		for _, condition := range []bool{numTiles > 256, numTiles > 512, numTiles > 1024, quality <= 50} {
			if condition {
				gain /= 2
			}
		}
	}
	return gain
}

// nearestHistograms selects the best histogram for each tile, and calculates the histograms again from their tiles.
//
// Parameters:
//   - perTile: the histogram of each tile.
//   - set: the merged histograms.
//
// It returns the index of the histogram for each tile.
func nearestHistograms(perTile, set []*histogram) []uint32 {
	symbols := make([]uint32, len(perTile))
	if len(set) > 1 {
		for i, h := range perTile {
			if h.isEmpty() {
				symbols[i] = symbols[i-1] // All values are correct. This one is the easiest to compress.
				continue
			}
			best := int64(math.MaxInt64)
			for k, candidate := range set {
				if _, total, ok := mergedCosts(candidate, h, saturatedAdd(best, candidate.cost)); ok {
					best = int64(total) - int64(candidate.cost)
					symbols[i] = uint32(k)
				}
			}
		}
	}
	for _, h := range set {
		h.clear()
	}
	for i, h := range perTile {
		if !h.isEmpty() {
			set[symbols[i]].merge(h)
		}
	}
	return symbols
}

// bestCacheBits calculates the best size of the color cache.
//
// Parameters:
//   - pixels: the picture.
//   - tokens: the tokens without a color cache.
//   - quality: the effort, from 0 to 100.
//   - maximum: the logarithm of the maximum size.
//
// It returns the logarithm of the size, or 0 if a cache is not useful.
func bestCacheBits(pixels []uint32, tokens []token, quality, maximum int) int {
	if quality <= 25 || maximum == 0 {
		return 0
	}
	histograms := make([]*histogram, maximum+1)
	caches := make([][]uint32, maximum+1)
	for bits := range histograms {
		histograms[bits] = newHistograms(1, bits)[0]
		caches[bits] = make([]uint32, 1<<bits)
	}
	shift := 32 - maximum
	for _, t := range tokens {
		if t.kind == literalToken {
			color := pixels[0]
			pixels = pixels[1:]
			histograms[0].addLiteral(color)
			key := color * hashMultiplier >> shift // The key of a smaller cache is the start of this key.
			for bits := maximum; bits >= 1; bits-- {
				if caches[bits][key] == color {
					histograms[bits].counts[greenChannel][firstCacheCode+int(key)]++
				} else {
					caches[bits][key] = color
					histograms[bits].addLiteral(color)
				}
				key >>= 1
			}
			continue
		}
		// The distances are the same for all sizes, so they are not necessary.
		code := prefixOf(int(t.length)).code
		for _, h := range histograms {
			h.counts[greenChannel][firstLengthCode+int(code)]++
		}
		previous := ^pixels[0]
		for _, color := range pixels[:t.length] {
			if color == previous {
				continue
			}
			previous = color
			key := color * hashMultiplier >> shift
			for bits := maximum; bits >= 1; bits-- {
				caches[bits][key] = color
				key >>= 1
			}
		}
		pixels = pixels[t.length:]
	}
	costs := make([]uint64, len(histograms))
	for bits, h := range histograms {
		costs[bits] = h.estimate()
	}
	return slices.Index(costs, slices.Min(costs))
}
