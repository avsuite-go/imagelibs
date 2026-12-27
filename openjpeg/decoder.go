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
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/j2k.c, jp2.c

package openjpeg

import (
	"image"
	"iter"
	"maps"
	"runtime"
	"slices"
	"sync"
)

// defaultMaxSamples is the limit of the picture size if the user does not give one.
const defaultMaxSamples = 1 << 30

// DecodeOptions changes what the decoder does. The zero value decodes the full picture.
type DecodeOptions struct {
	// Reduce is the number of the highest resolutions to ignore. Each one halves the
	// width and the height.
	Reduce int
	// Layers is the number of quality layers to decode. Zero means all.
	Layers int
	// Area is the part of the picture to decode, on the reference grid. If it is
	// empty, the decoder decodes the full picture.
	Area image.Rectangle
	// Components has the numbers of the components to decode. If it is nil, the
	// decoder decodes all. If not, there is no component transform and no palette.
	Components []int
	// Lenient lets the decoder accept a stream that is not complete. The missing parts
	// have a lower quality, or are zero.
	Lenient bool
	// NoPalette lets the decoder give the components as they are in the code stream,
	// without the palette and the channel definitions of the JP2 file.
	NoPalette bool
	// MaxSamples is the largest number of samples in the result. The decoder reports an
	// error if the picture is larger. Zero means 2^30.
	MaxSamples int
	// Workers is the largest number of goroutines. Zero means the value of GOMAXPROCS.
	Workers int
}

// Info describes how a picture is compressed.
type Info struct {
	Tiles       image.Point // Number of tiles in a row and in a column.
	TileSize    image.Point
	TileOrigin  image.Point
	Resolutions int // Number of resolutions of the first component.
	Layers      int // Number of quality layers.
	Progression Progression
	// Reversible is true if the stream uses the transform without loss.
	Reversible bool
	// HighThroughput is true if the stream has the fast code blocks of Part 15 of the
	// standard.
	HighThroughput bool
	Profile        int      // The capabilities field of the stream (Rsiz).
	Comments       [][]byte // The text comments. The encoding is usually Latin-1.
}

// Decoder decodes a picture. Its functions do not change it. Thus different goroutines
// can use the same decoder.
type Decoder struct {
	stream *codestream
	parts  []byte // The stream after the first SOT marker.
	file   fileHeader
}

// NewDecoder reads the headers of a picture.
//
// Parameters:
//   - data: a JP2 file or a raw code stream. The decoder does not change it, and does not
//     make a copy.
func NewDecoder(data []byte) (*Decoder, error) {
	d := &Decoder{}
	if isFile(data) {
		var err error
		if data, err = d.file.parse(data); err != nil {
			return nil, err
		}
	}
	var err error
	d.stream, d.parts, err = parseMainHeader(data, d.file.width, d.file.height)
	return d, err
}

// Decode decodes a picture with the usual options.
//
// Parameters:
//   - data: a JP2 file or a raw code stream.
func Decode(data []byte) (*Image, error) {
	d, err := NewDecoder(data)
	if err != nil {
		return nil, err
	}
	return d.Decode(nil)
}

// Info describes the compression.
func (d *Decoder) Info() Info {
	s, c := d.stream, &d.stream.main.comps[0]
	return Info{
		Tiles:          image.Pt(s.tilesX, s.tilesY),
		TileSize:       image.Pt(s.tileW, s.tileH),
		TileOrigin:     image.Pt(s.tileX0, s.tileY0),
		Resolutions:    c.numRes,
		Layers:         s.main.layers,
		Progression:    s.main.order,
		Reversible:     c.reversible,
		HighThroughput: c.blockStyle&styleHT != 0,
		Profile:        s.profile,
		Comments:       s.comments,
	}
}

// TileBounds gives the position of a tile on the reference grid. Use it as Area to
// decode only this tile.
//
// Parameters:
//   - n: the tile number, from 0. The numbers go from left to right, then down.
func (d *Decoder) TileBounds(n int) image.Rectangle {
	return d.stream.tileRect(n).image()
}

