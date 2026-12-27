package lossy

import (
	"runtime"
	"sync"
)

// maxComplexity is the highest value of macroblock.complexity.
const maxComplexity = 255

// analysis has the result for some rows of a picture.
type analysis struct {
	counts     [maxComplexity + 1]int // The number of macroblocks for each complexity.
	sum, color int                    // The sums of all complexities, and of the values for the colors.
}

// analyze divides the macroblocks into segments with a similar complexity.
func (e *encoder) analyze() {
	if !e.o.EmulateJPEGSize && e.numSegments == 1 && e.o.Method > 1 {
		for i := range e.blocks {
			e.blocks[i] = macroblock{is16: true}
		}
		return
	}
	jobs := 1
	if e.o.Threads {
		jobs = min(runtime.GOMAXPROCS(0), e.height)
	}
	results := make([]analysis, jobs)
	var group sync.WaitGroup
	for i := range results {
		c := newCursor(e)
		group.Go(func() { results[i].run(c, i*e.height/jobs, (i+1)*e.height/jobs) })
	}
	group.Wait()
	total := &results[0]
	for i := range results[1:] {
		r := &results[1+i]
		total.sum += r.sum
		total.color += r.color
		for n, count := range r.counts {
			total.counts[n] += count
		}
	}
	e.complexity = total.sum / len(e.blocks)
	e.colorComplexity = total.color / len(e.blocks)
	e.assignSegments(&total.counts)
}

// run examines some rows. It also selects a first mode for each macroblock.
//
// Parameters:
//   - c: the cursor to use.
//   - start, end: the rows.
func (a *analysis) run(c *cursor, start, end int) {
	var top [32]byte
	c.setRow(start)
	for c.y < end {
		c.load()
		c.loadEdges(&top)
		c.predict()
		*c.block() = macroblock{is16: true}
		complexity := 0
		if c.e.o.Method <= 1 {
			c.guessMode()
		} else {
			mode := 0
			complexity, mode = c.bestComplexity16()
			c.setMode16(mode)
		}
		color := c.colorComplexity()
		complexity = maxComplexity - (3*complexity+color+2)>>2
		complexity = max(0, min(complexity, maxComplexity))
		c.block().complexity = uint8(complexity)
		a.counts[complexity]++
		a.sum += complexity
		a.color += color
		if !c.next() {
			break
		}
	}
}

// guessMode selects one mode for 16x16 pixels if the average colors of the 4x4 blocks are similar.
func (c *cursor) guessMode() {
	var sum, squares uint32
	for _, offset := range lumaBlocks {
		average := uint32(0)
		for y := range 4 {
			for _, v := range row4(c.input[offset:], y) {
				average += uint32(v)
			}
		}
		sum += average
		squares += average * average
	}
	// The limit is higher for a high quality, because small blocks are then better.
	limit := uint32(8 + (17-8)*int(c.e.o.Quality)/100)
	if limit*squares < sum*sum {
		c.setMode16(modeDC)
	} else {
		c.setModes4(new([16]uint8))
	}
}

// bestComplexity16 compares two modes for 16x16 pixels. It returns the highest value of the function smoothness and its
// mode.
func (c *cursor) bestComplexity16() (best, mode int) {
	best = -1
	for m := range 2 {
		if v := smoothness(c.input[planeY:], c.predictions[predictions16[m]:], lumaBlocks[:]); v > best {
			best, mode = v, m
		}
	}
	return best, mode
}

// colorComplexity selects a mode for the colors. It returns the highest value of the function smoothness.
func (c *cursor) colorComplexity() int {
	dc := smoothness(c.input[planeU:], c.predictions[predictions8[modeDC]:], colorBlocks[:])
	tm := smoothness(c.input[planeU:], c.predictions[predictions8[modeTM]:], colorBlocks[:])
	c.block().colorMode = modeDC
	if tm < dc {
		c.block().colorMode = modeTM
	}
	return max(dc, tm)
}

