// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2010-2011, Kaori Hagihara
// Copyright (c) 2008, 2011-2012, Centre National d'Etudes Spatiales (CNES), FR
// Copyright (c) 2012, CS Systemes d'Information, France
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/jp2.c

package openjpeg

import (
	"bytes"
	"math"
)

// The types of the boxes in a JP2 file.
const (
	boxSignature = 0x6a502020 // "jP  "
	boxFileType  = 0x66747970 // "ftyp"
	boxHeader    = 0x6a703268 // "jp2h"
	boxStream    = 0x6a703263 // "jp2c"
	boxImage     = 0x69686472 // "ihdr"
	boxColor     = 0x636f6c72 // "colr"
	boxBitDepth  = 0x62706363 // "bpcc"
	boxPalette   = 0x70636c72 // "pclr"
	boxMapping   = 0x636d6170 // "cmap"
	boxChannels  = 0x63646566 // "cdef"

	signature = 0x0d0a870a // The content of the signature box.
	brandJP2  = 0x6a703220 // "jp2 "
)

// enumeratedColors gives the numbers that JP2 files use for the color spaces.
var enumeratedColors = map[ColorSpace]int{
	ColorSRGB: 16, ColorGray: 17, ColorSYCC: 18, ColorEYCC: 24, ColorCMYK: 12,
}

// fileHeader is the data of the JP2 header box.
type fileHeader struct {
	width, height int
	numComps      int
	color         ColorSpace
	profile       []byte // The ICC profile.
	palette       *palette
	channels      []channelDefinition

	hasImage, hasColor, hasHeader bool
}

// channelDefinition is one entry of the channel definition box.
type channelDefinition struct {
	component int
	kind      ChannelKind
	color     int // The color that the component is for, from 1, or 0 or 65535.
}

// isFile tells if the data is a JP2 file.
//
// Parameters:
//   - data: the start of the file.
func isFile(data []byte) bool {
	return len(data) >= 12 && bytes.Equal(data[:12], []byte("\x00\x00\x00\x0cjP  \r\n\x87\n"))
}

// readBox reads one box.
//
// Parameters:
//   - r: the input.
//
// If the box goes past the end of the data, the content is all remaining data, and
// complete is false.
func readBox(r *byteReader) (kind int, content byteReader, complete bool, err error) {
	size := r.uint(4)
	kind = r.uint(4)
	header := 8
	if size == 1 {
		size = r.uint(8)
		header = 16
	}
	if r.short {
		return 0, content, false, errorf("a box of the JP2 file is not complete")
	}
	if size == 0 {
		size = header + len(r.data) // The box goes until the end of the file.
	}
	if size < header {
		return 0, content, false, errorf("a box of the JP2 file has the size %d", size)
	}
	complete = size-header <= len(r.data)
	content.data = r.bytes(min(size-header, len(r.data)))
	return kind, content, complete, nil
}

// parse reads the boxes until the code stream.
//
// Parameters:
//   - data: the file.
//
// The result is the code stream.
func (f *fileHeader) parse(data []byte) ([]byte, error) {
	r := byteReader{data: data}
	hasType := false
	for {
		kind, box, complete, err := readBox(&r)
		if err != nil {
			return nil, err
		}
		if kind == boxStream {
			if !f.hasHeader {
				return nil, errorf("the JP2 file has no header before the code stream")
			}
			return box.data, nil
		}
		if !complete {
			return nil, errorf("a box of the JP2 file is not complete")
		}
		switch kind {
		case boxFileType:
			hasType = true
		case boxHeader:
			if !hasType {
				return nil, errorf("the JP2 file has no file type box before the header")
			}
			if err := f.readHeader(&box); err != nil {
				return nil, err
			}
		default:
			// Some files have the boxes of the header in the incorrect position.
			if f.hasHeader {
				if err := f.readHeaderBox(kind, &box); err != nil {
					return nil, err
				}
			}
		}
	}
}

// readHeader reads the header box, which contains other boxes.
//
// Parameters:
//   - r: the content of the box.
func (f *fileHeader) readHeader(r *byteReader) error {
	for len(r.data) > 0 {
		kind, box, complete, err := readBox(r)
		if err != nil {
			return err
		}
		if !complete {
			return errorf("a box in the JP2 header is not complete")
		}
		if err := f.readHeaderBox(kind, &box); err != nil {
			return err
		}
	}
	if !f.hasImage {
		return errorf("the JP2 header has no image header box")
	}
	f.hasHeader = true
	return nil
}

