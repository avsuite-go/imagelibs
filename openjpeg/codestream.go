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

import (
	"bytes"
	"maps"
	"math"
	"slices"
)

// The markers of a code stream.
const (
	markerSOC = 0xff4f // Start of the code stream.
	markerCAP = 0xff50 // Extended capabilities.
	markerSIZ = 0xff51 // Size of the picture and its tiles.
	markerCOD = 0xff52 // Coding style, default.
	markerCOC = 0xff53 // Coding style of one component.
	markerCBD = 0xff78 // Component bit depth (Part 2 of the standard).
	markerTLM = 0xff55 // Lengths of the tile-parts.
	markerPLT = 0xff58 // Lengths of the packets.
	markerQCD = 0xff5c // Quantisation, default.
	markerQCC = 0xff5d // Quantisation of one component.
	markerRGN = 0xff5e // Region of interest.
	markerPOC = 0xff5f // Progression order change.
	markerPPM = 0xff60 // Packet headers, in the main header.
	markerPPT = 0xff61 // Packet headers, in a tile-part header.
	markerCOM = 0xff64 // Comment.
	markerMCT = 0xff74 // Component transform array (Part 2).
	markerMCC = 0xff75 // Component transform collection (Part 2).
	markerMCO = 0xff77 // Component transform order (Part 2).
	markerSOT = 0xff90 // Start of a tile-part.
	markerSOD = 0xff93 // Start of the data of a tile-part.
	markerEOC = 0xffd9 // End of the code stream.
)

// Limits for damaged streams.
const (
	maxOrderChanges = 32
	// maxTileComponents is the largest sum of components of all the tiles that have
	// their own parameters.
	maxTileComponents = 1 << 18
)

// tileHeader has the parameters of the main header or of a tile header.
type tileHeader struct {
	tileParams
	custom     *customTransform
	arrays     map[int]transformArray // The MCT markers.
	transforms map[int]transformSet   // The MCC markers.

	// These fields tell which markers this header had. A marker for one component is
	// more important than one for all components, and a marker in a tile header is more
	// important than one in the main header.
	hasStyle, hasQuant, hasChanges bool
	ownStyle, ownQuant             map[int]bool // For each component.

	ownComps bool     // The slice comps does not belong to the main header.
	parts    int      // Number of the tile-parts until now.
	numParts int      // Number of tile-parts from the header, or 0.
	data     [][]byte // The packets of each tile-part.
	headers  []byte   // Packet headers from PPM and PPT markers.
	packed   packedHeaders
}

// codestream is the result of the parser.
type codestream struct {
	frameHeader
	profile int // The capabilities (Rsiz).
	main    tileHeader
	tiles   map[int]*tileHeader
	// packed has the PPM markers. After the main header, headerChunks has the packet
	// headers of each tile-part in the stream.
	packed       packedHeaders
	headerChunks [][]byte
	comments     [][]byte

	expectW, expectH int // Size from the JP2 header, or 0.
	tileComponents   int // For the limit maxTileComponents.
}

// packedHeaders collects the segments of PPM or PPT markers.
type packedHeaders map[int][]byte

// add stores one segment.
//
// Parameters:
//   - r: the segment.
func (p *packedHeaders) add(r *byteReader) error {
	index := r.uint(1)
	if len(r.data) == 0 {
		return errorf("a segment of packet headers is empty")
	}
	if _, ok := (*p)[index]; ok {
		return errorf("the segment %d of packet headers is there two times", index)
	}
	if *p == nil {
		*p = packedHeaders{}
	}
	(*p)[index] = r.data
	r.data = nil
	return nil
}

// join puts the segments together in the order of their indexes.
func (p packedHeaders) join() []byte {
	var all []byte
	for _, i := range slices.Sorted(maps.Keys(p)) {
		all = append(all, p[i]...)
	}
	return all
}

// headerParser reads marker segments into a header.
type headerParser struct {
	byteReader
	stream *codestream
	header *tileHeader
	inTile bool
}

// markerHandler reads one kind of marker segment.
type markerHandler struct {
	inMain, inTile bool // The headers that can have the marker.
	read           func(*headerParser) error
}

