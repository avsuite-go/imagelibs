package lossy

// The kinds of blocks with coefficients.
const (
	kindLumaAC = iota // 4x4 pixels, whose first coefficient is in a block of the kind kindDC.
	kindDC            // The first coefficients of 16 blocks.
	kindChroma
	kindLuma // 4x4 pixels with all coefficients.
	numKinds
)

const (
	numBands    = 8
	numContexts = 3
	numNodes    = 11 // The number of decisions that have a probability.
	// numVariableLevels is the number of levels whose costs change with the probabilities. The variable part is constant
	// for higher levels.
	numVariableLevels = 68
)

// bands has the group of probabilities for each coefficient.
var bands = [17]uint8{0, 1, 2, 3, 6, 4, 5, 6, 6, 6, 6, 6, 6, 6, 6, 7, 0}

// largeValue describes the coding of a group of large levels: the first level, and the probabilities of its extra bits.
type largeValue struct {
	first         uint32
	probabilities []uint8
}

// largeValues has the groups from the level 11.
var largeValues = [4]largeValue{
	{11, []uint8{173, 148, 140}},
	{19, []uint8{176, 155, 140, 135}},
	{35, []uint8{180, 157, 141, 134, 130}},
	{67, []uint8{254, 254, 243, 230, 196, 177, 153, 140, 133, 130, 129}},
}

// largeGroup returns the index in largeValues for a level.
//
// Parameters:
//   - level: a level from 11.
func largeGroup(level uint32) int {
	group := 0
	for group < 3 && level >= largeValues[group+1].first {
		group++
	}
	return group
}

// probabilities has a probability for each decision. Use the method node to get the decisions for a coefficient.
type probabilities [numKinds * numBands * numContexts * numNodes]uint8

// nodeOffset returns the position of the first decision of a coefficient.
//
// Parameters:
//   - kind: the kind of the block.
//   - band: the group of the coefficient.
//   - context: 0, 1 or 2 if the previous value was 0, 1 or larger.
func nodeOffset(kind, band, context int) int {
	return ((kind*numBands+band)*numContexts + context) * numNodes
}

// node returns the probabilities for a coefficient.
//
// Parameters:
//   - kind, band, context: see nodeOffset.
func (p *probabilities) node(kind, band, context int) *[numNodes]uint8 {
	return (*[numNodes]uint8)(p[nodeOffset(kind, band, context):])
}

// bitCost returns the cost of a bit. The cost 256 is one bit in the file.
//
// Parameters:
//   - bit: the bit.
//   - probability: the probability of the value false.
func bitCost(bit bool, probability uint8) int {
	if bit {
		probability = 255 - probability
	}
	return int(entropyCosts[probability])
}

// levelCosts has the costs of the levels for one context.
type levelCosts [numVariableLevels]uint16

// of returns the complete cost of a level.
//
// Parameters:
//   - level: the level.
func (c *levelCosts) of(level uint32) int {
	return int(fixedCosts[level&maxLevel]) + int(c[min(level, numVariableLevels-1)])
}

// fixedCosts has the part of the costs that does not change: the sign and the extra bits.
var fixedCosts = func() (costs [maxLevel + 1]uint16) {
	for i := range uint32(maxLevel + 1) {
		cost := 0
		switch {
		case i == 0:
			continue
		case i <= 4:
		case i <= 6:
			cost = bitCost(i == 6, 159)
		case i == 9 || i == 10:
			cost = 384 // This is not the correct cost, but libwebp uses it, and the files must be equal.
		case i <= 8:
			cost = bitCost(false, 165) + bitCost(i == 8, 145)
		default:
			g := largeValues[largeGroup(i)]
			for n, p := range g.probabilities {
				cost += bitCost((i-g.first)>>(len(g.probabilities)-1-n)&1 != 0, p)
			}
		}
		costs[i] = uint16(256 + cost)
	}
	return costs
}()

// set calculates the costs from the probabilities.
//
// Parameters:
//   - p: the probabilities.
//   - context: the context. The cost contains the decision that the block has more values, except for the context 0.
func (c *levelCosts) set(p *[numNodes]uint8, context int) {
	base := 0
	if context > 0 {
		base = bitCost(true, p[0])
	}
	c[0] = uint16(base + bitCost(false, p[1]))
	base += bitCost(true, p[1])
	c[1] = uint16(base + bitCost(false, p[2]))
	base += bitCost(true, p[2])
	small, large := base+bitCost(false, p[3]), base+bitCost(true, p[3])
	c[2] = uint16(small + bitCost(false, p[4]))
	c[3] = uint16(small + bitCost(true, p[4]) + bitCost(false, p[5]))
	c[4] = uint16(small + bitCost(true, p[4]) + bitCost(true, p[5]))
	medium, large := large+bitCost(false, p[6]), large+bitCost(true, p[6])
	lower, higher := large+bitCost(false, p[8]), large+bitCost(true, p[8])
	for level := 5; level < numVariableLevels; level++ {
		cost := 0
		switch {
		case level <= 10:
			cost = medium + bitCost(level > 6, p[7])
		case level < 35:
			cost = lower + bitCost(level >= 19, p[9])
		default:
			cost = higher + bitCost(level >= 67, p[10])
		}
		c[level] = uint16(cost)
	}
}

