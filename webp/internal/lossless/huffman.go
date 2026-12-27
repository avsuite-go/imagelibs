package lossless

import (
	"cmp"
	"math/bits"
	"slices"
)

const (
	numCodeLengthCodes = 19 // The number of symbols of the code that stores a Huffman code.
	maxCodeLength      = 15
	repeatPrevious     = 16 // Repeat the previous length 3 to 6 times.
	repeatZeros        = 17 // Repeat 0 3 to 10 times.
	repeatManyZeros    = 18 // Repeat 0 11 to 138 times.
)

// repeatBits is the number of extra bits for the symbols from repeatPrevious.
var repeatBits = [...]int{2, 3, 7}

// huffmanCode has the bits for each symbol. A length of 0 means that the symbol does not occur, or needs no bits.
type huffmanCode struct {
	lengths []uint8
	codes   []uint16 // The first bit to write is the lowest bit.
}

// put writes a symbol.
//
// Parameters:
//   - w: the destination.
//   - symbol: the symbol.
func (h *huffmanCode) put(w *bitWriter, symbol int) {
	w.put(uint32(h.codes[symbol]), int(h.lengths[symbol]))
}

// huffmanNode is a node of a Huffman tree.
type huffmanNode struct {
	count       uint32
	symbol      int // Or -1 for a node with children.
	left, right int // The indexes of the children in the list of completed nodes.
}

// huffmanBuilder makes Huffman codes. It keeps memory that all codes can use.
type huffmanBuilder struct {
	nodes, completed []huffmanNode
	isGoodRun        []bool
	tokens           []lengthToken
}

// build makes the code for a distribution. It changes some counts, so that the code itself needs less space.
//
// Parameters:
//   - counts: the number of times that each symbol occurs.
//   - limit: the maximum length of the code of a symbol.
func (b *huffmanBuilder) build(counts []uint32, limit int) huffmanCode {
	b.optimizeForRuns(counts)
	h := huffmanCode{lengths: make([]uint8, len(counts)), codes: make([]uint16, len(counts))}
	b.assignLengths(counts, limit, h.lengths)
	h.assignCodes()
	return h
}

// optimizeForRuns makes similar counts equal, because runs of equal lengths need little space.
//
// Parameters:
//   - counts: the number of times that each symbol occurs.
func (b *huffmanBuilder) optimizeForRuns(counts []uint32) {
	for len(counts) > 0 && counts[len(counts)-1] == 0 {
		counts = counts[:len(counts)-1]
	}
	n := len(counts)
	if n == 0 {
		return
	}

	// Mark the runs that are already good, and do not change them later.
	good := append(b.isGoodRun[:0], make([]bool, n)...)
	b.isGoodRun = good
	for start := 0; start < n; {
		end := start + 1
		for end < n && counts[end] == counts[start] {
			end++
		}
		if length := end - start; length >= 7 || length >= 5 && counts[start] == 0 {
			for i := start; i < end; i++ {
				good[i] = true
			}
		}
		start = end
	}

	// Replace the counts of each stride of similar numbers with their average.
	stride, limit, sum := uint32(0), counts[0], uint32(0)
	for i := 0; i <= n; i++ {
		if i == n || good[i] || i != 0 && good[i-1] || !isSimilar(counts[i], limit) {
			if stride >= 4 || stride >= 3 && sum == 0 {
				average := uint32(0)
				if sum != 0 {
					average = max((sum+stride/2)/stride, 1)
				}
				for k := range int(stride) {
					counts[i-k-1] = average
				}
			}
			stride, sum = 0, 0
			switch {
			case i < n-3:
				limit = (counts[i] + counts[i+1] + counts[i+2] + counts[i+3] + 2) / 4
			case i < n:
				limit = counts[i]
			default:
				limit = 0
			}
		}
		stride++
		if i != n {
			sum += counts[i]
			if stride >= 4 {
				limit = (sum + stride/2) / stride
			}
		}
	}
}

