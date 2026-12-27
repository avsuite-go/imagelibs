// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) Contributors to the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/openexr_attr.h, src/lib/OpenEXRCore/internal_structs.h

package openexr

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"strings"
)

// The start of a file: a number and the version with flags.
const (
	magic        = 20000630
	version      = 2
	flagTiled    = 0x200  // The file has one part, which has tiles.
	flagLongName = 0x400  // Names can have more than 31 bytes.
	flagDeep     = 0x800  // The file has parts with a variable number of samples for each pixel.
	flagParts    = 0x1000 // The file can have more than one part.

	shortName = 31  // The longest name without flagLongName.
	longName  = 255 // The longest name.
)

// Box is a rectangle of pixels. The pixels at the maximum belong to the rectangle.
type Box struct{ MinX, MinY, MaxX, MaxY int }

// Width returns the number of columns.
func (b Box) Width() int { return b.MaxX - b.MinX + 1 }

// Height returns the number of rows.
func (b Box) Height() int { return b.MaxY - b.MinY + 1 }

// valid tells if the rectangle has pixels and its positions are not too large.
func (b Box) valid() bool {
	const limit = math.MaxInt32 / 2
	return b.MinX <= b.MaxX && b.MinY <= b.MaxY && b.MinX > -limit && b.MinY > -limit && b.MaxX < limit && b.MaxY < limit
}

// LineOrder is the order of the chunks in a file.
type LineOrder uint8

// The orders.
const (
	IncreasingY LineOrder = iota
	DecreasingY
	RandomY // Only for tiles.
)

// Storage tells how the pixels of a part are stored.
type Storage uint8

// The types of storage. The module can read the pixels of the first two.
const (
	ScanLines Storage = iota
	Tiled
	DeepScanLines
	DeepTiled
	UnknownStorage // The type has a name that the module does not know.
)

// storageNames has the value of the attribute "type" for each storage.
var storageNames = [...]string{"scanlineimage", "tiledimage", "deepscanline", "deeptile"}

// hasTiles tells if the storage has tiles.
func (s Storage) hasTiles() bool { return s == Tiled || s == DeepTiled }

// Attribute is an additional value in the header.
type Attribute struct {
	Name  string
	Type  string // The name of the type, such as "string" or "float".
	Value []byte // The value as it is in the file. Numbers have the lowest byte first.
}

// Header describes a part of a file.
type Header struct {
	Name     string // The name of the part. A file with one part does not need it.
	Storage  Storage
	Channels []Channel // The channels, in the order of their names.
	// Compression is the method for the pixels.
	Compression Compression
	// DataWindow is the rectangle that has pixels. DisplayWindow is the rectangle to show.
	DataWindow, DisplayWindow Box
	LineOrder                 LineOrder
	// PixelAspectRatio is the width of a pixel divided by its height.
	PixelAspectRatio float32
	// ScreenWindowCenter and ScreenWindowWidth describe the perspective of the camera.
	ScreenWindowCenter [2]float32
	ScreenWindowWidth  float32
	// Tiles is nil for a part without tiles.
	Tiles *Tiles
	// Attributes has all other attributes.
	Attributes []Attribute

	chunkCount int // The number of chunks from the file. The reader uses it only for a part with an unknown storage.
}

// NewHeader returns a header with the usual values for a picture with scan lines and no compression.
//
// Parameters:
//   - width, height: the size of the picture.
//   - channels: the channels, in any order.
func NewHeader(width, height int, channels ...Channel) *Header {
	window := Box{0, 0, width - 1, height - 1}
	return &Header{
		Channels:          slices.Clone(channels),
		DataWindow:        window,
		DisplayWindow:     window,
		PixelAspectRatio:  1,
		ScreenWindowWidth: 1,
	}
}

// Attribute returns the additional attribute with a specified name, or nil.
func (h *Header) Attribute(name string) *Attribute {
	for i := range h.Attributes {
		if h.Attributes[i].Name == name {
			return &h.Attributes[i]
		}
	}
	return nil
}

// addChannel adds a channel at its position in the order of the names. It returns false if the channel is not correct.
func (h *Header) addChannel(c Channel) bool {
	i, found := slices.BinarySearchFunc(h.Channels, c.Name, func(c Channel, name string) int { return strings.Compare(c.Name, name) })
	if found || c.Name == "" || c.Type < 0 || c.Type > Float || c.XSampling <= 0 || c.YSampling <= 0 {
		return false
	}
	h.Channels = slices.Insert(h.Channels, i, c)
	return true
}

