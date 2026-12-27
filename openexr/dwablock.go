// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) DreamWorks Animation LLC and Contributors of the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/internal_dwa_encoder.h, src/lib/OpenEXRCore/internal_dwa_decoder.h, src/lib/OpenEXRCore/internal_dwa_table_init.c

package openexr

import (
	"encoding/binary"
	"math"
	"sync"
)

// acRun is the mark of a run of zeros. The low 8 bits are the length. The length 0 fills the block.
const acRun = 0xff00

// dwaTables has the functions that change the samples to steps that are equal for the eye, and back.
var dwaTables = sync.OnceValue(func() *struct{ toGamma, toLinear [1 << 16]Half } {
	const gamma float32 = 2.2
	t := new(struct{ toGamma, toLinear [1 << 16]Half })
	for i := range 1 << 16 {
		h := Half(i)
		if i == 0 || !h.isFinite() {
			continue
		}
		f := h.Float32()
		sign := float32(1)
		if f < 0 {
			sign, f = -1, -f
		}
		if f <= 1 {
			t.toLinear[i] = HalfOf(sign * float32(math.Pow(float64(f), float64(gamma))))
			t.toGamma[i] = HalfOf(sign * float32(math.Pow(float64(f), float64(1/gamma))))
		} else {
			t.toLinear[i] = HalfOf(sign * float32(math.Pow(float64(float32(9.02501329156)), float64(f-1))))
			t.toGamma[i] = HalfOf(sign * float32(float32(float32(math.Log(float64(f)))/gamma)+1))
		}
	}
	return t
})

// The steps of the coefficients, from the format JPEG. Large numbers permit large errors.
var (
	lumaSteps = [64]uint8{
		16, 11, 10, 16, 24, 40, 51, 61, 12, 12, 14, 19, 26, 58, 60, 55,
		14, 13, 16, 24, 40, 57, 69, 56, 14, 17, 22, 29, 51, 87, 80, 62,
		18, 22, 37, 56, 68, 109, 103, 77, 24, 35, 55, 64, 81, 104, 113, 92,
		49, 64, 78, 87, 103, 121, 120, 101, 72, 92, 95, 98, 112, 100, 103, 99,
	}
	chromaSteps = [64]uint8{
		17, 18, 24, 47, 99, 99, 99, 99, 18, 21, 26, 66, 99, 99, 99, 99,
		24, 26, 56, 99, 99, 99, 99, 99, 47, 66, 99, 99, 99, 99, 99, 99,
		99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99,
		99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99,
	}
)

// tolerances has the largest permitted error of each coefficient.
type tolerances struct {
	float [64]float32
	half  [64]Half
}

// newTolerances multiplies the steps.
//
// Parameters:
//   - level: the error of the smallest step.
//   - steps: the steps.
//   - smallest: the smallest step.
func newTolerances(level float32, steps *[64]uint8, smallest float32) *tolerances {
	t := new(tolerances)
	for i, s := range steps {
		t.float[i] = float32(level*float32(s)) / smallest
		t.half[i] = HalfOf(t.float[i])
	}
	return t
}

// dwaEncoder calculates the coefficients of the blocks and adds them to the codec.
type dwaEncoder struct {
	*dwaCodec
	src          []byte
	luma, chroma *tolerances
}

// newDWAEncoder prepares the encoder for a chunk with the samples src.
func newDWAEncoder(c *dwaCodec, src []byte) *dwaEncoder {
	level := c.level / 100000
	return &dwaEncoder{c, src, newTolerances(level, &lumaSteps, 10), newTolerances(level, &chromaSteps, 17)}
}

// mirror returns the position of each sample in blocks of 8. The positions after the end go back from the last sample.
func mirror(size int) []int {
	positions := make([]int, (size+7)/8*8)
	for i := range positions {
		positions[i] = i
		if i >= size {
			positions[i] = 2*size - 1 - i
			if positions[i] < 0 {
				positions[i] = size - 1
			}
		}
	}
	return positions
}

// encode adds the coefficients of one or three channels.
//
// Parameters:
//   - channels: one channel, or red, green and blue.
//   - table: changes the samples before the transform. It can be nil.
func (e *dwaEncoder) encode(channels []*dwaChannel, table *[1 << 16]Half) error {
	columns, rows := mirror(channels[0].width), mirror(channels[0].height)
	count := len(columns) / 8 * (len(rows) / 8)
	first := len(e.dc)
	e.dc = append(e.dc, make([]uint16, count*len(channels))...)
	var blocks [3]block
	var coefficients [64]Half
	n := 0
	for y := 0; y < len(rows); y += 8 {
		for x := 0; x < len(columns); x += 8 {
			for i, ch := range channels {
				e.load(&blocks[i], ch, table, (*[8]int)(rows[y:]), (*[8]int)(columns[x:]))
			}
			if len(channels) == 3 {
				toLuma(&blocks[0], &blocks[1], &blocks[2])
			}
			limits := e.luma
			for i := range channels {
				b := &blocks[i]
				b.forward()
				for j, v := range b {
					coefficients[zigzag[j]] = quantize(HalfOf(v), limits.half[j], limits.float[j])
				}
				e.dc[first+i*count+n] = uint16(coefficients[0])
				e.appendAC(&coefficients)
				limits = e.chroma
			}
			n++
		}
	}
	return nil
}