// isSimilar tells if two counts are so near that they can get the same value.
//
// Parameters:
//   - a, b: the counts.
func isSimilar(a, b uint32) bool {
	d := int(int32(a)) - int(int32(b))
	return -4 < d && d < 4
}

// assignLengths calculates the length of the code of each symbol.
//
// Parameters:
//   - counts: the number of times that each symbol occurs.
//   - limit: the maximum length.
//   - lengths: receives the lengths. All values must be 0.
func (b *huffmanBuilder) assignLengths(counts []uint32, limit int, lengths []uint8) {
	// If a code is too long, start again with a larger minimum for the counts. This makes the tree flatter.
	for minimum := uint32(1); ; minimum *= 2 {
		nodes := b.nodes[:0]
		for symbol, count := range counts {
			if count != 0 {
				nodes = append(nodes, huffmanNode{count: max(count, minimum), symbol: symbol, left: -1, right: -1})
			}
		}
		b.nodes = nodes
		if len(nodes) == 0 {
			return
		}
		if len(nodes) == 1 {
			lengths[nodes[0].symbol] = 1
			return
		}
		slices.SortFunc(nodes, func(x, y huffmanNode) int {
			return cmp.Or(cmp.Compare(y.count, x.count), cmp.Compare(x.symbol, y.symbol))
		})

		// Join the two nodes with the smallest counts until only the root remains.
		completed := b.completed[:0]
		for len(nodes) > 1 {
			n := len(nodes) - 2
			completed = append(completed, nodes[n+1], nodes[n])
			count := nodes[n].count + nodes[n+1].count
			position := n
			for position > 0 && nodes[position-1].count <= count {
				position--
			}
			nodes = nodes[:n+1]
			copy(nodes[position+1:], nodes[position:n])
			nodes[position] = huffmanNode{count: count, symbol: -1, left: len(completed) - 1, right: len(completed) - 2}
		}
		b.completed = completed
		if setLengths(nodes[0], completed, lengths, 0) <= limit {
			return
		}
	}
}

// setLengths stores the depth of all symbols below a node.
//
// Parameters:
//   - node: the node.
//   - completed: the list with the children.
//   - lengths: receives the depths.
//   - depth: the depth of the node.
//
// It returns the maximum depth.
func setLengths(node huffmanNode, completed []huffmanNode, lengths []uint8, depth int) int {
	if node.left < 0 {
		lengths[node.symbol] = uint8(depth)
		return depth
	}
	return max(setLengths(completed[node.left], completed, lengths, depth+1),
		setLengths(completed[node.right], completed, lengths, depth+1))
}

// assignCodes calculates the codes from the lengths.
func (h *huffmanCode) assignCodes() {
	var quantity, next [maxCodeLength + 1]int
	for _, length := range h.lengths {
		quantity[length]++
	}
	quantity[0] = 0
	for i := 1; i <= maxCodeLength; i++ {
		next[i] = (next[i-1] + quantity[i-1]) << 1
	}
	for symbol, length := range h.lengths {
		if length > 0 {
			h.codes[symbol] = bits.Reverse16(uint16(next[length])) >> (16 - length)
			next[length]++
		}
	}
}

// clearIfTrivial sets the length to 0 if there is only one symbol, because such a symbol needs no bits.
func (h *huffmanCode) clearIfTrivial() {
	quantity := 0
	for _, length := range h.lengths {
		if length != 0 {
			quantity++
		}
	}
	if quantity <= 1 {
		clear(h.lengths)
		clear(h.codes)
	}
}

// lengthToken is a length, or the repetition of a length.
type lengthToken struct{ symbol, extra uint8 }

