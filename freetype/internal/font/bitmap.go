// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from include/freetype/ftimage.h of FreeType 2.14.3.

package font

// Bitmap is the picture of a glyph. It has one byte for each pixel.
type Bitmap struct {
	Left, Top     int // the position of the top left corner from the origin of the glyph. The y axis goes up.
	Width, Height int
	Levels        int // the number of gray levels. The value Levels-1 is black.
	Pix           []byte
}