// statistics has the probabilities, and the counts of the decisions to improve them.
type statistics struct {
	probabilities
	counts [len(probabilities{})]uint32 // The number of decisions (high 16 bits) and of ones (low 16 bits).
	tables [numKinds][numBands][numContexts]levelCosts
	costs  [numKinds][17][numContexts]*levelCosts // The table for each coefficient.
	dirty  bool                                   // The tables do not agree with the probabilities.
}

// newStatistics returns the state at the start of a picture.
func newStatistics() *statistics {
	s := &statistics{probabilities: defaultProbabilities, dirty: true}
	for kind := range s.costs {
		for n, band := range bands {
			for context := range numContexts {
				s.costs[kind][n][context] = &s.tables[kind][band][context]
			}
		}
	}
	return s
}

// updateCosts calculates the costs of all levels again if the probabilities have changed.
func (s *statistics) updateCosts() {
	if !s.dirty {
		return
	}
	for kind := range s.tables {
		for band := range s.tables[kind] {
			for context := range s.tables[kind][band] {
				s.tables[kind][band][context].set(s.node(kind, band, context), context)
			}
		}
	}
	s.dirty = false
}

// count records a decision and returns it.
//
// Parameters:
//   - node: the index of the decision.
//   - bit: the decision.
func (s *statistics) count(node int, bit bool) bool {
	c := s.counts[node]
	if c >= 0xfffe0000 { // Prevent an overflow.
		c = (c + 1) >> 1 & 0x7fff7fff
	}
	if bit {
		c++
	}
	s.counts[node] = c + 0x10000
	return bit
}

// improve calculates better probabilities from the counts. It returns the cost of the changes in the file.
func (s *statistics) improve() (size int) {
	const newValueCost = 8 * 256
	s.dirty = false
	for i, c := range s.counts {
		ones, total := int(c&0xffff), int(c>>16)
		update, old := updateProbabilities[i], defaultProbabilities[i]
		improved := uint8(255)
		if ones > 0 {
			improved = uint8(255 - ones*255/total)
		}
		cost := func(p uint8) int { return ones*bitCost(true, p) + (total-ones)*bitCost(false, p) }
		change := cost(old)+bitCost(false, update) > cost(improved)+bitCost(true, update)+newValueCost
		size += bitCost(change, update)
		if change {
			size += newValueCost
			s.dirty = s.dirty || improved != old
		} else {
			improved = old
		}
		s.probabilities[i] = improved
	}
	return size
}

// firstCoefficient returns the index of the first coefficient of a block in the file.
//
// Parameters:
//   - kind: the kind of the block.
func firstCoefficient(kind int) int {
	if kind == kindLumaAC {
		return 1
	}
	return 0
}

// lastValue returns the index of the last coefficient that is not 0, or -1.
//
// Parameters:
//   - b: the block. If its kind is kindLumaAC, the first coefficient must be 0.
func lastValue(b *block) int {
	for n := 15; n >= 0; n-- {
		if b[n] != 0 {
			return n
		}
	}
	return -1
}

// blockCost returns the cost of a quantized block, and tells if it has values other than 0.
//
// Parameters:
//   - b: the block.
//   - kind: its kind.
//   - context: the number of neighbors with values, from 0 to 2.
func (s *statistics) blockCost(b *block, kind, context int) (cost int, hasValues bool) {
	n, last := firstCoefficient(kind), lastValue(b)
	// The band of the first coefficient has the same number as the coefficient.
	start := s.node(kind, n, context)[0]
	if last < 0 {
		return bitCost(false, start), false
	}
	if context == 0 {
		cost = bitCost(true, start) // The tables contain this cost for the other contexts.
	}
	costs := &s.costs[kind]
	table := costs[n][context]
	for ; n < last; n++ {
		level := uint32(abs(int32(b[n])))
		cost += table.of(level)
		table = costs[n+1][min(level, 2)]
	}
	level := uint32(abs(int32(b[n])))
	cost += table.of(level)
	if n < 15 {
		cost += bitCost(false, s.node(kind, int(bands[n+1]), int(min(level, 2)))[0])
	}
	return cost, true
}
