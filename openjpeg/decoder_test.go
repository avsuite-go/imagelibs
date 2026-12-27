// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import (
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
