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
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/j2k.c

package openjpeg

import "image"

// Profile is a set of rules for a special application. The value is the capabilities field
// of the stream (Rsiz).
type Profile uint16

// The profiles. Add an IMF profile to the result of IMFLevel. The profiles with the letter R
// use the transform without loss.
const (
	ProfileNone Profile = 0x0000
	Cinema2K    Profile = 0x0003 // Digital cinema, 2048x1080 maximum.
	Cinema4K    Profile = 0x0004 // Digital cinema, 4096x2160 maximum.
	IMF2K       Profile = 0x0400 // Interoperable Master Format, 2048x1556 maximum.
	IMF4K       Profile = 0x0500 // 4096x3112 maximum.
	IMF8K       Profile = 0x0600 // 8192x6224 maximum.
	IMF2KR      Profile = 0x0700
	IMF4KR      Profile = 0x0800
	IMF8KR      Profile = 0x0900

	profileMatrix Profile = 0x8100 // Part 2 of the standard, with a component transform.
)

// IMFLevel gives the number for the levels of an IMF profile.
//
// Parameters:
//   - main: the main level, from 0 to 11. It limits the number of samples in a second.
//   - sub: the sublevel, from 0 to 9. It limits the number of bits in a second.
func IMFLevel(main, sub int) Profile { return Profile(sub&15<<4 | main&15) }

// Limits of the size of a picture for digital cinema at 24 frames in a second, in bytes.
const (
	cinemaMaxSize          = 1302083
	cinemaMaxComponentSize = 1041666
)

// isCinema tells if this is a profile for digital cinema.
func (p Profile) isCinema() bool { return p == Cinema2K || p == Cinema4K }

// isIMF tells if this is an IMF profile with any level.
func (p Profile) isIMF() bool { return p >= IMF2K && p <= IMF8KR|0x9b }

// imfRules has the limits of an IMF profile.
type imfRules struct {
	size       image.Point
	levels     int // Largest number of decomposition levels.
	reversible bool
}

// imfRules gives the limits of an IMF profile.
func (p Profile) imfRules() imfRules {
	n := int(p-IMF2K) >> 8
	return imfRules{size: image.Pt(2048<<(n%3), 1556<<(n%3)), levels: 5 + n%3, reversible: n >= 3}
}

// maxLevels gives the largest number of decomposition levels for a tile.
//
// Parameters:
//   - width: the width of the tile.
//
// The result is false if there is no limit.
func (r *imfRules) maxLevels(width int) (int, bool) {
	if !r.reversible {
		return r.levels, true
	}
	if width < 1024 {
		return 0, false
	}
	return min(r.levels, floorLog2(width)-6), true
}

// applyProfile changes the options for the profile, and tests if the picture is permitted.
//
// Parameters:
//   - o: the options.
func (p *encodePlan) applyProfile(o *EncodeOptions) {
	p.limitRates(o)
	ok := false
	switch {
	case o.Profile.isCinema():
		p.applyCinema(o)
		ok = p.permittedInCinema(o)
	case o.Profile.isIMF():
		p.applyIMF(o)
		ok = p.permittedInIMF(o)
	case o.Profile == profileMatrix:
		ok = true
	}
	if !ok {
		o.Profile = ProfileNone
	}
	p.profile = o.Profile
}

// samplesSize gives the size of the samples in bits, if all components are the same as the
// first one. The second result is the number of bits in a byte, multiplied by the area of one
// sample on the reference grid.
func (p *encodePlan) samplesSize() (size, scale int) {
	c := &p.comps[0]
	area := componentRect(p.rect, c.dx, c.dy, 0)
	return len(p.comps) * area.width() * area.height() * c.precision, 8 * c.dx * c.dy
}

// profileRate gives the compression ratio for the option MaxSize. The division has the same
// rounding as in the C library.
//
// Parameters:
//   - maxSize: the value of the option.
func (p *encodePlan) profileRate(maxSize int) float32 {
	size, scale := p.samplesSize()
	return float32(size) / float32(maxSize*scale)
}

// limitRates uses the option MaxSize for the rates of the layers.
//
// Parameters:
//   - o: the options.
func (p *encodePlan) limitRates(o *EncodeOptions) {
	size, scale := p.samplesSize()
	if o.MaxSize <= 0 {
		if n := len(o.Rates); n > 0 && o.Rates[n-1] > 0 {
			o.MaxSize = int(min(float32(float64(size)/(float64(o.Rates[n-1])*float64(scale))), 1<<31-1))
		}
		return
	}
	if o.Profile.isIMF() && len(o.Rates) == 1 && o.Rates[0] == 0 {
		o.Rates[0] = p.profileRate(o.MaxSize)
	}
	rate := float32(float64(size) / float64(o.MaxSize*scale))
	for i := range o.Rates {
		o.Rates[i] = max(o.Rates[i], rate)
	}
}

