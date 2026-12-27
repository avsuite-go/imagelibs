// Package lossless writes pictures in the format VP8L, which keeps all pixels exact. It also compresses the alpha
// channel of lossy pictures.
//
// Ported from libwebp 1.6.0: src/enc/{vp8l,backward_references,backward_references_cost,histogram,near_lossless,
// predictor}_enc.c, src/dsp/{lossless,lossless_enc}.c and src/utils/{bit_writer,color_cache,huffman_encode,palette}.c.
// The result is equal, byte for byte.
// Copyright 2011-2023 Google Inc. All Rights Reserved.
package lossless

import (
	"runtime"
	"slices"
	"sync"
)

// The transforms of the format. The decoder reverses them.
const (
	predictorTransform = iota
	crossColorTransform
	subtractGreenTransform
	paletteTransform
)

const (
	signature         = 0x2f
	maximumHistograms = 2600    // The maximum number of tiles for histograms.
	maximumPredictors = 1 << 14 // The maximum number of tiles for predictors.
)

// Options controls the compression.
type Options struct {
	Quality      float32 // The effort, from 0 to 100.
	Method       int     // The effort, from 0 for the fastest method to 6.
	NearLossless int     // 100 keeps all pixels exact. A smaller value permits changes that are difficult to see.
	Exact        bool    // Keep the colors of transparent pixels.
	Threads      bool    // Use more than one goroutine.
}

// Encode compresses a picture. It returns the contents of a VP8L chunk.
//
// Parameters:
//   - p: the picture, which must have at least 1 pixel. The function does not change it.
//   - o: the options, which must be in their range.
func Encode(p *Picture, o Options) []byte {
	w := &bitWriter{buf: []byte{signature}}
	w.put(uint32(p.Width-1), 14)
	w.put(uint32(p.Height-1), 14)
	hasAlpha := uint32(0)
	if slices.ContainsFunc(p.Pix, func(color uint32) bool { return color>>24 != 0xff }) {
		hasAlpha = 1
	}
	w.put(hasAlpha, 1)
	w.put(0, 3) // The version.
	return encodeStream(w, p, o)
}

// EncodeStream compresses a picture without the header with its size, as the alpha channel of a lossy picture needs.
//
// Parameters:
//   - p, o: see Encode.
func EncodeStream(p *Picture, o Options) []byte { return encodeStream(new(bitWriter), p, o) }

// encodeStream adds the compressed pixels to a header.
//
// Parameters:
//   - header: the header.
//   - p, o: see Encode.
func encodeStream(header *bitWriter, p *Picture, o Options) []byte {
	a := analyze(p, o)
	results := make([]*bitWriter, len(a.attempts))
	workers := 1
	if o.Threads {
		workers = min(runtime.GOMAXPROCS(0), len(a.attempts))
	}
	next := make(chan int, len(a.attempts))
	for i := range a.attempts {
		next <- i
	}
	close(next)
	var group sync.WaitGroup
	for range workers {
		group.Go(func() {
			e := &encoder{analysis: a, picture: p, options: o, isFast: o.Method == 0, quality: int(o.Quality)}
			for i := range next {
				results[i] = e.try(header, a.attempts[i])
			}
		})
	}
	group.Wait()
	best := slices.MinFunc(results, func(a, b *bitWriter) int { return a.size() - b.size() })
	return best.finish()
}

// attempt is one combination of transforms to try.
type attempt struct {
	order         paletteOrder // Or noPalette.
	subtractGreen bool
	predict       bool // Use the predictors, and the cross-color transform if it is useful.
}

// analysis has the data that all attempts use.
type analysis struct {
	palette       []uint32 // The colors in increasing order, or nil if there are too many.
	attempts      []attempt
	methods       []method // The methods to find copies. The encoder tries each one.
	withoutCache  bool     // Try each method with and without a color cache.
	onlyGreen     bool     // The red and blue channels have only the value 0 after the transforms.
	histogramBits int      // The logarithm of the size of the tiles for histograms.
	transformBits int      // The logarithm of the size of the tiles for transforms.
}

// limitBits selects the size of tiles so that their number is not too large, and more than 1 if possible.
//
// Parameters:
//   - width, height: the size of the picture.
//   - bits: the logarithm of the preferred size.
//   - minimum: the minimum for the result.
//   - maximumTiles: the maximum number of tiles.
func limitBits(width, height, bits, minimum, maximumTiles int) int {
	quantity := func(bits int) int { return tiles(width, bits) * tiles(height, bits) }
	bits = min(max(bits, minimum), maximumTileBits)
	for bits < maximumTileBits && quantity(bits) > maximumTiles {
		bits++
	}
	if quantity(bits) == 1 {
		for bits > minimum && quantity(bits-1) == 1 {
			bits--
		}
	}
	return bits
}

