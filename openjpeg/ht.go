// Copyright (c) 2021, Aous Naman
// Copyright (c) 2021, Kakadu Software Pty Ltd, Australia
// Copyright (c) 2021, The University of New South Wales, Australia
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/ht_dec.c

package openjpeg

import "math/bits"

// The HT block coder (Part 15 of the standard) has 3 passes. The cleanup pass codes
// quads of 2x2 samples from 3 streams: a run-length code (MEL), a variable-length code
// that goes backwards (VLC), and the bits of the samples (MagSgn). The other two
// passes add one bit plane.

// htState is the working memory of the HT decoder.
type htState struct {
	// The state of the row of samples above the current row of quads, for each border
	// between two quads: a significance bit (0x80) and the magnitude exponent.
	above, current []uint8
}

// htBits is a queue of bits. The next bit is the least significant bit.
type htBits struct {
	queue uint64
	count uint // Number of bits in the queue.
}

// skip removes bits.
//
// Parameters:
//   - n: the number of bits.
func (b *htBits) skip(n uint) {
	b.queue >>= n
	b.count -= n
}

// htForward reads a stream from its start to its end. After a byte with the value
// 0xFF, the next byte has only 7 bits.
type htForward struct {
	htBits
	data  []byte
	fill  uint64 // Byte to use after the end.
	stuff bool   // The last byte was 0xFF.
}

// peek gives the next 32 bits.
func (r *htForward) peek() uint32 {
	for r.count < 32 {
		b := r.fill
		if len(r.data) > 0 {
			b = uint64(r.data[0])
			r.data = r.data[1:]
		}
		r.queue |= b << r.count
		r.count += 8
		if r.stuff {
			r.count--
		}
		r.stuff = b == 0xff
	}
	return uint32(r.queue)
}

// htBackward reads a stream from its end to its start. A byte with 7 bits comes before
// a byte that is larger than 0x8F, if its 7 low bits are all 1.
type htBackward struct {
	htBits
	data  []byte
	stuff bool // The last byte was larger than 0x8F.
}

// peek gives the next 32 bits. After the end, the bits are 0.
func (r *htBackward) peek() uint32 {
	for r.count < 32 {
		var b uint64
		if n := len(r.data); n > 0 {
			b = uint64(r.data[n-1])
			r.data = r.data[:n-1]
		}
		r.queue |= b << r.count
		r.count += 8
		if r.stuff && b&0x7f == 0x7f {
			r.count--
		}
		r.stuff = b > 0x8f
	}
	return uint32(r.queue)
}

// htMEL decodes the adaptive run-length code. It tells which quads without a
// significant neighbour have significant samples.
type htMEL struct {
	data  []byte
	last  byte // The current byte.
	left  uint // Bits that remain in the current byte.
	state int
	run   int // Remaining events multiplied by 2. Refer to event.
}

// htRunExponents gives the base-2 logarithm of the run length for each state.
var htRunExponents = [13]uint8{0, 0, 0, 1, 1, 1, 2, 2, 2, 3, 3, 4, 5}

// bit reads one bit, most significant bit first. After the end, the bits are 1.
func (m *htMEL) bit() int {
	if m.left == 0 {
		m.left = 8
		if m.last == 0xff {
			m.left = 7
		}
		m.last = 0xff
		if len(m.data) > 0 {
			m.last = m.data[0]
			if len(m.data) == 1 {
				m.last |= 0xf // The VLC stream uses these bits.
			}
			m.data = m.data[1:]
		}
	}
	m.left--
	return int(m.last >> m.left & 1)
}

// nextRun reads a run. The result is the number of events that are 0, multiplied by 2,
// plus 1 if an event that is 1 comes after them.
func (m *htMEL) nextRun() int {
	exponent := htRunExponents[m.state]
	if m.bit() != 0 {
		m.state = min(m.state+1, len(htRunExponents)-1)
		return (1<<exponent - 1) << 1
	}
	m.state = max(m.state-1, 0)
	run := 0
	for range exponent {
		run = run<<1 | m.bit()
	}
	return run<<1 | 1
}

// event reads the next event.
func (m *htMEL) event() bool {
	m.run -= 2
	event := m.run == -1
	if m.run < 0 {
		m.run = m.nextRun()
	}
	return event
}

