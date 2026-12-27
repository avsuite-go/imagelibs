// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg_test

import (
	"fmt"
	"image"
	"log"

	"github.com/avsuite-go/imagelibs/openjpeg"
)

// Example compresses packed RGB pixels, and decodes them at half of the size.
func Example() {
	const width, height = 64, 48
	pixels := make([]byte, width*height*3)
	img := &openjpeg.Image{Bounds: image.Rect(0, 0, width, height), ColorSpace: openjpeg.ColorSRGB}
	for i := range 3 {
		c := openjpeg.Component{Width: width, Height: height, Precision: 8}
		if err := c.ReadBytes(pixels, openjpeg.ByteLayout{Offset: i, Step: 3, Stride: 3 * width, Size: 1}); err != nil {
			log.Fatal(err)
		}
		img.Components = append(img.Components, c)
	}
	// The file is 20 times smaller than the pixels, or less.
	data, err := openjpeg.Encode(img, &openjpeg.EncodeOptions{Irreversible: true, Rates: []float32{20}})
	if err != nil {
		log.Fatal(err)
	}

	d, err := openjpeg.NewDecoder(data)
	if err != nil {
		log.Fatal(err)
	}
	small, err := d.Decode(&openjpeg.DecodeOptions{Reduce: 1})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(small.Components[0].Width, small.Components[0].Height)
	// Output: 32 24
}
