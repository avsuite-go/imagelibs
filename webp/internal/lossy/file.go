package lossy

const (
	firstPartitionLimit = 1 << 19 // The first partition must be smaller.
	partitionLimit      = 1 << 24 // The other partitions must be smaller, except for the last one.
	frameHeaderSize     = 10
)

// assemble makes the chunk from all parts. Its size is even.
func (e *encoder) assemble() ([]byte, error) {
	first := e.firstPartition()
	if len(first) >= firstPartitionLimit {
		return nil, ErrTooLarge
	}
	profile := 2 // The number tells the decoder which filter it needs.
	if e.o.FilterStrength > 0 || e.o.AutoFilter {
		profile = int(b2i(e.o.SimpleFilter))
	}
	bits := profile<<1 | 1<<4 | len(first)<<5 // The bit 4 tells that the frame is visible.
	w, h := e.p.Width, e.p.Height
	out := []byte{
		byte(bits), byte(bits >> 8), byte(bits >> 16), 0x9d, 0x01, 0x2a, byte(w), byte(w >> 8), byte(h), byte(h >> 8),
	}
	out = append(out, first...)
	parts := make([][]byte, len(e.partitions))
	for i, p := range e.partitions {
		parts[i] = p.finish()
		if i == len(parts)-1 {
			break // The file does not contain the size of the last partition.
		}
		size := len(parts[i])
		if size >= partitionLimit {
			return nil, ErrTooLarge
		}
		out = append(out, byte(size), byte(size>>8), byte(size>>16))
	}
	for _, p := range parts {
		out = append(out, p...)
	}
	if len(out)%2 != 0 {
		out = append(out, 0)
	}
	return out, nil
}

// firstPartition writes the partition with the parameters and the modes (RFC 6386, section 9).
func (e *encoder) firstPartition() []byte {
	w := newBoolWriter(len(e.blocks))
	w.putBits(0, 2) // The color space, and the decoder must limit the pixels.
	e.putSegments(w)

	w.putEven(e.o.SimpleFilter)
	w.putBits(uint32(e.filterLevel), 6)
	w.putBits(uint32(e.sharpness), 3)
	w.putEven(false) // The filter does not depend on the mode.

	w.putBits(uint32(map[int]int{1: 0, 2: 1, 4: 2, 8: 3}[len(e.partitions)]), 2)
	w.putBits(uint32(e.baseQuantizer), 7)
	for _, v := range [...]int{0, 0, 0, e.chromaDC, e.chromaAC} { // The first three are for Y.
		w.putSigned(v, 4)
	}
	w.putEven(false) // The probabilities are only for this frame.
	for i, p := range e.stats.probabilities {
		if w.put(p != defaultProbabilities[i], updateProbabilities[i]) {
			w.putBits(uint32(p), 8)
		}
	}
	if w.putEven(e.useSkip) {
		w.putBits(uint32(e.skipProbability), 8)
	}
	e.putModes(w)
	return w.finish()
}

// putSegments writes the parameters of the segments.
//
// Parameters:
//   - w: the output.
func (e *encoder) putSegments(w *boolWriter) {
	if !w.putEven(e.numSegments > 1) {
		return
	}
	w.putEven(e.storeSegments)
	w.putEven(true) // The file has the parameters.
	w.putEven(true) // They are not relative.
	for i := range e.segments {
		w.putSigned(e.segments[i].quantizer, 7)
	}
	for i := range e.segments {
		w.putSigned(e.segments[i].filterStrength, 6)
	}
	if e.storeSegments {
		for _, p := range e.segmentProbabilities {
			if w.putEven(p != 255) {
				w.putBits(uint32(p), 8)
			}
		}
	}
}

// putModes writes the modes of all macroblocks.
//
// Parameters:
//   - w: the output.
func (e *encoder) putModes(w *boolWriter) {
	for i := range e.blocks {
		b := &e.blocks[i]
		if e.storeSegments {
			p := &e.segmentProbabilities
			if w.put(b.segment >= 2, p[0]) {
				w.put(b.segment == 3, p[2])
			} else {
				w.put(b.segment == 1, p[1])
			}
		}
		if e.useSkip {
			w.put(b.skip, e.skipProbability)
		}
		first := e.modeStride*(4*(i/e.width)+1) + 4*(i%e.width) + 1
		if w.put(b.is16, 145) {
			putMode16(w, e.modes[first])
		} else {
			for n := range 16 {
				at := first + n>>2*e.modeStride + n&3
				putMode4(w, e.modes[at], &mode4Probabilities[e.modes[at-e.modeStride]][e.modes[at-1]])
			}
		}
		if w.put(b.colorMode != modeDC, 142) && w.put(b.colorMode != modeV, 114) {
			w.put(b.colorMode != modeH, 183)
		}
	}
}

// putMode16 writes the mode for 16x16 pixels.
//
// Parameters:
//   - w: the output.
//   - mode: the mode.
func putMode16(w *boolWriter, mode uint8) {
	if w.put(mode == modeTM || mode == modeH, 156) {
		w.put(mode == modeTM, 128)
	} else {
		w.put(mode == modeV, 163)
	}
}

// putMode4 writes the mode for 4x4 pixels.
//
// Parameters:
//   - w: the output.
//   - mode: the mode.
//   - p: the probabilities.
func putMode4(w *boolWriter, mode uint8, p *[numModes4 - 1]uint8) {
	if !w.put(mode != modeDC, p[0]) || !w.put(mode != modeTM, p[1]) || !w.put(mode != modeV, p[2]) {
		return
	}
	if !w.put(mode >= modeLD, p[3]) {
		if w.put(mode != modeH, p[4]) {
			w.put(mode != modeRD, p[5])
		}
		return
	}
	if w.put(mode != modeLD, p[6]) && w.put(mode != modeVL, p[7]) {
		w.put(mode != modeHD, p[8])
	}
}
