package lossy

// These are the positions of the planes in a working buffer. The two color planes are next to each other.
const (
	planeY     = 0
	planeU     = 16
	planeV     = 24
	bufferSize = 16 * rowSize
)

// lumaBlocks and colorBlocks have the positions of the 4x4 blocks in a plane. The first 4 color blocks are for U.
var (
	lumaBlocks  [16]int
	colorBlocks = [8]int{0, 4, 4 * rowSize, 4*rowSize + 4, 8, 12, 4*rowSize + 8, 4*rowSize + 12}
)

func init() {
	for i := range lumaBlocks {
		lumaBlocks[i] = i/4*4*rowSize + i%4*4
	}
}

// macroblock has the decisions for 16x16 pixels.
type macroblock struct {
	is16       bool // One mode for all 16x16 pixels. If not, each 4x4 block has a mode.
	colorMode  uint8
	skip       bool // The block has no coefficients.
	segment    uint8
	complexity uint8
}

// contexts tells which blocks at an edge have coefficients (1) or not (0). The elements are 4 blocks of Y, 2 of U, 2 of V
// and the block of DC values.
type contexts [9]uint8

// contextDC is the element of contexts for the block of DC values.
const contextDC = 8

// cursor moves through the macroblocks of a picture and has the pixels around the current one.
type cursor struct {
	e    *encoder
	x, y int

	input         [bufferSize]byte      // The pixels of the source.
	output, spare *[bufferSize]byte     // The pixels of the decoder for the best result, and a second buffer.
	predictions   [predictionsSize]byte // See predictions16, predictions8 and predictions4.

	leftY         [17]byte // The pixels to the left. The first one is the corner.
	leftU, leftV  [9]byte
	topY, topU    []byte // The pixels above.
	topV          []byte
	leftValues    contexts // The state of the macroblock to the left.
	top, left     contexts // The state at the current 4x4 block.
	leftErrors    colorErrors
	block4        int      // The number of the current 4x4 block.
	edges4        [37]byte // The pixels around the 4x4 blocks, from the bottom left to the top right.
	useTrellis    bool
	other16       candidate // A temporary result.
	colorAttempts [2]colorCandidate
}

// newCursor makes a cursor for the first macroblock.
//
// Parameters:
//   - e: the encoder. The function resets its data about the macroblocks above.
func newCursor(e *encoder) *cursor {
	c := &cursor{e: e, output: new([bufferSize]byte), spare: new([bufferSize]byte)}
	for i := range e.topPixels {
		e.topPixels[i] = 127
	}
	clear(e.topValues)
	clear(e.topErrors)
	c.setRow(0)
	return c
}

// setRow moves to the start of a row.
//
// Parameters:
//   - y: the row.
func (c *cursor) setRow(y int) {
	c.x, c.y = 0, y
	c.resetLeft()
	c.setTop()
}

// setTop selects the pixels above the current macroblock.
func (c *cursor) setTop() {
	n := 16 * c.e.width
	c.topY = c.e.topPixels[16*c.x : n]
	c.topU = c.e.topPixels[n+16*c.x:][:8]
	c.topV = c.e.topPixels[n+16*c.x+8:][:8]
}

// resetLeft sets the data to the left of the picture.
func (c *cursor) resetLeft() {
	for _, p := range [...][]byte{c.leftY[:], c.leftU[:], c.leftV[:]} {
		for i := range p {
			p[i] = 129
		}
		if c.y == 0 {
			p[0] = 127
		}
	}
	c.leftValues = contexts{}
	c.leftErrors = colorErrors{}
}

// next moves to the next macroblock. It returns false after the last one.
func (c *cursor) next() bool {
	c.x++
	if c.x < c.e.width {
		c.setTop()
		return true
	}
	if c.y+1 == c.e.height {
		return false
	}
	c.setRow(c.y + 1)
	return true
}

