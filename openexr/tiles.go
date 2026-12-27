// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/parse_header.c, src/lib/OpenEXRCore/chunk.c

package openexr

import "math/bits"

// LevelMode tells which smaller copies of a picture with tiles are in the file.
type LevelMode uint8

// The modes.
const (
	OneLevel LevelMode = iota // No copies.
	MipMap                    // Each copy has half of the width and half of the height.
	RipMap                    // The width and the height become smaller independently.
)

// Tiles describes the tiles of a part.
type Tiles struct {
	Width, Height int
	Levels        LevelMode
	RoundUp       bool // The size of a smaller copy is rounded up.
}

// valid tells if the size is in the permitted range.
func (t *Tiles) valid() bool {
	const limit = 1<<31/4 - 1
	return t.Width > 0 && t.Height > 0 && t.Width <= limit && t.Height <= limit
}

// levels returns the number of copies for a size, with the copy of full size.
func (t *Tiles) levels(size int) int {
	n := bits.Len(uint(size))
	if t.RoundUp && size&(size-1) != 0 {
		n++
	}
	return n
}

// levelSize returns the width or the height of a copy.
func (t *Tiles) levelSize(size, level int) int {
	n := size >> level
	if t.RoundUp && n<<level < size {
		n++
	}
	return max(n, 1)
}

// tileGrid describes the tiles of one copy.
type tileGrid struct {
	levelX, levelY int
	width, height  int // The size of the copy.
	columns, rows  int // The number of tiles.
	first          int // The number of the first chunk.
}

// grids returns the copies in the order of the file.
//
// Parameters:
//   - width, height: the size of the picture.
func (t *Tiles) grids(width, height int) []tileGrid {
	var list []tileGrid
	first := 0
	add := func(x, y int) {
		g := tileGrid{levelX: x, levelY: y, width: t.levelSize(width, x), height: t.levelSize(height, y), first: first}
		g.columns = (g.width + t.Width - 1) / t.Width
		g.rows = (g.height + t.Height - 1) / t.Height
		first += g.columns * g.rows
		list = append(list, g)
	}
	switch t.Levels {
	case MipMap:
		for i := range t.levels(max(width, height)) {
			add(i, i)
		}
	case RipMap:
		for y := range t.levels(height) {
			for x := range t.levels(width) {
				add(x, y)
			}
		}
	default:
		add(0, 0)
	}
	return list
}
