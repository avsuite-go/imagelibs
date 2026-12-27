// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// These tests do not use the C library. The hashes are from this port when its results were
// equal to the results of the C library.

// addImage adds a picture to a hash.
//
// Parameters:
//   - h: the hash.
//   - img: the picture.
func addImage(h hash.Hash, img *Image) {
	binary.Write(h, binary.LittleEndian, []int64{int64(img.Bounds.Min.X), int64(img.Bounds.Min.Y),
		int64(img.Bounds.Max.X), int64(img.Bounds.Max.Y), int64(img.ColorSpace)})
	for i := range img.Components {
		c := &img.Components[i]
		binary.Write(h, binary.LittleEndian, []int64{int64(c.Width), int64(c.Height), int64(c.Precision)})
		for y := range c.Height {
			binary.Write(h, binary.LittleEndian, c.Row(y))
		}
	}
}

// checkHash compares a hash with the correct value.
//
// Parameters:
//   - t: the test.
//   - h: the hash.
//   - want: the start of the correct value, as hexadecimal digits.
func checkHash(t *testing.T, h hash.Hash, want string) {
	t.Helper()
	if got := hex.EncodeToString(h.Sum(nil))[:16]; got != want {
		t.Errorf("the hash is %s, want %s", got, want)
	}
}

// TestGoldenFiles decodes some high-throughput files.
func TestGoldenFiles(t *testing.T) {
	for name, want := range map[string]string{
		"ht_yuv.jph":        "497ac039e7fc381a",
		"ht_gray16.jph":     "211c745a25ad8c02",
		"ht_reversible.j2c": "187aad7564149066",
	} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			img, err := Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			h := sha256.New()
			addImage(h, img)
			checkHash(t, h, want)
		})
	}
}

// TestGoldenSweep encodes and decodes pictures with random settings.
func TestGoldenSweep(t *testing.T) {
	encoded, decoded := sha256.New(), sha256.New()
	for seed := range 300 {
		r := rand.New(rand.NewPCG(uint64(seed), 3))
		img := randomPicture(r)
		data, err := Encode(img, randomOptions(r, img))
		if err != nil {
			continue // Some random options are not possible.
		}
		encoded.Write(data)
		got, err := Decode(data)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		addImage(decoded, got)
	}
	t.Run("encoder", func(t *testing.T) { checkHash(t, encoded, "5ee602d3a2b3da10") })
	t.Run("decoder", func(t *testing.T) { checkHash(t, decoded, "43a47bf4f5f55748") })
}
