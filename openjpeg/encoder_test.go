// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import (
	"bytes"
	"fmt"
	"image"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// settings gives the options in the format of reference/oracle.c.
//
// Parameters:
//   - img: the picture.
func (o *EncodeOptions) settings(img *Image) string {
	var s strings.Builder
	// set writes one setting. The value can be a number, a boolean, or a list.
	set := func(name string, value any) {
		switch v := value.(type) {
		case bool:
			if v {
				fmt.Fprintf(&s, " %s=1", name)
			}
		case []int, []float32:
			if text := strings.Trim(fmt.Sprint(v), "[]"); text != "" {
				fmt.Fprintf(&s, " %s=%s", name, strings.ReplaceAll(text, " ", ","))
			}
		case int:
			if v != 0 {
				fmt.Fprintf(&s, " %s=%d", name, v)
			}
		}
	}
	set("file", !o.Raw)
	set("irreversible", o.Irreversible)
	set("mct", o.usesTransform(img))
	set("rates", o.Rates)
	set("quality", o.Quality)
	set("planes", o.BitPlanes)
	set("maxstream", o.MaxSize)
	set("maxcomponent", o.MaxComponentSize)
	set("resolutions", o.Resolutions)
	set("blockw", o.BlockWidth)
	set("blockh", o.BlockHeight)
	set("mode", int(o.BlockStyle))
	var w, h, changes []int
	for _, p := range o.Precincts {
		w, h = append(w, p.X), append(h, p.Y)
	}
	set("precw", w)
	set("prech", h)
	set("order", int(o.Progression))
	for _, c := range o.Changes {
		changes = append(changes, c.Tile+1, c.FirstResolution, c.FirstComponent, c.EndLayer, c.EndResolution,
			c.EndComponent, int(c.Progression))
	}
	set("changes", changes)
	set("tilew", o.TileSize.X)
	set("tileh", o.TileSize.Y)
	set("tilex", o.TileOrigin.X)
	set("tiley", o.TileOrigin.Y)
	if o.TileParts != 0 {
		fmt.Fprintf(&s, " parts=%c", o.TileParts)
	}
	style := 0
	for i, flag := range []bool{len(o.Precincts) > 0, o.SOP, o.EPH} {
		if flag {
			style |= 1 << i
		}
	}
	set("style", style)
	set("plt", o.PLT)
	set("tlm", o.TLM)
	set("guard", o.GuardBits)
	set("profile", int(o.Profile))
	return s.String()
}

// randomOptions makes random options for the encoder.
//
// Parameters:
//   - r: the random numbers.
//   - img: the picture.
func randomOptions(r *rand.Rand, img *Image) *EncodeOptions {
	one := func(n int) bool { return r.IntN(n) == 0 }
	o := &EncodeOptions{
		Raw: !one(4), Irreversible: one(2), Transform: TransformOff,
		SOP: one(4), EPH: one(4), PLT: one(4), TLM: one(4),
		Progression: Progression(r.IntN(5)),
	}
	w, h := img.Bounds.Dx(), img.Bounds.Dy()
	if one(3) {
		tw, th := w/(1+r.IntN(4))+1+r.IntN(9), h/(1+r.IntN(4))+1+r.IntN(9)
		// The first tile must contain the origin of the picture.
		x, y := img.Bounds.Min.X, img.Bounds.Min.Y
		o.TileSize = image.Pt(tw, th)
		o.TileOrigin = image.Pt(x-r.IntN(min(x+1, tw)), y-r.IntN(min(y+1, th)))
		w, h = tw, th
	}
	o.Resolutions = 1 + r.IntN(1+min(floorLog2(w), floorLog2(h), 6))
	bw := 2 + r.IntN(6)
	o.BlockWidth, o.BlockHeight = 1<<bw, 1<<(2+r.IntN(min(10-bw, 6)))
	if one(2) {
		o.BlockStyle = BlockStyle(r.IntN(64))
	}
	if one(3) {
		for range 1 + r.IntN(o.Resolutions) {
			o.Precincts = append(o.Precincts, image.Pt(1<<(4+r.IntN(5)), 1<<(4+r.IntN(5))))
		}
	}
	if one(2) {
		o.Transform = TransformAuto
	}
	layers := 1
	switch r.IntN(5) {
	case 0:
		layers = 3
		o.Rates = []float32{float32(20 + r.IntN(80)), 5 + 10*r.Float32(), float32(r.IntN(4))}
	case 1:
		layers = 2
		o.Quality = []float32{float32(20 + r.IntN(10)), 30 + 20*r.Float32()}
	case 2:
		o.Rates = []float32{1 + 30*r.Float32()}
	case 3:
		layers = 1 + r.IntN(3)
		for layer := range layers {
			for range 3 * o.Resolutions {
				o.BitPlanes = append(o.BitPlanes, 5*(layer+1)+r.IntN(2))
			}
		}
	}
	if one(6) && o.Resolutions > 1 && o.TileSize.X == 0 {
		// The first progression has some of the resolutions, the second has the others.
		n, half := len(img.Components), o.Resolutions/2
		o.Changes = []ProgressionChange{
			{EndResolution: half, EndComponent: n, EndLayer: layers, Progression: Progression(r.IntN(5))},
			{FirstResolution: half, EndResolution: o.Resolutions, EndComponent: n, EndLayer: layers,
				Progression: Progression(r.IntN(5))},
		}
	}
	if one(4) {
		o.TileParts = TilePartDivision("RLCP"[r.IntN(4)])
	}
	if one(6) {
		o.GuardBits = 1 + r.IntN(6)
	}
	return o
}