// tokenize converts the lengths of a code to tokens.
//
// Parameters:
//   - lengths: the lengths.
func (b *huffmanBuilder) tokenize(lengths []uint8) []lengthToken {
	tokens := b.tokens[:0]
	previous := uint8(8) // The format defines this start value.
	for start := 0; start < len(lengths); {
		value, end := lengths[start], start+1
		for end < len(lengths) && lengths[end] == value {
			end++
		}
		run := end - start
		start = end
		if value != 0 && value != previous {
			tokens = append(tokens, lengthToken{symbol: value})
			run--
			previous = value
		}
		for run > 0 {
			n, token := 1, lengthToken{symbol: value}
			switch {
			case run < 3:
			case value != 0:
				n = min(run, 6)
				token = lengthToken{repeatPrevious, uint8(n - 3)}
			case run < 11:
				n = run
				token = lengthToken{repeatZeros, uint8(n - 3)}
			default:
				n = min(run, 138)
				token = lengthToken{repeatManyZeros, uint8(n - 11)}
			}
			tokens = append(tokens, token)
			run -= n
		}
	}
	b.tokens = tokens
	return tokens
}

// store writes a Huffman code.
//
// Parameters:
//   - w: the destination.
//   - h: the code.
func (b *huffmanBuilder) store(w *bitWriter, h huffmanCode) {
	quantity, symbols := 0, [2]int{}
	for symbol, length := range h.lengths {
		if length != 0 {
			if quantity == 2 {
				quantity = 3
				break
			}
			symbols[quantity] = symbol
			quantity++
		}
	}
	if quantity > 2 || symbols[0] >= 256 || symbols[1] >= 256 {
		b.storeLengths(w, h)
		return
	}
	// Short form: the list of one or two symbols.
	if quantity == 0 {
		w.put(1, 4)
		return
	}
	w.put(1, 1)
	w.put(uint32(quantity-1), 1)
	if symbols[0] <= 1 {
		w.put(0, 1)
		w.put(uint32(symbols[0]), 1)
	} else {
		w.put(1, 1)
		w.put(uint32(symbols[0]), 8)
	}
	if quantity == 2 {
		w.put(uint32(symbols[1]), 8)
	}
}

// storeLengths writes the lengths of a code. A second Huffman code compresses them.
//
// Parameters:
//   - w: the destination.
//   - h: the code.
func (b *huffmanBuilder) storeLengths(w *bitWriter, h huffmanCode) {
	// The order of the lengths of the second code in the file.
	order := [numCodeLengthCodes]uint8{17, 18, 0, 1, 2, 3, 4, 5, 16, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	w.put(0, 1)
	tokens := b.tokenize(h.lengths)
	var counts [numCodeLengthCodes]uint32
	for _, t := range tokens {
		counts[t.symbol]++
	}
	second := b.build(counts[:], 7)
	stored := len(order)
	for stored > 4 && second.lengths[order[stored-1]] == 0 {
		stored--
	}
	w.put(uint32(stored-4), 4)
	for _, symbol := range order[:stored] {
		w.put(uint32(second.lengths[symbol]), 3)
	}
	second.clearIfTrivial()

	// The file can omit zeros at the end. This is useful only if they need more bits than the number of tokens.
	trimmed, zeroBits := len(tokens), 0
	for ; trimmed > 0; trimmed-- {
		symbol := tokens[trimmed-1].symbol
		if symbol != 0 && symbol != repeatZeros && symbol != repeatManyZeros {
			break
		}
		zeroBits += int(second.lengths[symbol])
		if symbol >= repeatPrevious {
			zeroBits += repeatBits[symbol-repeatPrevious]
		}
	}
	if trimmed > 1 && zeroBits > 12 {
		w.put(1, 1)
		tokens = tokens[:trimmed]
		if trimmed == 2 {
			w.put(0, 3+2)
		} else {
			pairs := (bits.Len(uint(trimmed-2))-1)/2 + 1
			w.put(uint32(pairs-1), 3)
			w.put(uint32(trimmed-2), pairs*2)
		}
	} else {
		w.put(0, 1)
	}
	for _, t := range tokens {
		second.put(w, int(t.symbol))
		if t.symbol >= repeatPrevious {
			w.put(uint32(t.extra), repeatBits[t.symbol-repeatPrevious])
		}
	}
}
