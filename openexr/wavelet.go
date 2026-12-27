// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/internal_piz.c

package openexr

// This file has the wavelet transform of the method [PIZ]. Each step replaces two values with their average and their difference.
// Then the next level does the same for the averages.

// wavelet has the two functions of a step.
//
//   - average calculates the average and the difference of two values.
//   - values calculates the two values from the average and the difference.
type wavelet interface {
	average(a, b uint16) (l, h uint16)
	values(l, h uint16) (a, b uint16)
}

// small is the wavelet for values below 1<<14. It gives the best result, because the average of two values is in the same range.
type small struct{}

func (small) average(a, b uint16) (l, h uint16) {
	x, y := int(int16(a)), int(int16(b))
	return uint16((x + y) >> 1), uint16(x - y)
}

func (small) values(l, h uint16) (a, b uint16) {
	d := int(int16(h))
	x := int(int16(l)) + d&1 + d>>1
	return uint16(x), uint16(x - d)
}

// full is the wavelet for all values. It calculates with a modulus of 1<<16.
type full struct{}

func (full) average(a, b uint16) (l, h uint16) {
	x, y := int(a^0x8000), int(b)
	m, d := (x+y)>>1, x-y
	if d < 0 {
		m += 0x8000
	}
	return uint16(m), uint16(d)
}

func (full) values(l, h uint16) (a, b uint16) {
	b = l - h>>1
	return (h + b) ^ 0x8000, b
}

// The indexes of the functions in the tables below.
const (
	wavelet14 = iota
	wavelet16
)

// These tables select the function for the largest value before the loops start.
var (
	waveletEncode = [2]func(v []uint16, nx, ox, ny, oy int){encodePlane[small], encodePlane[full]}
	waveletDecode = [2]func(v []uint16, nx, ox, ny, oy int){decodePlane[small], decodePlane[full]}
)

// encodePlane transforms a plane.
//
// Parameters:
//   - v: the values.
//   - nx, ny: the number of columns and rows.
//   - ox, oy: the distance between two columns and between two rows in v.
func encodePlane[W wavelet](v []uint16, nx, ox, ny, oy int) {
	var w W
	for p := 1; 2*p <= min(nx, ny); p *= 2 {
		ox1, oy1 := ox*p, oy*p
		y := 0
		for ; y+2*p <= ny; y += 2 * p {
			i := y * oy
			for x := 0; x+2*p <= nx; x += 2 * p {
				a, b := w.average(v[i], v[i+ox1])
				c, d := w.average(v[i+oy1], v[i+oy1+ox1])
				v[i], v[i+oy1] = w.average(a, c)
				v[i+ox1], v[i+oy1+ox1] = w.average(b, d)
				i += 2 * ox1
			}
			if nx&p != 0 { // The last column does not have a neighbor.
				v[i], v[i+oy1] = w.average(v[i], v[i+oy1])
			}
		}
		if ny&p != 0 { // The last row does not have a neighbor.
			i := y * oy
			for x := 0; x+2*p <= nx; x += 2 * p {
				v[i], v[i+ox1] = w.average(v[i], v[i+ox1])
				i += 2 * ox1
			}
		}
	}
}

// decodePlane is the opposite of [encodePlane]. The parameters are the same.
func decodePlane[W wavelet](v []uint16, nx, ox, ny, oy int) {
	var w W
	p := 1
	for 2*p <= min(nx, ny) {
		p *= 2
	}
	for p /= 2; p >= 1; p /= 2 {
		ox1, oy1 := ox*p, oy*p
		y := 0
		for ; y+2*p <= ny; y += 2 * p {
			i := y * oy
			for x := 0; x+2*p <= nx; x += 2 * p {
				a, c := w.values(v[i], v[i+oy1])
				b, d := w.values(v[i+ox1], v[i+oy1+ox1])
				v[i], v[i+ox1] = w.values(a, b)
				v[i+oy1], v[i+oy1+ox1] = w.values(c, d)
				i += 2 * ox1
			}
			if nx&p != 0 {
				v[i], v[i+oy1] = w.values(v[i], v[i+oy1])
			}
		}
		if ny&p != 0 {
			i := y * oy
			for x := 0; x+2*p <= nx; x += 2 * p {
				v[i], v[i+ox1] = w.values(v[i], v[i+ox1])
				i += 2 * ox1
			}
		}
	}
}
