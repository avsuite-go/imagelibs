// Ported to Go from libjpeg-turbo 3.2.2: src/jchuff.c, src/jclhuff.c
//
// Copyright (C) 1991-1997, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2009-2011, 2014-2016, 2018-2026, D. R. Commander.
// Copyright (C) 2015, Matthieu Darbois.
// Copyright (C) 2018, Matthias Räncker.
// Copyright (C) 2020, Arm Limited.
// Copyright (C) 2022, Felix Hanau.
// Copyright (C) 2022, 2026, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

import "math/bits"

const (
	numSymbols  = 256 // number of different symbols of a Huffman table
	unusedCount = 1000000001

	errCoefTooLarge = FormatError("DCT coefficient out of range")
)

// huffEncoder is a Huffman table in a format for fast encoding: code << 8 | code length for each symbol.
type huffEncoder [numSymbols]uint32

// init makes the codes.
//
// Parameters: t is the table.
func (h *huffEncoder) init(t *HuffmanTable) {
	*h = huffEncoder{}
	code, p := uint32(0), 0
	for l := 1; l <= 16; l++ {
		for range t.Bits[l] {
			h[t.Values[p]] = code<<8 | uint32(l)
			code++
			p++
		}
		code <<= 1
	}
}

// optimalTable makes the best Huffman table for the number of times that each symbol occurs. ITU-T T.81, section K.2,
// contains the algorithm. The sequence of the symbols with the same code length is important to get the same file as the
// C library.
//
// Parameters: counts are the numbers for each symbol.
func optimalTable(counts *[numSymbols]int) *HuffmanTable {
	// The additional symbol at the end gets the code with only 1 bits, which is not permitted for other symbols.
	var symbols [numSymbols + 1]int
	var freq [numSymbols + 1]int
	n := 0
	for s, count := range counts {
		if count != 0 {
			symbols[n], freq[n] = s, count
			n++
		}
	}
	symbols[n], freq[n] = numSymbols, 1
	n++

	var size, next [numSymbols + 1]int
	for i := range next {
		next[i] = -1
	}
	for {
		// Find the two smallest numbers. If numbers are equal, use the last one.
		first, second := -1, -1
		v1, v2 := unusedCount-1, unusedCount-1
		for i, f := range freq[:n] {
			if f > v2 {
				continue
			}
			if f <= v1 {
				second, v2 = first, v1
				first, v1 = i, f
			} else {
				second, v2 = i, f
			}
		}
		if second < 0 {
			break
		}
		// Join the two groups of symbols. The codes of all their symbols become one bit longer.
		freq[first] += freq[second]
		freq[second] = unusedCount
		last := first
		for i := first; i >= 0; i = next[i] {
			size[i]++
			last = i
		}
		next[last] = second
		for i := second; i >= 0; i = next[i] {
			size[i]++
		}
	}
	return limitedTable(symbols[:n], size[:n])
}

// limitedTable makes a table from the code lengths and limits these lengths to 16 bits.
//
// Parameters: symbols are the symbols with the additional symbol at the end; size holds their code lengths.
func limitedTable(symbols, size []int) *HuffmanTable {
	var count, pos [numSymbols + 1]int
	for _, l := range size {
		count[l]++
	}
	p := 0
	for l := 1; l <= numSymbols; l++ {
		pos[l] = p
		p += count[l]
	}
	for l := numSymbols; l > 16; l-- {
		for count[l] > 0 {
			// Move two symbols: one becomes shorter, and one shares the prefix of a shorter code.
			j := l - 2
			for count[j] == 0 {
				j--
			}
			count[l] -= 2
			count[l-1]++
			count[j+1] += 2
			count[j]--
		}
	}
	l := 16
	for count[l] == 0 {
		l--
	}
	count[l]-- // remove the additional symbol
	table := new(HuffmanTable)
	for l := 1; l <= 16; l++ {
		table.Bits[l] = uint8(count[l])
	}
	for i, s := range symbols[:len(symbols)-1] {
		l := size[i]
		table.Values[pos[l]] = uint8(s)
		pos[l]++
	}
	return table
}

// scanEncoder writes the compressed data of a scan.
type scanEncoder interface {
	// start prepares the encoder for the current scan.
	//
	// Parameters: gather selects a pass that only counts the symbols to make the best Huffman tables.
	start(gather bool)
	// encodeMCU encodes the blocks of one MCU.
	encodeMCU(blocks []*block) error
	// finish ends the pass. After a pass that counts symbols, it stores the new tables.
	finish()
}

// huffOutput is the part that all Huffman encoders have: the output, the tables and the restart intervals.
type huffOutput struct {
	w         *bitWriter
	tables    *encoderTables
	scan      *scan
	gather    bool
	counts    [2][numTables][numSymbols]int // number of times that each symbol occurs, for DC and AC tables
	used      [2][numTables]bool            // tables of the current scan
	codes     [2][numTables]huffEncoder
	lastDC    [maxCompsInScan]int
	restarts  int // number of restart markers in the scan
	untilNext int // number of MCUs until the next restart marker
}

// The two classes of Huffman tables.
const (
	classDC = iota
	classAC
)

// encoderTables holds the Huffman tables of the file. A table must be written before the next scan that uses it.
type encoderTables struct {
	huffman [2][numTables]*HuffmanTable
	sent    [2][numTables]bool
}

