// Use of this source code is governed by the BSD license in the LICENSE file.

package openexr

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// This file has the pictures and the functions that the other tests use.

// picture is a picture for the tests.
type picture struct {
	kind     int // The contents.
	window   Box
	channels []Channel
	planes   [][]byte // The samples of each channel.
}

// The contents of the pictures.
const (
	smooth  = iota // A gradient with small noise, as in a photo.
	flat           // Large areas with one color.
	random         // All values, with infinity and NaN.
	content        // The number of contents.
)

// newPicture makes a picture.
//
// Parameters:
//   - window: the size.
//   - kind: the contents.
//   - channels: the channels.
func newPicture(window Box, kind int, channels ...Channel) *picture {
	p := &picture{kind: kind, window: window, channels: channels}
	r := rand.New(rand.NewPCG(uint64(window.Width()*window.Height()), uint64(kind)))
	for i := range channels {
		c := &channels[i]
		c.XSampling, c.YSampling = max(c.XSampling, 1), max(c.YSampling, 1)
		var plane []byte
		for y := range window.Height() / c.YSampling {
			for x := range window.Width() / c.XSampling {
				v := float32(math.Sin(float64(x*c.XSampling)/17+float64(i))+math.Cos(float64(y*c.YSampling)/23)+2) / 3
				if c.Linear {
					v -= 0.5
				}
				switch kind {
				case smooth:
					v += r.Float32() / 100
				case flat:
					v = float32(int(v*3)) / 2
				}
				switch {
				case c.Type == Uint && kind == random:
					plane = binary.LittleEndian.AppendUint32(plane, r.Uint32())
				case c.Type == Uint:
					plane = binary.LittleEndian.AppendUint32(plane, uint32(v*1000))
				case c.Type == HalfT && kind == random:
					plane = binary.LittleEndian.AppendUint16(plane, uint16(r.Uint32()))
				case c.Type == HalfT:
					plane = binary.LittleEndian.AppendUint16(plane, uint16(HalfOf(v)))
				case kind == random:
					plane = binary.LittleEndian.AppendUint32(plane, r.Uint32())
				default:
					plane = binary.LittleEndian.AppendUint32(plane, math.Float32bits(v))
				}
			}
		}
		p.planes = append(p.planes, plane)
	}
	return p
}

// makeFinite removes infinity and NaN. With them, the result of a cosine transform depends on the processor.
func (p *picture) makeFinite() {
	for i, c := range p.channels {
		size := c.Type.Size()
		for j := size - 1; j < len(p.planes[i]) && c.Type != Uint; j += size {
			p.planes[i][j] &^= 0x40 // The highest bit of the exponent.
		}
	}
}

