// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/sfnt/ttkern.c of FreeType 2.14.3.

package sfnt

import (
	"sort"

	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/fixed"
)

// kernPairSize is the number of bytes for a pair of glyphs.
const kernPairSize = 6

// kernTable is one part of the table "kern". It has corrections for pairs of glyphs.
type kernTable struct {
	pairs    data.Bytes
	count    int
	sorted   bool
	override bool // the value replaces the values of the tables before
}

// readKerning reads the usable parts of the table "kern".
func readKerning(b data.Bytes) []kernTable {
	if len(b) < 4 {
		return nil
	}
	var tables []kernTable
	p := 4
	for range min(b.U16(2), 32) {
		if !b.Has(p, 6) {
			break
		}
		length, coverage := b.U16(p+2), b.U16(p+4)
		if length <= 6+8 {
			break
		}
		next := min(p+length, len(b))
		// Use only horizontal corrections with format 0.
		if coverage>>8 == 0 && coverage&3 == 1 && p+6+8 <= next {
			pairs := b[p+14 : next]
			t := kernTable{pairs: pairs, override: coverage&8 != 0, sorted: true}
			t.count = min(b.U16(p+6), len(pairs)/kernPairSize)
			for i := 1; i < t.count; i++ {
				if pairs.U32(kernPairSize*i) < pairs.U32(kernPairSize*(i-1)) {
					t.sorted = false
					break
				}
			}
			tables = append(tables, t)
		}
		p = next
	}
	return tables
}

// find returns the correction for a pair of glyphs.
func (t *kernTable) find(key uint32) (value int, found bool) {
	at := func(i int) uint32 { return t.pairs.U32(kernPairSize * i) }
	i := 0
	if t.sorted {
		i = sort.Search(t.count, func(i int) bool { return at(i) >= key })
	} else {
		for i < t.count && at(i) != key {
			i++
		}
	}
	if i == t.count || at(i) != key {
		return 0, false
	}
	return t.pairs.I16(kernPairSize*i + 4), true
}

// Kerning returns the correction of the distance between two glyphs in font units.
func (f *Font) Kerning(left, right int) fixed.Vector {
	key := uint32(left)<<16 | uint32(right)
	result := 0
	for i := range f.kern {
		if value, found := f.kern[i].find(key); found {
			if f.kern[i].override {
				result = 0
			}
			result += value
		}
	}
	return fixed.Vector{X: int64(result)}
}
