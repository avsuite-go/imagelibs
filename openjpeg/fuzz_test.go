// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// FuzzDecode makes sure that the decoder does not panic for incorrect files, and that all
// ways to decode a file accept the same data.
func FuzzDecode(f *testing.F) {
	for seed := range 40 {
		r := rand.New(rand.NewPCG(uint64(seed), 4))
		img := randomPicture(r)
		if data, err := Encode(img, randomOptions(r, img)); err == nil && len(data) < 5000 {
			f.Add(data)
		}
	}
	files, err := filepath.Glob("testdata/*.j*")
	if err != nil {
		f.Fatal(err)
	}
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := NewDecoder(data)
		if err != nil {
			return
		}
		for _, o := range []DecodeOptions{{}, {Lenient: true}, {Reduce: 1, NoPalette: true}} {
			o.MaxSamples, o.Workers = 1<<18, 1
			img, err := d.Decode(&o)
			if err != nil {
				continue
			}
			for i := range img.Components {
				if c := &img.Components[i]; len(c.Samples) < c.Width*c.Height {
					t.Fatalf("component %d has only %d samples", i, len(c.Samples))
				}
			}
		}
	})
}

// FuzzEncode makes sure that the encoder does not panic for incorrect options, and that the
// decoder accepts the result.
func FuzzEncode(f *testing.F) {
	f.Add(uint64(1), 64, 64, 6, 0, 0, 0, 0, 0, 0, uint8(0))
	f.Fuzz(func(t *testing.T, seed uint64, blockW, blockH, resolutions, tile, precinct, guard, profile, size, layers int, flags uint8) {
		r := rand.New(rand.NewPCG(seed, 5))
		img := randomPicture(r)
		o := randomOptions(r, img)
		o.BlockWidth, o.BlockHeight, o.Resolutions, o.GuardBits = blockW, blockH, resolutions, guard
		o.Profile, o.MaxSize, o.MaxComponentSize, o.Workers = Profile(profile), size, size/2, 1
		o.TileSize.X += tile
		if len(o.Precincts) > 0 {
			o.Precincts[0].X = precinct
		}
		if len(o.Changes) > 0 {
			o.Changes[0].EndLayer = layers
		}
		o.Irreversible = flags&1 != 0
		o.PLT, o.TLM = flags&2 != 0, flags&4 != 0
		data, err := Encode(img, o)
		if err != nil {
			return
		}
		if _, err := Decode(data); err != nil {
			t.Errorf("%v %+v: %v", img.Bounds, o, err)
		}
	})
}
