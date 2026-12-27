// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2008, Jerome Fimes, Communications & Systemes <jerome.fimes@c-s.fr>
// Copyright (c) 2006-2007, Parvatha Elangovan
// Copyright (c) 2010-2011, Kaori Hagihara
// Copyright (c) 2011-2012, Centre National d'Etudes Spatiales (CNES), France
// Copyright (c) 2012, CS Systemes d'Information, France
// Copyright (c) 2017, IntoPIX SA
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/j2k.h

package openjpeg

// Limits of the format.
const (
	maxResolutions = 33
	maxBands       = 3*maxResolutions - 2
	maxComponents  = 16384
	maxLayers      = 65535
	maxTiles       = 65535
	maxCoordinate  = 1<<32 - 1
	maxPrecision   = 31 // The standard permits 38, but the C library has this limit.
)

// componentInfo describes a component of the picture, as in the SIZ marker.
type componentInfo struct {
	dx, dy    int // Distance between two samples on the reference grid.
	precision int // Number of bits of a sample.
	signed    bool
}

// sampleRange gives the smallest and the largest value of a sample.
func (c *componentInfo) sampleRange() (lo, hi int32) {
	if c.signed {
		return -1 << uint(c.precision-1), 1<<uint(c.precision-1) - 1
	}
	return 0, int32(1<<uint(c.precision) - 1)
}

// defaultShift gives the number that the decoder adds to each sample. The samples of an
// unsigned component are thus symmetrical about zero in the encoder.
func (c *componentInfo) defaultShift() int32 {
	if c.signed {
		return 0
	}
	return 1 << uint(c.precision-1)
}

// frameHeader is the data of the SIZ marker: the picture and its tiles on the
// reference grid.
type frameHeader struct {
	rect
	comps          []componentInfo
	tileX0, tileY0 int // Origin of the first tile.
	tileW, tileH   int
	tilesX, tilesY int // Number of tiles.
}

// tileRect gives the part of the picture that a tile contains.
//
// Parameters:
//   - n: the tile number.
func (f *frameHeader) tileRect(n int) rect {
	x := f.tileX0 + n%f.tilesX*f.tileW
	y := f.tileY0 + n/f.tilesX*f.tileH
	return rect{x, y, x + f.tileW, y + f.tileH}.intersect(f.rect)
}

// check tests the sizes, and calculates the number of tiles.
func (f *frameHeader) check() error {
	if f.empty() || f.x0 < 0 || f.y0 < 0 || f.x1 > maxCoordinate || f.y1 > maxCoordinate {
		return errorf("the picture area %d,%d - %d,%d is not correct", f.x0, f.y0, f.x1, f.y1)
	}
	if f.tileW < 1 || f.tileH < 1 || f.tileW > maxCoordinate || f.tileH > maxCoordinate {
		return errorf("the tile size %dx%d is not correct", f.tileW, f.tileH)
	}
	// The first tile must contain the first sample of the picture.
	if f.tileX0 < 0 || f.tileY0 < 0 || f.tileX0 > f.x0 || f.tileY0 > f.y0 ||
		f.tileX0+f.tileW <= f.x0 || f.tileY0+f.tileH <= f.y0 {
		return errorf("the tile origin %d,%d is not correct", f.tileX0, f.tileY0)
	}
	for i, c := range f.comps {
		if c.dx < 1 || c.dx > 255 || c.dy < 1 || c.dy > 255 {
			return errorf("component %d has the incorrect sample distance %dx%d", i, c.dx, c.dy)
		}
		if c.precision < 1 || c.precision > maxPrecision {
			return errorf("component %d has a precision of %d bits, but the limit is %d", i, c.precision, maxPrecision)
		}
	}
	f.tilesX = ceilDiv(f.x1-f.tileX0, f.tileW)
	f.tilesY = ceilDiv(f.y1-f.tileY0, f.tileH)
	if f.tilesX > maxTiles/f.tilesY {
		return errorf("%dx%d tiles are too many", f.tilesX, f.tilesY)
	}
	return nil
}

// Coding style bits of a tile (Scod).
const (
	stylePrecincts = 0x01
	styleSOP       = 0x02
	styleEPH       = 0x04
)

// quantStyle tells how the QCD and QCC markers give the quantisation steps.
type quantStyle uint8

const (
	quantNone     quantStyle = 0 // The reversible transform.
	quantDerived  quantStyle = 1 // One step. The steps of all bands come from it.
	quantExplicit quantStyle = 2 // One step for each band.
)

// stepSize is a quantisation step: 2^(range-exp) * (1 + mant/2048).
type stepSize struct{ exp, mant int }

// componentParams has the coding parameters of one component in one tile.
type componentParams struct {
	precincts      bool // The precinct sizes are in the marker.
	numRes         int  // Number of resolutions.
	blockW, blockH int  // Exponents of the size of the code blocks.
	blockStyle     uint8
	reversible     bool
	quant          quantStyle
	steps          [maxBands]stepSize
	guardBits      int
	roiShift       int
	// Exponents of the size of the precincts for each resolution.
	precW, precH [maxResolutions]int
	dcShift      int32
}

// deriveSteps calculates the steps of all bands from the step of the first band.
func (c *componentParams) deriveSteps() {
	for i := 1; i < maxBands; i++ {
		c.steps[i] = stepSize{exp: max(0, c.steps[0].exp-(i-1)/3), mant: c.steps[0].mant}
	}
}

// setStyle copies the parameters of a COD marker.
//
// Parameters:
//   - from: the parameters.
func (c *componentParams) setStyle(from *componentParams) {
	c.precincts, c.numRes, c.blockW, c.blockH = from.precincts, from.numRes, from.blockW, from.blockH
	c.blockStyle, c.reversible = from.blockStyle, from.reversible
	c.precW, c.precH = from.precW, from.precH
}

// setQuant copies the parameters of a QCD marker.
//
// Parameters:
//   - from: the parameters.
func (c *componentParams) setQuant(from *componentParams) {
	c.quant, c.guardBits, c.steps = from.quant, from.guardBits, from.steps
}

// Kinds of component transform (SGcod).
const (
	transformNone     = 0
	transformStandard = 1 // RCT or ICT on the first 3 components.
	transformCustom   = 2 // A matrix of the user (Part 2 of the standard).
)

// tileParams has the coding parameters of one tile.
type tileParams struct {
	style     uint8
	order     Progression
	layers    int
	transform int
	changes   []orderChange // Progression order changes.
	comps     []componentParams
}

// clone makes an independent copy.
func (t *tileParams) clone() tileParams {
	c := *t
	c.comps = append([]componentParams(nil), t.comps...)
	c.changes = append([]orderChange(nil), t.changes...)
	return c
}

// orderChange is one record of the POC marker.
type orderChange struct {
	res0, res1   int
	comp0, comp1 int
	layer1       int
	order        Progression
}
