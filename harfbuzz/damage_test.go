package harfbuzz

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/avsuite-go/imagelibs/harfbuzz/internal/ot"
)

// plainMetrics gives simple metrics. The glyph of a character is its number modulo
// the number of glyphs.
type plainMetrics int

func (m plainMetrics) NominalGlyph(char rune) (GID, bool)      { return GID(int(char) % int(m)), true }
func (m plainMetrics) VariationGlyph(char, _ rune) (GID, bool) { return 0, false }
func (m plainMetrics) HorizontalAdvance(g GID) Position        { return 500 + Position(g%16) }
func (m plainMetrics) VerticalAdvance(GID) Position            { return -1000 }
func (m plainMetrics) VerticalOrigin(GID) (x, y Position)      { return 250, 800 }
func (m plainMetrics) Extents(GID) (GlyphExtents, bool) {
	return GlyphExtents{10, 700, 480, -700}, true
}
func (m plainMetrics) ContourPoint(GID, uint16) (x, y Position, ok bool) { return 1, 2, true }
func (m plainMetrics) Kerning(first, second GID) Position                { return Position(first) - Position(second) }

// damageTexts has texts for all types of shapers.
var damageTexts = []string{
	"office fi 1/2 AVA", "السلام عليكم", "שָׁלוֹם", "क्षत्रिय र्कि", "ကြောင်း", "ខ្មែរ", "สวัสดีครับ", "한국어 각", "བོད་སྐད", "ᠮᠣᠩᠭᠣᠯ", "ꦗꦮ",
}

// shapeAll shapes texts with a font. It must not stop the program.
//
// tables has the tables of the font.
func shapeAll(tables map[string][]byte, texts ...string) {
	const glyphs, upem = 40, 1000
	face := NewFace(func(tag string) []byte { return tables[tag] }, glyphs, upem)
	font := NewFont(face, plainMetrics(glyphs), Size{XScale: upem, YScale: upem, XPPEM: 20, YPPEM: 20, Points: 12})
	b := NewBuffer()
	for _, text := range texts {
		for _, vertical := range []bool{false, true} {
			b.Clear()
			b.AddRunes([]rune(text), 0, -1)
			b.GuessSegmentProperties()
			if vertical {
				b.Props.Direction = TopToBottom
			}
			b.Shape(font, []Feature{{Tag: ot.MustNewTag("aalt"), Value: 1, End: FeatureGlobalEnd}})
		}
	}
}

// layoutTags has the tables that the package reads.
var layoutTags = []string{"GSUB", "GPOS", "GDEF", "morx", "kerx", "kern", "ankr", "trak", "feat", "ltag", "STAT"}

// readTables returns the tables of a TrueType or OpenType file that the package uses.
//
// file is the content of the file.
func readTables(file []byte) map[string][]byte {
	tables := map[string][]byte{}
	if len(file) < 12 {
		return tables
	}
	be := func(i int) int { return int(file[i])<<24 | int(file[i+1])<<16 | int(file[i+2])<<8 | int(file[i+3]) }
	for i := 12; i+16 <= len(file) && i < 12+16*(be(4)>>16); i += 16 {
		tag, start, length := string(file[i:i+4]), be(i+8), be(i+12)
		if slices.Contains(layoutTags, tag) && start < len(file) {
			tables[tag] = file[start:min(start+length, len(file))]
		}
	}
	return tables
}

// TestDamagedFonts shapes texts with random changes in the tables of the fonts of
// the C library.
func TestDamagedFonts(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(reference(t), "data", "*", "fonts", "*.[ot]tf"))
	for i, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		tables := readTables(data)
		if len(tables) == 0 {
			continue
		}
		t.Run(filepath.Base(file), func(t *testing.T) {
			t.Parallel()
			random := rand.New(rand.NewPCG(1, uint64(i)))
			for range 40 {
				changed := map[string][]byte{}
				for tag, table := range tables {
					table = slices.Clone(table)
					for range min(1+random.IntN(8), len(table)) {
						// The first bytes have the structure of the table.
						limit := min(len(table), 1<<(3+random.IntN(14)))
						table[random.IntN(limit)] = byte(random.IntN(256) >> random.IntN(8))
					}
					changed[tag] = table[:len(table)-random.IntN(2)*random.IntN(len(table)+1)]
				}
				shapeAll(changed, damageTexts...)
			}
		})
	}
}