// applyCinema sets the options for digital cinema.
//
// Parameters:
//   - o: the options.
func (p *encodePlan) applyCinema(o *EncodeOptions) {
	o.TLM = true
	o.TileSize, o.TileOrigin = image.Point{}, image.Point{}
	o.TileParts = TilePartsComponents
	o.BlockWidth, o.BlockHeight, o.BlockStyle = 32, 32, 0
	o.Irreversible = true
	o.Progression = CPRL
	o.Changes = nil
	if o.Profile == Cinema2K {
		o.Resolutions = min(o.Resolutions, 6)
	} else {
		// The packets of the highest resolution are after all others.
		o.Resolutions = min(max(o.Resolutions, 2), 7)
		last := o.Resolutions - 1
		o.Changes = []ProgressionChange{
			{EndResolution: last, EndComponent: 3, EndLayer: 1, Progression: CPRL},
			{FirstResolution: last, EndResolution: last + 1, EndComponent: 3, EndLayer: 1, Progression: CPRL},
		}
	}
	o.setProfilePrecincts()
	limit := func(v *int, largest int) {
		if *v <= 0 || *v > largest {
			*v = largest
		}
	}
	limit(&o.MaxSize, cinemaMaxSize)
	limit(&o.MaxComponentSize, cinemaMaxComponentSize)
	// There is only one layer.
	o.BitPlanes = nil
	o.Quality = o.Quality[:min(len(o.Quality), 1)]
	o.Rates = []float32{p.profileRate(o.MaxSize)}
}

// setProfilePrecincts sets the size of the precincts to 256, and to 128 for the lowest
// resolution.
func (o *EncodeOptions) setProfilePrecincts() {
	o.Precincts = nil
	for range o.Resolutions - 1 {
		o.Precincts = append(o.Precincts, image.Pt(256, 256))
	}
	if o.Resolutions == 1 {
		o.Precincts = []image.Point{image.Pt(128, 128)}
	}
}

// permittedInCinema tests the picture.
//
// Parameters:
//   - o: the options.
func (p *encodePlan) permittedInCinema(o *EncodeOptions) bool {
	if len(p.comps) != 3 {
		return false
	}
	for _, c := range p.comps {
		if c.precision != 12 || c.signed {
			return false
		}
	}
	scale := 1
	if o.Profile == Cinema4K {
		scale = 2
	}
	size := p.planes[0].rect
	return size.width() <= 2048*scale && size.height() <= 1080*scale
}

// applyIMF sets the options for the Interoperable Master Format. It keeps most options that
// are different from the default.
//
// Parameters:
//   - o: the options.
func (p *encodePlan) applyIMF(o *EncodeOptions) {
	rules := o.Profile.imfRules()
	o.TLM = true
	if o.BlockWidth == defaultBlockSize && o.BlockHeight == defaultBlockSize {
		o.BlockWidth, o.BlockHeight = 32, 32
	}
	o.TileParts = TilePartsComponents
	if o.Progression == LRCP {
		o.Progression = CPRL
	}
	if !rules.reversible {
		o.Irreversible = true
	}
	if o.Resolutions == defaultResolutions && p.x0 == 0 && p.y0 == 0 {
		if levels, ok := rules.maxLevels(p.imfTileWidth(o)); ok {
			o.Resolutions = min(o.Resolutions, levels+1)
		}
		if o.TileSize == (image.Point{}) {
			o.Resolutions = min(o.Resolutions, 1+min(floorLog2(p.x1), floorLog2(p.y1)))
		}
	}
	if len(o.Precincts) == 0 && !o.SOP && !o.EPH {
		o.setProfilePrecincts()
	}
}

// imfTileWidth gives the width of the tiles for the IMF rules.
//
// Parameters:
//   - o: the options.
func (p *encodePlan) imfTileWidth(o *EncodeOptions) int {
	if o.TileSize != (image.Point{}) {
		return o.TileSize.X
	}
	return p.x1
}

// permittedInIMF tests the picture and the options.
//
// Parameters:
//   - o: the options.
func (p *encodePlan) permittedInIMF(o *EncodeOptions) bool {
	rules := o.Profile.imfRules()
	main, sub := int(o.Profile&15), int(o.Profile>>4&15)
	maxSub := 15
	if main > 0 {
		maxSub = max(1, main-2)
	}
	levels := o.Resolutions - 1
	maxLevels, limited := rules.maxLevels(p.imfTileWidth(o))
	size := p.planes[0].rect
	layers, err := o.numLayers()
	switch {
	case main > 11, sub > maxSub,
		len(p.comps) > 3,
		p.x0 != 0, p.y0 != 0, o.TileOrigin != image.Point{},
		!p.tilesPermittedInIMF(o.TileSize, rules),
		size.width() > rules.size.X, size.height() > rules.size.Y,
		o.BlockWidth != 32, o.BlockHeight != 32, o.BlockStyle != 0,
		o.Progression != CPRL, len(o.Changes) > 0,
		o.Irreversible == rules.reversible,
		err != nil, layers != 1,
		limited && (levels < 1 || levels > maxLevels):
		return false
	}
	for i, c := range p.comps {
		if c.precision < 8 || c.precision > 16 || c.signed || c.dy != 1 ||
			i == 0 && c.dx != 1 || i == 1 && c.dx > 2 || i > 1 && c.dx != p.comps[1].dx {
			return false
		}
	}
	want := image.Pt(256, 256)
	if o.Resolutions == 1 {
		want = image.Pt(128, 128)
		if len(o.Precincts) != 1 {
			return false
		}
	}
	for _, size := range o.Precincts {
		if size != want {
			return false
		}
	}
	return true
}

// tilesPermittedInIMF tests the size of the tiles.
//
// Parameters:
//   - size: the size, or zero.
//   - rules: the limits of the profile.
func (p *encodePlan) tilesPermittedInIMF(size image.Point, rules imfRules) bool {
	if size == (image.Point{}) || size.X >= p.x1 && size.Y >= p.y1 {
		return true
	}
	// Only the profiles without loss permit more than one tile.
	return rules.reversible && size.X == size.Y && size.X <= rules.size.X/2 &&
		(size.X == 1024 || size.X == 2048 || size.X == 4096)
}