// smoothness estimates from the coefficients of some blocks how much they tolerate compression.
//
// Parameters:
//   - src, ref: the source and its prediction.
//   - offsets: the positions of the 4x4 blocks.
func smoothness(src, ref []byte, offsets []int) int {
	var counts [32]int
	var coefficients block
	for _, offset := range offsets {
		forwardTransform(src[offset:], ref[offset:], &coefficients)
		for _, v := range coefficients {
			counts[min(abs(int32(v))>>3, int32(len(counts)-1))]++
		}
	}
	highest, last := 0, 0
	for i, count := range counts {
		if count > 0 {
			highest, last = max(highest, count), i
		}
	}
	if highest <= 1 {
		return 0
	}
	return 2 * maxComplexity * last / highest
}

// assignSegments finds groups of similar complexities (k-means algorithm), and gives a segment to each macroblock.
//
// Parameters:
//   - counts: the number of macroblocks for each complexity.
func (e *encoder) assignSegments(counts *[maxComplexity + 1]int) {
	lowest, highest := 0, maxComplexity
	for lowest < maxComplexity && counts[lowest] == 0 {
		lowest++
	}
	for highest > lowest && counts[highest] == 0 {
		highest--
	}
	n := e.numSegments
	var centers [maxSegments]int
	for i := range n {
		centers[i] = lowest + (2*i+1)*(highest-lowest)/(2*n)
	}

	var groups [maxComplexity + 1]uint8
	average := 0
	for range 6 {
		var sums, sizes [maxSegments]int
		group := 0
		for v := lowest; v <= highest; v++ {
			if counts[v] == 0 {
				continue
			}
			for group+1 < n && distance(v, centers[group+1]) < distance(v, centers[group]) {
				group++
			}
			groups[v] = uint8(group)
			sums[group] += v * counts[v]
			sizes[group] += counts[v]
		}
		moved, total := 0, 0
		average = 0
		for i := range n {
			if sizes[i] == 0 {
				continue
			}
			center := (sums[i] + sizes[i]/2) / sizes[i]
			moved += distance(center, centers[i])
			centers[i] = center
			average += center * sizes[i]
			total += sizes[i]
		}
		average = (average + total/2) / total
		if moved < 5 {
			break
		}
	}

	for i := range e.blocks {
		b := &e.blocks[i]
		b.segment = groups[b.complexity]
	}
	if n > 1 && e.o.SmoothSegments {
		e.smoothSegments()
	}

	low, high := centers[0], centers[0]
	for _, center := range centers[:n] {
		low, high = min(low, center), max(high, center)
	}
	size := max(high-low, 1)
	for i, center := range centers[:n] {
		e.segments[i].complexity = max(-127, min(255*(center-average)/size, 127))
		e.segments[i].filterability = max(0, min(255*(center-low)/size, 255))
	}
}

// distance returns the absolute difference of two values.
//
// Parameters:
//   - a, b: the values.
func distance(a, b int) int { return max(a-b, b-a) }

// smoothSegments moves a macroblock to the segment of most of its 8 neighbors.
func (e *encoder) smoothSegments() {
	const majority = 5
	w := e.width
	smooth := make([]uint8, len(e.blocks))
	for i := range e.blocks {
		smooth[i] = e.blocks[i].segment
		x, y := i%w, i/w
		if x == 0 || y == 0 || x == w-1 || y == e.height-1 {
			continue
		}
		var counts [maxSegments]int
		for _, offset := range [...]int{-w - 1, -w, -w + 1, -1, 1, w - 1, w, w + 1} {
			counts[e.blocks[i+offset].segment]++
		}
		for s, count := range counts {
			if count >= majority {
				smooth[i] = uint8(s)
			}
		}
	}
	for i := range e.blocks {
		e.blocks[i].segment = smooth[i]
	}
}
