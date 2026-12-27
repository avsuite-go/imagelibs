package lossy

import "math/bits"

// boolWriter is an arithmetic encoder for bits (RFC 6386, section 7).
type boolWriter struct {
	width int32 // The width of the current interval, minus 1.
	low   int32 // The low end of the interval.
	ready int   // The number of bits of low that are ready, minus 8.
	ones  int   // The number of bytes with the value 255 that wait for a carry.
	buf   []byte
}

// newBoolWriter makes an empty encoder.
//
// Parameters:
//   - capacity: the expected number of bytes.
func newBoolWriter(capacity int) *boolWriter {
	return &boolWriter{width: 254, ready: -8, buf: make([]byte, 0, max(capacity, 64))}
}

// put writes a bit and returns it.
//
// Parameters:
//   - bit: the bit.
//   - probability: the probability of the value false, multiplied by 256.
func (w *boolWriter) put(bit bool, probability uint8) bool {
	w.narrow(bit, w.width*int32(probability)>>8)
	return bit
}

// putEven writes a bit whose two values have the same probability, and returns it.
//
// Parameters:
//   - bit: the bit.
func (w *boolWriter) putEven(bit bool) bool {
	w.narrow(bit, w.width>>1)
	return bit
}

// narrow selects a part of the interval, and writes the bits that cannot change after that.
//
// Parameters:
//   - bit: false for the low part.
//   - split: the end of the low part.
func (w *boolWriter) narrow(bit bool, split int32) {
	if bit {
		w.low += split + 1
		w.width -= split + 1
	} else {
		w.width = split
	}
	if w.width < 127 {
		shift := 8 - bits.Len32(uint32(w.width+1))
		w.width = (w.width+1)<<shift - 1
		w.low <<= shift
		w.ready += shift
		if w.ready > 0 {
			w.flush()
		}
	}
}

// flush moves a byte to the buffer. A byte 255 waits, because a carry can change it.
func (w *boolWriter) flush() {
	shift := 8 + w.ready
	value := w.low >> shift
	w.low -= value << shift
	w.ready -= 8
	if value&0xff == 0xff {
		w.ones++
		return
	}
	waiting := byte(0xff)
	if value&0x100 != 0 {
		if len(w.buf) > 0 {
			w.buf[len(w.buf)-1]++
		}
		waiting = 0
	}
	for ; w.ones > 0; w.ones-- {
		w.buf = append(w.buf, waiting)
	}
	w.buf = append(w.buf, byte(value))
}

// putBits writes a number, starting with its highest bit.
//
// Parameters:
//   - v: the number.
//   - count: the number of bits.
func (w *boolWriter) putBits(v uint32, count int) {
	for i := count - 1; i >= 0; i-- {
		w.putEven(v>>i&1 != 0)
	}
}

// putSigned writes a number that can be negative. The number 0 needs only one bit.
//
// Parameters:
//   - v: the number.
//   - count: the number of bits for the absolute value.
func (w *boolWriter) putSigned(v, count int) {
	if !w.putEven(v != 0) {
		return
	}
	w.putBits(uint32(max(v, -v)), count)
	w.putEven(v < 0)
}

// finish writes the remaining bits and returns all bytes.
func (w *boolWriter) finish() []byte {
	w.putBits(0, 9-w.ready)
	w.ready = 0
	w.flush()
	return w.buf
}
