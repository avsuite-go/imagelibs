package lossless

import (
	"math/bits"

	"github.com/avsuite-go/imagelibs/webp/internal/cmath"
)

// All costs are in bits, as fixed-point numbers with this number of digits after the binary point.
const precisionBits = 23

const (
	logTableSize        = 256
	log2Reciprocal      = 12102203.161561485379934310913085937500 // 1/ln(2), with precisionBits.
	log2ReciprocalInt   = 12102203
	exactLogMinimum     = 1 << 16 // Larger numbers use the function Log.
	correctedLogMinimum = 1 << 12 // Larger numbers use a correction.
)

var log2Table, slog2Table = newLogTables()

// newLogTables calculates log2(v) and v*log2(v) for small values.
func newLogTables() (log2 [logTableSize]uint32, slog2 [logTableSize]uint64) {
	for v := 1; v < logTableSize; v++ {
		x := float64(cmath.Log(float64(v)) * log2Reciprocal)
		log2[v] = uint32(x + 0.5)
		slog2[v] = uint64(float64(x*float64(v)) + 0.5)
	}
	return log2, slog2
}

// fastLog2 returns an approximation of log2(v), or 0 for v = 0.
//
// Parameters:
//   - v: the number.
func fastLog2(v uint32) uint32 {
	if v < logTableSize {
		return log2Table[v]
	}
	return slowLog2(v)
}

// slowLog2 is fastLog2 for a number that is not in the table.
//
// Parameters:
//   - v: the number.
func slowLog2(v uint32) uint32 {
	if v >= exactLogMinimum {
		return uint32(float64(log2Reciprocal*cmath.Log(float64(v))) + 0.5)
	}
	shift := bits.Len32(v) - 8
	result := log2Table[v>>shift] + uint32(shift)<<precisionBits
	if v >= correctedLogMinimum {
		remainder := v & (1<<shift - 1)
		result += uint32(divRound(int64(log2ReciprocalInt*uint64(remainder)), int64(v)))
	}
	return result
}

// fastSLog2 returns an approximation of v*log2(v).
//
// Parameters:
//   - v: the number.
func fastSLog2(v uint32) uint64 {
	if v < logTableSize {
		return slog2Table[v]
	}
	return slowSLog2(v)
}

// slowSLog2 is fastSLog2 for a number that is not in the table.
//
// Parameters:
//   - v: the number.
func slowSLog2(v uint32) uint64 {
	if v >= exactLogMinimum {
		return uint64(float64(float64(log2Reciprocal*float64(v))*cmath.Log(float64(v))) + 0.5)
	}
	// log2(1+d) is approximately d/ln(2) for the small part d that the table does not contain.
	shift := bits.Len32(v) - 8
	remainder := v & (1<<shift - 1)
	return uint64(v)*(uint64(log2Table[v>>shift])+uint64(shift)<<precisionBits) + log2ReciprocalInt*uint64(remainder)
}

// divRound divides and rounds to the nearest integer.
//
// Parameters:
//   - a, b: the dividend and the divisor.
func divRound(a, b int64) int64 {
	if (a < 0) == (b < 0) {
		return (a + b/2) / b
	}
	return (a - b/2) / b
}

// divRoundUnsigned is divRound for an unsigned dividend.
//
// Parameters:
//   - a: the dividend.
//   - b: the divisor.
func divRoundUnsigned(a uint64, b int64) uint64 { return uint64(divRound(int64(a), b)) }

// shannonEntropy returns the entropy of a distribution.
//
// Parameters:
//   - x: the number of times that each symbol occurs.
func shannonEntropy(x []uint32) uint64 {
	var symbols uint64
	var sum uint32
	for _, v := range x {
		if v != 0 {
			sum += v
			symbols += fastSLog2(v)
		}
	}
	return fastSLog2(sum) - symbols
}

// combinedShannonEntropy returns the entropy of the distribution x, plus the entropy of the sum of x and y.
//
// Parameters:
//   - x, y: the distributions.
func combinedShannonEntropy(x, y *[256]uint32) uint64 {
	var symbols uint64
	var sumX, sumXY uint32
	for i, v := range x {
		w := y[i]
		if v != 0 {
			sumX += v
			symbols += fastSLog2(v)
			w += v
		}
		if w != 0 {
			sumXY += w
			symbols += fastSLog2(w)
		}
	}
	return fastSLog2(sumX) + fastSLog2(sumXY) - symbols
}

// nonTrivial is the symbol of a distribution with more than one symbol, or with none.
const nonTrivial = 0xffff

// entropyStats collects the data to estimate the size of a Huffman code and its symbols. The numbers of a distribution
// come as runs of equal numbers.
type entropyStats struct {
	entropy     uint64
	sum         uint32
	nonzeros    int
	maximum     uint32
	nonzeroCode int // The start of the last run that is not 0.

	// The first index is 1 for a run of numbers other than 0. The second index of lengths is 1 for a run of more than 3.
	longRuns [2]uint32
	lengths  [2][2]uint32
}

