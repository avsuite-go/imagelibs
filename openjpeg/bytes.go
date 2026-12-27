// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import "slices"

// byteReader reads big-endian numbers from a marker segment or a box.
type byteReader struct {
	data []byte
	// short becomes true if a function asked for more data than there is. The result
	// of the function is then zero. Thus a parser can test for this one time, at the
	// end.
	short bool
}

// uint reads an unsigned number.
//
// Parameters:
//   - n: number of bytes, 8 or less.
func (r *byteReader) uint(n int) int {
	v := 0
	for _, b := range r.bytes(n) {
		v = v<<8 | int(b)
	}
	return v
}

// bytes reads n bytes. The result is a part of the input, not a copy.
//
// Parameters:
//   - n: number of bytes.
func (r *byteReader) bytes(n int) []byte {
	if n < 0 || n > len(r.data) {
		r.short = true
		r.data = nil
		return nil
	}
	b := r.data[:n:n]
	r.data = r.data[n:]
	return b
}

// byteWriter collects big-endian numbers.
type byteWriter struct{ data []byte }

// uint writes an unsigned number.
//
// Parameters:
//   - v: the number.
//   - n: number of bytes.
func (w *byteWriter) uint(v, n int) {
	for i := n - 1; i >= 0; i-- {
		w.data = append(w.data, byte(v>>uint(8*i)))
	}
}

// uints writes some numbers of the same size.
//
// Parameters:
//   - n: number of bytes of each number.
//   - v: the numbers.
func (w *byteWriter) uints(n int, v ...int) {
	for _, x := range v {
		w.uint(x, n)
	}
}

// setUint replaces a number.
//
// Parameters:
//   - pos: position of the number.
//   - v: the number.
//   - n: number of bytes.
func (w *byteWriter) setUint(pos, v, n int) {
	part := byteWriter{w.data[pos:pos]}
	part.uint(v, n)
}

// grow makes space for more bytes.
//
// Parameters:
//   - n: number of bytes.
func (w *byteWriter) grow(n int) { w.data = slices.Grow(w.data, n) }