// startTables prepares the tables that the scan uses.
//
// Parameters: gather tells that the pass only counts symbols; dc and ac tell which classes of tables are necessary.
func (o *huffOutput) startTables(gather, dc, ac bool) {
	o.gather = gather
	o.used = [2][numTables]bool{}
	for _, c := range o.scan.comps {
		o.used[classDC][c.dcTable] = o.used[classDC][c.dcTable] || dc
		o.used[classAC][c.acTable] = o.used[classAC][c.acTable] || ac
	}
	for class := range o.used {
		for i, used := range o.used[class] {
			if used && gather {
				o.counts[class][i] = [numSymbols]int{}
			} else if used {
				o.codes[class][i].init(o.tables.huffman[class][i])
			}
		}
	}
	o.lastDC = [maxCompsInScan]int{}
	o.restarts, o.untilNext = 0, o.scan.restart
}

// finishTables makes the best tables after a pass that counts symbols. After other passes, it writes the last bits.
func (o *huffOutput) finishTables() {
	if !o.gather {
		o.w.align()
		return
	}
	for class := range o.used {
		for i, used := range o.used[class] {
			if used {
				o.tables.huffman[class][i] = optimalTable(&o.counts[class][i])
				o.tables.sent[class][i] = false
			}
		}
	}
}

// restartDue counts the MCUs. It returns true if a restart marker must come before the next MCU.
func (o *huffOutput) restartDue() bool {
	if o.scan.restart == 0 {
		return false
	}
	due := o.untilNext == 0
	if due {
		o.untilNext = o.scan.restart
	}
	o.untilNext--
	return due
}

// writeRestart writes a restart marker and starts a new prediction of the DC coefficients.
func (o *huffOutput) writeRestart() {
	if !o.gather {
		o.w.align()
		o.w.marker(markerRST0 + o.restarts&7)
	}
	o.restarts++
	o.lastDC = [maxCompsInScan]int{}
}

// symbol writes or counts a symbol with its extra bits.
//
// Parameters: class and table select the Huffman table; s is the symbol; extra holds the extra bits, and only the low
// bits are used; size is the number of the extra bits.
func (o *huffOutput) symbol(class, table, s, extra int, size uint) {
	if o.gather {
		o.counts[class][table&3][s&0xFF]++
		return
	}
	code := uint64(o.codes[class][table&3][s&0xFF])
	o.w.put(code>>8<<size|uint64(extra)&(1<<size-1), uint(code&0xFF)+size)
}

// magnitude returns the number of bits of a value and the extra bits that stand for it.
//
// Parameters: v is the value.
func magnitude(v int) (size, extra int) {
	sign := v >> 63 // -1 for a negative value
	return bits.Len(uint((v ^ sign) - sign)), v + sign
}

// nonZero returns a number in which bit k is 1 if the AC coefficient k in zigzag order is not zero. Most coefficients
// are zero, thus a loop over the bits is faster than a loop with a comparison for each coefficient.
func (b *block) nonZero() uint64 {
	mask := uint64(0)
	for k := blockSize - 1; k > 0; k-- {
		v := uint32(int32(b[zigzag[k]&63]))
		mask = mask<<1 | uint64((v|-v)>>31)
	}
	return mask << 1
}

// huffmanEncoder encodes sequential scans.
type huffmanEncoder struct {
	huffOutput
}

// start implements scanEncoder.
func (e *huffmanEncoder) start(gather bool) { e.startTables(gather, true, true) }

// finish implements scanEncoder.
func (e *huffmanEncoder) finish() { e.finishTables() }

// encodeMCU implements scanEncoder.
func (e *huffmanEncoder) encodeMCU(blocks []*block) error {
	if e.restartDue() {
		e.writeRestart()
	}
	for i, b := range blocks {
		ci := e.scan.owner[i]
		c := e.scan.comps[ci]
		if err := e.encodeBlock(b, ci, c.dcTable, c.acTable); err != nil {
			return err
		}
	}
	return nil
}

// encodeBlock encodes one block.
//
// Parameters: b holds the coefficients; ci is the position of the component in the scan; dc and ac are the numbers of
// the tables.
func (e *huffmanEncoder) encodeBlock(b *block, ci, dc, ac int) error {
	limit := e.scan.precision + 2
	size, extra := magnitude(int(b[0]) - e.lastDC[ci])
	e.lastDC[ci] = int(b[0])
	if size > limit+1 {
		return errCoefTooLarge
	}
	e.symbol(classDC, dc, size, extra, uint(size))
	last := 0 // position of the last coefficient that is not zero
	for rest := b.nonZero(); rest != 0; rest &= rest - 1 {
		k := bits.TrailingZeros64(rest)
		run := k - last - 1
		last = k
		for ; run > 15; run -= 16 {
			e.symbol(classAC, ac, 0xF0, 0, 0)
		}
		size, extra := magnitude(int(b[zigzag[k]&63]))
		if size > limit {
			return errCoefTooLarge
		}
		e.symbol(classAC, ac, run<<4|size, extra, uint(size))
	}
	if last < blockSize-1 {
		e.symbol(classAC, ac, 0, 0, 0) // end of the block
	}
	return nil
}
