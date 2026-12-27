// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/sfnt/sfwoff.c of FreeType 2.14.3.

package sfnt

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"encoding/binary"
	"io"
	"math/bits"
	"slices"

	"github.com/avsuite-go/imagelibs/freetype/internal/data"
	"github.com/avsuite-go/imagelibs/freetype/internal/font"
)

// woffTable is an entry of the table directory of a WOFF file.
type woffTable struct {
	tag, checksum         uint32
	offset, packed, plain int
	result                int // the position in the plain font
}

// unpackWOFF changes a WOFF file to a plain font.
func unpackWOFF(b data.Bytes) (data.Bytes, error) {
	const headerSize, entrySize = 44, 20
	flavor, count, total := b.U32(4), b.U16(12), int(b.U32(16))
	metaOffset, metaLength, metaPlain := int(b.U32(24)), int(b.U32(28)), int(b.U32(32))
	privateOffset, privateLength := int(b.U32(36)), int(b.U32(40))
	if flavor == tagWOFF || flavor == tagTTCF || int(b.U32(8)) != len(b) || count == 0 || count > 0xFFF ||
		headerSize+count*entrySize >= len(b) || 12+count*16 >= total || total&3 != 0 ||
		metaOffset == 0 && (metaLength != 0 || metaPlain != 0) || metaLength != 0 && metaPlain == 0 ||
		privateOffset == 0 && privateLength != 0 {
		return nil, font.ErrFont
	}

	tables := make([]woffTable, count)
	for i := range tables {
		e := headerSize + i*entrySize
		tables[i] = woffTable{tag: b.U32(e), checksum: b.U32(e + 16),
			offset: int(b.U32(e + 4)), packed: int(b.U32(e + 8)), plain: int(b.U32(e + 12))}
		if i > 0 && tables[i].tag <= tables[i-1].tag {
			return nil, font.ErrFont
		}
	}
	// The tables must fill the file without gaps.
	order := make([]*woffTable, count)
	for i := range tables {
		order[i] = &tables[i]
	}
	slices.SortStableFunc(order, func(a, b *woffTable) int { return cmp.Compare(a.offset, b.offset) })
	from, to := headerSize+count*entrySize, 12+count*16
	for _, t := range order {
		if t.offset != from || !b.Has(t.offset, t.packed) || t.plain > total || to > total-t.plain || t.packed > t.plain {
			return nil, font.ErrFont
		}
		t.result = to
		from += (t.packed + 3) &^ 3
		to += (t.plain + 3) &^ 3
	}
	for i, part := range [][2]int{{metaOffset, metaLength}, {privateOffset, privateLength}} {
		if part[0] == 0 {
			continue
		}
		if i == 1 {
			from = (from + 3) &^ 3
		}
		if part[0] != from || part[0]+part[1] > len(b) {
			return nil, font.ErrFont
		}
		from += part[1]
	}
	if to != total || from != len(b) {
		return nil, font.ErrFont
	}

	// The compressed data can have at most 1032 times this size. Thus a small file cannot use all memory.
	if total > 1032*len(b) {
		return nil, font.ErrFont
	}
	selector := bits.Len(uint(count)) - 1
	out := make([]byte, 0, total)
	out = binary.BigEndian.AppendUint32(out, flavor)
	for _, v := range []int{count, 16 << selector, selector, 16*count - 16<<selector} {
		out = binary.BigEndian.AppendUint16(out, uint16(v))
	}
	for _, t := range tables {
		for _, v := range []uint32{t.tag, t.checksum, uint32(t.result), uint32(t.plain)} {
			out = binary.BigEndian.AppendUint32(out, v)
		}
	}
	out = out[:total]
	for _, t := range tables {
		src, dst := b[t.offset:t.offset+t.packed], out[t.result:t.result+t.plain]
		if t.packed == t.plain {
			copy(dst, src)
			continue
		}
		r, err := zlib.NewReader(bytes.NewReader(src))
		if err != nil {
			return nil, font.ErrFont
		}
		if _, err := io.ReadFull(r, dst); err != nil {
			return nil, font.ErrFont
		}
	}
	return out, nil
}
