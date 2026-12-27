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
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/j2k.c, openjpeg.c

package openjpeg

import (
	"image"
	"runtime"
)

// Defaults of the encoder.
const (
	defaultResolutions = 6
	defaultBlockSize   = 64
	defaultComment     = "Created by OpenJPEG version 2.5.4"
)

// EncodeOptions changes what the encoder does. The zero value makes a JP2 file without
// loss.
type EncodeOptions struct {
	// Raw makes only the code stream, without the JP2 file around it.
	Raw bool
	// Irreversible selects the 9/7 wavelet transform. It makes smaller files, but some
	// loss occurs also without a limit of the size.
	Irreversible bool
	// Transform is the component transform.
	Transform ComponentTransform
	// Matrix is a component transform of the user, or nil. It replaces Transform, and
	// always uses the 9/7 wavelet transform.
	Matrix *MatrixTransform

	// Rates, Quality and BitPlanes give the size of the quality layers. Use only one of
	// them. Without them, there is one layer with all the data.
	//
	// Rates has the compression ratio of each layer. A ratio of 20 makes the file 20
	// times smaller than the samples. The numbers must decrease. A number of 1 or less
	// puts all remaining data into the layer.
	Rates []float32
	// Quality has the peak signal-to-noise ratio of each layer in dB. The numbers must
	// increase. Zero puts all remaining data into the layer.
	Quality []float32
	// BitPlanes has the number of bit planes for each layer, resolution and band: 3
	// numbers for each resolution. The first resolution uses only the first number. The
	// numbers are for components of 16 bits.
	BitPlanes []int
	// MaxSize is the largest size of the code stream in bytes, or zero. It increases the
	// numbers in Rates if this is necessary. It has no effect without Rates, but the
	// profiles for cinema and IMF also use it.
	MaxSize int
	// MaxComponentSize is the largest size of each component in a tile in bytes, or
	// zero. It has an effect only on layers that have a rate, and with the profiles.
	MaxComponentSize int

	// Resolutions is the number of resolutions, from 1 to 32. Zero means 6, or less if the
	// tiles are small.
	Resolutions int
	// BlockWidth and BlockHeight are the size of the code blocks. They must be powers of 2
	// from 4 to 1024, and a block has 4096 samples or less. Zero means 64.
	BlockWidth, BlockHeight int
	BlockStyle              BlockStyle
	// Precincts has the size of the precincts for each resolution. The first element is
	// for the full resolution. The sizes are powers of 2. If there are fewer elements than
	// resolutions, each one of the remaining sizes is half of the size before it. Without
	// this option, the precincts have the largest possible size.
	Precincts []image.Point

	// Progression is the order of the packets.
	Progression Progression
	// Changes replaces Progression in some tiles. The changes of a tile must together
	// contain all the packets.
	Changes []ProgressionChange
	// TileSize is the size of the tiles. Zero means one tile.
	TileSize image.Point
	// TileOrigin is the position of the first tile on the reference grid.
	TileOrigin image.Point
	// TileParts divides the data of each tile into parts.
	TileParts TilePartDivision

	SOP bool // Write a marker before each packet.
	EPH bool // Write a marker after each packet header.
	PLT bool // Write the lengths of the packets.
	TLM bool // Write the lengths of the tile-parts.
	// GuardBits is the number of guard bits, from 1 to 7. Zero means 2, or 1 for the
	// profile Cinema2K.
	GuardBits int
	// Profile makes a stream for a special application. The encoder then changes other
	// options. If the picture is not permitted in the profile, the encoder still uses
	// these options, but the stream does not have the number of the profile.
	Profile Profile

	// Comment is the text comment in the stream. If it is empty, the encoder writes the
	// same comment as the C library.
	Comment   string
	NoComment bool

	// Workers is the largest number of goroutines. Zero means the value of GOMAXPROCS.
	Workers int
}

// ComponentTransform selects the transform of the first 3 components. The transform is
// for RGB pictures. It changes them to luminance and color differences.
type ComponentTransform uint8

// The component transforms.
const (
	// TransformAuto uses the transform for 3 or more components of the same kind,
	// unless the color space of the picture already has color differences.
	TransformAuto ComponentTransform = iota
	TransformOff
	TransformOn // The same as TransformOff if the 3 components have different sizes.
)

// MatrixTransform is a component transform of the user. This is an extension from Part 2 of
// the standard, and many decoders do not support it.
type MatrixTransform struct {
	// Matrix has a row for each output component and a column for each component of the
	// picture. It must have an inverse.
	Matrix []float32
	// Offsets has a number for each component of the picture. The encoder subtracts it
	// before the transform.
	Offsets []int
}