// markerHandlers has the marker segments that the decoder uses. The parser ignores
// all others.
var markerHandlers = map[int]markerHandler{
	markerSIZ: {true, false, (*headerParser).readSize},
	markerCBD: {true, false, (*headerParser).readBitDepth},
	markerCOD: {true, true, (*headerParser).readStyle},
	markerCOC: {true, true, (*headerParser).readComponentStyle},
	markerQCD: {true, true, (*headerParser).readQuant},
	markerQCC: {true, true, (*headerParser).readComponentQuant},
	markerRGN: {true, true, (*headerParser).readInterest},
	markerPOC: {true, true, (*headerParser).readOrderChanges},
	markerPPM: {true, false, func(p *headerParser) error { return p.stream.packed.add(&p.byteReader) }},
	markerPPT: {false, true, (*headerParser).readTilePackedHeaders},
	markerCOM: {true, false, (*headerParser).readComment},
	markerMCT: {true, true, (*headerParser).readTransformArray},
	markerMCC: {true, true, (*headerParser).readTransformSet},
	markerMCO: {true, true, (*headerParser).readTransformOrder},
}

// readHeader reads marker segments until the marker that ends the header.
//
// Parameters:
//   - src: the stream after the first marker of the header.
//   - end: the marker after the header.
//
// The result is the stream after the marker end.
func (p *headerParser) readHeader(src []byte, end int) ([]byte, error) {
	in := byteReader{data: src}
	for {
		marker := in.uint(2)
		if in.short {
			return nil, errorf("the stream ends in a header")
		}
		if marker == end {
			return in.data, nil
		}
		if marker < 0xff00 {
			return nil, errorf("found %#04x instead of a marker", marker)
		}
		if marker >= 0xff30 && marker <= 0xff3f {
			continue // These markers have no segment.
		}
		p.byteReader = byteReader{data: in.bytes(in.uint(2) - 2)}
		if in.short {
			return nil, errorf("the segment of marker %#04x is not complete", marker)
		}
		if p.stream.comps == nil && marker != markerSIZ {
			return nil, errorf("the first marker is %#04x instead of SIZ", marker)
		}
		h, ok := markerHandlers[marker]
		switch {
		case !ok && (marker == markerSOT || marker == markerSOD || marker == markerEOC):
			return nil, errorf("marker %#04x is not permitted in this position", marker)
		case !ok:
			continue
		case p.inTile && !h.inTile, !p.inTile && !h.inMain:
			return nil, errorf("marker %#04x is not permitted in this header", marker)
		}
		if err := h.read(p); err != nil {
			return nil, err
		}
		if p.short || len(p.data) != 0 {
			return nil, errorf("the segment of marker %#04x has an incorrect length", marker)
		}
	}
}

// parseMainHeader reads the main header.
//
// Parameters:
//   - src: the code stream.
//   - width, height: the size of the picture in the JP2 header, or 0.
//
// The results are the parsed header, and the stream after the first SOT marker.
func parseMainHeader(src []byte, width, height int) (*codestream, []byte, error) {
	r := byteReader{data: src}
	if r.uint(2) != markerSOC {
		return nil, nil, errorf("this is not a JPEG 2000 stream")
	}
	s := &codestream{expectW: width, expectH: height}
	p := headerParser{stream: s, header: &s.main}
	rest, err := p.readHeader(r.data, markerSOT)
	if err != nil {
		return nil, nil, err
	}
	if !s.main.hasStyle || !s.main.hasQuant {
		return nil, nil, errorf("the main header has no COD or no QCD marker")
	}
	return s, rest, s.splitPackedHeaders()
}

// splitPackedHeaders finds the packet headers of each tile-part in the PPM markers.
func (s *codestream) splitPackedHeaders() error {
	for r := (byteReader{data: s.packed.join()}); len(r.data) > 0; {
		s.headerChunks = append(s.headerChunks, r.bytes(r.uint(4)))
		if r.short {
			return errorf("the PPM markers are not complete")
		}
	}
	return nil
}

// readSize reads a SIZ segment.
func (p *headerParser) readSize() error {
	s := p.stream
	if s.comps != nil {
		return errorf("there is more than one SIZ marker")
	}
	s.profile = p.uint(2)
	s.x1, s.y1, s.x0, s.y0 = p.uint(4), p.uint(4), p.uint(4), p.uint(4)
	s.tileW, s.tileH, s.tileX0, s.tileY0 = p.uint(4), p.uint(4), p.uint(4), p.uint(4)
	n := p.uint(2)
	if n < 1 || n > maxComponents || len(p.data) != 3*n {
		return errorf("the number of components %d is not correct", n)
	}
	for range n {
		depth := p.uint(1)
		s.comps = append(s.comps, componentInfo{
			precision: depth&0x7f + 1, signed: depth>>7 != 0, dx: p.uint(1), dy: p.uint(1),
		})
	}
	if err := s.check(); err != nil {
		return err
	}
	if s.expectW > 0 && s.expectH > 0 && (s.expectW != s.width() || s.expectH != s.height()) {
		return errorf("the picture has %dx%d samples, but the JP2 header has %dx%d",
			s.width(), s.height(), s.expectW, s.expectH)
	}
	p.header.comps = make([]componentParams, n)
	p.header.ownComps = true
	for i := range s.comps {
		p.header.comps[i].dcShift = s.comps[i].defaultShift()
	}
	return nil
}