// analyze selects the attempts for a picture.
//
// Parameters:
//   - p: the picture.
//   - o: the options.
func analyze(p *Picture, o Options) *analysis {
	a := &analysis{palette: paletteOf(p), methods: []method{matchMethod | runMethod}}
	hasPalette := a.palette != nil

	a.histogramBits = 7 - o.Method
	if hasPalette {
		a.histogramBits = 9 - o.Method
	}
	a.histogramBits = limitBits(p.Width, p.Height, a.histogramBits, minimumTileBits, maximumHistograms)
	a.transformBits = min(a.histogramBits, 5)
	if o.Method < 4 {
		a.transformBits = min(a.histogramBits, 6)
	} else if o.Method > 4 {
		a.transformBits = min(a.histogramBits, 4)
	}

	if o.Method == 0 {
		a.attempts = []attempt{{subtractGreen: true, predict: true}}
		if hasPalette {
			a.attempts = []attempt{{order: increasingOrder}}
		}
		return a
	}
	if hasPalette && len(a.palette) <= 16 {
		a.methods = append(a.methods, nearMethod)
	}
	best, onlyGreen := bestAttempt(p, a.palette, a.transformBits)
	a.onlyGreen = onlyGreen
	switch {
	case o.Method == 6 && o.Quality == 100:
		a.withoutCache = true
		a.attempts = []attempt{{}, {predict: true}, {subtractGreen: true}, {subtractGreen: true, predict: true}}
		if hasPalette {
			a.attempts = append(a.attempts, attempt{order: smallDeltas}, attempt{order: neighborOrder},
				attempt{order: smallDeltas, predict: true}, attempt{order: neighborOrder, predict: true})
		}
	case o.Method == 5 && o.Quality >= 75:
		a.withoutCache = true
		a.attempts = []attempt{best}
		if best.order != noPalette {
			a.attempts = append(a.attempts, attempt{order: best.order, predict: true})
		}
	default:
		a.attempts = []attempt{best}
	}
	return a
}

// bestAttempt estimates the sizes and returns the best attempt.
//
// Parameters:
//   - p: the picture.
//   - palette: its colors, or nil.
//   - bits: the logarithm of the size of the tiles for transforms.
//
// It returns also whether the red and blue channels have only the value 0 after the transforms.
func bestAttempt(p *Picture, palette []uint32, bits int) (best attempt, onlyGreen bool) {
	if palette != nil && len(palette) <= 16 {
		return attempt{order: smallDeltas}, true // A pixel can contain more than one index, which is always better.
	}

	// The distributions for the attempts without a palette, and of a hash of the colors.
	attempts := [...]attempt{{}, {predict: true}, {subtractGreen: true}, {subtractGreen: true, predict: true}}
	var histograms [len(attempts)]pixelHistogram
	var hashes [256]uint32
	previous := p.Pix[0]
	for i, color := range p.Pix {
		difference := subPixels(color, previous)
		previous = color
		if difference == 0 || i >= p.Width && color == p.Pix[i-p.Width] {
			continue
		}
		pixels := [...]uint32{color, difference, color, difference}
		subtractGreen(pixels[2:])
		for k := range histograms {
			histograms[k].add(pixels[k : k+1])
		}
		hashes[uint32((uint64(color)+uint64(color>>19))*0x39c5fba7)>>24]++
	}

	numTiles := uint64(tiles(p.Width, bits) * tiles(p.Height, bits))
	costs := make([]uint64, len(attempts), len(attempts)+1)
	for k := range histograms {
		h := &histograms[k]
		if attempts[k].predict {
			// A difference of 0 is probable, but the loop does not count it.
			for channel := range h {
				h[channel][0]++
			}
		}
		for channel := range h {
			costs[k] += bitsEntropy(h[channel][:])
		}
	}
	// The transforms need space for the data of each tile.
	costs[1] += numTiles * uint64(fastLog2(numPredictors))
	costs[3] += numTiles * uint64(fastLog2(24))
	if palette != nil {
		costs = append(costs, bitsEntropy(hashes[:])+uint64(len(palette)*8)<<precisionBits)
	}

	k := slices.Index(costs, slices.Min(costs))
	if k == len(attempts) {
		best, k = attempt{order: smallDeltas}, 0
	} else {
		best = attempts[k]
	}
	const red, blue = 1, 3
	onlyGreen = true
	for v := 1; v < 256; v++ {
		if histograms[k][red][v]|histograms[k][blue][v] != 0 {
			onlyGreen = false
		}
	}
	return best, onlyGreen
}

// encoder performs attempts. It keeps memory that all attempts can use.
type encoder struct {
	*analysis
	picture *Picture
	options Options
	isFast  bool
	quality int

	tokenizer, tileTokenizer tokenizer
	huffman                  huffmanBuilder
	pixels                   []uint32
}