// BlockStyle has options for the code blocks. Add the constants together.
type BlockStyle uint8

// The options for the code blocks.
const (
	BlockBypass      BlockStyle = styleBypass      // Store some low bit planes without arithmetic coding.
	BlockReset       BlockStyle = styleReset       // Reset the probabilities after each coding pass.
	BlockTerminate   BlockStyle = styleTermAll     // End the codeword after each coding pass.
	BlockCausal      BlockStyle = styleCausal      // Do not use the samples of the next stripe.
	BlockPredictable BlockStyle = stylePredictable // Use a termination that lets the decoder find errors.
	BlockSegments    BlockStyle = styleSegSymbols  // Write a symbol after each bit plane.
)

// ProgressionChange selects packets of a tile and gives their order. The numbers start at 0.
type ProgressionChange struct {
	Tile int
	// FirstResolution is the first resolution, and EndResolution is the first one that
	// does not belong to the change.
	FirstResolution, EndResolution int
	FirstComponent, EndComponent   int
	EndLayer                       int
	Progression                    Progression
}

// TilePartDivision tells where a new tile-part starts.
type TilePartDivision byte

// The divisions.
const (
	TilePartsOff         TilePartDivision = 0
	TilePartsResolutions TilePartDivision = 'R'
	TilePartsLayers      TilePartDivision = 'L'
	TilePartsComponents  TilePartDivision = 'C'
	TilePartsPrecincts   TilePartDivision = 'P'
)

// Encode compresses a picture.
//
// Parameters:
//   - img: the picture. The function does not change it. The fields Width and Height of a
//     component must agree with Bounds, DX and DY.
//   - o: the options, or nil.
func Encode(img *Image, o *EncodeOptions) ([]byte, error) {
	if o == nil {
		o = &EncodeOptions{}
	}
	p, err := newEncodePlan(img, *o)
	if err != nil {
		return nil, err
	}
	w := &streamWriter{plan: p}
	if !o.Raw {
		writeFileHeader(&w.byteWriter, img, p)
	}
	start := len(w.data)
	if err := w.writeStream(); err != nil {
		return nil, err
	}
	if !o.Raw {
		finishFile(&w.byteWriter, start)
	}
	return w.data, nil
}

// encodePlan has all parameters of the encoder, after the tests and the changes for the
// profile.
type encodePlan struct {
	frameHeader
	options EncodeOptions
	planes  []plane[int32] // The samples of the picture.
	profile Profile
	params  tileParams // The parameters that all tiles have in common.
	custom  *customTransform
	inverse []float32 // The matrix for the decoder, if custom is not nil.
	workers int
}

// newEncodePlan tests the picture and the options.
//
// Parameters:
//   - img: the picture.
//   - o: the options.
func newEncodePlan(img *Image, o EncodeOptions) (*encodePlan, error) {
	p := &encodePlan{workers: o.Workers}
	if p.workers <= 0 {
		p.workers = runtime.GOMAXPROCS(0)
	}
	if err := p.setPicture(img); err != nil {
		return nil, err
	}
	auto := o.Resolutions == 0
	setDefault(&o.Resolutions, defaultResolutions)
	setDefault(&o.BlockWidth, defaultBlockSize)
	setDefault(&o.BlockHeight, defaultBlockSize)
	switch given := min(len(o.Rates), 1) + min(len(o.Quality), 1) + min(len(o.BitPlanes), 1); {
	case given == 0:
		o.Rates = []float32{0}
	case given > 1:
		return nil, errorf("use only one of the options Rates, Quality and BitPlanes")
	}
	o.Rates = append([]float32(nil), o.Rates...) // The encoder can change them.
	if o.Matrix != nil {
		o.Irreversible = true
		o.Profile = profileMatrix
	}
	p.applyProfile(&o)
	if err := p.setTiles(&o, auto); err != nil {
		return nil, err
	}
	p.options = o
	if err := p.setParams(img); err != nil {
		return nil, err
	}
	return p, p.checkChanges()
}

// setDefault replaces an option that is zero.
//
// Parameters:
//   - v: the option.
//   - value: the default.
func setDefault(v *int, value int) {
	if *v == 0 {
		*v = value
	}
}

