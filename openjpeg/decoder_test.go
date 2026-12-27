// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import (
	"fmt"
	"image"
	"math/rand/v2"
	"testing"
)

// TestDecodeAgainstC compares the decoder with the C library for different settings of
// the encoder.
func TestDecodeAgainstC(t *testing.T) {
	c := startOracle(t)
	rgb := []Component{{Precision: 8}, {Precision: 8}, {Precision: 8}}
	for _, test := range []struct {
		name, encode, decode string
		comps                []Component
		options              *DecodeOptions
	}{
		{name: "lossless", comps: rgb},
		{name: "lossless transform", encode: "mct=1", comps: rgb},
		{name: "irreversible", encode: "irreversible=1 rates=20", comps: rgb},
		{name: "irreversible transform", encode: "mct=1 irreversible=1 rates=20", comps: rgb},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := rand.New(rand.NewPCG(1, 2))
			img := newPicture(r, image.Rect(0, 0, 257, 301), test.comps...)
			data, ok := c.encode(img, test.encode)
			if !ok {
				t.Fatal("the C encoder reports an error")
			}
			want, ok := c.decode(data, test.decode)
			if !ok {
				t.Fatal("the C decoder reports an error")
			}
			d, err := NewDecoder(data)
			if err != nil {
				t.Fatal(err)
			}
			got, err := d.Decode(test.options)
			if err != nil {
				t.Fatal(err)
			}
			compareImages(t, got, want)
		})
	}
}

// randomPicture makes a picture with random components.
//
// Parameters:
//   - r: the random numbers.
func randomPicture(r *rand.Rand) *Image {
	x, y := 0, 0
	if r.IntN(3) == 0 {
		x, y = r.IntN(70), r.IntN(70)
	}
	size := 1 << r.IntN(9)
	bounds := image.Rect(x, y, x+1+r.IntN(size), y+1+r.IntN(size))
	comps := make([]Component, 1+r.IntN(4))
	same := r.IntN(3) > 0
	for i := range comps {
		comps[i] = Component{Precision: 1 + r.IntN(16), Signed: r.IntN(4) == 0}
		if r.IntN(2) == 0 {
			comps[i].Precision = 8
		}
		if r.IntN(3) == 0 && i > 0 {
			comps[i].DX, comps[i].DY = 1+r.IntN(2), 1+r.IntN(2)
		}
		if same {
			comps[i] = comps[0]
		}
	}
	return newPicture(r, bounds, comps...)
}

// TestDecodeSweep compares the decoder with the C library for many random settings.
func TestDecodeSweep(t *testing.T) {
	c := startOracle(t)
	count := 1500
	if testing.Short() {
		count = 200
	}
	valid := 0
	for seed := range count {
		r := rand.New(rand.NewPCG(uint64(seed), 1))
		img := randomPicture(r)
		o := randomOptions(r, img)
		if _, err := Encode(img, o); err != nil {
			continue // The C encoder makes an incorrect stream for some of these options.
		}
		settings := o.settings(img)
		if r.IntN(10) == 0 {
			settings += fmt.Sprintf(" roicomponent=0 roishift=%d", r.IntN(12))
		}
		data, ok := c.encode(img, settings)
		if !ok {
			continue
		}
		options := &DecodeOptions{}
		decode := ""
		d, err := NewDecoder(data)
		if err != nil {
			t.Fatalf("seed %d, %v, %s: %v", seed, img.Bounds, settings, err)
		}
		info := d.Info()
		if r.IntN(3) == 0 {
			options.Reduce = r.IntN(info.Resolutions)
			options.Layers = r.IntN(info.Layers + 1)
			decode = fmt.Sprintf("reduce=%d layers=%d", options.Reduce, options.Layers)
		}
		if r.IntN(4) == 0 && len(img.Components) > 1 {
			options.Components = []int{len(img.Components) - 1, 0}
			decode += fmt.Sprintf(" components=%d,0", len(img.Components)-1)
		}
		if r.IntN(3) == 0 && info.Reversible {
			b := img.Bounds
			a := image.Rect(0, 0, 1+r.IntN(b.Dx()), 1+r.IntN(b.Dy()))
			options.Area = a.Add(image.Pt(r.IntN(b.Dx()-a.Dx()+1), r.IntN(b.Dy()-a.Dy()+1))).Add(b.Min)
			a = options.Area
			decode += fmt.Sprintf(" area=%d,%d,%d,%d", a.Min.X, a.Min.Y, a.Max.X, a.Max.Y)
		}
		want, ok := c.decode(data, decode)
		if !ok {
			continue
		}
		valid++
		got, err := d.Decode(options)
		if err != nil {
			t.Fatalf("seed %d, %v, %s, %s: %v", seed, img.Bounds, settings, decode, err)
		}
		if !t.Run(fmt.Sprint(seed), func(t *testing.T) { compareImages(t, got, want) }) {
			t.Fatalf("%v, %s, %s", img.Bounds, settings, decode)
		}
	}
	if valid < count/2 {
		t.Errorf("only %d of %d settings are valid", valid, count)
	}
	t.Logf("compared %d of %d settings", valid, count)
}
