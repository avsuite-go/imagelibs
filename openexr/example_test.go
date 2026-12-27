// Use of this source code is governed by the BSD license in the LICENSE file.

package openexr_test

import (
	"bytes"
	"fmt"
	"log"

	"github.com/avsuite-go/imagelibs/openexr"
)

// Example writes a small picture and reads one row of its red channel.
func Example() {
	const width, height = 4, 2
	pixels := make([]openexr.RGBA, width*height)
	for i := range pixels {
		// The value 1 is white. A lamp or the sun can have a much larger value.
		pixels[i] = openexr.RGBA{R: openexr.HalfOf(float32(i) * 100), G: openexr.HalfOf(0.5), A: openexr.HalfOf(1)}
	}
	var file bytes.Buffer
	if err := openexr.EncodeRGBA(&file, pixels, width, openexr.WriteRGBA, openexr.ZIP, nil); err != nil {
		log.Fatal(err)
	}

	f, err := openexr.Open(file.Bytes(), nil)
	if err != nil {
		log.Fatal(err)
	}
	part := f.Parts[0]
	var chunk openexr.Chunk
	if err := part.ReadChunk(0, &chunk); err != nil {
		log.Fatal(err)
	}
	for i, c := range part.Channels {
		if c.Name == "R" {
			fmt.Println(chunk.Float32s(nil, i, 1))
		}
	}
	// Output: [400 500 600 700]
}
