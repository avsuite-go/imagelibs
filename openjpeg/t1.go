// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2007, Callum Lerwick
// Copyright (c) 2012, Carl Hetherington
// Copyright (c) 2017, IntoPIX SA
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/t1.c, t1.h, t1_generate_luts.c

package openjpeg

import "math"

// Code-block style bits (SPcod). They change the operation of the code-block coder.
const (
	styleBypass      = 0x01 // Write the low bit planes as raw bits.
	styleReset       = 0x02 // Reset the contexts after each pass.
	styleTermAll     = 0x04 // End the codeword segment after each pass.
	styleCausal      = 0x08 // Do not use the stripe below as context.
	stylePredictable = 0x10 // Predictable termination.
	styleSegSymbols  = 0x20 // Write a symbol at the end of each cleanup pass.
	styleHT          = 0x40 // High-throughput code blocks (HTJ2K).
	styleHTMixed     = 0x80 // HT and usual code blocks together.
)

// The coder processes a code block in stripes of 4 rows. One 32-bit flags word
// holds the state of one column of a stripe:
//
//	bits 0-17   significance (sigma) of the 4 samples and of all their neighbours,
//	            as 6 rows (one above, 4 of the column, one below) of 3 columns
//	bits 18-31  signs (chi) of the 4 samples and of the samples above and below,
//	            refinement state (mu) and "coded in this bit plane" (pi)
//
// For the sample in row n of the column, shift the word to the right by 3*n. Then
// the bits below apply. The sign bits have an irregular position in the first row.
const (
	sigmaNW    = 1 << 0
	sigmaN     = 1 << 1
	sigmaNE    = 1 << 2
	sigmaW     = 1 << 3
	sigmaThis  = 1 << 4
	sigmaE     = 1 << 5
	sigmaSW    = 1 << 6
	sigmaS     = 1 << 7
	sigmaSE    = 1 << 8
	sigmaBelow = 1 << 16 // Sample below the stripe.
	muThis     = 1 << 20
	piThis     = 1 << 21

	chiAboveBit = 18 // Sign of the sample above the stripe.
	chiBit      = 19 // Sign of the sample in row 0. Add 3 for each row.
	chiBelowBit = 31 // Sign of the sample below the stripe.

	sigmaNeighbours = sigmaNW | sigmaN | sigmaNE | sigmaW | sigmaE | sigmaSW | sigmaS | sigmaSE
	allRows         = 1 | 1<<3 | 1<<6 | 1<<9 // One bit for each row of the stripe.
	sigmaColumn     = sigmaThis * allRows    // Significance of the 4 samples.
	piColumn        = piThis * allRows
)

// Fractional bits that the encoder keeps for the estimate of the distortion.
const (
	nmseBits     = 7
	nmseFracBits = nmseBits - 1
	nmseMask     = 1<<nmseBits - 1
)

// t1Tables has the lookup tables of the code-block coder.
type t1Tables struct {
	zc [4][512]uint8 // Zero-coding context for a band and the sigma bits 0-8.
	sc [256]uint8    // Sign-coding context. Refer to signIndex.
	// spb is the bit to combine with the sign.
	spb [256]uint8
	// Decrease of the distortion for a sample that becomes significant, and for a
	// refinement. The tables with a 0 are for the last bit plane.
	sig, sig0, ref, ref0 [1 << nmseBits]int32
}

// luts is the set of tables that all coders use.
var luts = buildT1Tables()

// buildT1Tables calculates the lookup tables.
func buildT1Tables() *t1Tables {
	t := new(t1Tables)
	for band := range t.zc {
		for f := range t.zc[band] {
			t.zc[band][f] = zeroContext(uint32(f), band)
		}
	}
	for i := range t.sc {
		t.sc[i], t.spb[i] = signContext(uint32(i))
	}
	const one = 1 << nmseFracBits
	// quant rounds a difference of squares to the precision of the tables.
	quant := func(v float64) int32 {
		return max(0, int32(math.Floor(v*one+0.5)/one*8192))
	}
	for i := range t.sig {
		x := float64(i) / one
		t.sig[i] = quant(x*x - (x-1.5)*(x-1.5))
		t.sig0[i] = quant(x * x)
		u, v := x-1, x-0.5
		if i >= one {
			v = x - 1.5
		}
		t.ref[i] = quant(u*u - v*v)
		t.ref0[i] = quant(u * u)
	}
	return t
}

// bit tells if a flag is set, as a number.
//
// Parameters:
//   - f: the flags word.
//   - mask: the flag.
func bit(f, mask uint32) int {
	if f&mask != 0 {
		return 1
	}
	return 0
}

// zeroContext finds the zero-coding context (table D.1 of the standard).
//
// Parameters:
//   - f: the sigma bits of the neighbours.
//   - band: the band number: 0 LL, 1 HL, 2 LH, 3 HH.
func zeroContext(f uint32, band int) uint8 {
	h := bit(f, sigmaW) + bit(f, sigmaE)
	v := bit(f, sigmaN) + bit(f, sigmaS)
	d := bit(f, sigmaNW) + bit(f, sigmaNE) + bit(f, sigmaSE) + bit(f, sigmaSW)
	if band == 3 {
		switch hv := min(h+v, 2); {
		case d == 0:
			return ctxZC + uint8(hv)
		case d == 1:
			return ctxZC + 3 + uint8(hv)
		case d == 2:
			return ctxZC + 6 + uint8(min(hv, 1))
		}
		return ctxZC + 8
	}
	if band == 1 {
		h, v = v, h
	}
	switch {
	case h == 2:
		return ctxZC + 8
	case h == 1 && v > 0:
		return ctxZC + 7
	case h == 1:
		return ctxZC + 5 + uint8(min(d, 1))
	case v > 0:
		return ctxZC + 2 + uint8(v)
	}
	return ctxZC + uint8(min(d, 2))
}