// check makes sure that the values are correct.
//
// Parameters:
//   - o: the limits for the size.
func (h *Header) check(o *Options) error {
	if !h.DisplayWindow.valid() || !h.DataWindow.valid() {
		return ErrCorrupt
	}
	width, height := h.DataWindow.Width(), h.DataWindow.Height()
	if o.MaxWidth > 0 && width > o.MaxWidth || o.MaxHeight > 0 && height > o.MaxHeight {
		return ErrLimit
	}
	if o.MaxWidth > 0 && o.MaxHeight > 0 && h.chunkCount > o.MaxWidth*o.MaxHeight {
		return ErrLimit
	}
	// The comparison is also false for NaN.
	if !(h.PixelAspectRatio >= 1e-6 && h.PixelAspectRatio <= 1e6) || h.ScreenWindowWidth < 0 {
		return ErrCorrupt
	}
	if len(h.Channels) == 0 || len(h.Channels) > math.MaxInt16 {
		return ErrCorrupt
	}
	tiled := h.Storage.hasTiles()
	if tiled && (h.Tiles == nil || !h.Tiles.valid()) {
		return ErrCorrupt
	}
	for i := range h.Channels {
		c := &h.Channels[i]
		if c.XSampling < 1 || c.YSampling < 1 ||
			h.DataWindow.MinX%c.XSampling != 0 || h.DataWindow.MinY%c.YSampling != 0 ||
			width%c.XSampling != 0 || height%c.YSampling != 0 ||
			(tiled || h.Storage == DeepScanLines) && (c.XSampling != 1 || c.YSampling != 1) {
			return ErrCorrupt
		}
	}
	return nil
}

// headerReader reads the attributes. The C library ignores an attribute with an error and continues after it. This type does the
// same.
type headerReader struct {
	data     []byte
	position int
	header   *Header
	seen     map[string]bool // The attributes that a part can have only once.
	flags    uint32
}

// next returns the next n bytes, or nil if the file ends before. The position then is the end of the file.
func (r *headerReader) next(n int) []byte {
	if n < 0 || n > len(r.data)-r.position {
		r.position = len(r.data)
		return nil
	}
	p := r.data[r.position : r.position+n]
	r.position += n
	return p
}

// text reads a name that ends with a zero. It returns false if the name is too long or the file ends.
func (r *headerReader) text() (string, bool) {
	rest := r.data[r.position:]
	rest = rest[:min(len(rest), longName+1)]
	n := bytes.IndexByte(rest, 0)
	if n < 0 {
		r.position += len(rest)
		return "", false
	}
	r.position += n + 1
	return string(rest[:n]), true
}

// attribute reads one attribute and puts its value in the header.
func (r *headerReader) attribute() {
	name, ok := r.text()
	if !ok {
		return
	}
	kind, ok := r.text()
	if !ok || kind == "" {
		return
	}
	b := r.next(4)
	if b == nil {
		return
	}
	size := int(int32(binary.LittleEndian.Uint32(b)))
	if size < 0 {
		// The C library tries to skip a very large value, but not for all types.
		skip := true
		switch kind {
		case "box2i", "chlist", "compression", "lineOrder":
			skip = false
		}
		if t, known := attributeTypes[name]; known && (skip || t.kind != kind) {
			r.position = len(r.data)
		}
		return
	}
	end := r.position + size
	if name == "channels" && kind == "chlist" {
		r.channels(size)
		r.position = max(r.position, min(end, len(r.data)))
		return
	}
	if value := r.next(size); value != nil {
		r.value(name, kind, value)
	}
}

// channels reads the list of channels. An error in the first list removes all its channels.
//
// Parameters:
//   - size: the number of bytes of the list.
func (r *headerReader) channels(size int) {
	h := r.header
	first := !r.seen["channels"]
	for size > 0 {
		start := r.position
		name, ok := r.text()
		size -= r.position - start
		if ok && name == "" {
			break
		}
		if ok = ok && size >= 16; ok {
			b := r.next(16)
			size -= 16
			ok = b != nil && b[4] <= 1 && h.addChannel(Channel{
				Name:      name,
				Type:      PixelType(binary.LittleEndian.Uint32(b)),
				Linear:    b[4] == 1,
				XSampling: int(int32(binary.LittleEndian.Uint32(b[8:]))),
				YSampling: int(int32(binary.LittleEndian.Uint32(b[12:]))),
			})
		}
		if !ok {
			if first {
				h.Channels = nil
			}
			return
		}
	}
	r.seen["channels"] = true
}