// htExponents reads the magnitude exponents of two quads.
//
// Parameters:
//   - r: the VLC stream.
//   - first, second: tells if the code of a quad is present. If not, the result is 1.
//   - event: the MEL event for the first row of quads, if the two codes are present.
//   - firstRow: the quads are in the first row.
func htExponents(r *htBackward, first, second, event, firstRow bool) (u [2]uint32) {
	v := r.peek()
	var used uint
	take := func(n uint) uint32 {
		x := v & (1<<n - 1)
		v >>= n
		used += n
		return x
	}
	// prefix reads the first part of a code: 1, 01, 001 or 000 in the order of the
	// stream. The results are the smallest value and the number of bits to add.
	prefix := func() (base uint32, suffix uint) {
		switch n := bits.TrailingZeros32(v | 8); n {
		case 0, 1:
			take(uint(n + 1))
			return uint32(n + 1), 0
		case 2:
			take(3)
			return 3, 1
		}
		take(3)
		return 5, 5
	}
	u = [2]uint32{1, 1}
	switch {
	case first && second:
		add := uint32(1)
		if event {
			add = 3
		}
		b0, s0 := prefix()
		if firstRow && !event && s0 > 0 {
			// The first exponent is large. Thus the second one has a short code.
			u[1] = take(1) + 2
			u[0] = b0 + take(s0) + 1
			break
		}
		b1, s1 := prefix()
		u[0] = b0 + take(s0) + add
		u[1] = b1 + take(s1) + add
	case first:
		b, s := prefix()
		u[0] = b + take(s) + 1
	case second:
		b, s := prefix()
		u[1] = b + take(s) + 1
	}
	r.skip(used)
	return u
}

// decodeHT decodes an HT code block into d.data. The compressed bytes are in d.bytes.
//
// Parameters:
//   - cblk: the code block.
//   - numBPS: number of bit planes of the band.
//   - c: the coding parameters of the component.
func (d *blockDecoder) decodeHT(cblk *decBlock, numBPS int, c *componentParams) error {
	if c.roiShift != 0 {
		return errorf("a region of interest with HT code blocks is not supported")
	}
	if numBPS == 0 {
		return nil
	}
	passes := 0
	var length [2]int
	for i := range min(cblk.numSegs, 2) {
		passes += cblk.segs[i].realNumPasses
	}
	for i := range min(passes, cblk.numSegs, 2) {
		length[i] = cblk.segs[i].length
	}
	zeros := numBPS + 1 - cblk.numBPS // Bit planes without data.
	switch {
	case passes > 1 && length[1] == 0:
		passes = 1
	case passes > 3:
		return errorf("HT code block has %d passes; the maximum is 3", passes)
	}
	switch {
	case numBPS > 30 || zeros > numBPS:
		return errorf("HT code block has %d empty bit planes of %d", zeros, numBPS)
	case zeros == numBPS:
		passes = 1
	}
	size := len(d.bytes) - 2 // The last 2 bytes are not data.
	if length[0] < 2 || length[0]+length[1] > size {
		return errorf("HT code block has incorrect lengths")
	}
	cleanup, refinement := d.bytes[:length[0]], d.bytes[length[0]:length[0]+length[1]]
	if err := d.htCleanupPass(cleanup, cblk.numBPS, zeros+1); err != nil {
		return err
	}
	if passes > 2 {
		d.htRefinementPass(refinement, cblk.numBPS)
	}
	if passes > 1 {
		d.htSignificancePass(refinement, cblk.numBPS)
	}
	// Change the sign and magnitude into a number.
	for i, v := range d.data {
		if v < 0 {
			d.data[i] = -(v & 0x7fffffff)
		}
	}
	return nil
}