// readBitDepth reads a CBD segment. It changes the precision of the components.
func (p *headerParser) readBitDepth() error {
	if n := p.uint(2); n != len(p.stream.comps) || len(p.data) != n {
		return errorf("the CBD marker has an incorrect number of components")
	}
	for i := range p.stream.comps {
		c := &p.stream.comps[i]
		depth := p.uint(1)
		c.precision, c.signed = depth&0x7f+1, depth>>7 != 0
	}
	return p.stream.check()
}

// readComment reads a COM segment.
func (p *headerParser) readComment() error {
	if p.uint(2); !p.short {
		p.stream.comments = append(p.stream.comments, bytes.Clone(p.data))
	}
	p.data = nil
	return nil
}

// ownComponents makes sure that the header can change its component parameters. A tile
// uses the parameters of the main header until this moment.
func (p *headerParser) ownComponents() error {
	h := p.header
	if h.ownComps {
		return nil
	}
	if p.stream.tileComponents += len(h.comps); p.stream.tileComponents > maxTileComponents {
		return errorf("too many tiles have their own parameters")
	}
	h.comps, h.ownComps = slices.Clone(h.comps), true
	return nil
}

// componentNumber reads the number of a component.
func (p *headerParser) componentNumber() (int, error) {
	n := p.uint(p.componentBytes())
	if n >= len(p.stream.comps) {
		return 0, errorf("component %d does not exist", n)
	}
	return n, p.ownComponents()
}

// componentBytes gives the size of a component number.
func (p *headerParser) componentBytes() int {
	if len(p.stream.comps) <= 256 {
		return 1
	}
	return 2
}

// forOthers copies parameters from the first component to the other components that do
// not have their own marker in this header.
//
// Parameters:
//   - from: the parameters to copy.
//   - own: the components with their own marker.
//   - set: copies the parameters.
func (p *headerParser) forOthers(own map[int]bool, set func(c *componentParams)) error {
	if err := p.ownComponents(); err != nil {
		return err
	}
	for i := range p.header.comps {
		if !own[i] {
			set(&p.header.comps[i])
		}
	}
	return nil
}

// readStyle reads a COD segment.
func (p *headerParser) readStyle() error {
	h := p.header
	h.style = uint8(p.uint(1))
	h.order = Progression(p.uint(1))
	h.layers = p.uint(2)
	h.transform = p.uint(1)
	switch {
	case h.style&^(stylePrecincts|styleSOP|styleEPH) != 0:
		return errorf("the coding style %#x is not known", h.style)
	case h.order > CPRL:
		return errorf("the progression order %d is not known", h.order)
	case h.layers < 1 && !p.short:
		return errorf("the number of layers is 0")
	case h.transform > transformCustom:
		return errorf("the component transform %d is not known", h.transform)
	}
	var style componentParams
	if err := p.blockStyle(&style, h.style&stylePrecincts != 0); err != nil {
		return err
	}
	h.hasStyle = true
	return p.forOthers(h.ownStyle, func(c *componentParams) { c.setStyle(&style) })
}

// readComponentStyle reads a COC segment.
func (p *headerParser) readComponentStyle() error {
	n, err := p.componentNumber()
	if err != nil {
		return err
	}
	if p.header.ownStyle == nil {
		p.header.ownStyle = map[int]bool{}
	}
	p.header.ownStyle[n] = true
	return p.blockStyle(&p.header.comps[n], p.uint(1)&stylePrecincts != 0)
}