// defectInC tells if a defect of the C encoder changes its result. DETAILS.md describes the
// defects. The result is an empty string if there is no defect.
//
// Parameters:
//   - img: the picture.
//   - o: the options.
func defectInC(t *testing.T, img *Image, o *EncodeOptions) string {
	p, err := newEncodePlan(img, *o)
	if err != nil {
		t.Fatal(err)
	}
	numTiles := p.tilesX * p.tilesY
	switch {
	case o.TileParts != 0 && len(o.Changes) > 0:
		return "tile-parts with progression changes"
	case o.TileParts == TilePartsPrecincts && o.Progression.byPosition():
		return "tile-parts by precinct with a positional progression"
	case !o.Raw && slices.ContainsFunc(img.Components, func(c Component) bool {
		return c.Precision == img.Components[0].Precision && c.Signed != img.Components[0].Signed
	}):
		return "file header with different signs"
	}
	b := img.Bounds
	for _, c := range p.comps {
		if numTiles > 1 && ceilDiv(b.Dx(), c.dx) != ceilDiv(b.Max.X, c.dx)-ceilDiv(b.Min.X, c.dx) {
			return "incorrect row length of a component"
		}
	}
	for i := range numTiles {
		e, err := newTileEncoder(p, i)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range e.grid.comps {
			for r, pos := range c.rects {
				switch {
				case pos.empty() && !c.rects[r+min(1, len(c.rects)-1-r)].empty() && !o.Irreversible && pos.x0&1 != 0:
					return "horizontal transform without samples"
				case pos.empty() && o.TileParts != 0 && !o.Progression.byPosition():
					return "packets of empty resolutions"
				case r > 0 && numTiles > 1 && len(o.Rates)+len(o.Quality) > 0 &&
					(pos.width() == 1 || pos.height() == 1):
					return "code blocks of the previous tile in empty bands"
				}
			}
		}
	}
	return ""
}

// TestEncodeSweep compares the encoder with the C library for many random settings.
func TestEncodeSweep(t *testing.T) {
	c := startOracle(t)
	count := 1500
	if testing.Short() {
		count = 200
	}
	valid := 0
	for seed := range count {
		r := rand.New(rand.NewPCG(uint64(seed), 2))
		img := randomPicture(r)
		o := randomOptions(r, img)
		settings := o.settings(img)
		got, err := Encode(img, o)
		if err != nil {
			if !strings.Contains(err.Error(), "tile-parts") {
				t.Errorf("seed %d, %v,%s: %v", seed, img.Bounds, settings, err)
			}
			continue
		}
		if slices.ContainsFunc(img.Components, func(c Component) bool { return c.Width == 0 || c.Height == 0 }) {
			continue // The decoder in C does not accept a component without samples.
		}
		// The decoder in C must accept the result, also if the encoder in C has a defect.
		want, ok := c.decode(got, "")
		if !ok {
			t.Errorf("seed %d, %v,%s: C cannot decode the result", seed, img.Bounds, settings)
			continue
		}
		decoded, err := Decode(got)
		if err != nil {
			t.Errorf("seed %d, %v,%s: %v", seed, img.Bounds, settings, err)
			continue
		}
		compareImages(t, decoded, want)
		if defectInC(t, img, o) != "" {
			continue
		}
		reference, ok := c.encode(img, settings)
		if !ok {
			continue
		}
		valid++
		if !bytes.Equal(got, reference) {
			n := 0
			for n < min(len(got), len(reference)) && got[n] == reference[n] {
				n++
			}
			t.Errorf("seed %d, %v x %d,%s: got %d bytes, want %d, the first difference is at %d", seed, img.Bounds,
				len(img.Components), settings, len(got), len(reference), n)
		}
	}
	if valid < count/2 {
		t.Errorf("only %d of %d settings are valid", valid, count)
	}
	t.Logf("compared %d of %d settings", valid, count)
}

// colorPicture makes a picture with components that all have the same size.
//
// Parameters:
//   - w, h: size of the picture.
//   - space: the color space.
//   - precision: number of bits of a sample.
//   - kinds: the kind of each component.
func colorPicture(w, h int, space ColorSpace, precision int, kinds ...ChannelKind) *Image {
	comps := make([]Component, len(kinds))
	for i, k := range kinds {
		comps[i] = Component{Precision: precision, Kind: k}
	}
	img := newPicture(rand.New(rand.NewPCG(1, uint64(w))), image.Rect(0, 0, w, h), comps...)
	img.ColorSpace = space
	return img
}