// attributeTypes has the type and the size of each attribute that is a field of [Header].
var attributeTypes = map[string]struct {
	kind string
	size int // The size, or -1 for a text.
}{
	"compression":        {"compression", 1},
	"dataWindow":         {"box2i", 16},
	"displayWindow":      {"box2i", 16},
	"lineOrder":          {"lineOrder", 1},
	"pixelAspectRatio":   {"float", 4},
	"screenWindowCenter": {"v2f", 8},
	"screenWindowWidth":  {"float", 4},
	"tiles":              {"tiledesc", 9},
	"name":               {"string", -1},
	"type":               {"string", -1},
	"chunkCount":         {"int", 4},
	"version":            {"int", 4},
	"channels":           {"chlist", -1},
}

// value puts a value in the header. It ignores a value with a wrong type.
func (r *headerReader) value(name, kind string, value []byte) {
	h := r.header
	t, known := attributeTypes[name]
	if !known {
		if a := h.Attribute(name); a == nil {
			h.Attributes = append(h.Attributes, Attribute{name, kind, bytes.Clone(value)})
		} else if a.Type == kind {
			a.Value = bytes.Clone(value)
		}
		return
	}
	if kind != t.kind || t.size >= 0 && len(value) != t.size {
		return
	}
	// integer and float return the number at a position. Each number has 4 bytes.
	integer := func(i int) int { return int(int32(binary.LittleEndian.Uint32(value[4*i:]))) }
	float := func(i int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(value[4*i:])) }
	switch name {
	case "compression":
		if c := Compression(value[0]); c < compressionEnd {
			h.Compression = c
		}
	case "dataWindow":
		h.DataWindow = Box{integer(0), integer(1), integer(2), integer(3)}
	case "displayWindow":
		h.DisplayWindow = Box{integer(0), integer(1), integer(2), integer(3)}
	case "lineOrder":
		if o := LineOrder(value[0]); o <= RandomY {
			h.LineOrder = o
		}
	case "pixelAspectRatio":
		h.PixelAspectRatio = float(0)
	case "screenWindowCenter":
		h.ScreenWindowCenter = [2]float32{float(0), float(1)}
	case "screenWindowWidth":
		h.ScreenWindowWidth = float(0)
	case "tiles":
		if mode, round := value[8]&15, value[8]>>4; mode <= uint8(RipMap) && round <= 1 {
			h.Tiles = &Tiles{
				Width:   int(binary.LittleEndian.Uint32(value)),
				Height:  int(binary.LittleEndian.Uint32(value[4:])),
				Levels:  LevelMode(mode),
				RoundUp: round == 1,
			}
		}
	case "chunkCount":
		h.chunkCount = integer(0)
	case "name":
		if !r.seen[name] {
			h.Name = cString(value)
			r.seen[name] = true
		}
	case "type":
		if r.seen[name] {
			return
		}
		r.seen[name] = true
		// The flags of the file have priority.
		if r.flags&(flagDeep|flagParts) != 0 {
			h.Storage = UnknownStorage
			if i := slices.Index(storageNames[:], string(value)); i >= 0 {
				h.Storage = Storage(i)
			}
		}
	}
}

