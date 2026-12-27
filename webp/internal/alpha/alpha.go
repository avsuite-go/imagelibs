// Package alpha compresses the transparency of a lossy picture.
//
// Ported from libwebp 1.6.0: src/enc/alpha_enc.c, src/dsp/filters.c, src/utils/{filters,quant_levels}_utils.c. The result
// is equal, byte for byte.
// Copyright 2011 Google Inc. All Rights Reserved.
package alpha

import (
	"github.com/avsuite-go/imagelibs/webp/internal/lossless"
)

// Filtering selects the filters to try. A filter replaces each value by the difference from its neighbors.
type Filtering int

// These are the values of Filtering.
const (
	FilterNone Filtering = iota
	FilterFast           // Estimate the best filter.
	FilterBest           // Try all filters.
)

// The numbers of the filters in the format.
const (
	noFilter = iota
	horizontalFilter
	verticalFilter
	gradientFilter
	numFilters
)

// Options controls the compression.
type Options struct {
	Quality      int  // From 0 to 100. A value below 100 decreases the number of different values.
	Uncompressed bool // Store the values without compression.
	Filtering    Filtering
	Method       int // The effort, from 0 to 6.
}

// Encode compresses a plane. It returns the contents of a chunk "ALPH".
//
// Parameters:
//   - plane: the values.
//   - stride: the number of bytes from one row to the next.
//   - width, height: the size.
//   - o: the options.
func Encode(plane []byte, stride, width, height int, o Options) []byte {
	p := picture{width: width, height: height, pix: make([]byte, width*height)}
	for y := range height {
		copy(p.pix[y*width:][:width], plane[y*stride:])
	}
	if o.Quality < 100 {
		levels := 2 + o.Quality/5
		if o.Quality > 70 {
			levels = 16 + (o.Quality-70)*8
		}
		reduceLevels(p.pix, levels)
	}
	if o.Uncompressed {
		o.Filtering = FilterNone
	}
	var best []byte
	for filter, try := range p.filters(&o) {
		if !try {
			continue
		}
		if result := p.encode(filter, &o); best == nil || len(result) < len(best) {
			best = result
		}
	}
	return best
}

// picture has the values without space between the rows.
type picture struct {
	width, height int
	pix           []byte
}

// filters selects the filters to try.
//
// Parameters:
//   - o: the options.
func (p *picture) filters(o *Options) (try [numFilters]bool) {
	switch o.Filtering {
	case FilterNone:
		try[noFilter] = true
	case FilterBest:
		return [numFilters]bool{true, true, true, true}
	default:
		var isUsed [256]bool
		count := 0
		for _, v := range p.pix {
			if !isUsed[v] {
				isUsed[v] = true
				count++
			}
		}
		try[noFilter] = o.Method > 3 || count > 192
		if count <= 16 {
			try[noFilter] = true
		} else {
			try[p.estimateFilter()] = true
		}
	}
	return try
}

// predictGradient estimates a value from its neighbors.
//
// Parameters:
//   - left, top, corner: the neighbors.
func predictGradient(left, top, corner byte) byte {
	return byte(max(0, min(int(left)+int(top)-int(corner), 255)))
}

// estimateFilter finds the filter that gives the smallest differences. It looks at a quarter of the values.
func (p *picture) estimateFilter() int {
	var occurs [numFilters][16]bool
	for y := 2; y < p.height-1; y += 2 {
		row, top := p.pix[y*p.width:][:p.width], p.pix[(y-1)*p.width:][:p.width]
		average := int(row[0])
		for x := 2; x < p.width-1; x += 2 {
			v := int(row[x])
			predictions := [numFilters]int{
				noFilter: average, horizontalFilter: int(row[x-1]), verticalFilter: int(top[x]),
				gradientFilter: int(predictGradient(row[x-1], top[x], top[x-1])),
			}
			for filter, prediction := range predictions {
				occurs[filter][max(v-prediction, prediction-v)>>4] = true
			}
			average = (3*average + v + 2) >> 2
		}
	}
	best, bestScore := noFilter, 0
	for filter, bins := range occurs {
		score := 0
		for i, b := range bins {
			if b {
				score += i
			}
		}
		if filter == 0 || score < bestScore {
			best, bestScore = filter, score
		}
	}
	return best
}