// blockStyle reads the part that the COD and COC segments both have.
//
// Parameters:
//   - c: gets the parameters.
//   - precincts: the segment has the precinct sizes.
func (p *headerParser) blockStyle(c *componentParams, precincts bool) error {
	c.precincts = precincts
	c.numRes = p.uint(1) + 1
	c.blockW, c.blockH = p.uint(1)+2, p.uint(1)+2
	c.blockStyle = uint8(p.uint(1))
	wavelet := p.uint(1)
	c.reversible = wavelet == 1
	switch {
	case c.numRes > maxResolutions:
		return errorf("%d resolutions are not permitted", c.numRes)
	case c.blockW > 10 || c.blockH > 10 || c.blockW+c.blockH > 12:
		return errorf("the code block size 2^%d x 2^%d is not permitted", c.blockW, c.blockH)
	case c.blockStyle&styleHTMixed != 0:
		return errorf("streams with the two kinds of code blocks are not supported")
	case wavelet > 1:
		return errorf("the wavelet transform %d is not known", wavelet)
	}
	for i := range c.numRes {
		c.precW[i], c.precH[i] = 15, 15
		if precincts {
			size := p.uint(1)
			c.precW[i], c.precH[i] = size&15, size>>4
			if i > 0 && !p.short && (c.precW[i] == 0 || c.precH[i] == 0) {
				return errorf("the precinct size of resolution %d is not correct", i)
			}
		}
	}
	return nil
}

// readQuant reads a QCD segment.
func (p *headerParser) readQuant() error {
	var quant componentParams
	if err := p.quantSteps(&quant); err != nil {
		return err
	}
	p.header.hasQuant = true
	return p.forOthers(p.header.ownQuant, func(c *componentParams) { c.setQuant(&quant) })
}

// readComponentQuant reads a QCC segment.
func (p *headerParser) readComponentQuant() error {
	n, err := p.componentNumber()
	if err != nil {
		return err
	}
	if p.header.ownQuant == nil {
		p.header.ownQuant = map[int]bool{}
	}
	p.header.ownQuant[n] = true
	return p.quantSteps(&p.header.comps[n])
}

// quantSteps reads the part that the QCD and QCC segments both have.
//
// Parameters:
//   - c: gets the parameters.
func (p *headerParser) quantSteps(c *componentParams) error {
	v := p.uint(1)
	c.quant, c.guardBits = quantStyle(v&31), v>>5
	c.steps = [maxBands]stepSize{}
	size := 2
	if c.quant == quantNone {
		size = 1
	}
	n := len(p.data) / size
	if c.quant == quantDerived {
		n = 1
	}
	for i := range n {
		v := p.uint(size) << uint(16-8*size)
		if i < maxBands {
			c.steps[i] = stepSize{exp: v >> 11, mant: v & 0x7ff}
		}
	}
	if c.quant == quantDerived {
		c.deriveSteps()
	}
	return nil
}

// readInterest reads an RGN segment.
func (p *headerParser) readInterest() error {
	n, err := p.componentNumber()
	if err != nil {
		return err
	}
	p.uint(1) // The style. There is only one.
	p.header.comps[n].roiShift = p.uint(1)
	return nil
}

// readOrderChanges reads a POC segment.
func (p *headerParser) readOrderChanges() error {
	h := p.header
	if !h.hasChanges {
		h.changes, h.hasChanges = nil, true // Ignore the records of the main header.
	}
	size := p.componentBytes()
	if len(p.data) == 0 {
		return errorf("the POC marker is empty")
	}
	for len(p.data) > 0 {
		c := orderChange{res0: p.uint(1), comp0: p.uint(size), layer1: p.uint(2), res1: p.uint(1), comp1: p.uint(size)}
		if size == 1 && c.comp1 == 0 {
			c.comp1 = 256
		}
		c.comp1 = min(c.comp1, len(p.stream.comps))
		c.order = Progression(p.uint(1))
		if c.order > CPRL {
			return errorf("the progression order %d is not known", c.order)
		}
		h.changes = append(h.changes, c)
	}
	if len(h.changes) >= maxOrderChanges {
		return errorf("there are too many progression order changes")
	}
	return nil
}

// readTilePackedHeaders reads a PPT segment.
func (p *headerParser) readTilePackedHeaders() error {
	if p.stream.packed != nil {
		return errorf("the stream has PPM and PPT markers")
	}
	return p.header.packed.add(&p.byteReader)
}

// transformArray is an array of numbers in an MCT marker.
type transformArray struct {
	kind int // 0: int16, 1: int32, 2: float32, 3: float64.
	data []byte
}