// addRun adds a run of equal numbers.
//
// Parameters:
//   - v: the number.
//   - start: the index of the first number.
//   - length: the quantity of numbers.
func (s *entropyStats) addRun(v uint32, start, length int) {
	kind := 0
	if v != 0 {
		kind = 1
		s.sum += v * uint32(length)
		s.nonzeros += length
		s.nonzeroCode = start
		s.entropy += fastSLog2(v) * uint64(length)
		s.maximum = max(s.maximum, v)
	}
	isLong := 0
	if length > 3 {
		isLong = 1
		s.longRuns[kind]++
	}
	s.lengths[kind][isLong] += uint32(length)
}

// statsOf examines a distribution.
//
// Parameters:
//   - x: the number of times that each symbol occurs.
func statsOf(x []uint32) (s entropyStats) {
	start, previous := 0, x[0]
	for i, v := range x {
		if v != previous {
			s.addRun(previous, start, i-start)
			start, previous = i, v
		}
	}
	s.addRun(previous, start, len(x)-start)
	s.entropy = fastSLog2(s.sum) - s.entropy
	return s
}

// statsOfSum examines the sum of two distributions.
//
// Parameters:
//   - x, y: the distributions, which have the same length.
func statsOfSum(x, y []uint32) (s entropyStats) {
	y = y[:len(x)]
	start, previous := 0, x[0]+y[0]
	for i, v := range x {
		v += y[i]
		if v != previous {
			s.addRun(previous, start, i-start)
			start, previous = i, v
		}
	}
	s.addRun(previous, start, len(x)-start)
	s.entropy = fastSLog2(s.sum) - s.entropy
	return s
}

// symbolBits estimates the number of bits for all symbols. A Huffman code uses more bits than the entropy.
func (s *entropyStats) symbolBits() uint64 {
	var mix uint64
	switch s.nonzeros {
	case 0, 1:
		return 0
	case 2:
		// The symbols have the codes 0 and 1. A small part of the entropy helps to join similar distributions.
		return divRoundUnsigned(99*(uint64(s.sum)<<precisionBits)+s.entropy, 100)
	case 3:
		mix = 950
	case 4:
		mix = 700
	default:
		mix = 627
	}
	minimum := uint64(2*s.sum-s.maximum) << precisionBits
	minimum = divRoundUnsigned(mix*minimum+(1000-mix)*s.entropy, 1000)
	return max(s.entropy, minimum)
}

// codeBits estimates the number of bits to store the Huffman code. The factors come from tests of libwebp.
func (s *entropyStats) codeBits() uint64 {
	const base = numCodeLengthCodes*3<<precisionBits - (91<<precisionBits+5)/10
	extra := s.longRuns[0]*1600 + 240*s.lengths[0][1]
	extra += s.longRuns[1]*2640 + 720*s.lengths[1][1]
	extra += 1840 * s.lengths[0][0]
	extra += 3360 * s.lengths[1][0]
	return base + uint64(extra)<<(precisionBits-10)
}

// bitsEntropy estimates the number of bits for the symbols of a distribution.
//
// Parameters:
//   - x: the number of times that each symbol occurs.
func bitsEntropy(x []uint32) uint64 {
	s := entropyStats{}
	for i, v := range x {
		if v != 0 {
			s.addRun(v, i, 1)
		}
	}
	s.entropy = fastSLog2(s.sum) - s.entropy
	return s.symbolBits()
}

// prefixCode is the code of a length or a distance. The code selects a range, and extra bits give the position in it.
type prefixCode struct{ code, extraBits uint8 }

const prefixTableSize = 512

var prefixTable = newPrefixTable()

// newPrefixTable calculates the codes of small values.
func newPrefixTable() (t [prefixTableSize]prefixCode) {
	for v := 2; v < len(t); v++ {
		t[v] = calculatePrefix(v)
	}
	return t
}

// calculatePrefix returns the prefix code of a value.
//
// Parameters:
//   - v: the length or the distance, at least 2.
func calculatePrefix(v int) prefixCode {
	v--
	if v < 2 {
		return prefixCode{code: uint8(v)}
	}
	highest := bits.Len(uint(v)) - 1
	return prefixCode{code: uint8(2*highest + v>>(highest-1)&1), extraBits: uint8(highest - 1)}
}

// prefixOf returns the prefix code of a value.
//
// Parameters:
//   - v: the length or the distance.
func prefixOf(v int) prefixCode {
	if v < prefixTableSize {
		return prefixTable[v]
	}
	return calculatePrefix(v)
}

// extraValue returns the extra bits of a value.
//
// Parameters:
//   - v: the length or the distance.
func (p prefixCode) extraValue(v int) uint32 { return uint32(v-1) & (1<<p.extraBits - 1) }