// block returns the current macroblock.
func (c *cursor) block() *macroblock { return &c.e.blocks[c.y*c.e.width+c.x] }

// segment returns the segment of the current macroblock.
func (c *cursor) segment() *segment { return &c.e.segments[c.block().segment] }

// modeIndex returns the position of the first mode of the current macroblock in encoder.modes.
func (c *cursor) modeIndex() int { return c.e.modeStride*(4*c.y+1) + 4*c.x + 1 }

// setMode16 selects one mode for all 16x16 pixels.
//
// Parameters:
//   - mode: the mode.
func (c *cursor) setMode16(mode int) {
	var modes [16]uint8
	for i := range modes {
		modes[i] = uint8(mode)
	}
	c.setModes(&modes)
	c.block().is16 = true
}

// setModes4 selects a mode for each 4x4 block.
//
// Parameters:
//   - modes: the modes.
func (c *cursor) setModes4(modes *[16]uint8) {
	c.setModes(modes)
	c.block().is16 = false
}

// setModes stores the modes of the 4x4 blocks.
//
// Parameters:
//   - modes: the modes.
func (c *cursor) setModes(modes *[16]uint8) {
	n := c.modeIndex()
	for y := range 4 {
		copy(c.e.modes[n+y*c.e.modeStride:][:4], modes[4*y:])
	}
}

// load copies the source pixels to the input buffer. It repeats the last pixels at the right and at the bottom of the
// picture.
func (c *cursor) load() {
	c.forEachPlane(func(p plane, dst []byte, size int, _ edge, _ []byte) {
		width, height := min(p.width-c.x*size, size), min(p.height-c.y*size, size)
		for y := range size {
			row := dst[y*rowSize:][:size]
			if y >= height {
				copy(row, dst[(y-1)*rowSize:])
				continue
			}
			copy(row, p.pix[(c.y*size+y)*p.stride+c.x*size:][:width])
			for x := width; x < size; x++ {
				row[x] = row[width-1]
			}
		}
	})
}

// loadEdges replaces the pixels to the left and above with pixels of the source.
//
// Parameters:
//   - top: a buffer for 32 pixels above the macroblock.
func (c *cursor) loadEdges(top *[32]byte) {
	c.topY, c.topU, c.topV = top[:16], top[16:24], top[24:]
	if c.x == 0 {
		c.resetLeft()
	}
	c.forEachPlane(func(p plane, _ []byte, size int, left edge, top []byte) {
		n := c.y*size*p.stride + c.x*size // The position of the first pixel.
		if c.x > 0 {
			left[0] = 127
			if c.y > 0 {
				left[0] = p.pix[n-p.stride-1]
			}
			height := min(p.height-c.y*size, size)
			for y := range size {
				left[1+y] = p.pix[n+min(y, height-1)*p.stride-1]
			}
		}
		width := min(p.width-c.x*size, size)
		for x := range top {
			top[x] = 127
			if c.y > 0 {
				top[x] = p.pix[n-p.stride+min(x, width-1)]
			}
		}
	})
}

// plane is one plane of a picture.
type plane struct {
	pix                   []byte
	stride, width, height int
}

// forEachPlane calls a function for the three planes.
//
// Parameters:
//   - f: the function. Its parameters are the plane, the part of the input buffer, the size of a macroblock in this
//     plane, and the pixels to the left and above.
func (c *cursor) forEachPlane(f func(p plane, input []byte, size int, left edge, top []byte)) {
	p := c.e.p
	width, height := (p.Width+1)/2, (p.Height+1)/2
	f(plane{p.Y, p.YStride, p.Width, p.Height}, c.input[planeY:], 16, c.leftY[:], c.topY[:16])
	f(plane{p.U, p.UVStride, width, height}, c.input[planeU:], 8, c.leftU[:], c.topU)
	f(plane{p.V, p.UVStride, width, height}, c.input[planeV:], 8, c.leftV[:], c.topV)
}

