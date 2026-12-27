// Use of this source code is governed by the FreeType Project License in the LICENSE file.

package freetype_test

import (
	"fmt"
	"os"

	"github.com/avsuite-go/imagelibs/freetype"
)

// This example draws one letter as text.
func Example() {
	file, err := os.ReadFile("testdata/truetype.ttf")
	if err != nil {
		panic(err)
	}
	font, err := freetype.Open(file, 0)
	if err != nil {
		panic(err)
	}
	if _, err := font.SetSize(14*64, 0, 72, 72); err != nil {
		panic(err)
	}
	glyph, err := font.Load(font.GlyphIndex('g'), freetype.LoadOptions{Target: freetype.TargetLight})
	if err != nil {
		panic(err)
	}
	picture, err := glyph.Render(false)
	if err != nil {
		panic(err)
	}
	for y := range picture.Height {
		line := []byte("|")
		for _, level := range picture.Pix[y*picture.Width:][:picture.Width] {
			line = append(line, ".-+#"[level>>6])
		}
		fmt.Println(string(line))
	}
	// Output:
	// |..+##-##-
	// |.+#..+#-.
	// |.#-...#-.
	// |.#....#-.
	// |.#....#-.
	// |.#-...#-.
	// |.+#..+#-.
	// |..+##-#-.
	// |......#..
	// |.+-..-#..
	// |.-#+++...
}
