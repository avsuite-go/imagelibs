// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/chunk.c, src/lib/OpenEXRCore/decoding.c, src/lib/OpenEXRCore/unpack.c

package openexr

import (
	"encoding/binary"
	"math"
	"slices"
	"sync"
)

const (
	maxChunks = 1 << 20 // The largest number of chunks that the C library reads.
	// maxExpansion is the largest quotient of the sizes with and without compression. The largest value of Deflate is 1032.
	// The methods with a cosine transform can make blocks with one color much smaller.
	maxExpansion    = 1 << 11
	maxDWAExpansion = 1 << 18
)

// Options has the limits for the function [Open].
type Options struct {
	MaxWidth, MaxHeight int // The largest size of a part. The value 0 means that there is no limit.
}

// File is a file in memory.
type File struct {
	Parts []*Part // Most files have one part.
	data  []byte
	flags uint32
	end   int // The position after the tables of all parts.
}

// Part is one of the pictures in a file. More than one goroutine can read its chunks at the same time.
type Part struct {
	Header
	file       *File
	index      int
	table      int // The position of the table with the positions of the chunks.
	count      int // The number of chunks.
	grids      []tileGrid
	packedSize int // The largest size of a chunk in the file.

	once     sync.Once
	offsets  []uint64
	tableErr error
	codecs   sync.Pool
}

// Open reads the headers of a file. The function uses the data later, thus the caller must not change it.
//
// Parameters:
//   - data: the contents of the file.
//   - o: the limits. The value nil means that there are no limits.
func Open(data []byte, o *Options) (*File, error) {
	if o == nil {
		o = &Options{}
	}
	headers, flags, position, err := readHeaders(data, o)
	if err != nil {
		return nil, err
	}
	f := &File{data: data, flags: flags}
	for i, h := range headers {
		p := &Part{Header: *h, file: f, index: i, table: position}
		if err := p.countChunks(); err != nil {
			return nil, err
		}
		position += 8 * p.count
		f.Parts = append(f.Parts, p)
	}
	f.end = position
	return f, nil
}

// countChunks calculates the number of chunks and their largest size.
func (p *Part) countChunks() error {
	width, height := p.DataWindow.Width(), p.DataWindow.Height()
	rows := p.Compression.rows()
	switch p.Storage {
	case UnknownStorage:
		p.count = max(p.chunkCount, 0) // The table of the next part is after that of this part.
		return nil
	case Tiled, DeepTiled:
		p.grids = p.Tiles.grids(width, height)
		last := p.grids[len(p.grids)-1]
		p.count = last.first + last.columns*last.rows
		width, rows = p.Tiles.Width, p.Tiles.Height
	default:
		p.count = (height + rows - 1) / rows
	}
	if p.count > math.MaxInt32 {
		return ErrCorrupt
	}
	for _, c := range p.Channels {
		size := sampledWidth(width, c.XSampling) * sampledHeight(rows, c.YSampling, p.DataWindow.MinY)
		if size > (math.MaxInt64-p.packedSize)/4 {
			return ErrCorrupt
		}
		p.packedSize += size * c.Type.Size()
	}
	return nil
}

// Chunks returns the number of chunks of the part. A chunk has some rows, or it is a tile.
func (p *Part) Chunks() int { return p.count }

// Rows returns the number of rows of each chunk. The last chunk can have less. For tiles, this is the height of a tile.
func (p *Part) Rows() int {
	if p.Tiles != nil && p.Storage.hasTiles() {
		return p.Tiles.Height
	}
	return p.Compression.rows()
}

// Levels returns the number of smaller copies in both directions, with the picture of full size.
func (p *Part) Levels() (x, y int) {
	if len(p.grids) == 0 {
		return 1, 1
	}
	last := p.grids[len(p.grids)-1]
	return last.levelX + 1, last.levelY + 1
}

// Tile returns the number of the chunk with a tile, or -1 if there is no such tile.
//
// Parameters:
//   - x, y: the column and the row of the tile.
//   - levelX, levelY: the smaller copy. The values 0 are the picture of full size.
func (p *Part) Tile(x, y, levelX, levelY int) int {
	for _, g := range p.grids {
		if g.levelX == levelX && g.levelY == levelY && x >= 0 && y >= 0 && x < g.columns && y < g.rows {
			return g.first + y*g.columns + x
		}
	}
	return -1
}

// Chunk has the samples of some rows or of a tile.
type Chunk struct {
	// X and Y are the position of the first pixel. The first pixel of the data window has the position 0, 0.
	X, Y           int
	Width, Height  int
	LevelX, LevelY int // The smaller copy to which a tile belongs.

	// Data has the samples. For each row, it has the samples of the first channel, then those of the second channel, and so on.
	// The numbers have the lowest byte first.
	Data   []byte
	layout *layout
	rows   []chunkRow
}