// readHeaderBox reads one box of the header.
//
// Parameters:
//   - kind: the type of the box. The function ignores a type that it does not know.
//   - r: the content of the box.
func (f *fileHeader) readHeaderBox(kind int, r *byteReader) error {
	var err error
	switch kind {
	case boxImage:
		err = f.readImage(r)
	case boxColor:
		f.readColor(r)
	case boxPalette:
		err = f.readPalette(r)
	case boxMapping:
		err = f.readMapping(r)
	case boxChannels:
		err = f.readChannels(r)
	}
	if err == nil && r.short {
		err = errorf("the box %q of the JP2 header is too short", string([]byte{byte(kind >> 24), byte(kind >> 16), byte(kind >> 8), byte(kind)}))
	}
	return err
}

// readImage reads the image header box.
//
// Parameters:
//   - r: the content of the box.
func (f *fileHeader) readImage(r *byteReader) error {
	if f.hasImage {
		return nil
	}
	if len(r.data) != 14 {
		return errorf("the image header box has %d bytes instead of 14", len(r.data))
	}
	f.height, f.width, f.numComps = r.uint(4), r.uint(4), r.uint(2)
	if f.height < 1 || f.width < 1 || f.numComps < 1 {
		return errorf("the image header box has a size of zero")
	}
	f.hasImage = true
	return nil
}

// readColor reads a color specification box. The decoder uses the first one that has a
// known method.
//
// Parameters:
//   - r: the content of the box.
func (f *fileHeader) readColor(r *byteReader) {
	method := r.uint(1)
	r.bytes(2) // Precedence and approximation.
	if f.hasColor {
		return
	}
	switch method {
	case 1:
		number := r.uint(4)
		f.color = ColorUnknown
		for space, n := range enumeratedColors {
			if n == number {
				f.color = space
			}
		}
		f.hasColor = true
	case 2:
		f.color, f.profile = ColorUnknown, bytes.Clone(r.data)
		f.hasColor = true
	}
}

// readChannels reads the channel definition box.
//
// Parameters:
//   - r: the content of the box.
func (f *fileHeader) readChannels(r *byteReader) error {
	if f.channels != nil {
		return errorf("the JP2 header has more than one channel definition box")
	}
	n := r.uint(2)
	if n == 0 || len(r.data) < 6*n {
		return errorf("the channel definition box is not correct")
	}
	for range n {
		f.channels = append(f.channels, channelDefinition{r.uint(2), ChannelKind(r.uint(2)), r.uint(2)})
	}
	return nil
}

// check tests the palette and the channel definitions.
//
// Parameters:
//   - n: number of components of the code stream.
func (f *fileHeader) check(n int) error {
	if f.palette != nil && f.palette.mapping != nil {
		if err := f.palette.check(n); err != nil {
			return err
		}
		n = len(f.palette.mapping)
	}
	if f.channels == nil {
		return nil
	}
	defined := make([]bool, n)
	for _, c := range f.channels {
		if c.component >= n || c.color != math.MaxUint16 && c.color > n {
			return errorf("the channel definition box uses component %d for color %d, but there are only %d components",
				c.component, c.color, n)
		}
		defined[c.component] = true
	}
	for i := range defined {
		if !defined[i] {
			return errorf("the channel definition box does not have component %d", i)
		}
	}
	return nil
}

// applyChannels sets the kinds of the components, and puts them in the order of the
// colors.
//
// Parameters:
//   - img: the picture.
func (f *fileHeader) applyChannels(img *Image) {
	comps := img.Components
	list := append([]channelDefinition(nil), f.channels...)
	for i, c := range list {
		to := c.color - 1
		if c.color != 0 && c.color != math.MaxUint16 && to != c.component && c.kind == ChannelColor {
			comps[c.component], comps[to] = comps[to], comps[c.component]
			// The other entries must follow the exchanged components.
			for j := i + 1; j < len(list); j++ {
				switch list[j].component {
				case c.component:
					list[j].component = to
				case to:
					list[j].component = c.component
				}
			}
		}
		comps[c.component].Kind = c.kind
	}
}

