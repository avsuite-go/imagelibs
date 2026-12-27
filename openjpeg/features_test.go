// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"math/rand/v2"
	"slices"
	"testing"
)

// roundTrip encodes and decodes a picture.
//
// Parameters:
//   - img: the picture.
//   - e: the options of the encoder.
//   - d: the options of the decoder.
func roundTrip(t testing.TB, img *Image, e *EncodeOptions, d *DecodeOptions) *Image {
	t.Helper()
	data, err := Encode(img, e)
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := NewDecoder(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decoder.Decode(d)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// largestDifference gives the largest difference between the samples of two components.
//
// Parameters:
//   - a, b: the components. They have the same size.
func largestDifference(a, b *Component) int32 {
	largest := int32(0)
	for y := range a.Height {
		p, q := a.Row(y), b.Row(y)
		for x := range p {
			largest = max(largest, p[x]-q[x], q[x]-p[x])
		}
	}
	return largest
}

// TestSmallSizes makes sure that the reversible transform has no loss for small pictures at
// different positions.
func TestSmallSizes(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for w := range 12 {
		for h := range 12 {
			for origin := range 4 {
				b := image.Rect(0, 0, w+1, h+1).Add(image.Pt(origin&1, origin>>1))
				img := newPicture(r, b, Component{Precision: 8}, Component{Precision: 8}, Component{Precision: 8})
				got := roundTrip(t, img, &EncodeOptions{Resolutions: 1 + r.IntN(1+floorLog2(min(w, h)+1))}, nil)
				got.ColorSpace = img.ColorSpace
				if !t.Run(fmt.Sprint(b), func(t *testing.T) { compareImages(t, got, img) }) {
					return
				}
			}
		}
	}
}

// TestMatrixTransform tests the component transform of the user.
func TestMatrixTransform(t *testing.T) {
	img := colorPicture(90, 70, ColorSRGB, 8, make([]ChannelKind, 4)...)
	got := roundTrip(t, img, &EncodeOptions{Raw: true, Irreversible: true, Matrix: &MatrixTransform{
		Matrix: []float32{
			0.25, 0.25, 0.25, 0.25,
			0.5, -0.5, 0, 0,
			0, 0.5, -0.5, 0,
			0, 0, 0.5, -0.5,
		},
		Offsets: []int{128, 128, 128, 100},
	}}, nil)
	for i := range img.Components {
		if d := largestDifference(&got.Components[i], &img.Components[i]); d > 3 {
			t.Errorf("component %d has a difference of %d", i, d)
		}
	}
}

// TestMaxComponentSize makes sure that no component is larger than the limit.
func TestMaxComponentSize(t *testing.T) {
	const limit = 9000
	img := colorPicture(300, 200, ColorSRGB, 8, ChannelColor, ChannelColor, ChannelColor)
	data, err := Encode(img, &EncodeOptions{Raw: true, Irreversible: true, MaxComponentSize: limit,
		Rates: []float32{5}, TileParts: TilePartsComponents, Progression: CPRL})
	if err != nil {
		t.Fatal(err)
	}
	// Each component has a tile-part with its own length.
	for start := bytes.Index(data, []byte{0xff, 0x90}); data[start+1] == 0x90; {
		n := int(binary.BigEndian.Uint32(data[start+6:]))
		if n > limit+14 {
			t.Errorf("a component has %d bytes", n)
		}
		start += n
	}
}

// TestDecodeParts decodes parts of a picture, and compares them with the full picture.
func TestDecodeParts(t *testing.T) {
	img := colorPicture(250, 190, ColorSRGB, 8, ChannelColor, ChannelColor, ChannelColor)
	for _, irreversible := range []bool{false, true} {
		data, err := Encode(img, &EncodeOptions{Irreversible: irreversible, TileSize: image.Pt(120, 100),
			Rates: []float32{30, 10, 4}})
		if err != nil {
			t.Fatal(err)
		}
		d, err := NewDecoder(data)
		if err != nil {
			t.Fatal(err)
		}
		full, err := d.Decode(&DecodeOptions{Workers: 1})
		if err != nil {
			t.Fatal(err)
		}
		reused := &Image{}
		for _, area := range []image.Rectangle{image.Rect(0, 0, 1, 1), image.Rect(33, 41, 77, 99), image.Rect(100, 90, 201, 150),
			image.Rect(249, 189, 250, 190), d.TileBounds(4)} {
			if err := d.DecodeInto(reused, &DecodeOptions{Area: area}); err != nil {
				t.Fatal(err)
			}
			want := *full
			want.Bounds = area
			want.Components = slices.Clone(full.Components)
			for i := range want.Components {
				c := &want.Components[i]
				c.Width, c.Height = area.Dx(), area.Dy()
				c.Samples = c.Samples[area.Min.Y*c.Stride+area.Min.X:]
			}
			compareImages(t, reused, &want)
		}
		if small, err := d.Decode(&DecodeOptions{Reduce: 2}); err != nil {
			t.Error(err)
		} else if c := small.Components[0]; c.Width != 63 || c.Height != 48 {
			t.Errorf("the small picture has %dx%d samples", c.Width, c.Height)
		}
	}
}

// TestLenient decodes streams that are not complete.
func TestLenient(t *testing.T) {
	img := colorPicture(250, 190, ColorSRGB, 8, ChannelColor, ChannelColor, ChannelColor)
	data, err := Encode(img, nil)
	if err != nil {
		t.Fatal(err)
	}
	data = data[:len(data)/2]
	d, err := NewDecoder(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Decode(nil); err == nil {
		t.Error("there is no error for a stream that is not complete")
	}
	got, err := d.Decode(&DecodeOptions{Lenient: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := largestDifference(&got.Components[0], &img.Components[0]); n == 0 {
		t.Error("half of the data gives the full picture")
	}
}

// TestPalette decodes a file with a palette and an opacity channel.
func TestPalette(t *testing.T) {
	index := newPicture(rand.New(rand.NewPCG(1, 2)), image.Rect(0, 0, 20, 10), Component{Precision: 2})
	stream, err := Encode(index, &EncodeOptions{Raw: true, Resolutions: 1})
	if err != nil {
		t.Fatal(err)
	}
	colors := [4][2]uint8{{10, 255}, {90, 200}, {200, 100}, {255, 0}}
	w := &byteWriter{}
	w.box(0x6a502020, func() { w.uint(0x0d0a870a, 4) })
	w.box(0x66747970, func() { w.uint(0x6a703220, 4); w.uint(0, 4); w.uint(0x6a703220, 4) })
	w.box(0x6a703268, func() {
		w.box(0x69686472, func() { w.uint(10, 4); w.uint(20, 4); w.uint(1, 2); w.uints(1, 1, 7, 0, 0) })
		w.box(0x636f6c72, func() { w.uints(1, 1, 0, 0); w.uint(17, 4) })
		w.box(0x70636c72, func() { // The palette.
			w.uint(4, 2)
			w.uints(1, 2, 7, 7)
			for _, c := range colors {
				w.uints(1, int(c[0]), int(c[1]))
			}
		})
		w.box(0x636d6170, func() { // The columns for the two channels.
			w.uint(0, 2)
			w.uints(1, 1, 0)
			w.uint(0, 2)
			w.uints(1, 1, 1)
		})
		w.box(0x63646566, func() { w.uints(2, 2, 0, 0, 1, 1, 1, 0) })
	})
	w.box(0x6a703263, func() { w.data = append(w.data, stream...) })
	got, err := Decode(w.data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Components) != 2 || got.ColorSpace != ColorGray || got.Components[1].Kind != ChannelOpacity {
		t.Fatalf("got %d components with the color space %d", len(got.Components), got.ColorSpace)
	}
	for i := range got.Components {
		for j, v := range got.Components[i].Samples {
			if want := int32(colors[index.Components[0].Samples[j]][i]); v != want {
				t.Fatalf("sample %d of component %d is %d, want %d", j, i, v, want)
			}
		}
	}
}

// TestByteLayout tests the conversions from and to bytes.
func TestByteLayout(t *testing.T) {
	src := []byte{1, 2, 0xff, 0xfe, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18}
	for _, test := range []struct {
		layout ByteLayout
		signed bool
		want   []int32
	}{
		{ByteLayout{Step: 3, Stride: 9, Size: 1, Offset: 2}, false, []int32{255, 6, 12, 15}},
		{ByteLayout{Step: 3, Stride: 9, Size: 1, Offset: 2}, true, []int32{-1, 6, 12, 15}},
		{ByteLayout{Step: 4, Stride: 8, Size: 2, Offset: 2, BigEndian: true}, true, []int32{-2, 0x0708, 0x0b0c, 0x0f10}},
		{ByteLayout{Step: 4, Stride: 8, Size: 2, Offset: 2}, false, []int32{0xfeff, 0x0807, 0x0c0b, 0x100f}},
	} {
		c := Component{Width: 2, Height: 2, Precision: 16, Signed: test.signed}
		if err := c.ReadBytes(src, test.layout); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(c.Samples, test.want) {
			t.Errorf("%+v: got %d, want %d", test.layout, c.Samples, test.want)
		}
		dst := bytes.Clone(src)
		clear(dst[test.layout.Offset:][:test.layout.Size])
		if err := c.WriteBytes(dst, test.layout); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(dst, src) {
			t.Errorf("%+v: WriteBytes gave %d", test.layout, dst)
		}
		if c.ReadBytes(src[:12], test.layout) == nil {
			t.Errorf("%+v: there is no error for a slice that is too small", test.layout)
		}
	}
}

// TestEncodeErrors makes sure that the encoder finds incorrect options.
func TestEncodeErrors(t *testing.T) {
	good := colorPicture(20, 20, ColorSRGB, 8, ChannelColor, ChannelColor)
	short := colorPicture(20, 20, ColorSRGB, 8, ChannelColor)
	short.Components[0].Samples = short.Components[0].Samples[:300]
	for name, test := range map[string]struct {
		img *Image
		o   EncodeOptions
	}{
		"no components":   {&Image{Bounds: image.Rect(0, 0, 5, 5)}, EncodeOptions{}},
		"no size":         {&Image{Components: good.Components}, EncodeOptions{}},
		"few samples":     {short, EncodeOptions{}},
		"resolutions":     {good, EncodeOptions{Resolutions: 40}},
		"block size":      {good, EncodeOptions{BlockWidth: 48}},
		"two limits":      {good, EncodeOptions{Rates: []float32{1}, Quality: []float32{1}}},
		"tile origin":     {good, EncodeOptions{TileSize: image.Pt(9, 9), TileOrigin: image.Pt(3, 0)}},
		"few bit planes":  {good, EncodeOptions{BitPlanes: []int{1, 2}}},
		"few packets":     {good, EncodeOptions{Changes: []ProgressionChange{{EndResolution: 1, EndComponent: 1, EndLayer: 1}}}},
		"matrix size":     {good, EncodeOptions{Matrix: &MatrixTransform{Matrix: []float32{1}, Offsets: []int{0}}}},
		"singular matrix": {good, EncodeOptions{Matrix: &MatrixTransform{Matrix: make([]float32, 4), Offsets: []int{0, 0}}}},
		"guard bits":      {good, EncodeOptions{GuardBits: 8}},
	} {
		if _, err := Encode(test.img, &test.o); err == nil {
			t.Errorf("%s: there is no error", name)
		}
	}
}
