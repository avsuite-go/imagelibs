// Package lossy compresses pictures to the format VP8. It is a port of the encoder of libwebp 1.6.0
// (https://chromium.googlesource.com/webm/libwebp), directories src/enc and src/dsp, and makes the same files.
//
// Copyright 2011 Google Inc. All Rights Reserved. The file LICENSE of the module has the license.
//
// The encoder divides the picture into macroblocks with 16x16 pixels. It predicts each macroblock from its neighbors, and
// stores the difference as coefficients of a cosine transform.
package lossy

import (
	"errors"

	"github.com/avsuite-go/imagelibs/webp/internal/yuv"
)

// maxSegments is the maximum number of segments.
const maxSegments = 4

// ErrTooLarge tells that a part of the compressed picture is too large for the format.
var ErrTooLarge = errors.New("webp: the picture is too large for the format VP8")

// Options controls the compression. The caller must check the ranges. The options have the same meaning as in the
// structure WebPConfig of libwebp.
type Options struct {
	Quality                float32 // From 0 to 100.
	TargetSize             int     // The size of the file in bytes, or 0.
	TargetPSNR             float32 // The signal-to-noise ratio in decibels, or 0. TargetSize is more important.
	Method                 int     // From 0 to 6.
	Segments               int     // The maximum number of segments, from 1 to 4.
	SpatialNoiseShaping    int     // From 0 to 100.
	FilterStrength         int     // From 0 to 100.
	FilterSharpness        int     // From 0 to 7.
	SimpleFilter           bool
	AutoFilter             bool // Find the best strength for the filter.
	Passes                 int  // From 1 to 10.
	MinQuality, MaxQuality int  // From 0 to 100.
	SmoothSegments         bool
	Partitions             int // The logarithm of the number of partitions, from 0 to 3.
	PartitionLimit         int // From 0 to 100.
	EmulateJPEGSize        bool
	LowMemory              bool
	Threads                bool
}

// encoder has the state of the compression.
type encoder struct {
	o             Options
	p             *yuv.Picture
	width, height int // The number of macroblocks.
	effort        effort

	blocks     []macroblock
	modes      []uint8 // The modes of all 4x4 blocks. The first row and the first column are outside of the picture.
	modeStride int
	topPixels  []byte        // The last row of the macroblocks above: Y, and then 8 pixels of U and V for each macroblock.
	topValues  []contexts    // The states of the macroblocks above.
	topErrors  []colorErrors // The errors of the macroblocks above, or nil.
	result     candidate     // The result for the current macroblock.

	complexity, colorComplexity int // The averages.
	segments                    [maxSegments]segment
	numSegments                 int
	segmentProbabilities        [3]uint8
	storeSegments               bool // The file has the segment of each macroblock.
	segmentCost                 int  // The cost to store them.
	baseQuantizer               int
	chromaDC, chromaAC          int // The differences of the quantizers for the colors.
	filterLevel, sharpness      int // The parameters of the filter.
	filterStatistics            *filterStatistics

	stats           *statistics
	recorder        recorder
	numSkipped      int // The number of macroblocks without coefficients.
	useSkip         bool
	skipProbability uint8
	maxHeader4      int   // The maximum cost of the modes for the 4x4 blocks of a macroblock.
	maxHeader       int64 // The maximum cost of the modes for a macroblock.
	partitions      []*boolWriter
}

// Encode compresses a picture and returns the contents of a chunk "VP8 ".
//
// Parameters:
//   - p: the picture.
//   - o: the options.
func Encode(p *yuv.Picture, o Options) ([]byte, error) {
	e := newEncoder(p, o)
	e.analyze()
	if e.effort >= effortScore && !o.LowMemory {
		e.partitions = e.partitions[:1]
		e.encodeTokens()
	} else {
		e.encodeDirect()
	}
	e.finishFilters()
	return e.assemble()
}

// newEncoder prepares the compression.
//
// Parameters:
//   - p, o: see Encode.
func newEncoder(p *yuv.Picture, o Options) *encoder {
	width, height := (p.Width+15)/16, (p.Height+15)/16
	e := &encoder{
		o: o, p: p, width: width, height: height, numSegments: o.Segments, stats: newStatistics(),
		blocks: make([]macroblock, width*height), modeStride: 4*width + 1,
		topPixels: make([]byte, 32*width), topValues: make([]contexts, width),
		segmentProbabilities: [3]uint8{255, 255, 255},
	}
	e.recorder.statistics = e.stats
	e.modes = make([]uint8, e.modeStride*(4*height+1))
	switch {
	case o.Method >= 6:
		e.effort = effortTrellisFull
	case o.Method >= 5:
		e.effort = effortTrellis
	case o.Method >= 3:
		e.effort = effortScore
	}
	// Quantizers with a high quality do not cause visible errors in the colors.
	if o.Quality <= 98 || o.Passes > 1 {
		e.topErrors = make([]colorErrors, width)
	}
	if o.AutoFilter {
		e.filterStatistics = new(filterStatistics)
	}
	limit := 100 - o.PartitionLimit
	e.maxHeader4 = 256 * 16 * 16 * (limit * limit) / (100 * 100)
	e.maxHeader = 256 * 510 * 8 * 1024 / int64(len(e.blocks))
	for range 1 << o.Partitions {
		e.partitions = append(e.partitions, newBoolWriter(len(e.blocks)*8>>o.Partitions))
	}
	return e
}