// htCleanupPass decodes the samples of all bit planes but the last one.
//
// Parameters:
//   - data: the segment.
//   - plane: position of the least significant bit, plus one.
//   - maxExponent: the largest correct exponent.
func (d *blockDecoder) htCleanupPass(data []byte, plane, maxExponent int) error {
	n := len(data)
	// The length of the MEL and VLC streams is in the last 12 bits.
	suffix := int(data[n-1])<<4 | int(data[n-2]&0xf)
	if suffix < 2 || suffix > n || suffix > 4079 {
		return errorf("HT code block has an incorrect stream length")
	}
	mel := htMEL{data: data[n-suffix : n-1]}
	mel.run = mel.nextRun()
	vlc := htBackward{data: data[n-suffix : n-2]}
	magnitudes := htForward{data: data[:n-suffix], fill: 0xff}
	// Only 4 bits of the first byte belong to the VLC stream.
	first := uint64(data[n-2])
	vlc.queue, vlc.count, vlc.stuff = first>>4, 4, first|0xf > 0x8f
	if first>>4&7 == 7 {
		vlc.count = 3
	}

	quads := (d.w + 1) / 2
	if len(d.ht.above) < quads+3 {
		d.ht.above, d.ht.current = make([]uint8, quads+3), make([]uint8, quads+3)
	}
	above, current := d.ht.above[:quads+3], d.ht.current[:quads+3]
	clear(above)
	for y := 0; y < d.h; y += 2 {
		clear(current)
		context := uint32(0)
		for q := 0; q < quads; q += 2 {
			// Read the significance of the samples of two quads.
			var info [2]uint32
			for i := range min(2, quads-q) {
				table := &htFirstRow
				if y > 0 {
					table = &htOtherRows
					context |= uint32(above[q+i]>>7) | uint32(above[q+i+1]>>5&4)
				}
				if context != 0 || mel.event() {
					info[i] = uint32(table[context<<7|vlc.peek()&0x7f])
				}
				vlc.skip(uint(info[i] & 7))
				if y > 0 {
					context = info[i]>>5&2 | info[i]>>6&2
				} else {
					context = info[i]>>4&1 | info[i]>>5&7
				}
			}
			coded0, coded1 := info[0]&8 != 0, info[1]&8 != 0
			event := y == 0 && coded0 && coded1 && mel.event()
			exponents := htExponents(&vlc, coded0, coded1, event, y == 0)

			for i := range min(2, quads-q) {
				u := exponents[i]
				significant := info[i] >> 4 & 0xf
				if y > 0 && significant&(significant-1) != 0 {
					e := uint32(max(above[q+i]&0x7f, above[q+i+1]&0x7f))
					u += max(e, 2) - 2
				}
				if int(u) > maxExponent {
					return errorf("HT code block has an incorrect exponent")
				}
				x := 2 * (q + i)
				if x+1 >= d.w && significant&0xc != 0 || y+1 >= d.h && significant&0xa != 0 {
					return errorf("HT code block has samples out of its area")
				}
				for k := range 4 {
					if significant>>uint(k)&1 == 0 {
						continue
					}
					bitsOf := magnitudes.peek()
					m := uint(u - info[i]>>uint(12+k)&1)
					magnitudes.skip(m)
					v := bitsOf&(1<<m-1) | info[i]>>uint(8+k)&1<<m | 1
					d.data[(y+k&1)*d.w+x+k>>1] = int32(bitsOf<<31 | (v+2)<<uint(plane-1))
					if k&1 != 0 {
						// Keep the exponent for the next row of quads.
						s := &current[q+i+k>>1]
						*s = 0x80 | max(*s&0x7f, uint8(bits.Len32(v)))
					}
				}
			}
		}
		above, current = current, above
	}
	return nil
}

// htRefinementPass decodes one more bit of the samples that are significant after the
// cleanup pass.
//
// Parameters:
//   - data: the segment. The bits start at its end.
//   - plane: position of the least significant bit of the cleanup pass, plus one.
func (d *blockDecoder) htRefinementPass(data []byte, plane int) {
	r := htBackward{data: data, stuff: true}
	half := int32(1) << uint(plane-2)
	for y := 0; y < d.h; y += 4 {
		for x := range d.w {
			for i := y; i < min(y+4, d.h); i++ {
				v := &d.data[i*d.w+x]
				if *v == 0 {
					continue
				}
				if r.peek()&1 == 0 {
					*v ^= half << 1
				}
				*v |= half
				r.skip(1)
			}
		}
	}
}

// htSignificancePass decodes one more bit of the samples that are not significant, but
// have a significant neighbour.
//
// Parameters:
//   - data: the segment.
//   - plane: position of the least significant bit of the cleanup pass, plus one.
func (d *blockDecoder) htSignificancePass(data []byte, plane int) {
	r := htForward{data: data}
	value := int32(3) << uint(plane-2)
	// The signs come after the significance of each group of 4 columns.
	var found []*int32
	for y := 0; y < d.h; y += 4 {
		for x0 := 0; x0 < d.w; x0 += 4 {
			found = found[:0]
			for x := x0; x < min(x0+4, d.w); x++ {
				for i := y; i < min(y+4, d.h); i++ {
					v := &d.data[i*d.w+x]
					if *v != 0 || !d.hasNeighbour(x, i, y+4) {
						continue
					}
					if r.peek()&1 != 0 {
						*v = value
						found = append(found, v)
					}
					r.skip(1)
				}
			}
			for _, v := range found {
				*v |= int32(r.peek() << 31)
				r.skip(1)
			}
		}
	}
}

// hasNeighbour tells if a sample has a neighbour that is not 0.
//
// Parameters:
//   - x, y: position of the sample.
//   - end: the first row of the next stripe.
func (d *blockDecoder) hasNeighbour(x, y, end int) bool {
	last := min(y+2, d.h)
	if d.causal {
		last = min(last, end)
	}
	for i := max(y-1, 0); i < last; i++ {
		row := d.data[i*d.w:][:d.w]
		for _, v := range row[max(x-1, 0):min(x+2, d.w)] {
			if v != 0 {
				return true
			}
		}
	}
	return false
}