// Header gives the description of the picture that Decode will make. It has no samples.
//
// Parameters:
//   - o: the options, or nil.
func (d *Decoder) Header(o *DecodeOptions) (*Image, error) {
	r, err := d.newRequest(o)
	if err != nil {
		return nil, err
	}
	img := &Image{}
	r.describe(img)
	if d.usesPalette(&r.options) {
		img.Components = d.file.palette.describe(img.Components)
	}
	if !r.options.NoPalette && r.options.Components == nil {
		d.file.applyChannels(img)
	}
	return img, nil
}

// Decode decodes the picture.
//
// Parameters:
//   - o: the options, or nil.
func (d *Decoder) Decode(o *DecodeOptions) (*Image, error) {
	img := &Image{}
	if err := d.DecodeInto(img, o); err != nil {
		return nil, err
	}
	return img, nil
}

// DecodeInto decodes the picture into an existing Image. It replaces all fields, but
// uses the memory of the samples again if this is sufficient. This is useful for a
// sequence of pictures.
//
// Parameters:
//   - img: the result. If there is an error, its content is not defined.
//   - o: the options, or nil.
func (d *Decoder) DecodeInto(img *Image, o *DecodeOptions) error {
	r, err := d.newRequest(o)
	if err != nil {
		return err
	}
	r.describe(img)
	for i := range img.Components {
		img.Components[i].allocate()
	}
	if err := r.decodeTiles(img); err != nil {
		return err
	}
	if d.usesPalette(&r.options) {
		img.Components = d.file.palette.apply(img.Components)
	}
	if !r.options.NoPalette && r.options.Components == nil {
		d.file.applyChannels(img)
	}
	return nil
}

// usesPalette tells if the decoder must replace the samples with colors of the palette.
//
// Parameters:
//   - o: the options.
func (d *Decoder) usesPalette(o *DecodeOptions) bool {
	return !o.NoPalette && o.Components == nil && d.file.palette != nil && d.file.palette.mapping != nil
}

// request is one call of Decode.
type request struct {
	*Decoder
	options DecodeOptions
	window  rect   // The area on the reference grid.
	comps   []int  // Numbers of the components in the result.
	used    []bool // The same as comps, for each component of the stream. It can be nil.
	workers int
}

// newRequest tests the options.
//
// Parameters:
//   - o: the options, or nil.
func (d *Decoder) newRequest(o *DecodeOptions) (*request, error) {
	r := &request{Decoder: d, window: d.stream.rect}
	if o != nil {
		r.options = *o
	}
	o = &r.options
	if o.Reduce < 0 || o.Layers < 0 {
		return nil, errorf("an option is negative")
	}
	if !o.Area.Empty() {
		r.window = rect{o.Area.Min.X, o.Area.Min.Y, o.Area.Max.X, o.Area.Max.Y}.intersect(d.stream.rect)
		if r.window.empty() {
			return nil, errorf("the area %v is not in the picture", o.Area)
		}
	}
	n := len(d.stream.comps)
	if o.Components == nil {
		for i := range n {
			r.comps = append(r.comps, i)
		}
		if !o.NoPalette {
			if err := d.file.check(n); err != nil {
				return nil, err
			}
		}
	} else {
		r.comps, r.used = o.Components, make([]bool, n)
		for _, i := range r.comps {
			if i < 0 || i >= n {
				return nil, errorf("component %d does not exist", i)
			}
			if r.used[i] {
				return nil, errorf("component %d is selected two times", i)
			}
			r.used[i] = true
		}
	}
	r.workers = o.Workers
	if r.workers <= 0 {
		r.workers = runtime.GOMAXPROCS(0)
	}
	return r, r.checkSize()
}

