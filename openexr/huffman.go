// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/internal_huf.c

package openexr

import (
	"encoding/binary"
	"math/bits"
)

const (
	huffmanSymbols = 1<<16 + 1 // All values with 16 bits and the symbol for a run.
	huffmanHeader  = 20        // The number of bytes before the table with the lengths.

	// The table has the length of each code, with 6 bits. These values are runs of symbols without a code.
	shortZeroRun = 59 // 59 to 62 are runs of 2 to 5 symbols.
	longZeroRun  = 63 // A byte with the length minus 6 follows.
	minLongRun   = 2 + longZeroRun - shortZeroRun
	maxLongRun   = 255 + minLongRun

	// maxCodeLength is the longest code that the reader accepts. A code with this length needs more than 10¹¹ values.
	maxCodeLength = 56
	// lookupBits is the number of bits that the reader looks up in one step.
	lookupBits = 12
)

// bitWriter adds bits to a byte slice. The first bit is the highest bit of a byte.
type bitWriter struct {
	out   []byte
	bits  uint64
	count int
}

// write adds the low bits of a number.
//
// Parameters:
//   - n: the number of bits, at most 56.
//   - value: the bits.
func (w *bitWriter) write(n int, value uint64) {
	w.bits = w.bits<<n | value
	w.count += n
	for w.count >= 8 {
		w.count -= 8
		w.out = append(w.out, byte(w.bits>>w.count))
	}
}

// flush writes the last bits and fills their byte with zeros. It returns the number of bits in this byte.
func (w *bitWriter) flush() int {
	n := w.count
	if n > 0 {
		w.out = append(w.out, byte(w.bits<<(8-n)))
	}
	w.bits, w.count = 0, 0
	return n
}

// huffmanEncoder compresses numbers with 16 bits. Frequent numbers get short codes. An additional symbol repeats a number.
type huffmanEncoder struct {
	frequency [huffmanSymbols]uint64
	link      [huffmanSymbols]uint32 // The next symbol in the same part of the tree.
	length    [huffmanSymbols]uint8
	code      [huffmanSymbols]uint64
	heap      []uint64
}

// append adds the compressed form of the values to a slice.
func (e *huffmanEncoder) append(out []byte, values []uint16) []byte {
	if len(values) == 0 {
		return out
	}
	clear(e.frequency[:])
	for _, v := range values {
		e.frequency[v]++
	}
	first, last := e.build()

	start := len(out)
	out = append(out, make([]byte, huffmanHeader)...)
	w := bitWriter{out: out}
	e.writeLengths(&w, first, last)
	w.flush()
	data := len(w.out)
	e.writeValues(&w, values, last)
	size := (len(w.out) - data) * 8
	if n := w.flush(); n > 0 {
		size += n
	}

	header := w.out[start:]
	binary.LittleEndian.PutUint32(header, uint32(first))
	binary.LittleEndian.PutUint32(header[4:], uint32(last))
	binary.LittleEndian.PutUint32(header[8:], uint32(data-start-huffmanHeader))
	binary.LittleEndian.PutUint32(header[12:], uint32(size))
	return w.out
}

// build calculates the codes from the frequencies. It returns the first symbol with a code and the last symbol, which is the
// symbol for a run.
func (e *huffmanEncoder) build() (first, last int) {
	// An element of the heap has the frequency in its high bits and the symbol in its low bits. Thus two equal frequencies
	// have the order of their symbols.
	const symbolBits = 17
	e.heap = e.heap[:0]
	first = -1
	for i, f := range &e.frequency {
		if f != 0 {
			if first < 0 {
				first = i
			}
			last = i
			e.link[i] = uint32(i)
			e.heap = append(e.heap, f<<symbolBits|uint64(i))
		}
	}
	last++
	e.link[last] = uint32(last)
	e.heap = append(e.heap, 1<<symbolBits|uint64(last))
	for i := len(e.heap)/2 - 1; i >= 0; i-- {
		e.sink(i)
	}

	// Join the two parts with the lowest frequencies until one part stays. Each step makes the codes in both parts longer.
	clear(e.length[:])
	for len(e.heap) > 1 {
		low := e.heap[0]
		n := len(e.heap) - 1
		e.heap[0] = e.heap[n]
		e.heap = e.heap[:n]
		e.sink(0)
		other := uint32(low & (1<<symbolBits - 1))
		symbol := uint32(e.heap[0] & (1<<symbolBits - 1))
		e.heap[0] += low >> symbolBits << symbolBits
		e.sink(0)

		e.link[e.deepen(symbol)] = other
		e.deepen(other)
	}

	// Codes with equal lengths are consecutive numbers in the order of the symbols.
	var next [maxCodeLength + 3]uint64
	for i := first; i <= last; i++ {
		next[e.length[i]]++
	}
	code := uint64(0)
	for i := len(next) - 1; i > 0; i-- {
		code, next[i] = (code+next[i])>>1, code
	}
	for i := first; i <= last; i++ {
		if n := e.length[i]; n > 0 {
			e.code[i] = next[n]
			next[n]++
		}
	}
	return first, last
}