// load reads the samples of a block.
//
// Parameters:
//   - rows, columns: the positions of the samples in the channel.
func (e *dwaEncoder) load(b *block, ch *dwaChannel, table *[1 << 16]Half, rows, columns *[8]int) {
	for y, row := range rows {
		samples := e.src[ch.rows[row]:][:ch.stride]
		for x, column := range columns {
			var h Half
			if ch.Type == Float {
				f := math.Float32frombits(binary.LittleEndian.Uint32(samples[4*column:]))
				if f > maxHalf {
					f = maxHalf
				} else if f < -maxHalf {
					f = -maxHalf
				}
				h = HalfOf(f)
			} else {
				h = getHalf(samples[2*column:])
			}
			if table != nil {
				h = table[h]
			}
			b[8*y+x] = h.Float32()
		}
	}
}

// appendAC adds the coefficients after the first, with runs of zeros.
func (e *dwaEncoder) appendAC(coefficients *[64]Half) {
	for i := 1; i < 64; {
		if coefficients[i] != 0 {
			e.ac = append(e.ac, uint16(coefficients[i]))
			i++
			continue
		}
		start := i
		for i++; i < 64 && coefficients[i] == 0; i++ {
		}
		switch {
		case i-start == 1:
			e.ac = append(e.ac, 0)
		case i == 64:
			e.ac = append(e.ac, acRun)
		default:
			e.ac = append(e.ac, uint16(acRun|(i-start)))
		}
	}
}

// dwaDecoder calculates the samples from the coefficients.
type dwaDecoder struct {
	dst    []byte
	ac, dc []uint16 // The coefficients that stay.
}

// decode calculates the samples of one or three channels. The parameters are those of [dwaEncoder.encode].
func (d *dwaDecoder) decode(channels []*dwaChannel, table *[1 << 16]Half) error {
	width, height := channels[0].width, channels[0].height
	count := (width + 7) / 8 * ((height + 7) / 8)
	if len(d.dc) < count*len(channels) {
		return ErrCorrupt
	}
	var blocks [3]block
	n := 0
	for y := 0; y < height; y += 8 {
		for x := 0; x < width; x += 8 {
			constant := true
			for i := range channels {
				last, err := d.readBlock(&blocks[i], Half(d.dc[i*count+n]))
				if err != nil {
					return err
				}
				blocks[i].inverse(last)
				constant = constant && last == 0
			}
			n++
			if len(channels) == 3 {
				fromLuma(&blocks[0], &blocks[1], &blocks[2])
			}
			for i, ch := range channels {
				rows := ch.rows[y:min(y+8, height)]
				d.store(&blocks[i], rows, x, min(8, width-x), table, constant)
			}
		}
	}
	d.dc = d.dc[count*len(channels):]
	for _, ch := range channels {
		if ch.Type != Float {
			continue
		}
		// Change the samples to 32 bits. Start at the end, because the result is longer.
		for _, start := range ch.rows {
			row := d.dst[start:][:ch.stride]
			for x := width - 1; x >= 0; x-- {
				binary.LittleEndian.PutUint32(row[4*x:], math.Float32bits(getHalf(row[2*x:]).Float32()))
			}
		}
	}
	return nil
}

// readBlock reads the coefficients of a block. It returns the position of the last coefficient that is not zero.
//
// Parameters:
//   - dc: the first coefficient.
func (d *dwaDecoder) readBlock(b *block, dc Half) (last int, err error) {
	var coefficients [64]Half
	coefficients[0] = dc
	for i := 1; i < 64; {
		if len(d.ac) == 0 {
			return 0, ErrCorrupt
		}
		v := d.ac[0]
		d.ac = d.ac[1:]
		if v&acRun != acRun {
			last = i
			coefficients[i] = Half(v)
			i++
		} else if v == acRun {
			break
		} else {
			i += int(v & 0xff)
		}
	}
	if last == 0 {
		b[0] = dc.Float32()
		return 0, nil
	}
	for i := range b {
		b[i] = coefficients[zigzag[i]].Float32()
	}
	return last, nil
}

// store writes the samples of a block as numbers of the type [Half].
//
// Parameters:
//   - rows: the position of each row in the interleaved samples.
//   - x, width: the first column and the number of columns.
//   - table: changes the samples. It can be nil.
//   - constant: all samples of the block are equal.
func (d *dwaDecoder) store(b *block, rows []int, x, width int, table *[1 << 16]Half, constant bool) {
	convert := func(f float32) Half {
		h := HalfOf(f)
		if table != nil {
			h = table[h]
		}
		return h
	}
	first := Half(0)
	if constant {
		first = convert(b[0])
	}
	for y, start := range rows {
		row := d.dst[start+2*x:][:2*width]
		for i := range width {
			h := first
			if !constant {
				h = convert(b[8*y+i])
			}
			putHalf(row[2*i:], h)
		}
	}
}