// checkSize tests if the result is not too large.
func (r *request) checkSize() error {
	limit := r.options.MaxSamples
	if limit <= 0 {
		limit = defaultMaxSamples
	}
	left := limit
	for _, i := range r.comps {
		area := r.componentRect(i)
		if area.empty() {
			continue
		}
		if area.width() > left/area.height() {
			return errorf("the picture has more than %d samples", limit)
		}
		left -= area.width() * area.height()
	}
	return nil
}

// componentRect gives the position of the samples of a component in the result.
//
// Parameters:
//   - i: the component number.
func (r *request) componentRect(i int) rect {
	c := &r.stream.comps[i]
	return componentRect(r.window, c.dx, c.dy, r.options.Reduce)
}

// describe sets all fields of the result but the samples.
//
// Parameters:
//   - img: the result.
func (r *request) describe(img *Image) {
	img.Bounds = r.window.image()
	img.ColorSpace, img.ICCProfile = r.file.color, r.file.profile
	img.Components = slices.Grow(img.Components[:0], len(r.comps))[:len(r.comps)]
	for i, n := range r.comps {
		from, to := &r.stream.comps[n], &img.Components[i]
		area := r.componentRect(n)
		*to = Component{
			Width: area.width(), Height: area.height(), DX: from.dx, DY: from.dy,
			Precision: from.precision, Signed: from.signed, Samples: to.Samples,
		}
	}
}

// decodeTiles decodes all tiles that are in the area.
//
// Parameters:
//   - img: the result. Its samples are zero.
func (r *request) decodeTiles(img *Image) error {
	s := *r.stream // The parser of the tile-parts changes the copy.
	wanted := func(n int) bool { return !s.tileRect(n).intersect(r.window).empty() }
	if err := s.readTileParts(r.parts, !r.options.Lenient, wanted); err != nil {
		return err
	}
	numbers := slices.Sorted(maps.Keys(s.tiles))
	numbers = slices.DeleteFunc(numbers, func(n int) bool { return len(s.tiles[n].data) == 0 })
	if len(numbers) == 0 {
		return errorf("the stream has no data for the picture")
	}
	planes := make([]plane[int32], len(s.comps))
	for i, n := range r.comps {
		planes[n] = img.Components[i].plane(r.componentRect(n))
	}
	// Many tiles are decoded at the same time. If there are only some, the decoder of
	// each tile uses more goroutines.
	outer, inner := r.workers, 1
	if len(numbers) < r.workers {
		outer, inner = 1, r.workers
	}
	var failure firstError
	parallel(outer, len(numbers), 1, func(items iter.Seq[int]) {
		for i := range items {
			if err := r.decodeTile(&s, numbers[i], planes, inner); err != nil {
				failure.set(i, errorf("tile %d: %w", numbers[i], err))
				return
			}
		}
	})
	return failure.err
}

// decodeTile decodes one tile.
//
// Parameters:
//   - s: the stream.
//   - n: the tile number.
//   - planes: the result, for each component of the stream.
//   - workers: largest number of goroutines.
func (r *request) decodeTile(s *codestream, n int, planes []plane[int32], workers int) error {
	h := s.tiles[n]
	for i := range h.comps {
		if r.options.Reduce >= h.comps[i].numRes {
			return errorf("component %d has only %d resolutions", i, h.comps[i].numRes)
		}
	}
	data, headers := h.packets(s)
	layers := h.layers
	if r.options.Layers > 0 {
		layers = r.options.Layers
	}
	t := tileDecoder{
		frame: &s.frameHeader, params: &h.tileParams, custom: h.custom, number: n,
		window: r.window, reduce: r.options.Reduce, layers: layers, used: r.used,
		strict: !r.options.Lenient, workers: workers, headers: headers,
	}
	return t.decode(data, planes)
}

// firstError keeps the error of the work item with the lowest number, so that the result
// does not depend on the order of the goroutines.
type firstError struct {
	mu   sync.Mutex
	item int
	err  error
}

// set stores an error.
//
// Parameters:
//   - item: number of the work item.
//   - err: the error.
func (f *firstError) set(item int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err == nil || item < f.item {
		f.item, f.err = item, err
	}
}
