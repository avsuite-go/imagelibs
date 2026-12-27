package lossy

const (
	numFilterLevels = 64
	maxEdge         = 64 // Higher edges need the same filter as this height minus 1.
)

// filterStrengthFor returns the smallest strength of the filter that removes an edge.
//
// Parameters:
//   - sharpness: the sharpness of the filter, from 0 to 7.
//   - height: the difference of the pixels at the edge.
func filterStrengthFor(sharpness, height int) int {
	return int(filterLevels[sharpness][min(height, maxEdge-1)])
}

// innerLevel returns the limit for the differences of neighbor pixels (RFC 6386, section 15.2).
//
// Parameters:
//   - sharpness: the sharpness of the filter, from 0 to 7.
//   - level: the strength of the filter.
func innerLevel(sharpness, level int) int {
	if sharpness > 0 {
		level >>= 1
		if sharpness > 4 {
			level >>= 1
		}
		level = min(level, 9-sharpness)
	}
	return max(level, 1)
}

// clamp returns a value that is not outside of a range.
//
// Parameters:
//   - v: the value.
//   - low, high: the range.
func clamp(v, low, high int32) int32 { return max(low, min(v, high)) }

// edgeFilter removes edges between 4x4 blocks.
type edgeFilter struct {
	limit, inner, variance int32 // The limits for the edge, for neighbor pixels, and for the narrow filter.
}

// needsFilter tells if an edge is so small that it comes from the compression.
//
// Parameters:
//   - p: the pixels.
//   - i: the position of the first pixel after the edge.
//   - step: the distance between two pixels across the edge.
func (f *edgeFilter) needsFilter(p []byte, i, step int) bool {
	p1, p0, q0, q1 := int32(p[i-2*step]), int32(p[i-step]), int32(p[i]), int32(p[i+step])
	return 4*abs(p0-q0)+abs(p1-q1) <= f.limit
}

// isSmooth tells if the pixels on each side of an edge are similar.
//
// Parameters:
//   - p, i, step: see needsFilter.
func (f *edgeFilter) isSmooth(p []byte, i, step int) bool {
	for n := -4; n < 3; n++ {
		if n != -1 && abs(int32(p[i+n*step])-int32(p[i+(n+1)*step])) > f.inner {
			return false
		}
	}
	return true
}

// narrow changes the two pixels at an edge.
//
// Parameters:
//   - p, i, step: see needsFilter.
func (f *edgeFilter) narrow(p []byte, i, step int) {
	p1, p0, q0, q1 := int32(p[i-2*step]), int32(p[i-step]), int32(p[i]), int32(p[i+step])
	a := 3*(q0-p0) + clamp(p1-q1, -128, 127)
	p[i-step] = clip8(p0 + clamp((a+3)>>3, -16, 15))
	p[i] = clip8(q0 - clamp((a+4)>>3, -16, 15))
}

// wide changes the four pixels at an edge.
//
// Parameters:
//   - p, i, step: see needsFilter.
func (f *edgeFilter) wide(p []byte, i, step int) {
	p1, p0, q0, q1 := int32(p[i-2*step]), int32(p[i-step]), int32(p[i]), int32(p[i+step])
	a := 3 * (q0 - p0)
	a1, a2 := clamp((a+4)>>3, -16, 15), clamp((a+3)>>3, -16, 15)
	a3 := (a1 + 1) >> 1
	p[i-2*step] = clip8(p1 + a3)
	p[i-step] = clip8(p0 + a2)
	p[i] = clip8(q0 - a1)
	p[i+step] = clip8(q1 - a3)
}

// filterPlane filters the edges inside a macroblock.
//
// Parameters:
//   - p: the pixels.
//   - size: the width and the height.
//   - simple: use the simple filter.
func (f *edgeFilter) filterPlane(p []byte, size int, simple bool) {
	// The first pass filters vertical edges and the second pass horizontal edges.
	for _, d := range [...]struct{ across, along int }{{1, rowSize}, {rowSize, 1}} {
		for edge := 4; edge < size; edge += 4 {
			for n := range size {
				i := edge*d.across + n*d.along
				if !f.needsFilter(p, i, d.across) {
					continue
				}
				if simple {
					f.narrow(p, i, d.across)
				} else if f.isSmooth(p, i, d.across) {
					p1, p0 := int32(p[i-2*d.across]), int32(p[i-d.across])
					q0, q1 := int32(p[i]), int32(p[i+d.across])
					if abs(p1-p0) > f.variance || abs(q1-q0) > f.variance {
						f.narrow(p, i, d.across)
					} else {
						f.wide(p, i, d.across)
					}
				}
			}
		}
	}
}