// deepen makes all codes in a part of the tree one bit longer, and returns the last symbol of the part.
func (e *huffmanEncoder) deepen(symbol uint32) uint32 {
	for {
		e.length[symbol]++
		next := e.link[symbol]
		if next == symbol {
			return symbol
		}
		symbol = next
	}
}

// sink moves an element of the heap down until the elements below it are larger.
func (e *huffmanEncoder) sink(i int) {
	heap := e.heap
	if i >= len(heap) {
		return
	}
	value := heap[i]
	for {
		child := 2*i + 1
		if child >= len(heap) {
			break
		}
		if child+1 < len(heap) && heap[child+1] < heap[child] {
			child++
		}
		if value <= heap[child] {
			break
		}
		heap[i] = heap[child]
		i = child
	}
	heap[i] = value
}

// writeLengths writes the length of each code.
func (e *huffmanEncoder) writeLengths(w *bitWriter, first, last int) {
	for i := first; i <= last; i++ {
		if e.length[i] == 0 {
			run := 1
			for i < last && run < maxLongRun && e.length[i+1] == 0 {
				i++
				run++
			}
			if run >= minLongRun {
				w.write(6, longZeroRun)
				w.write(8, uint64(run-minLongRun))
				continue
			} else if run >= 2 {
				w.write(6, uint64(shortZeroRun+run-2))
				continue
			}
		}
		w.write(6, uint64(e.length[i]))
	}
}

// writeValues writes the codes of the values.
func (e *huffmanEncoder) writeValues(w *bitWriter, values []uint16, runSymbol int) {
	runCode, runLength := e.code[runSymbol], int(e.length[runSymbol])
	for i := 0; i < len(values); {
		value := values[i]
		repeat := 0
		for i++; i < len(values) && values[i] == value && repeat < 255; i++ {
			repeat++
		}
		code, n := e.code[value], int(e.length[value])
		if n+runLength+8 < n*repeat {
			w.write(n, code)
			w.write(runLength, runCode)
			w.write(8, uint64(repeat))
			continue
		}
		for range repeat + 1 {
			w.write(n, code)
		}
	}
}

// huffmanDecoder is the opposite of [huffmanEncoder].
type huffmanDecoder struct {
	length [huffmanSymbols]uint8
	symbol [huffmanSymbols]uint32 // The symbols in the order of their codes.
	// lookup has the length and the symbol for the first bits of the data. The length is in the low 8 bits. It is 0 if the
	// code is longer.
	lookup [1 << lookupBits]uint32
	// base has the lowest code of each length, moved to the highest 63 bits. Thus the end of all codes also fits.
	base [maxCodeLength + 2]uint64
	// offset is the position in symbol of a code with the value zero.
	offset  [maxCodeLength + 2]uint64
	symbols int
}

// decode expands data and fills dst.
func (d *huffmanDecoder) decode(dst []uint16, src []byte) error {
	if len(src) < huffmanHeader {
		if len(dst) != 0 {
			return ErrCorrupt
		}
		return nil
	}
	first, last := binary.LittleEndian.Uint32(src), binary.LittleEndian.Uint32(src[4:])
	size := int64(binary.LittleEndian.Uint32(src[12:]))
	if first >= huffmanSymbols || last >= huffmanSymbols {
		return ErrCorrupt
	}
	src = src[huffmanHeader:]
	n := d.readLengths(src, int(first), int(last))
	if n < 0 || size > int64(len(src)-n)*8 {
		return ErrCorrupt
	}
	if !d.build(int(first), int(last)) {
		return ErrCorrupt
	}
	return d.readValues(dst, src[n:], size, last)
}

