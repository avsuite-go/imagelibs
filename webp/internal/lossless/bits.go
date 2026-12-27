package lossless

import (
	"encoding/binary"
	"math"
)

// bitWriter collects bits. The first bit is the lowest bit of the first byte.
type bitWriter struct {
	buf         []byte
	accumulator uint64 // Bits that are not in buf yet.
	used        int    // The number of bits in the accumulator, less than 32.
}

// put adds bits.
//
// Parameters:
//   - bits: the value. The bits above n must be 0.
//   - n: the number of bits, from 0 to 32.
func (w *bitWriter) put(bits uint32, n int) {
	w.accumulator |= uint64(bits) << w.used
	w.used += n
	if w.used >= 32 {
		w.buf = binary.LittleEndian.AppendUint32(w.buf, uint32(w.accumulator))
		w.accumulator >>= 32
		w.used -= 32
	}
}

// size returns the number of bytes that the bits use.
func (w *bitWriter) size() int { return len(w.buf) + (w.used+7)/8 }

// copyFrom replaces the contents with the contents of a different writer. It uses the memory of w again.
//
// Parameters:
//   - src: the other writer.
func (w *bitWriter) copyFrom(src *bitWriter) {
	w.buf = append(w.buf[:0], src.buf...)
	w.accumulator, w.used = src.accumulator, src.used
}

// finish fills the last byte with 0 and returns all bytes.
func (w *bitWriter) finish() []byte {
	for ; w.used > 0; w.used -= 8 {
		w.buf = append(w.buf, byte(w.accumulator))
		w.accumulator >>= 8
	}
	w.used = 0
	return w.buf
}

// smallest keeps the shortest of many bit streams that have the same start.
type smallest struct {
	start    bitWriter
	best     bitWriter
	bestSize int
}

// newSmallest returns an object that has no complete stream yet.
//
// Parameters:
//   - w: the common start.
func newSmallest(w *bitWriter) *smallest {
	s := &smallest{bestSize: math.MaxInt}
	s.start.copyFrom(w)
	return s
}

// reset makes a writer ready for the next attempt.
//
// Parameters:
//   - w: the writer.
func (s *smallest) reset(w *bitWriter) { w.copyFrom(&s.start) }

// offer keeps the stream if it is the shortest. The writer must not be used again without a reset.
//
// Parameters:
//   - w: the writer with the complete stream.
func (s *smallest) offer(w *bitWriter) {
	if w.size() < s.bestSize {
		s.bestSize = w.size()
		s.best, *w = *w, s.best
	}
}