// filterOutput writes a filtered copy of the output to the second buffer.
//
// Parameters:
//   - level: the strength of the filter.
func (c *cursor) filterOutput(level int) {
	*c.spare = *c.output
	inner := innerLevel(c.e.o.FilterSharpness, level)
	f := edgeFilter{limit: int32(2*(2*level+inner) + 1), inner: int32(inner)}
	if level >= 40 {
		f.variance = 2
	} else if level >= 15 {
		f.variance = 1
	}
	f.filterPlane(c.spare[planeY:], 16, c.e.o.SimpleFilter)
	if !c.e.o.SimpleFilter {
		f.filterPlane(c.spare[planeU:], 8, false)
		f.filterPlane(c.spare[planeV:], 8, false)
	}
}

// similarity returns the sum of the structural similarity (SSIM) for the pixels of an area.
//
// Parameters:
//   - a, b: the two versions of the area.
//   - size: the width and the height.
//   - margin: the number of pixels at each edge that do not count.
func similarity(a, b []byte, size, margin int) (sum float64) {
	for y := margin; y < size-margin; y++ {
		for x := margin; x < size-margin; x++ {
			sum += similarityAt(a, b, x, y, size)
		}
	}
	return sum
}

// similarityAt returns the structural similarity around a pixel, from 0 to 1.
//
// Parameters:
//   - a, b, size: see similarity.
//   - x, y: the pixel.
func similarityAt(a, b []byte, x, y, size int) float64 {
	const radius = 3
	weights := [2*radius + 1]uint32{1, 2, 3, 4, 3, 2, 1}
	var count, sumA, sumB, squaresA, squaresB, products uint32
	for j := max(y-radius, 0); j <= min(y+radius, size-1); j++ {
		rowA, rowB := a[j*rowSize:][:size], b[j*rowSize:][:size]
		for i := max(x-radius, 0); i <= min(x+radius, size-1); i++ {
			w := weights[i-x+radius] * weights[j-y+radius]
			p, q := uint32(rowA[i]), uint32(rowB[i])
			count += w
			sumA += w * p
			sumB += w * q
			squaresA += w * p * p
			squaresB += w * q * q
			products += w * p * q
		}
	}
	n, sa, sb := uint64(count), uint64(sumA), uint64(sumB)
	if sa*sa+sb*sb < 64*n*n {
		return 1 // The area is too dark.
	}
	covariance := max(int64(uint64(products)*n)-int64(sa*sb), 0)
	variances := uint64(squaresA)*n - sa*sa + uint64(squaresB)*n - sb*sb
	numerator := (2*sa*sb + 20*n*n) * ((2*uint64(covariance) + 60*n*n) >> 8)
	denominator := (sa*sa + sb*sb + 20*n*n) * ((variances + 60*n*n) >> 8)
	return float64(numerator) / float64(denominator)
}

// filterStatistics has the similarity of the filtered picture with the source, for each segment and level.
type filterStatistics [maxSegments][numFilterLevels]float64

// tryFilters compares the filter levels near the current level.
func (c *cursor) tryFilters() {
	b, s := c.block(), c.segment()
	if c.e.filterStatistics == nil || b.is16 && b.skip {
		return
	}
	sums := &c.e.filterStatistics[b.segment]
	measure := func(p *[bufferSize]byte) float64 {
		// The order of these additions changes the result.
		sum := similarity(c.input[planeY:], p[planeY:], 16, 3)
		for x := 1; x < 7; x++ {
			for y := 1; y < 7; y++ {
				sum += similarityAt(c.input[planeU:], p[planeU:], x, y, 8)
				sum += similarityAt(c.input[planeV:], p[planeV:], x, y, 8)
			}
		}
		return sum
	}
	sums[0] += measure(c.output)
	step := 4
	if 2*s.quantizer < 4 {
		step = 1
	}
	for d := -s.quantizer; d <= s.quantizer; d += step {
		if level := s.filterStrength + d; level > 0 && level < numFilterLevels {
			c.filterOutput(level)
			sums[level] += measure(c.spare)
		}
	}
}

// finishFilters selects the final strength of the filter for each segment.
func (e *encoder) finishFilters() {
	if e.filterStatistics != nil {
		for i := range e.segments {
			sums := &e.filterStatistics[i]
			best, level := float64(1.00001*sums[0]), 0 // The filter must be better than no filter.
			for n, v := range sums {
				if n > 0 && v > best {
					best, level = v, n
				}
			}
			e.segments[i].filterStrength = level
		}
		return
	}
	if e.o.FilterStrength == 0 {
		return
	}
	e.filterLevel = 0
	for i := range e.segments {
		s := &e.segments[i]
		height := s.maxEdge * int(s.dc.q[1]) >> 3
		s.filterStrength = max(s.filterStrength, filterStrengthFor(e.sharpness, height))
		e.filterLevel = max(e.filterLevel, s.filterStrength)
	}
}