// palette is the data of the palette box and the component mapping box.
type palette struct {
	columns []paletteColumn
	size    int     // Number of entries.
	entries []int32 // All columns of the first entry, then of the second, and so on.
	mapping []paletteMapping
}

// paletteColumn describes a column of the palette.
type paletteColumn struct {
	precision int
	signed    bool
}

// paletteMapping tells how to make one component of the result.
type paletteMapping struct {
	component int // The component of the code stream.
	usesTable bool
	column    int // The column of the palette.
}

// readPalette reads the palette box.
//
// Parameters:
//   - r: the content of the box.
func (f *fileHeader) readPalette(r *byteReader) error {
	if f.palette != nil {
		return errorf("the JP2 header has more than one palette")
	}
	p := &palette{size: r.uint(2)}
	columns := r.uint(1)
	if p.size < 1 || p.size > 1024 || columns < 1 {
		return errorf("the palette has %d entries with %d columns", p.size, columns)
	}
	for range columns {
		depth := r.uint(1)
		p.columns = append(p.columns, paletteColumn{depth&0x7f + 1, depth>>7 != 0})
	}
	for range p.size {
		for _, c := range p.columns {
			p.entries = append(p.entries, int32(r.uint(min((c.precision+7)/8, 4))))
		}
	}
	f.palette = p
	return nil
}

// readMapping reads the component mapping box.
//
// Parameters:
//   - r: the content of the box.
func (f *fileHeader) readMapping(r *byteReader) error {
	if f.palette == nil || f.palette.mapping != nil {
		return errorf("the component mapping box is in an incorrect position")
	}
	for range f.palette.columns {
		m := paletteMapping{component: r.uint(2)}
		kind := r.uint(1)
		if kind > 1 {
			return errorf("the component mapping type %d is not known", kind)
		}
		m.usesTable, m.column = kind == 1, r.uint(1)
		f.palette.mapping = append(f.palette.mapping, m)
	}
	return nil
}

// check tests the mapping. It repairs a frequent error.
//
// Parameters:
//   - n: number of components of the code stream.
func (p *palette) check(n int) error {
	used := make([]bool, len(p.mapping))
	for i, m := range p.mapping {
		switch {
		case m.component >= n:
			return errorf("the palette uses component %d, but there are only %d", m.component, n)
		case m.usesTable && m.column != i, !m.usesTable && m.column != 0:
			return errorf("output %d of the palette uses column %d. This is not supported", i, m.column)
		}
		used[m.column] = true
	}
	for i, m := range p.mapping {
		if !used[i] && m.usesTable {
			return errorf("column %d of the palette is not used", i)
		}
	}
	return nil
}

// repaired gives the mapping. If the picture has only one component and the mapping does
// not use all columns, the mapping is replaced: each output uses its own column.
//
// Parameters:
//   - n: number of components of the code stream.
func (p *palette) repaired(n int) []paletteMapping {
	used := make([]bool, len(p.mapping))
	for _, m := range p.mapping {
		used[m.column] = true
	}
	for _, u := range used {
		if !u && n == 1 {
			fixed := make([]paletteMapping, len(p.mapping))
			for i := range fixed {
				fixed[i] = paletteMapping{0, true, i}
			}
			return fixed
		}
	}
	return p.mapping
}

// describe gives the components of the result, without samples.
//
// Parameters:
//   - in: the components of the code stream.
func (p *palette) describe(in []Component) []Component {
	mapping := p.repaired(len(in))
	out := make([]Component, len(mapping))
	for i, m := range mapping {
		out[i] = in[m.component]
		out[i].Precision, out[i].Signed = p.columns[i].precision, p.columns[i].signed
		out[i].Samples, out[i].Stride = nil, 0
	}
	return out
}

// apply replaces the samples with the entries of the palette.
//
// Parameters:
//   - in: the components of the code stream.
func (p *palette) apply(in []Component) []Component {
	mapping := p.repaired(len(in))
	out := p.describe(in)
	for i, m := range mapping {
		out[i].allocate()
		from := &in[m.component]
		for y := range out[i].Height {
			src, dst := from.Row(y), out[i].Row(y)
			if !m.usesTable {
				copy(dst, src)
				continue
			}
			for x, v := range src {
				entry := int(clamp(v, 0, int32(p.size-1)))
				dst[x] = p.entries[entry*len(p.columns)+m.column]
			}
		}
	}
	return out
}
