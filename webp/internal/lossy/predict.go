package lossy

// The modes of a prediction. Blocks with 16x16 and 8x8 pixels have only the first four.
const (
	modeDC = iota // The average of the edges.
	modeTM        // The sum of both edges, minus the corner.
	modeV         // Copies of the edge above.
	modeH         // Copies of the edge to the left.
	modeRD
	modeVR
	modeLD
	modeVL
	modeHD
	modeHU
	numModes4           // The number of modes for 4x4 pixels.
	numModes16 = modeRD // The number of modes for 16x16 pixels and for the colors.
)

// These are the positions of the predictions in cursor.predictions, for each mode.
var (
	predictions16 = [numModes16]int{0, 16, 16 * rowSize, 16*rowSize + 16}
	predictions8  = [numModes16]int{32 * rowSize, 32*rowSize + 16, 40 * rowSize, 40*rowSize + 16}
	predictions4  = [numModes4]int{
		48 * rowSize, 48*rowSize + 4, 48*rowSize + 8, 48*rowSize + 12, 48*rowSize + 16, 48*rowSize + 20, 48*rowSize + 24,
		48*rowSize + 28, 52 * rowSize, 52*rowSize + 4,
	}
)

const (
	scratch4        = 52*rowSize + 8 // The position of a temporary block in cursor.predictions.
	predictionsSize = 56 * rowSize
)

// edge has the pixels to the left of an area. The first one is the corner above it.
type edge []byte

// fill sets all pixels of a square area.
//
// Parameters:
//   - dst: the area.
//   - v: the value.
//   - size: the width and the height.
func fill(dst []byte, v byte, size int) {
	for y := range size {
		row := dst[y*rowSize:][:size]
		for x := range row {
			row[x] = v
		}
	}
}

// predictSquare makes the predictions of an area for the first four modes.
//
// Parameters:
//   - dst: the buffer for the predictions.
//   - offsets: the position of each prediction.
//   - left: the edge to the left, or nil at the edge of the picture.
//   - top: the edge above, or nil at the edge of the picture.
//   - size: the width and the height.
func predictSquare(dst []byte, offsets *[numModes16]int, left edge, top []byte, size int) {
	predictDC(dst[offsets[modeDC]:], left, top, size)
	predictV(dst[offsets[modeV]:], top, size, 127)
	predictH(dst[offsets[modeH]:], left, size)
	tm := dst[offsets[modeTM]:]
	switch {
	case left == nil:
		// All pixels to the left have the value 129, so the result has copies of the edge above.
		predictV(tm, top, size, 129)
	case top == nil:
		predictH(tm, left, size)
	default:
		predictTM(tm, left, top, size)
	}
}

// predictDC fills an area with the average of its edges.
//
// Parameters:
//   - dst: the area.
//   - left, top, size: see predictSquare.
func predictDC(dst []byte, left edge, top []byte, size int) {
	sum := 0
	add := func(pixels []byte) {
		for _, v := range pixels[:size] {
			sum += int(v)
		}
	}
	if left == nil && top == nil {
		fill(dst, 0x80, size)
		return
	}
	if top != nil {
		add(top)
	}
	if left != nil {
		add(left[1:])
	}
	if top == nil || left == nil {
		sum *= 2
	}
	fill(dst, byte((sum+size)/(2*size)), size)
}

// predictV copies the edge above to all rows.
//
// Parameters:
//   - dst: the area.
//   - top, size: see predictSquare.
//   - missing: the value for an edge that is nil.
func predictV(dst, top []byte, size int, missing byte) {
	if top == nil {
		fill(dst, missing, size)
		return
	}
	for y := range size {
		copy(dst[y*rowSize:][:size], top)
	}
}

// predictH copies the edge to the left to all columns.
//
// Parameters:
//   - dst: the area.
//   - left, size: see predictSquare.
func predictH(dst []byte, left edge, size int) {
	if left == nil {
		fill(dst, 129, size)
		return
	}
	for y, v := range left[1:][:size] {
		row := dst[y*rowSize:][:size]
		for x := range row {
			row[x] = v
		}
	}
}

// predictTM adds both edges and subtracts the corner.
//
// Parameters:
//   - dst: the area.
//   - left, top, size: see predictSquare.
func predictTM(dst []byte, left edge, top []byte, size int) {
	for y, v := range left[1:][:size] {
		row, top := dst[y*rowSize:][:size], top[:size]
		delta := int32(v) - int32(left[0])
		for x := range row {
			row[x] = clip8(int32(top[x]) + delta)
		}
	}
}