// numbers gives the numbers of the array.
//
// Parameters:
//   - n: the necessary quantity of numbers.
func (a *transformArray) numbers(n int) ([]float64, error) {
	size := [...]int{2, 4, 4, 8}[a.kind]
	if len(a.data) != n*size {
		return nil, errorf("an array of the component transform has %d bytes instead of %d", len(a.data), n*size)
	}
	r := byteReader{data: a.data}
	out := make([]float64, n)
	for i := range out {
		v := r.uint(size)
		switch a.kind {
		case 0:
			out[i] = float64(int16(v))
		case 1:
			out[i] = float64(int32(v))
		case 2:
			out[i] = float64(math.Float32frombits(uint32(v)))
		case 3:
			out[i] = math.Float64frombits(uint64(v))
		}
	}
	return out, nil
}

// transformSet is the content of an MCC marker. It tells which arrays to use. The
// number 0 means no array.
type transformSet struct {
	numComps       int
	matrix, offset int
}

// readTransformArray reads an MCT segment. Like the C library, it ignores arrays that
// need more than one marker.
func (p *headerParser) readTransformArray() error {
	defer func() { p.data = nil }()
	if p.uint(2) != 0 {
		return nil
	}
	kind := p.uint(2)
	if p.uint(2) != 0 {
		return nil
	}
	arrays := maps.Clone(p.header.arrays)
	if arrays == nil {
		arrays = map[int]transformArray{}
	}
	arrays[kind&0xff] = transformArray{kind: kind >> 10 & 3, data: p.data}
	p.header.arrays = arrays
	return nil
}

// readTransformSet reads an MCC segment. Like the C library, it ignores all transforms
// but a matrix for all components in the usual order.
func (p *headerParser) readTransformSet() error {
	if p.uint(2) != 0 {
		p.data = nil
		return nil
	}
	index := p.uint(1)
	if last, collections := p.uint(2), p.uint(2); last != 0 || collections != 1 || p.uint(1) != 1 {
		p.data = nil
		return nil
	}
	var set transformSet
	for i := range 2 {
		// The input and the output components.
		n := p.uint(2)
		size := 1 + n>>15
		n &= 0x7fff
		if i == 1 && n != set.numComps {
			p.data = nil
			return nil
		}
		set.numComps = n
		for j := range n {
			if p.uint(size) != j && !p.short {
				p.data = nil
				return nil
			}
		}
	}
	v := p.uint(3)
	set.matrix, set.offset = v&0xff, v>>8&0xff
	for _, a := range []int{set.matrix, set.offset} {
		if _, ok := p.header.arrays[a]; a != 0 && !ok {
			return errorf("array %d of the component transform does not exist", a)
		}
	}
	sets := maps.Clone(p.header.transforms)
	if sets == nil {
		sets = map[int]transformSet{}
	}
	sets[index] = set
	p.header.transforms = sets
	return nil
}

// readTransformOrder reads an MCO segment. It selects the component transform.
func (p *headerParser) readTransformOrder() error {
	stages := p.uint(1)
	if stages > 1 {
		p.data = nil
		return nil
	}
	h := p.header
	h.custom = nil
	if stages == 0 {
		return nil
	}
	if err := p.ownComponents(); err != nil {
		return err
	}
	for i := range h.comps {
		h.comps[i].dcShift = 0
	}
	set, ok := h.transforms[p.uint(1)]
	n := len(h.comps)
	if !ok || set.numComps != n {
		return nil
	}
	if a, ok := h.arrays[set.matrix]; ok {
		v, err := a.numbers(n * n)
		if err != nil {
			return err
		}
		h.custom = &customTransform{matrix: make([]float32, len(v))}
		for i := range v {
			h.custom.matrix[i] = float32(v[i])
		}
	}
	if a, ok := h.arrays[set.offset]; ok {
		v, err := a.numbers(n)
		if err != nil {
			return err
		}
		for i := range v {
			h.comps[i].dcShift = int32(clampFloat(v[i], math.MinInt32, math.MaxInt32))
		}
	}
	return nil
}

// clampFloat limits a number to a range. If the number is NaN, the result is lo.
//
// Parameters:
//   - v: the number.
//   - lo, hi: the smallest and the largest result.
func clampFloat(v, lo, hi float64) float64 {
	if !(v > lo) {
		return lo
	}
	return min(v, hi)
}

// tilePart is the content of a SOT marker.
type tilePart struct {
	tile, length, part, numParts int
}

