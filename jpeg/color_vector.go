// Ported to Go from libjpeg-turbo 3.2.2: src/jdcolor.c, src/jccolor.c
//
// Copyright (C) 1991-1997, Thomas G. Lane.
// Modified 2011 by Guido Vollbeding.
// Copyright 2009 Pierre Ossman <ossman@cendio.se> for Cendio AB
// Copyright (C) 2009, 2011-2012, 2014-2015, 2022, 2024-2025, D. R. Commander.
// Copyright (C) 2013, Linaro Limited.
// Copyright (C) 1991-1996, Thomas G. Lane.
// Copyright (C) 2009-2012, 2015, 2022, 2024-2025, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

//go:build goexperiment.simd && (amd64 || arm64)

package jpeg

import (
	"encoding/binary"
	"simd/archsimd"
)

// yccRowToRGB converts the first pixels of a row from YCbCr to RGB with vector code and returns their number. It
// converts only 8-bit samples.
//
// Parameters: dst gets the pixels; y, cb and cr are the components, which have the same length.
func yccRowToRGB[S sample](dst, y, cb, cr []S) int {
	out, ok := any(dst).([]uint8)
	if !ok || !vectorSupport() {
		return 0
	}
	return yccBytesToRGB(out, any(y).([]uint8), any(cb).([]uint8), any(cr).([]uint8))
}

// yccBytesToRGB does the work of yccRowToRGB.
//
// Parameters: see yccRowToRGB.
func yccBytesToRGB(dst, y, cb, cr []uint8) int {
	k := archsimd.BroadcastInt32x4
	half, center, limit := k(colorHalf), k(128), k(255)
	var zero archsimd.Int32x4
	x := 0
	// Each step reads 16 samples and uses eight. It writes two bytes after its last pixel, which the next step replaces.
	for ; x+16 <= len(y); x += 8 {
		ys, bs, rs := loadEight(y[x:]), loadEight(cb[x:]), loadEight(cr[x:])
		out := dst[x*3:][:24+2]
		for i := range 2 {
			l, b, r := ys[i], bs[i].Sub(center), rs[i].Sub(center)
			red := l.Add(r.Mul(k(crToR)).Add(half).ShiftAllRight(colorBits)).Max(zero).Min(limit)
			green := l.Add(half.Sub(b.Mul(k(cbToG))).Sub(r.Mul(k(crToG))).ShiftAllRight(colorBits)).Max(zero).Min(limit)
			blue := l.Add(b.Mul(k(cbToB)).Add(half).ShiftAllRight(colorBits)).Max(zero).Min(limit)
			pixels := red.Or(green.ShiftAllLeft(8)).Or(blue.ShiftAllLeft(16)).ToBits().ReshapeToUint64s()
			putTwoPixels(out[i*12:], pixels.GetElem(0))
			putTwoPixels(out[i*12+6:], pixels.GetElem(1))
		}
	}
	return x
}

// putTwoPixels stores two pixels of three bytes. It also writes the two bytes after them.
//
// Parameters: dst gets the bytes; v holds one pixel in the low bytes of each half.
func putTwoPixels(dst []uint8, v uint64) {
	binary.LittleEndian.PutUint64(dst, v&0xFFFFFF|v>>32<<24)
}

// twoPixels loads two pixels of three bytes into the low bytes of each half. It reads eight bytes.
//
// Parameters: src starts with the first pixel.
func twoPixels(src []uint8) uint64 {
	v := binary.LittleEndian.Uint64(src)
	return v&0xFFFFFF | v>>24<<32
}

// loadEight loads eight samples as numbers with 32 bits. It reads 16 bytes.
//
// Parameters: src starts with the first sample.
func loadEight(src []uint8) [2]archsimd.Int32x4 {
	wide := archsimd.LoadUint8x16(src[:16]).ExtendLo8ToUint16()
	var zero archsimd.Uint16x8
	return [2]archsimd.Int32x4{
		wide.InterleaveLo(zero).ReshapeToUint32s().BitsToInt32(), wide.InterleaveHi(zero).ReshapeToUint32s().BitsToInt32(),
	}
}

// rgbRowToYCC converts the first pixels of a row from RGB to YCbCr with vector code and returns their number. It
// converts only 8-bit samples.
//
// Parameters: y, cb and cr get the components; src holds the pixels.
func rgbRowToYCC[S sample](y, cb, cr, src []S) int {
	in, ok := any(src).([]uint8)
	if !ok || !vectorSupport() {
		return 0
	}
	return rgbBytesToYCC(any(y).([]uint8), any(cb).([]uint8), any(cr).([]uint8), in)
}

// rgbBytesToYCC does the work of rgbRowToYCC.
//
// Parameters: see rgbRowToYCC.
func rgbBytesToYCC(y, cb, cr, src []uint8) int {
	k := archsimd.BroadcastInt32x4
	mask, half, offset := k(255), k(colorHalf), k(128<<colorBits+colorHalf-1)
	x := 0
	// Each step reads two bytes after its last pixel.
	for ; x+5 <= len(y); x += 4 {
		in := src[x*3:][:14]
		pairs := archsimd.BroadcastUint64x2(twoPixels(in)).SetElem(1, twoPixels(in[6:]))
		pixels := pairs.ReshapeToUint32s().BitsToInt32()
		r, g, b := pixels.And(mask), pixels.ShiftAllRight(8).And(mask), pixels.ShiftAllRight(16).And(mask)
		luma := r.Mul(k(rToY)).Add(g.Mul(k(gToY))).Add(b.Mul(k(bToY))).Add(half)
		blue := b.ShiftAllLeft(15).Sub(r.Mul(k(rToCb))).Sub(g.Mul(k(gToCb))).Add(offset)
		red := r.ShiftAllLeft(15).Sub(g.Mul(k(gToCr))).Sub(b.Mul(k(bToCr))).Add(offset)
		storeFour(y[x:], luma)
		storeFour(cb[x:], blue)
		storeFour(cr[x:], red)
	}
	return x
}

// storeFour removes the fraction bits of four samples and stores them.
//
// Parameters: dst gets the samples; v holds the samples.
func storeFour(dst []uint8, v archsimd.Int32x4) {
	pairs := v.ShiftAllRight(colorBits).ToBits().ReshapeToUint64s()
	a, b := pairs.GetElem(0), pairs.GetElem(1)
	binary.LittleEndian.PutUint32(dst, uint32(uint16(a|a>>24))|uint32(b|b>>24)<<16)
}