// TestEncodeAgainstC compares the encoder with the C library for profiles, size limits, and
// file headers.
func TestEncodeAgainstC(t *testing.T) {
	const color, alpha = ChannelColor, ChannelOpacity
	rgb := []ChannelKind{color, color, color}
	profile := colorPicture(30, 20, ColorSRGB, 8, rgb...)
	profile.ICCProfile = []byte("an ICC profile")
	tests := []struct {
		name    string
		img     *Image
		options EncodeOptions
	}{
		{"defaults", colorPicture(200, 150, ColorSRGB, 8, rgb...), EncodeOptions{}},
		{"gray", colorPicture(200, 150, ColorGray, 8, color), EncodeOptions{}},
		{"gray and alpha", colorPicture(20, 15, ColorGray, 8, color, alpha), EncodeOptions{Resolutions: 3}},
		{"RGB and alpha", colorPicture(20, 15, ColorSRGB, 16, color, color, color, alpha), EncodeOptions{Resolutions: 3}},
		{"YCC", colorPicture(20, 15, ColorSYCC, 8, rgb...), EncodeOptions{Resolutions: 3}},
		{"ICC profile", profile, EncodeOptions{Resolutions: 4}},
		{"many components", colorPicture(9, 7, ColorGray, 8, make([]ChannelKind, 300)...), EncodeOptions{Raw: true, Resolutions: 2}},
		{"high precision", colorPicture(70, 80, ColorGray, 24, color), EncodeOptions{Raw: true}},
		{"many packets", colorPicture(700, 800, ColorGray, 8, color), EncodeOptions{Raw: true, PLT: true,
			Precincts: []image.Point{{X: 8, Y: 8}}, BlockWidth: 4, BlockHeight: 4, Irreversible: true,
			Resolutions: 3}},
		{"many tiles", colorPicture(700, 800, ColorGray, 8, color), EncodeOptions{Raw: true, TLM: true,
			TileSize: image.Pt(20, 30), Resolutions: 2}},
		{"cinema 2K small", colorPicture(640, 480, ColorSRGB, 12, rgb...), EncodeOptions{Raw: true, Profile: Cinema2K}},
		{"cinema 2K", colorPicture(2048, 1080, ColorSRGB, 12, rgb...), EncodeOptions{Raw: true, Profile: Cinema2K}},
		{"cinema 2K limits", colorPicture(640, 480, ColorSRGB, 12, rgb...), EncodeOptions{Raw: true, Profile: Cinema2K,
			MaxSize: 100000, MaxComponentSize: 30000}},
		{"cinema 4K", colorPicture(2600, 1200, ColorSRGB, 12, rgb...), EncodeOptions{Raw: true, Profile: Cinema4K,
			Resolutions: 7, MaxSize: 200000}},
		{"cinema not permitted", colorPicture(640, 480, ColorSRGB, 8, rgb...), EncodeOptions{Raw: true, Profile: Cinema2K}},
		{"IMF 2K", colorPicture(640, 480, ColorSRGB, 12, rgb...), EncodeOptions{Raw: true, Irreversible: true,
			Profile: IMF2K + IMFLevel(4, 1), MaxSize: 90000, MaxComponentSize: 40000, Rates: []float32{0}}},
		{"IMF 2K layers", colorPicture(640, 480, ColorSRGB, 12, rgb...), EncodeOptions{Raw: true, Irreversible: true,
			Profile: IMF2K + IMFLevel(4, 1), Rates: []float32{40, 20}}},
		{"IMF 2K reversible", colorPicture(1100, 480, ColorSRGB, 12, rgb...), EncodeOptions{Raw: true,
			Profile: IMF2KR + IMFLevel(4, 1)}},
		{"IMF 4K", colorPicture(2100, 480, ColorSRGB, 12, rgb...), EncodeOptions{Raw: true, Irreversible: true,
			Profile: IMF4K + IMFLevel(6, 3), Resolutions: 7}},
		{"IMF 8K reversible", colorPicture(4100, 200, ColorSRGB, 12, rgb...), EncodeOptions{Raw: true,
			Profile: IMF8KR + IMFLevel(6, 3)}},
		{"size", colorPicture(300, 200, ColorSRGB, 8, rgb...), EncodeOptions{MaxSize: 20000, Rates: []float32{100, 20, 1}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			c := startOracle(t)
			got, err := Encode(test.img, &test.options)
			if err != nil {
				t.Fatal(err)
			}
			want, ok := c.encode(test.img, test.options.settings(test.img))
			if !ok {
				t.Fatal("C cannot encode the picture")
			}
			if !bytes.Equal(got, want) {
				n := 0
				for n < min(len(got), len(want)) && got[n] == want[n] {
					n++
				}
				t.Errorf("got %d bytes, want %d, the first difference is at %d", len(got), len(want), n)
			}
		})
	}
}
