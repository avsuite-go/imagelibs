// Use of this source code is governed by the FreeType Project License in the LICENSE file.

package freetype

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write testdata/golden.txt again")

const goldenFile = "testdata/golden.txt"

// openTestFont opens a font of the directory testdata, with its metrics file if there is one.
func openTestFont(t testing.TB, name string) *Font {
	t.Helper()
	file, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	f, err := Open(file, 0)
	if err != nil {
		t.Fatal(name, err)
	}
	if metrics, err := os.ReadFile(filepath.Join("testdata", strings.TrimSuffix(name, filepath.Ext(name))+".afm")); err == nil {
		if err := f.Attach(metrics); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// ownFonts has the font files in the directory testdata.
var ownFonts = []string{"truetype.ttf", "opentype.otf", "variable.otf", "type1.pfb"}

// golden returns the checksums of the results for all fonts in the directory testdata.
func golden(t testing.TB) string {
	var b strings.Builder
	for _, name := range ownFonts {
		f := openTestFont(t, name)
		fmt.Fprintf(&b, "%s: font %016x\n", name, checksum([]byte(describeFont(f)+describeTables(f))))
		for _, c := range comparisons {
			size, err := c.apply(f)
			if err != nil {
				t.Fatal(err)
			}
			text := size + c.describeGlyphs(f, 1) + c.describeShapes(f, 1) + describeKerning(f, 1)
			fmt.Fprintf(&b, "%s: %s %016x\n", name, c.name, checksum([]byte(text)))
		}
	}
	return b.String()
}

// writeGolden writes the file with the checksums, if the comparison with the C library had no error.
func writeGolden(t *testing.T) {
	t.Cleanup(func() {
		if t.Failed() {
			return
		}
		if err := os.WriteFile(goldenFile, []byte(golden(t)), 0o644); err != nil {
			t.Error(err)
		}
	})
}

// TestGolden compares the results with checksums. Thus it does not need the C library.
func TestGolden(t *testing.T) {
	want, err := os.ReadFile(goldenFile)
	if err != nil {
		t.Fatal(err)
	}
	got, lines := strings.Split(golden(t), "\n"), strings.Split(string(want), "\n")
	if len(got) != len(lines) {
		t.Fatalf("got %d lines, want %d", len(got), len(lines))
	}
	for i, line := range got {
		if line != lines[i] {
			t.Errorf("got %s, want %s", line, lines[i])
		}
	}
}

// exercise uses all functions with a file that can be damaged. It must not stop the program.
func exercise(file []byte) {
	f, err := Open(file, 0)
	if err != nil {
		return
	}
	describeFont(f)
	describeTables(f)
	for _, c := range comparisons {
		if _, err := c.apply(f); err != nil {
			continue
		}
		for g := range min(f.Info().Glyphs, 12) {
			if glyph, err := f.Load(g, c.options); err == nil && !c.options.Unscaled {
				glyph.Render(true)
				describeShapes(f, g, c.options, thickness)
			}
			f.Kerning(g, g+1)
		}
	}
}

// TestDamagedFonts opens fonts with random changes.
func TestDamagedFonts(t *testing.T) {
	rounds := 400
	if testing.Short() {
		rounds = 40
	}
	for _, name := range ownFonts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			for round := range rounds {
				r := rand.New(rand.NewPCG(uint64(round), 1))
				damaged := append([]byte(nil), file...)
				for range 1 + r.IntN(8) {
					// Most of the important numbers are near the start.
					limit := len(damaged) >> (2 * r.IntN(3))
					damaged[r.IntN(limit)] = [...]byte{0, 0xFF, byte(r.Uint32())}[r.IntN(3)]
				}
				if round%4 == 0 {
					damaged = damaged[:r.IntN(len(damaged))]
				}
				exercise(damaged)
			}
		})
	}
}

// FuzzOpen searches for files that stop the program.
func FuzzOpen(f *testing.F) {
	for _, name := range ownFonts {
		file, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(file)
	}
	f.Fuzz(func(t *testing.T, file []byte) { exercise(file) })
}

// TestNoFormat makes sure that a file that is not a font gives the correct error.
func TestNoFormat(t *testing.T) {
	for _, file := range []string{"", "GIF89a", strings.Repeat("x", 1000)} {
		if _, err := Open([]byte(file), 0); err != ErrFormat {
			t.Errorf("%.6q: got %v, want %v", file, err, ErrFormat)
		}
	}
}

// BenchmarkOpen measures the time to open a font.
func BenchmarkOpen(b *testing.B) {
	for _, name := range ownFonts {
		file, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			b.Fatal(err)
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Open(file, 0); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkGlyph measures the time to load and draw one glyph with the options that programs usually use.
func BenchmarkGlyph(b *testing.B) {
	for _, name := range ownFonts {
		for _, size := range []int64{12, 96} {
			for _, render := range []bool{false, true} {
				b.Run(fmt.Sprintf("%s/size=%d/render=%v", name, size, render), func(b *testing.B) {
					f := openTestFont(b, name)
					f.SetSize(size*64, 0, 72, 72)
					b.ReportAllocs()
					for i := 0; b.Loop(); i++ {
						g, err := f.Load(1+i%(f.Info().Glyphs-1), LoadOptions{Target: TargetLight})
						if err == nil && render {
							_, err = g.Render(true)
						}
						if err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		}
	}
}
