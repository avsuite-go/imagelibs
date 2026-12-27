package lossy

// token is a decision for the file. The bit 15 is the decision. The other bits are the index of its probability, or the
// probability itself if the bit 14 is set.
type token uint16

const (
	tokenBit   token = 1 << 15
	tokenFixed token = 1 << 14
)

// recorder counts the decisions for coefficients, and can keep them. The encoder writes them when it knows the
// probabilities.
type recorder struct {
	*statistics
	tokens []token
	keep   bool // Keep the decisions.
}

// add records a decision and returns it.
//
// Parameters:
//   - bit: the decision.
//   - node: the index of its probability.
func (r *recorder) add(bit bool, node int) bool {
	r.keepToken(bit, token(node))
	return r.count(node, bit)
}

// addFixed records a decision whose probability does not change.
//
// Parameters:
//   - bit: the decision.
//   - probability: its probability.
func (r *recorder) addFixed(bit bool, probability uint8) {
	r.keepToken(bit, tokenFixed|token(probability))
}

// keepToken stores a decision.
//
// Parameters:
//   - bit: the decision.
//   - t: the token without the decision.
func (r *recorder) keepToken(bit bool, t token) {
	if !r.keep {
		return
	}
	if bit {
		t |= tokenBit
	}
	r.tokens = append(r.tokens, t)
}

// addBlock records a quantized block, and tells if it has values other than 0.
//
// Parameters:
//   - b: the block.
//   - kind: its kind.
//   - context: the number of neighbors with values, from 0 to 2.
func (r *recorder) addBlock(b *block, kind, context int) bool {
	n, last := firstCoefficient(kind), lastValue(b)
	node := nodeOffset(kind, n, context)
	if !r.add(last >= 0, node) {
		return false
	}
	for n < 16 {
		v := int32(b[n])
		level := uint32(abs(v))
		n++
		next := nodeOffset(kind, int(bands[n]), int(min(level, 2)))
		if !r.add(level != 0, node+1) {
			node = next
			continue
		}
		if r.add(level > 1, node+2) {
			r.addLevel(level, node)
		}
		node = next
		r.addFixed(v < 0, 128)
		if n == 16 || !r.add(n <= last, node) {
			break
		}
	}
	return true
}

// addLevel records a level from 2.
//
// Parameters:
//   - level: the level.
//   - node: the index of the first probability of the coefficient.
func (r *recorder) addLevel(level uint32, node int) {
	if !r.add(level > 4, node+3) {
		if r.add(level != 2, node+4) {
			r.add(level == 4, node+5)
		}
		return
	}
	if !r.add(level > 10, node+6) {
		if !r.add(level > 6, node+7) {
			r.addFixed(level == 6, 159)
		} else {
			r.addFixed(level >= 9, 165)
			r.addFixed(level&1 == 0, 145)
		}
		return
	}
	group := largeGroup(level)
	r.add(group >= 2, node+8)
	bit := group&1 != 0
	switch {
	case group < 2:
		r.add(bit, node+9)
	case r.keep:
		// libwebp counts this decision for the probability 9 here. This makes the file larger, but the files must be equal.
		r.keepToken(bit, token(node+10))
		r.count(node+9, bit)
	default:
		r.add(bit, node+10)
	}
	g := largeValues[group]
	for i, p := range g.probabilities {
		r.addFixed((level-g.first)>>(len(g.probabilities)-1-i)&1 != 0, p)
	}
}

// size returns the cost of all decisions.
func (r *recorder) size() (cost int) {
	for _, t := range r.tokens {
		cost += bitCost(t&tokenBit != 0, r.probabilityOf(t))
	}
	return cost
}

// probabilityOf returns the probability of a decision.
//
// Parameters:
//   - t: the decision.
func (r *recorder) probabilityOf(t token) uint8 {
	if t&tokenFixed != 0 {
		return uint8(t)
	}
	return r.probabilities[t&(tokenFixed-1)]
}

// write moves all decisions to a file.
//
// Parameters:
//   - w: the output.
func (r *recorder) write(w *boolWriter) {
	for _, t := range r.tokens {
		w.put(t&tokenBit != 0, r.probabilityOf(t))
	}
	r.tokens = r.tokens[:0]
}