// encode writes the picture with the module.
func (p *picture) encode(t testing.TB, c Compression, o *EncodeOptions) []byte {
	t.Helper()
	h := NewHeader(1, 1, p.channels...)
	h.DataWindow, h.DisplayWindow, h.Compression = p.window, p.window, c
	var b bytes.Buffer
	if err := Encode(&b, h, o, p.fill); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// fill puts the samples in a chunk.
func (p *picture) fill(c *Chunk) error {
	for i := range c.layout.channels {
		ch := &c.layout.channels[i]
		for j := range p.channels {
			if p.channels[j].Name != ch.Name {
				continue
			}
			for y := range c.Height {
				if row := c.Row(i, y); row != nil {
					copy(row, p.planes[j][(c.Y+y)/ch.YSampling*ch.stride:])
				}
			}
		}
	}
	return nil
}

// layouts has the channels of the test pictures.
var layouts = []struct {
	name     string
	sampling bool
	channels []Channel
}{
	{"rgb", false, []Channel{{Name: "R", Type: HalfT}, {Name: "G", Type: HalfT}, {Name: "B", Type: HalfT}}},
	{"rgbaFloat", false, []Channel{{Name: "R", Type: Float}, {Name: "G", Type: Float}, {Name: "B", Type: Float}, {Name: "A", Type: Float}}},
	{"mixed", false, []Channel{{Name: "left.R", Type: HalfT}, {Name: "left.G", Type: Float}, {Name: "left.B", Type: HalfT},
		{Name: "id", Type: Uint}, {Name: "A", Type: HalfT}, {Name: "Z", Type: Float}, {Name: "Y", Type: HalfT, Linear: true}}},
	{"luma", true, []Channel{{Name: "Y", Type: HalfT}, {Name: "RY", Type: HalfT, Linear: true, XSampling: 2, YSampling: 2},
		{Name: "BY", Type: HalfT, Linear: true, XSampling: 2, YSampling: 2}, {Name: "A", Type: Uint, XSampling: 2}}},
}

// methods has the methods that the module supports.
var methods = []Compression{None, RLE, ZIPS, ZIP, PIZ, PXR24, B44, B44A, DWAA, DWAB}

// windows has the sizes of the test pictures.
var windows = []Box{{0, 0, 0, 0}, {-3, 5, 13, 40}, {0, 0, 199, 149}, {-10, -20, 53, 279}}

// eachPicture calls a function for all layouts, contents and sizes.
func eachPicture(f func(name string, p *picture)) {
	for _, l := range layouts {
		for kind := range content {
			for _, w := range windows {
				if l.sampling && (w.MinX%2 != 0 || w.MinY%2 != 0 || w.Width()%2 != 0 || w.Height()%2 != 0) {
					continue
				}
				f(fmt.Sprintf("%s/%d/%dx%d", l.name, kind, w.Width(), w.Height()), newPicture(w, kind, append([]Channel(nil), l.channels...)...))
			}
		}
	}
}

// describe reads a file with the module and returns the same description as the command read of oracle.cpp.
func describe(data []byte) ([]byte, bool) {
	f, err := Open(data, &Options{MaxWidth: 20000, MaxHeight: 20000})
	if err != nil {
		return nil, false
	}
	var out []byte
	put := func(values ...int) {
		for _, v := range values {
			out = binary.LittleEndian.AppendUint32(out, uint32(v))
		}
	}
	bits := func(f float32) int { return int(math.Float32bits(f)) }
	put(len(f.Parts))
	for _, p := range f.Parts {
		d, w := p.DataWindow, p.DisplayWindow
		storage := int(p.Storage)
		if p.Storage == UnknownStorage {
			storage = 5 // The number in the C library.
		}
		put(storage, int(p.Compression), int(p.LineOrder), d.MinX, d.MinY, d.MaxX, d.MaxY, w.MinX, w.MinY, w.MaxX, w.MaxY,
			bits(p.PixelAspectRatio), bits(p.ScreenWindowCenter[0]), bits(p.ScreenWindowCenter[1]), bits(p.ScreenWindowWidth),
			len(p.Channels))
		for _, c := range p.Channels {
			put(len(c.Name))
			out = append(out, c.Name...)
			linear := 0
			if c.Linear {
				linear = 1
			}
			put(int(c.Type), linear, c.XSampling, c.YSampling)
		}
		if p.Storage > Tiled {
			put(0)
			continue
		}
		put(p.Chunks())
		var c Chunk
		for i := range p.Chunks() {
			if err := p.ReadChunk(i, &c); err != nil {
				put(0)
				continue
			}
			put(1, len(c.Data))
			out = append(out, c.Data...)
		}
	}
	return out, true
}

// damage changes some bytes of a file or removes its end.
//
// Parameters:
//   - r: the random numbers.
//   - data: the file. The function does not change it.
func damage(r *rand.Rand, data []byte) []byte {
	data = bytes.Clone(data)
	// Most changes are in the header and in the table after it.
	size := len(data)
	if r.IntN(3) > 0 {
		size = min(size, 700)
	}
	for range 1 + r.IntN(3) {
		i := r.IntN(size)
		switch r.IntN(4) {
		case 0:
			data[i] = byte(r.Uint32())
		case 1:
			data[i] ^= 1 << r.IntN(8)
		case 2:
			data[i]++
		case 3:
			if r.IntN(4) == 0 {
				data = data[:max(i, 8)]
				size = len(data)
			} else {
				data[i] = 0
			}
		}
	}
	return data
}