// Bits of the index of the sign tables. Refer to signIndex.
const (
	signChiW   = 1 << 0
	signSigmaN = 1 << 1
	signChiE   = 1 << 2
	signSigmaW = 1 << 3
	signChiN   = 1 << 4
	signSigmaE = 1 << 5
	signChiS   = 1 << 6
	signSigmaS = 1 << 7
)

// signContext finds the sign-coding context and the bit to combine with the sign
// (tables D.2 and D.3 of the standard).
//
// Parameters:
//   - f: the index from signIndex.
func signContext(f uint32) (ctx, spb uint8) {
	// contribution gives the sign of the sum of two neighbours.
	contribution := func(sigmaA, chiA, sigmaB, chiB uint32) int {
		sum := bit(f, sigmaA)*(1-2*bit(f, chiA)) + bit(f, sigmaB)*(1-2*bit(f, chiB))
		return max(-1, min(1, sum))
	}
	hc := contribution(signSigmaE, signChiE, signSigmaW, signChiW)
	vc := contribution(signSigmaN, signChiN, signSigmaS, signChiS)
	if hc < 0 || hc == 0 && vc < 0 {
		hc, vc, spb = -hc, -vc, 1
	}
	if hc == 0 {
		return ctxSC + uint8(vc), spb
	}
	return ctxSC + 3 + uint8(vc), spb
}

// signIndex collects the significance and the signs of the 4 direct neighbours of a
// sample, as the index for the sign tables.
//
// Parameters:
//   - f: the flags word of the column.
//   - left, right: the flags words of the columns on the two sides.
//   - row: the row in the stripe multiplied by 3.
func signIndex(f, left, right, row uint32) uint32 {
	lu := f >> (row & 31) & (sigmaN | sigmaW | sigmaE | sigmaS)
	lu |= left >> ((chiBit + row) & 31) & signChiW
	lu |= right >> ((chiBit - 2 + row) & 31) & signChiE
	if row == 0 {
		lu |= f >> (chiAboveBit - 4) & signChiN
	} else {
		lu |= f >> ((chiBit - 7 + row) & 31) & signChiN
	}
	return lu | f>>((chiBit+3-6+row)&31)&signChiS
}

// blockState is the part that the encoder and the decoder of code blocks share: the
// size of the block and the flags words.
type blockState struct {
	w, h int
	// flags has one row of words for each stripe, plus one row above and one row
	// below. Each row has one more word on each side.
	flags  []uint32
	stride int // Number of words in one row of flags.
	causal bool
}

// setSize clears the state for a new code block.
//
// Parameters:
//   - w, h: size of the code block.
func (b *blockState) setSize(w, h int) {
	b.w, b.h, b.stride = w, h, w+2
	stripes := (h + 3) / 4
	n := (stripes + 2) * b.stride
	if cap(b.flags) < n {
		b.flags = make([]uint32, n)
	}
	b.flags = b.flags[:n]
	clear(b.flags)
	// Mark the samples out of the code block as coded. Then no pass uses them.
	fill := func(row int, v uint32) {
		words := b.flags[row*b.stride:][:b.stride]
		for i := range words {
			words[i] = v
		}
	}
	fill(0, piColumn)
	fill(stripes+1, piColumn)
	if h%4 != 0 {
		fill(stripes, piColumn&^(piThis*(allRows&(1<<(3*uint(h%4))-1))))
	}
}

// setSignificant records that a sample is significant, in the words of the sample and
// of all its neighbours.
//
// Parameters:
//   - p: index of the flags word of the column.
//   - row: the row in the stripe multiplied by 3.
//   - sign: 1 if the sample is negative.
func (b *blockState) setSignificant(p int, row, sign uint32) {
	three := b.flags[p-1 : p+2 : p+2]
	three[0] |= sigmaE << (row & 31)
	three[1] |= (sign<<chiBit | sigmaThis) << (row & 31)
	three[2] |= sigmaW << (row & 31)
	if row == 0 && !b.causal {
		above := b.flags[p-b.stride-1:][:3]
		above[0] |= sigmaBelow << 1
		above[1] |= sign<<chiBelowBit | sigmaBelow
		above[2] |= sigmaBelow >> 1
	}
	if row == 9 {
		below := b.flags[p+b.stride-1:][:3]
		below[0] |= sigmaNE
		below[1] |= sign<<chiAboveBit | sigmaN
		below[2] |= sigmaNW
	}
}

// refineContext finds the context for a magnitude refinement.
//
// Parameters:
//   - f: the flags word, shifted for the row.
func refineContext(f uint32) uint8 {
	switch {
	case f&muThis != 0:
		return ctxMag + 2
	case f&sigmaNeighbours != 0:
		return ctxMag + 1
	}
	return ctxMag
}