// predict makes the predictions for 16x16 pixels and for the colors.
func (c *cursor) predict() {
	// edges returns nil for an edge outside the picture.
	edges := func(left edge, top []byte) (edge, []byte) {
		if c.x == 0 {
			left = nil
		}
		if c.y == 0 {
			top = nil
		}
		return left, top
	}
	left, top := edges(c.leftY[:], c.topY)
	predictSquare(c.predictions[:], &predictions16, left, top, 16)
	left, top = edges(c.leftU[:], c.topU)
	predictSquare(c.predictions[:], &predictions8, left, top, 8)
	left, top = edges(c.leftV[:], c.topV)
	predictSquare(c.predictions[8:], &predictions8, left, top, 8)
}

// saveEdges keeps the pixels of the output for the macroblocks to the right and below.
func (c *cursor) saveEdges() {
	out := c.output
	if c.x < c.e.width-1 {
		c.leftY[0], c.leftU[0], c.leftV[0] = c.topY[15], c.topU[7], c.topV[7]
		for y := range 16 {
			c.leftY[1+y] = out[y*rowSize+15]
		}
		for y := range 8 {
			c.leftU[1+y] = out[y*rowSize+planeU+7]
			c.leftV[1+y] = out[y*rowSize+planeV+7]
		}
	}
	if c.y < c.e.height-1 {
		copy(c.topY[:16], out[15*rowSize:])
		copy(c.topU, out[7*rowSize+planeU:])
		copy(c.topV, out[7*rowSize+planeV:])
	}
}

// loadContexts gets the state of the macroblocks to the left and above.
func (c *cursor) loadContexts() { c.top, c.left = c.e.topValues[c.x], c.leftValues }

// saveContexts keeps the state for the macroblocks to the right and below.
func (c *cursor) saveContexts() { c.e.topValues[c.x], c.leftValues = c.top, c.left }

// skipContexts sets the state after a macroblock without coefficients.
func (c *cursor) skipContexts() {
	top, left := &c.e.topValues[c.x], &c.leftValues
	dcTop, dcLeft := top[contextDC], left[contextDC]
	*top, *left = contexts{}, contexts{}
	if !c.block().is16 { // The macroblock has no DC block, so it does not change this state.
		top[contextDC], left[contextDC] = dcTop, dcLeft
	}
}

// topRight4 has the position in cursor.edges4 of the first pixel above each 4x4 block.
var topRight4 = [16]uint8{17, 21, 25, 29, 13, 17, 21, 25, 9, 13, 17, 21, 5, 9, 13, 17}

// start4 moves to the first 4x4 block of the macroblock.
func (c *cursor) start4() {
	c.block4 = 0
	for i, v := range c.leftY {
		c.edges4[16-i] = v
	}
	top := c.edges4[17:]
	copy(top, c.topY[:16])
	if c.x < c.e.width-1 {
		copy(top[16:], c.topY[16:20])
	} else { // Repeat the last pixel.
		last := top[15]
		copy(top[16:], []byte{last, last, last, last})
	}
	c.loadContexts()
}

// predict4 makes the predictions for the current 4x4 block.
func (c *cursor) predict4() {
	predict4(c.predictions[:], (*[13]byte)(c.edges4[topRight4[c.block4]-5:]))
}

// next4 moves to the next 4x4 block. It returns false after the last one.
//
// Parameters:
//   - luma: the pixels of the decoder.
func (c *cursor) next4(luma []byte) bool {
	pixels := luma[lumaBlocks[c.block4]:]
	n := int(topRight4[c.block4])
	copy(c.edges4[n-4:][:4], pixels[3*rowSize:])
	top := c.edges4[n:]
	if c.block4&3 != 3 {
		top[0], top[1], top[2] = pixels[2*rowSize+3], pixels[rowSize+3], pixels[3]
	} else { // The format repeats the pixels at the top right.
		copy(top[:4], top[4:8])
	}
	c.block4++
	return c.block4 < 16
}