// readTileParts finds the data of the tiles.
//
// Parameters:
//   - src: the stream after the first SOT marker.
//   - strict: report an error if the stream is not complete.
//   - wanted: tells if a tile is necessary.
func (s *codestream) readTileParts(src []byte, strict bool, wanted func(tile int) bool) error {
	s.tiles = map[int]*tileHeader{}
	for number := 0; ; number++ {
		rest, err := s.readTilePart(src, number, strict, wanted)
		if err != nil {
			if strict {
				return err
			}
			return nil // Use the tile-parts before the error.
		}
		r := byteReader{data: rest}
		if r.uint(2) != markerSOT {
			// The end of the stream. Some streams have no EOC marker.
			if strict && !s.complete() {
				return errorf("the stream ends, but some tile-parts are missing")
			}
			return nil
		}
		src = r.data
	}
}

// complete tells if all known tiles have all of their tile-parts.
func (s *codestream) complete() bool {
	for _, t := range s.tiles {
		if t.parts < t.numParts {
			return false
		}
	}
	return true
}

// readTilePart reads one tile-part.
//
// Parameters:
//   - src: the stream after the SOT marker.
//   - number: number of tile-parts before this one.
//   - strict: report an error if the data is not complete.
//   - wanted: tells if a tile is necessary.
//
// The result is the stream after the tile-part.
func (s *codestream) readTilePart(src []byte, number int, strict bool, wanted func(tile int) bool) ([]byte, error) {
	r := byteReader{data: src}
	size := r.uint(2)
	sot := tilePart{r.uint(2), r.uint(4), r.uint(1), r.uint(1)}
	if r.short || size != 10 {
		return nil, errorf("a SOT marker is not correct")
	}
	if sot.tile >= s.tilesX*s.tilesY {
		return nil, errorf("tile %d does not exist", sot.tile)
	}
	if sot.length != 0 && sot.length < 14 && sot.length != 12 {
		return nil, errorf("the length of a tile-part is %d", sot.length)
	}
	// The length includes the 12 bytes of the SOT marker. A length of zero means that
	// the tile-part goes until the end of the stream.
	end := len(src)
	switch {
	case sot.length == 0 && len(src) >= 2 && src[len(src)-2] == 0xff && src[len(src)-1] == 0xd9:
		end = len(src) - 2
	case sot.length != 0:
		end = sot.length - 2
	}
	if !wanted(sot.tile) {
		return src[min(end, len(src)):], nil
	}
	t := s.tiles[sot.tile]
	if t == nil {
		t = new(tileHeader)
		*t = s.main
		t.ownComps, t.hasChanges, t.ownStyle, t.ownQuant = false, false, nil, nil
		s.tiles[sot.tile] = t
	}
	if sot.part != t.parts {
		return nil, errorf("tile %d has the tile-part %d instead of %d", sot.tile, sot.part, t.parts)
	}
	// Some encoders write a number of tile-parts that is too small by one.
	if sot.numParts != 0 {
		t.numParts = sot.numParts
	}
	if t.numParts != 0 && sot.part > t.numParts {
		return nil, errorf("tile %d has more than %d tile-parts", sot.tile, t.numParts)
	}
	p := headerParser{stream: s, header: t, inTile: true}
	data, err := p.readHeader(r.data, markerSOD)
	if err != nil {
		return nil, err
	}
	t.parts++
	if number < len(s.headerChunks) {
		t.headers = append(t.headers, s.headerChunks[number]...)
	}
	used := len(src) - len(data)
	if end > len(src) && strict {
		return nil, errorf("a tile-part has %d bytes, but the stream has only %d", end-used, len(data))
	}
	end = clampInt(end, used, len(src))
	t.data = append(t.data, src[used:end])
	return src[end:], nil
}

// clampInt limits a value to a range.
//
// Parameters:
//   - v: the value.
//   - lo, hi: the smallest and the largest result.
func clampInt(v, lo, hi int) int { return min(max(v, lo), hi) }

// packets gives the data of the tile, and the packet headers if they are not in the
// data. If not, headers is nil.
//
// Parameters:
//   - s: the stream.
func (t *tileHeader) packets(s *codestream) (data []byte, headers *[]byte) {
	data = t.data[0]
	if len(t.data) > 1 {
		data = bytes.Join(t.data, nil)
	}
	switch {
	case s.packed != nil:
		in := t.headers
		headers = &in
	case t.packed != nil:
		in := t.packed.join()
		headers = &in
	}
	return data, headers
}