// try compresses the picture with one combination of transforms.
//
// Parameters:
//   - header: the start of the result.
//   - t: the transforms.
func (e *encoder) try(header *bitWriter, t attempt) *bitWriter {
	w := new(bitWriter)
	w.copyFrom(header)
	width, height := e.picture.Width, e.picture.Height
	maximumCache := maxCacheBits
	nearLossless := e.options.NearLossless
	switch {
	case t.order != noPalette:
		palette := t.order.sort(e.picture, e.palette)
		e.storePalette(w, palette)
		e.pixels, width = mapToPalette(e.picture, palette, e.pixels)
		maximumCache = floorLog2(len(palette)) + 1
		nearLossless = 100
	case nearLossless < 100 && !t.predict:
		e.pixels = append(e.pixels[:0], roundPixels(e.picture, nearLossless).Pix...)
	default:
		e.pixels = append(e.pixels[:0], e.picture.Pix...)
	}

	if t.subtractGreen {
		startTransform(w, subtractGreenTransform)
		subtractGreen(e.pixels)
	}
	if t.predict {
		maximum := limitBits(width, height, e.transformBits, minimumTileBits, maximumPredictors)
		minimum := limitBits(width, height, maximum-2*max(e.options.Method-4, 0), minimumTileBits, maximumPredictors)
		modes, bits := applyPredictors(e.pixels, width, height, predictorOptions{
			minimumBits: minimum, maximumBits: maximum, isFast: e.isFast, maximumStep: 1 << stepBits(nearLossless),
			isExact: e.options.Exact, noGreen: t.subtractGreen,
		})
		startTransform(w, predictorTransform)
		e.storeTiles(w, modes, width, height, bits)
		if !e.isFast && t.order == noPalette && !e.onlyGreen {
			factors, bits := applyCrossColor(e.pixels, width, height, e.transformBits, e.quality)
			startTransform(w, crossColorTransform)
			e.storeTiles(w, factors, width, height, bits)
		}
	}
	w.put(0, 1) // There are no more transforms.
	return e.storePixels(w, e.pixels[:width*height], width, height, maximumCache)
}

// startTransform writes the header of a transform.
//
// Parameters:
//   - w: the destination.
//   - transform: the number of the transform.
func startTransform(w *bitWriter, transform uint32) {
	w.put(1, 1)
	w.put(transform, 2)
}

// storeTiles writes the data of each tile of a transform.
//
// Parameters:
//   - w: the destination.
//   - values: the data of each tile as a pixel.
//   - width, height: the size of the picture.
//   - bits: the logarithm of the size of a tile.
func (e *encoder) storeTiles(w *bitWriter, values []uint32, width, height, bits int) {
	w.put(uint32(bits-minimumTileBits), 3)
	e.storeSimple(w, &e.tokenizer, values, tiles(width, bits), e.quality)
}

// storePalette writes the colors of a palette.
//
// Parameters:
//   - w: the destination.
//   - palette: the colors.
func (e *encoder) storePalette(w *bitWriter, palette []uint32) {
	const quality = 20
	if len(palette) > 17 && palette[len(palette)-1] == 0 {
		palette = palette[:len(palette)-1] // The decoder uses 0 for colors that the file does not contain.
	}
	startTransform(w, paletteTransform)
	w.put(uint32(len(palette)-1), 8)
	differences := make([]uint32, len(palette))
	previous := uint32(0)
	for i, color := range palette {
		differences[i] = subPixels(color, previous)
		previous = color
	}
	e.storeSimple(w, &e.tokenizer, differences, len(palette), quality)
}

// storeSimple writes a small picture. It uses only one histogram and no color cache.
//
// Parameters:
//   - w: the destination.
//   - t: the memory for the tokens.
//   - pixels: the picture.
//   - width: its width.
//   - quality: the effort, from 0 to 100.
func (e *encoder) storeSimple(w *bitWriter, t *tokenizer, pixels []uint32, width, quality int) {
	t.findMatches(pixels, width, quality, e.isFast)
	tokens := t.tokenize(pixels, width, tokenizeOptions{quality: quality, methods: matchMethod | runMethod})[0].tokens
	h := histogramOf(tokens, 0)
	w.put(0, 1) // There is no color cache.
	codes := e.buildCodes(h)
	e.storeCodes(w, &codes)
	storeTokens(w, tokens, width, 0, []uint32{0}, []channelCodes{codes})
}

// channelCodes has the Huffman codes of a histogram.
type channelCodes [numChannels]huffmanCode