// setPicture copies the description of the picture.
//
// Parameters:
//   - img: the picture.
func (p *encodePlan) setPicture(img *Image) error {
	b := img.Bounds
	p.rect = rect{b.Min.X, b.Min.Y, b.Max.X, b.Max.Y}
	if n := len(img.Components); n < 1 || n > maxComponents {
		return errorf("%d components are not supported", n)
	}
	for i := range img.Components {
		c := &img.Components[i]
		info := componentInfo{dx: max(c.DX, 1), dy: max(c.DY, 1), precision: c.Precision, signed: c.Signed}
		area := componentRect(p.rect, info.dx, info.dy, 0)
		if area.width() != c.Width || area.height() != c.Height {
			return errorf("component %d has %dx%d samples, but must have %dx%d", i, c.Width, c.Height,
				area.width(), area.height())
		}
		if !area.empty() && (c.Stride < c.Width || len(c.Samples) < (c.Height-1)*c.Stride+c.Width) {
			return errorf("component %d has not sufficient samples", i)
		}
		p.comps = append(p.comps, info)
		p.planes = append(p.planes, c.plane(area))
	}
	return nil
}

// setTiles sets the size of the tiles.
//
// Parameters:
//   - o: the options. The function can change the number of resolutions.
//   - auto: the user did not give the number of resolutions.
func (p *encodePlan) setTiles(o *EncodeOptions, auto bool) error {
	p.tileX0, p.tileY0 = o.TileOrigin.X, o.TileOrigin.Y
	p.tileW, p.tileH = o.TileSize.X, o.TileSize.Y
	if o.TileSize == (image.Point{}) {
		p.tileW, p.tileH = p.x1-p.tileX0, p.y1-p.tileY0
	}
	if err := p.frameHeader.check(); err != nil {
		return err
	}
	limit := 1 + min(floorLog2(p.tileW), floorLog2(p.tileH))
	if auto {
		o.Resolutions = min(o.Resolutions, limit)
	}
	if o.Resolutions < 1 || o.Resolutions > min(limit, 32) {
		return errorf("%d resolutions are not possible for tiles of %dx%d samples", o.Resolutions, p.tileW, p.tileH)
	}
	return nil
}

// setParams makes the coding parameters from the options.
//
// Parameters:
//   - img: the picture.
func (p *encodePlan) setParams(img *Image) error {
	o, t := &p.options, &p.params
	c, err := o.componentParams()
	if err != nil {
		return err
	}
	if t.layers, err = o.numLayers(); err != nil {
		return err
	}
	if o.Progression > CPRL {
		return errorf("the progression order %d does not exist", o.Progression)
	}
	t.order = o.Progression
	for _, flag := range []struct {
		set bool
		bit uint8
	}{{c.precincts, stylePrecincts}, {o.SOP, styleSOP}, {o.EPH, styleEPH}} {
		if flag.set {
			t.style |= flag.bit
		}
	}
	if o.usesTransform(img) {
		t.transform = transformStandard
	}
	for i := range p.comps {
		c.dcShift = p.comps[i].defaultShift()
		c.setSteps(p.comps[i].precision)
		t.comps = append(t.comps, c)
	}
	if o.Matrix != nil {
		return p.setMatrix(o.Matrix)
	}
	return nil
}

// usesTransform tells if the standard component transform is necessary.
//
// Parameters:
//   - img: the picture.
func (o *EncodeOptions) usesTransform(img *Image) bool {
	if o.Transform == TransformOff || len(img.Components) < 3 {
		return false
	}
	c := img.Components
	same := true
	for i := 1; i < 3; i++ {
		if max(c[i].DX, 1) != max(c[0].DX, 1) || max(c[i].DY, 1) != max(c[0].DY, 1) {
			return false
		}
		same = same && c[i].Precision == c[0].Precision && c[i].Signed == c[0].Signed
	}
	return o.Transform == TransformOn || same && img.ColorSpace != ColorSYCC && img.ColorSpace != ColorEYCC &&
		img.ColorSpace != ColorCMYK
}

// numLayers gives the number of quality layers.
func (o *EncodeOptions) numLayers() (int, error) {
	n := max(len(o.Rates), len(o.Quality))
	if len(o.BitPlanes) > 0 {
		n = len(o.BitPlanes) / (3 * o.Resolutions)
		if n*3*o.Resolutions != len(o.BitPlanes) {
			return 0, errorf("the number of bit planes is not a multiple of 3 times %d resolutions", o.Resolutions)
		}
	}
	if n > maxLayers {
		return 0, errorf("%d layers are too many", n)
	}
	return n, nil
}