// applyFilter returns the differences between the values and their predictions.
//
// Parameters:
//   - filter: the number of the filter.
func (p *picture) applyFilter(filter int) []byte {
	if filter == noFilter {
		return p.pix
	}
	w := p.width
	out := make([]byte, len(p.pix))
	out[0] = p.pix[0]
	for x := 1; x < w; x++ {
		out[x] = p.pix[x] - p.pix[x-1]
	}
	for y := 1; y < p.height; y++ {
		row, top, dst := p.pix[y*w:][:w], p.pix[(y-1)*w:][:w], out[y*w:][:w]
		dst[0] = row[0] - top[0]
		for x := 1; x < w; x++ {
			switch filter {
			case horizontalFilter:
				dst[x] = row[x] - row[x-1]
			case verticalFilter:
				dst[x] = row[x] - top[x]
			default:
				dst[x] = row[x] - predictGradient(row[x-1], top[x], top[x-1])
			}
		}
	}
	return out
}

// encode compresses the values with one filter.
//
// Parameters:
//   - filter: the number of the filter.
//   - o: the options.
func (p *picture) encode(filter int, o *Options) []byte {
	const compressed, reducedLevels = 1, 1 << 4
	header := byte(filter << 2)
	if o.Quality < 100 {
		header |= reducedLevels
	}
	data := p.applyFilter(filter)
	if !o.Uncompressed {
		// The format has the values in the green channel.
		green := &lossless.Picture{Width: p.width, Height: p.height, Pix: make([]uint32, len(data))}
		for i, v := range data {
			green.Pix[i] = uint32(v) << 8
		}
		quality := 8 * o.Method
		if o.Quality == 100 && o.Method == 6 {
			quality = 100
		}
		result := lossless.EncodeStream(green, lossless.Options{
			Quality: float32(quality), Method: o.Method, NearLossless: 100, Exact: true,
		})
		if len(result) <= len(data) {
			data = result
			header |= compressed
		}
	}
	return append([]byte{header}, data...)
}

// reduceLevels decreases the number of different values (k-means algorithm).
//
// Parameters:
//   - pix: the values to change.
//   - levels: the maximum number of different values.
func reduceLevels(pix []byte, levels int) {
	var counts [256]int
	for _, v := range pix {
		counts[v]++
	}
	numUsed, lowest, highest := 0, 255, 0
	for v, count := range counts {
		if count > 0 {
			numUsed++
			lowest, highest = min(lowest, v), v
		}
	}
	if numUsed <= levels {
		return
	}
	centers := make([]float64, levels) // The first and the last center do not move.
	for i := range centers {
		centers[i] = float64(lowest) + float64(float64(highest-lowest)*float64(i))/float64(levels-1)
	}
	var groups [256]int // The center for each value.
	previousError := 1e38
	for range 6 {
		sums, sizes := make([]float64, levels), make([]float64, levels)
		group := 0
		for v := lowest; v <= highest; v++ {
			for group < levels-1 && float64(2*v) > centers[group]+centers[group+1] {
				group++
			}
			sums[group] += float64(v * counts[v])
			sizes[group] += float64(counts[v])
			groups[v] = group
		}
		for i := 1; i < levels-1; i++ {
			if sizes[i] > 0 {
				centers[i] = sums[i] / sizes[i]
			}
		}
		sum := 0.0
		for v := lowest; v <= highest; v++ {
			d := float64(v) - centers[groups[v]]
			sum += float64(float64(float64(counts[v])*d) * d)
		}
		if previousError-sum < 1e-4*float64(len(pix)) {
			break
		}
		previousError = sum
	}
	for i, v := range pix {
		pix[i] = byte(centers[groups[v]] + 0.5)
	}
}