// chunkRow is the position of the samples of one channel in a row.
type chunkRow struct{ start, end int }

// place sets the size of the chunk.
//
// Parameters:
//   - h: the description of the part.
func (c *Chunk) place(h *Header, x, y, width, height int) {
	c.X, c.Y, c.Width, c.Height = x, y, width, height
	start := h.DataWindow.MinY + y
	if h.Storage.hasTiles() {
		start = 0 // The channels of tiles have all samples.
	}
	c.layout = newLayout(h.Channels, start, width, height)
	c.rows = slices.Grow(c.rows[:0], height*len(h.Channels))[:height*len(h.Channels)]
	clear(c.rows)
	i := 0
	position := 0
	for row := range height {
		for j := range c.layout.channels {
			ch := &c.layout.channels[j]
			if ch.YSampling <= 1 || (start+row)%ch.YSampling == 0 {
				c.rows[i] = chunkRow{position, position + ch.stride}
				position += ch.stride
			}
			i++
		}
	}
}

// Channels returns the number of channels. They are in the order of their names.
func (c *Chunk) Channels() int { return len(c.layout.channels) }

// Channel returns the description of a channel.
//
// Parameters:
//   - channel: the position of the channel in the header.
func (c *Chunk) Channel(channel int) Channel { return *c.layout.channels[channel].Channel }

// Row returns the samples of one channel in one row. It returns nil if the channel does not have samples in this row, which is only
// possible for a channel with sampling.
//
// Parameters:
//   - channel: the position of the channel in the header.
//   - row: the row in the chunk. The first row is 0.
func (c *Chunk) Row(channel, row int) []byte {
	r := c.rows[row*len(c.layout.channels)+channel]
	if r.start == r.end {
		return nil
	}
	return c.Data[r.start:r.end]
}

// Float32s returns the samples of a row as numbers of the type float32. The parameters are those of [Chunk.Row].
//
// Parameters:
//   - dst: receives the samples if it is large enough.
func (c *Chunk) Float32s(dst []float32, channel, row int) []float32 {
	b := c.Row(channel, row)
	kind := c.layout.channels[channel].Type
	n := len(b) / kind.Size()
	dst = slices.Grow(dst[:0], n)[:n]
	for i := range dst {
		switch kind {
		case HalfT:
			dst[i] = getHalf(b[2*i:]).Float32()
		case Float:
			dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
		default:
			dst[i] = float32(binary.LittleEndian.Uint32(b[4*i:]))
		}
	}
	return dst
}

// ReadChunk reads the samples of a chunk.
//
// Parameters:
//   - index: the number of the chunk. The chunks start at the first row, also if the order in the file is different.
//   - c: receives the samples. The function uses its memory again.
func (p *Part) ReadChunk(index int, c *Chunk) error {
	if index < 0 || index >= p.count {
		return ErrInvalid
	}
	if p.Storage > Tiled || p.Compression != None && newCodec(p.Compression, nil) == nil {
		return ErrUnsupported
	}
	p.once.Do(p.readTable)
	if p.tableErr != nil {
		return p.tableErr
	}
	src, err := p.locate(index, c)
	if err != nil {
		return err
	}
	size := c.layout.size
	expansion := maxExpansion
	if p.Compression == DWAA || p.Compression == DWAB {
		expansion = maxDWAExpansion
	}
	if len(src) == 0 && size > 0 || p.Compression == None && len(src) != size || size/expansion > len(src) {
		return ErrCorrupt
	}
	if size > math.MaxInt32 {
		return ErrLimit
	}
	c.Data = slices.Grow(c.Data[:0], size)[:size]
	if p.Compression == None {
		copy(c.Data, src)
		return nil
	}
	method, _ := p.codecs.Get().(codec)
	if method == nil {
		method = newCodec(p.Compression, nil)
	}
	defer p.codecs.Put(method)
	return decompress(method, c.layout, c.Data, src)
}