// readLengths reads the length of each code. It returns the number of bytes, or -1 if the table is damaged.
func (d *huffmanDecoder) readLengths(src []byte, first, last int) int {
	clear(d.length[:])
	position, count := 0, 0
	var buffer uint32
	// read returns the next n bits. It returns -1 at the end of the data.
	read := func(n int) int {
		if count < n {
			if position == len(src) {
				return -1
			}
			buffer = buffer<<8 | uint32(src[position])
			position++
			count += 8
		}
		count -= n
		return int(buffer >> count & (1<<n - 1))
	}
	for i := first; i <= last; {
		n := read(6)
		run := 1
		switch {
		case n < 0:
			return -1
		case n == longZeroRun:
			if run = read(8); run < 0 {
				return -1
			}
			run += minLongRun
		case n >= shortZeroRun:
			run = n - shortZeroRun + 2
		case n > maxCodeLength:
			return -1
		default:
			d.length[i] = uint8(n)
		}
		i += run
		if i > last+1 {
			return -1
		}
	}
	return position
}

// build calculates the tables for [huffmanDecoder.readValues]. It returns false if the lengths are not possible.
func (d *huffmanDecoder) build(first, last int) bool {
	var count [maxCodeLength + 1]uint64
	for i := first; i <= last; i++ {
		count[d.length[i]]++
	}
	// The longest codes have the lowest values. The symbols of the longest codes come first.
	var next [maxCodeLength + 1]uint64
	code, position := uint64(0), uint64(0)
	d.base[maxCodeLength+1] = 0
	for n := maxCodeLength; n > 0; n-- {
		if code&1 != 0 {
			return false // The code is not complete. The result of the C library depends on the processor.
		}
		code >>= 1
		d.base[n] = code << (63 - n)
		d.offset[n] = position - code
		next[n] = position
		position += count[n]
		code += count[n]
		if code > 1<<n {
			return false
		}
	}
	d.symbols = int(position)
	for i := first; i <= last; i++ {
		if n := d.length[i]; n > 0 {
			d.symbol[next[n]] = uint32(i)
			next[n]++
		}
	}
	// Short codes fill the end of the table.
	clear(d.lookup[:])
	end := uint64(1 << lookupBits)
	for n := 1; n <= lookupBits; n++ {
		if count[n] == 0 {
			continue
		}
		start := d.base[n] >> (63 - lookupBits)
		for i := start; i < end; i++ {
			id := d.offset[n] + i>>(lookupBits-n)
			if id >= position {
				return false
			}
			d.lookup[i] = d.symbol[id]<<8 | uint32(n)
		}
		end = start
	}
	return true
}

// readValues reads the codes of the values.
//
// Parameters:
//   - dst: receives the values. The data must have a value for each element.
//   - src: the data.
//   - size: the number of bits in the data.
//   - runSymbol: the symbol that repeats the last value.
func (d *huffmanDecoder) readValues(dst []uint16, src []byte, size int64, runSymbol uint32) error {
	var buffer uint64 // The next bits, in the highest positions.
	count := 0        // The number of correct bits in the buffer.
	position := 0     // The next byte of the data.
	used := int64(0)  // The number of bits that belong to the values in dst.

	// refill makes sure that the buffer has at least 56 bits. After the end of the data, these are zeros.
	refill := func() {
		if position+8 <= len(src) {
			buffer |= binary.BigEndian.Uint64(src[position:]) >> count
			n := (63 - count) >> 3
			position += n
			count += n * 8
			return
		}
		for count <= 56 {
			if position < len(src) {
				buffer |= uint64(src[position]) << (56 - count)
			}
			position++
			count += 8
		}
	}

	for i := 0; i < len(dst); {
		if count < maxCodeLength {
			refill()
		}
		var n int
		var symbol uint32
		if entry := d.lookup[buffer>>(64-lookupBits)]; entry != 0 {
			n, symbol = int(entry&0xff), entry>>8
		} else {
			for n = lookupBits + 1; d.base[n] > buffer>>1; n++ {
			}
			id := d.offset[n] + buffer>>(64-n)
			if n > maxCodeLength || id >= uint64(d.symbols) {
				return ErrCorrupt
			}
			symbol = d.symbol[id]
		}
		buffer <<= n
		count -= n
		used += int64(n)
		if symbol != runSymbol {
			dst[i] = uint16(symbol)
			i++
			continue
		}
		if count < 8 {
			refill()
		}
		run := int(buffer >> 56)
		buffer <<= 8
		count -= 8
		used += 8
		if i == 0 || run == 0 || run > len(dst)-i {
			return ErrCorrupt
		}
		value := dst[i-1]
		for j := range dst[i : i+run] {
			dst[i+j] = value
		}
		i += run
	}
	// On some processors, the C library does not find all differences of the size.
	if used != size {
		return ErrCorrupt
	}
	return nil
}

// codeLength returns the number of bits of a number. It is a shorter name for the functions that select short numbers.
func codeLength(v uint32) uint { return uint(bits.Len32(v)) }