// predict4 makes the predictions of a block (4x4 pixels) for all modes.
//
// Parameters:
//   - p: the buffer for the predictions.
//   - edges: the 13 pixels around the block. They start at the bottom left, continue up to the corner at position 4, and
//     then to the right.
func predict4(p []byte, edges *[13]byte) {
	// avg2 and avg3 return the weighted averages of neighbors. The position n is the first of them.
	avg2 := func(n int) byte { return byte((int32(edges[n]) + int32(edges[n+1]) + 1) >> 1) }
	avg3 := func(n int) byte {
		return byte((int32(edges[n]) + 2*int32(edges[n+1]) + int32(edges[n+2]) + 2) >> 2)
	}
	// lastLeft and lastTop repeat the pixel at the end of the edges.
	lastLeft := byte((3*int32(edges[0]) + int32(edges[1]) + 2) >> 2)
	lastTop := byte((int32(edges[11]) + 3*int32(edges[12]) + 2) >> 2)

	left, top := edges[:4], edges[5:9]
	sum := int32(4)
	for i := range 4 {
		sum += int32(left[i]) + int32(top[i])
	}
	dc, tm := p[predictions4[modeDC]:], p[predictions4[modeTM]:]
	v, h := p[predictions4[modeV]:], p[predictions4[modeH]:]
	vertical := [4]byte{avg3(4), avg3(5), avg3(6), avg3(7)}
	horizontal := [4]byte{avg3(2), avg3(1), avg3(0), lastLeft}
	for y := range 4 {
		m, delta := row4(tm, y), int32(edges[3-y])-int32(edges[4])
		average := byte(sum >> 3)
		*row4(dc, y) = [4]byte{average, average, average, average}
		*row4(v, y) = vertical
		*row4(h, y) = [4]byte{horizontal[y], horizontal[y], horizontal[y], horizontal[y]}
		for x := range m {
			m[x] = clip8(int32(top[x]) + delta)
		}
	}

	// The other modes repeat values along diagonal lines.
	a := [7]byte{avg3(0), avg3(1), avg3(2), avg3(3), avg3(4), avg3(5), avg3(6)}
	rd := p[predictions4[modeRD]:]
	*row4(rd, 0) = [4]byte{a[3], a[4], a[5], a[6]}
	*row4(rd, 1) = [4]byte{a[2], a[3], a[4], a[5]}
	*row4(rd, 2) = [4]byte{a[1], a[2], a[3], a[4]}
	*row4(rd, 3) = [4]byte{a[0], a[1], a[2], a[3]}

	b := [6]byte{avg3(5), avg3(6), avg3(7), avg3(8), avg3(9), avg3(10)}
	ld := p[predictions4[modeLD]:]
	*row4(ld, 0) = [4]byte{b[0], b[1], b[2], b[3]}
	*row4(ld, 1) = [4]byte{b[1], b[2], b[3], b[4]}
	*row4(ld, 2) = [4]byte{b[2], b[3], b[4], b[5]}
	*row4(ld, 3) = [4]byte{b[3], b[4], b[5], lastTop}

	c := [4]byte{avg2(4), avg2(5), avg2(6), avg2(7)}
	vr := p[predictions4[modeVR]:]
	*row4(vr, 0) = c
	*row4(vr, 1) = [4]byte{a[3], a[4], a[5], a[6]}
	*row4(vr, 2) = [4]byte{a[2], c[0], c[1], c[2]}
	*row4(vr, 3) = [4]byte{a[1], a[3], a[4], a[5]}

	d := [4]byte{avg2(5), avg2(6), avg2(7), avg2(8)}
	vl := p[predictions4[modeVL]:]
	*row4(vl, 0) = d
	*row4(vl, 1) = [4]byte{b[0], b[1], b[2], b[3]}
	*row4(vl, 2) = [4]byte{d[1], d[2], d[3], b[4]}
	*row4(vl, 3) = [4]byte{b[1], b[2], b[3], b[5]}

	e := [4]byte{avg2(0), avg2(1), avg2(2), avg2(3)}
	hd := p[predictions4[modeHD]:]
	*row4(hd, 0) = [4]byte{e[3], a[3], a[4], a[5]}
	*row4(hd, 1) = [4]byte{e[2], a[2], e[3], a[3]}
	*row4(hd, 2) = [4]byte{e[1], a[1], e[2], a[2]}
	*row4(hd, 3) = [4]byte{e[0], a[0], e[1], a[1]}

	last := edges[0]
	hu := p[predictions4[modeHU]:]
	*row4(hu, 0) = [4]byte{e[2], a[1], e[1], a[0]}
	*row4(hu, 1) = [4]byte{e[1], a[0], e[0], lastLeft}
	*row4(hu, 2) = [4]byte{e[0], lastLeft, last, last}
	*row4(hu, 3) = [4]byte{last, last, last, last}
}