// buildCodes makes the Huffman codes for a histogram. It changes the histogram.
//
// Parameters:
//   - h: the histogram.
func (e *encoder) buildCodes(h *histogram) (codes channelCodes) {
	for c, counts := range h.counts {
		codes[c] = e.huffman.build(counts, maxCodeLength)
	}
	return codes
}

// storeCodes writes the Huffman codes of a histogram, and makes the codes ready for the tokens.
//
// Parameters:
//   - w: the destination.
//   - codes: the codes.
func (e *encoder) storeCodes(w *bitWriter, codes *channelCodes) {
	for c := range codes {
		e.huffman.store(w, codes[c])
		codes[c].clearIfTrivial()
	}
}

// storeTokens writes the tokens of a picture.
//
// Parameters:
//   - w: the destination.
//   - tokens: the tokens.
//   - width: the width of the picture.
//   - bits: the logarithm of the size of the tiles, or 0 if there is only one tile.
//   - symbols: the index of the codes for each tile.
//   - codes: the Huffman codes.
func storeTokens(w *bitWriter, tokens []token, width, bits int, symbols []uint32, codes []channelCodes) {
	columns := tiles(width, bits)
	c := &codes[symbols[0]]
	x, y := 0, 0
	for _, t := range tokens {
		if bits > 0 {
			c = &codes[symbols[(y>>bits)*columns+x>>bits]]
		}
		switch t.kind {
		case literalToken:
			c[greenChannel].put(w, int(t.value>>8&0xff))
			c[redChannel].put(w, int(t.value>>16&0xff))
			c[blueChannel].put(w, int(t.value&0xff))
			c[alphaChannel].put(w, int(t.value>>24))
		case cacheToken:
			c[greenChannel].put(w, firstCacheCode+int(t.value))
		case copyToken:
			storePrefixed(w, &c[greenChannel], firstLengthCode, int(t.length))
			storePrefixed(w, &c[distanceChannel], 0, int(t.value))
		}
		for x += int(t.length); x >= width; x -= width {
			y++
		}
	}
}

// storePrefixed writes a length or a distance.
//
// Parameters:
//   - w: the destination.
//   - code: the Huffman code.
//   - first: the symbol of the first prefix code.
//   - v: the length or the distance.
func storePrefixed(w *bitWriter, code *huffmanCode, first, v int) {
	p := prefixOf(v)
	code.put(w, first+int(p.code))
	w.put(p.extraValue(v), int(p.extraBits))
}

// storePixels writes the picture after the transforms.
//
// Parameters:
//   - w: the start of the result.
//   - pixels: the picture.
//   - width, height: its size.
//   - maximumCache: the logarithm of the maximum size of the color cache.
//
// It returns the smallest result.
func (e *encoder) storePixels(w *bitWriter, pixels []uint32, width, height, maximumCache int) *bitWriter {
	results := newSmallest(w)
	e.tokenizer.findMatches(pixels, width, e.quality, e.isFast)
	for _, m := range e.methods {
		lists := e.tokenizer.tokenize(pixels, width, tokenizeOptions{
			quality: e.quality, methods: m, maximumCache: maximumCache, withoutCache: e.withoutCache, isFast: e.isFast,
		})
		if len(lists) > 1 && lists[0].cacheBits == 0 {
			lists = lists[:1] // Both lists are the same.
		}
		for _, l := range lists {
			results.reset(w)
			e.storeWithHistograms(w, l, width, height)
			results.offer(w)
		}
	}
	return &results.best
}

// storeWithHistograms writes a picture with a histogram for each tile.
//
// Parameters:
//   - w: the destination.
//   - l: the tokens.
//   - width, height: the size of the picture.
func (e *encoder) storeWithHistograms(w *bitWriter, l *tokenList, width, height int) {
	if l.cacheBits > 0 {
		w.put(1, 1)
		w.put(uint32(l.cacheBits), 4)
	} else {
		w.put(0, 1)
	}
	bits := e.histogramBits
	set, symbols := selectHistograms(l.tokens, width, height, bits, l.cacheBits, e.quality, e.isFast)
	set = set[:slices.Max(symbols)+1]
	if len(set) == 1 {
		w.put(0, 1)
		bits = 0
	} else {
		w.put(1, 1)
		symbols, bits = shrinkTiles(symbols, width, height, bits)
		w.put(uint32(bits-minimumTileBits), 3)
		tilePixels := make([]uint32, len(symbols))
		for i, symbol := range symbols {
			tilePixels[i] = symbol << 8
		}
		e.storeSimple(w, &e.tileTokenizer, tilePixels, tiles(width, bits), e.quality)
	}
	codes := make([]channelCodes, len(set))
	for i, h := range set {
		codes[i] = e.buildCodes(h)
		e.storeCodes(w, &codes[i])
	}
	storeTokens(w, l.tokens, width, bits, symbols, codes)
}