// locate reads the start of a chunk and sets its size. It returns the compressed samples.
func (p *Part) locate(index int, c *Chunk) ([]byte, error) {
	offset := p.offsets[index]
	if offset < uint64(p.table+8*p.count) || offset > uint64(len(p.file.data)) {
		return nil, ErrCorrupt
	}
	l, ok := p.readLeader(int(offset))
	if !ok || l.size > p.packedSize || l.size > len(p.file.data)-l.data {
		return nil, ErrCorrupt
	}
	var expected leader
	if p.Storage.hasTiles() {
		g := p.grids[0]
		for _, next := range p.grids[1:] {
			if index >= next.first {
				g = next
			}
		}
		x, y := (index-g.first)%g.columns, (index-g.first)/g.columns
		expected = leader{x: x, y: y, levelX: g.levelX, levelY: g.levelY}
		c.LevelX, c.LevelY = g.levelX, g.levelY
		x, y = x*p.Tiles.Width, y*p.Tiles.Height
		c.place(&p.Header, x, y, min(p.Tiles.Width, g.width-x), min(p.Tiles.Height, g.height-y))
	} else {
		rows := p.Compression.rows()
		y := index * rows
		expected.y = p.DataWindow.MinY + y
		c.place(&p.Header, 0, y, p.DataWindow.Width(), min(rows, p.DataWindow.Height()-y))
	}
	// For scan lines, the C library compares only with the size of the first chunk.
	if p.Storage.hasTiles() && l.size > c.layout.size {
		return nil, ErrCorrupt
	}
	if expected.x != l.x || expected.y != l.y || expected.levelX != l.levelX || expected.levelY != l.levelY {
		return nil, ErrCorrupt
	}
	return p.file.data[l.data : l.data+l.size], nil
}

// leader is the start of a chunk.
type leader struct {
	x, y           int // The tile. For scan lines, y is the first row.
	levelX, levelY int
	data, size     int // The position and the number of the compressed bytes.
}

// readLeader reads the start of a chunk. It returns false if the file ends or if the chunk belongs to a different part.
func (p *Part) readLeader(offset int) (l leader, ok bool) {
	data := p.file.data
	position := offset
	ok = true
	next := func() int {
		if len(data)-position < 4 {
			ok = false
			return 0
		}
		v := int(int32(binary.LittleEndian.Uint32(data[position:])))
		position += 4
		return v
	}
	if p.file.flags&flagParts != 0 && next() != p.index {
		return l, false
	}
	if p.Storage.hasTiles() || p.Storage == UnknownStorage {
		l.x, l.y, l.levelX, l.levelY = next(), next(), next(), next()
	} else {
		l.y = next()
	}
	if p.Storage == DeepScanLines || p.Storage == DeepTiled {
		// There are three numbers with 8 bytes: the sizes of the table and of the samples, and the size without compression.
		table, high1, samples, high2 := next(), next(), next(), next()
		next()
		next()
		if high1|high2 != 0 || table < 0 || samples < 0 {
			return l, false
		}
		l.size = table + samples
	} else {
		l.size = next()
	}
	l.data = position
	return l, ok && l.size >= 0 && l.size <= len(data)
}

// readTable reads the positions of the chunks.
func (p *Part) readTable() {
	data := p.file.data
	if p.count <= 0 || p.count > maxChunks || p.table+8*p.count > len(data) {
		p.tableErr = ErrCorrupt
		return
	}
	p.offsets = make([]uint64, p.count)
	complete := true
	for i := range p.offsets {
		v := binary.LittleEndian.Uint64(data[p.table+8*i:])
		p.offsets[i] = v
		complete = complete && v >= uint64(p.table+8*p.count) && v < uint64(len(data))
	}
	if !complete {
		p.repairTable()
	}
}

// repairTable finds the chunks if the table is not complete. This occurs if the program that wrote the file stopped too early. The
// chunks are one after the other.
func (p *Part) repairTable() {
	size := uint64(len(p.file.data))
	position := uint64(p.file.end)
	if p.index > 0 {
		// The chunks start after those of the part before.
		before := p.file.Parts[p.index-1]
		before.once.Do(before.readTable)
		if before.tableErr != nil {
			return
		}
		for _, v := range before.offsets {
			if v > position && v < size {
				position = v
			}
		}
		l, ok := before.readLeader(int(position))
		if !ok {
			return
		}
		position = uint64(l.data + l.size)
	}
	found := make([]uint64, p.count)
	complete := true
	for i := range found {
		if v := p.offsets[i]; v >= position && v < size {
			position = v
		}
		start := position
		index := i
		if p.LineOrder == DecreasingY {
			index = p.count - 1 - i
		}
		if position > size {
			complete = false
			break
		}
		l, ok := p.readLeader(int(position))
		if ok {
			position = uint64(l.data + l.size)
			index, ok = p.indexOf(l, index)
		}
		if !ok {
			complete = false
			continue
		}
		if found[index] == 0 {
			found[index] = start
		}
	}
	for i, v := range found {
		if complete || v != 0 {
			p.offsets[i] = v
		}
	}
}

// indexOf returns the number of the chunk with a specified start.
//
// Parameters:
//   - expected: the number that a chunk with scan lines must have.
func (p *Part) indexOf(l leader, expected int) (int, bool) {
	if p.Storage.hasTiles() {
		i := p.Tile(l.x, l.y, l.levelX, l.levelY)
		return i, i >= 0
	}
	i := (l.y - p.DataWindow.MinY) / p.Compression.rows()
	return i, i == expected
}