// cString returns the text before the first zero.
func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// readHeaders reads the headers of all parts. It returns the position after them.
func readHeaders(data []byte, o *Options) (headers []*Header, flags uint32, position int, err error) {
	if len(data) < 8 || binary.LittleEndian.Uint32(data) != magic {
		return nil, 0, 0, ErrCorrupt
	}
	flags = binary.LittleEndian.Uint32(data[4:])
	const all = flagTiled | flagLongName | flagDeep | flagParts
	if flags&0xff != version || flags&^(0xff|all) != 0 {
		return nil, 0, 0, ErrUnsupported
	}
	if flags&flagTiled != 0 && flags&(flagDeep|flagParts) != 0 {
		return nil, 0, 0, ErrCorrupt
	}
	r := &headerReader{data: data, position: 8, flags: flags}
	r.start()
	for {
		if r.position >= len(data) {
			return nil, 0, 0, ErrCorrupt
		}
		if data[r.position] != 0 {
			r.attribute()
			continue
		}
		r.position++
		if err := r.finish(o); err != nil {
			return nil, 0, 0, err
		}
		headers = append(headers, r.header)
		if flags&flagParts == 0 {
			break
		}
		if r.position >= len(data) {
			return nil, 0, 0, ErrCorrupt
		}
		if data[r.position] == 0 { // An empty header is the end of the list.
			r.position++
			break
		}
		r.start()
	}
	for _, h := range headers[1:] {
		if !headers[0].compatible(h) {
			return nil, 0, 0, ErrCorrupt
		}
	}
	return headers, flags, r.position, nil
}

// start prepares the header of the next part.
func (r *headerReader) start() {
	r.header = NewHeader(64, 64)
	r.header.Compression = ZIP
	if r.flags&flagTiled != 0 {
		r.header.Storage = Tiled
	}
	r.seen = map[string]bool{}
}

// finish examines a complete header.
func (r *headerReader) finish(o *Options) error {
	if r.flags&flagParts != 0 && (!r.seen["name"] || !r.seen["type"]) || r.flags&flagDeep != 0 && !r.seen["type"] {
		return ErrCorrupt
	}
	return r.header.check(o)
}

// compatible tells if two parts have the same values for the attributes that must be equal in all parts of a file.
func (h *Header) compatible(other *Header) bool {
	if h.DisplayWindow != other.DisplayWindow || h.PixelAspectRatio != other.PixelAspectRatio {
		return false
	}
	for _, name := range []string{"timecode", "chromaticities"} {
		a, b := h.Attribute(name), other.Attribute(name)
		if b != nil && (a == nil || a.Type != b.Type || !bytes.Equal(a.Value, b.Value)) {
			return false
		}
	}
	return true
}

// append adds the header to a slice in the form of the file. The attributes have the order of their names.
func (h *Header) append(out []byte) []byte {
	attributes := slices.Clone(h.Attributes)
	add := func(name string, value []byte) {
		attributes = append(attributes, Attribute{name, attributeTypes[name].kind, value})
	}
	// numbers makes the bytes of integers and of numbers of the type float32.
	numbers := func(values ...any) (b []byte) {
		for _, v := range values {
			switch v := v.(type) {
			case int:
				b = binary.LittleEndian.AppendUint32(b, uint32(v))
			case float32:
				b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
			}
		}
		return b
	}
	box := func(b Box) []byte { return numbers(b.MinX, b.MinY, b.MaxX, b.MaxY) }

	var list []byte
	for i := range h.Channels {
		c := &h.Channels[i]
		linear := 0
		if c.Linear {
			linear = 1
		}
		list = append(append(list, c.Name...), 0)
		list = append(list, numbers(int(c.Type), linear, c.XSampling, c.YSampling)...)
	}
	add("channels", append(list, 0))
	add("compression", []byte{byte(h.Compression)})
	add("dataWindow", box(h.DataWindow))
	add("displayWindow", box(h.DisplayWindow))
	add("lineOrder", []byte{byte(h.LineOrder)})
	add("pixelAspectRatio", numbers(h.PixelAspectRatio))
	add("screenWindowCenter", numbers(h.ScreenWindowCenter[0], h.ScreenWindowCenter[1]))
	add("screenWindowWidth", numbers(h.ScreenWindowWidth))
	slices.SortStableFunc(attributes, func(a, b Attribute) int { return strings.Compare(a.Name, b.Name) })
	for _, a := range attributes {
		out = append(append(out, a.Name...), 0)
		out = append(append(out, a.Type...), 0)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(a.Value)))
		out = append(out, a.Value...)
	}
	return append(out, 0)
}

// hasLongName tells if a name needs flagLongName.
func (h *Header) hasLongName() bool {
	return slices.ContainsFunc(h.Channels, func(c Channel) bool { return len(c.Name) > shortName }) ||
		slices.ContainsFunc(h.Attributes, func(a Attribute) bool { return len(a.Name) > shortName || len(a.Type) > shortName })
}