// componentParams makes the parameters of a component. They do not depend on its
// precision.
func (o *EncodeOptions) componentParams() (componentParams, error) {
	c := componentParams{
		numRes: o.Resolutions, blockStyle: uint8(o.BlockStyle), reversible: !o.Irreversible,
		blockW: floorLog2(o.BlockWidth), blockH: floorLog2(o.BlockHeight),
		guardBits: o.GuardBits, precincts: len(o.Precincts) > 0,
	}
	if 1<<uint(c.blockW) != o.BlockWidth || 1<<uint(c.blockH) != o.BlockHeight ||
		c.blockW < 2 || c.blockH < 2 || c.blockW > 10 || c.blockH > 10 || c.blockW+c.blockH > 12 {
		return c, errorf("code blocks of %dx%d samples are not possible", o.BlockWidth, o.BlockHeight)
	}
	if o.BlockStyle >= styleHT {
		return c, errorf("the code-block style %#x is not possible", o.BlockStyle)
	}
	if c.guardBits == 0 {
		c.guardBits = 2
		if o.Profile == Cinema2K {
			c.guardBits = 1
		}
	}
	if c.guardBits < 0 || c.guardBits > 7 {
		return c, errorf("%d guard bits are not possible", c.guardBits)
	}
	if o.Irreversible {
		c.quant = quantExplicit
	}
	// The first element of Precincts is for the highest resolution.
	for i := range c.numRes {
		r := c.numRes - 1 - i
		c.precW[r], c.precH[r] = 15, 15
		if n := len(o.Precincts); n > 0 {
			last := min(i, n-1)
			size := o.Precincts[last]
			c.precW[r] = min(15, max(1, floorLog2(size.X>>uint(i-last))))
			c.precH[r] = min(15, max(1, floorLog2(size.Y>>uint(i-last))))
		}
	}
	return c, nil
}

// setSteps calculates the quantisation steps of the bands.
//
// Parameters:
//   - precision: number of bits of the samples.
func (c *componentParams) setSteps(precision int) {
	for i := range 3*c.numRes - 2 {
		level, num := c.numRes-1, 0
		if i > 0 {
			level, num = c.numRes-1-(i-1)/3-1, (i-1)%3+1
		}
		// All bands have the same effect on the error of the picture.
		step, bits := 1<<13, precision+bandGain(num)
		if !c.reversible {
			step, bits = int(8192/bandNorm(false, level, num)), precision
		}
		// The step has 13 fractional bits. The mantissa has 11 bits.
		top := floorLog2(step)
		mant := step << 11 >> uint(top) & 0x7ff
		c.steps[i] = stepSize{exp: bits - (top - 13), mant: mant}
	}
}

// setMatrix prepares the component transform of the user.
//
// Parameters:
//   - m: the transform.
func (p *encodePlan) setMatrix(m *MatrixTransform) error {
	n := len(p.comps)
	if len(m.Matrix) != n*n || len(m.Offsets) != n {
		return errorf("the matrix of the component transform needs %dx%d numbers and %d offsets", n, n, n)
	}
	if !sameSize(p.planes) {
		return errorf("the matrix of the component transform needs components of the same size")
	}
	inverse, ok := invertMatrix(m.Matrix, n)
	if !ok {
		return errorf("the matrix of the component transform has no inverse")
	}
	p.inverse = inverse
	p.custom = &customTransform{matrix: m.Matrix, norms: columnNorms(inverse, n)}
	p.params.transform = transformCustom
	for i, v := range m.Offsets {
		p.params.comps[i].dcShift = int32(v)
	}
	return nil
}

// checkChanges tests the progression changes.
func (p *encodePlan) checkChanges() error {
	perTile := map[int]int{}
	for i, c := range p.options.Changes {
		if c.Tile < 0 || c.Tile >= p.tilesX*p.tilesY || c.Progression > CPRL || c.EndLayer < 1 ||
			c.FirstResolution < 0 || c.FirstResolution >= c.EndResolution ||
			c.FirstComponent < 0 || c.FirstComponent >= c.EndComponent || c.FirstComponent >= len(p.comps) {
			return errorf("the progression change %d is not correct", i)
		}
		if perTile[c.Tile]++; perTile[c.Tile] > maxOrderChanges {
			return errorf("tile %d has more than %d progression changes", c.Tile, maxOrderChanges)
		}
	}
	return nil
}

// tileParams gives the parameters of one tile.
//
// Parameters:
//   - n: the tile number.
func (p *encodePlan) tileParams(n int) *tileParams {
	t := p.params
	for _, c := range p.options.Changes {
		if c.Tile == n {
			t.changes = append(t.changes, orderChange{
				res0: c.FirstResolution, res1: min(c.EndResolution, p.options.Resolutions),
				comp0: c.FirstComponent, comp1: min(c.EndComponent, len(p.comps)),
				layer1: min(c.EndLayer, t.layers), order: c.Progression,
			})
		}
	}
	return &t
}
