package harfbuzz

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/avsuite-go/imagelibs/harfbuzz/language"
)

// oracle is a process of the program reference/oracle.c, which uses the C library.
type oracle struct {
	t   testing.TB
	in  io.Writer
	out *bufio.Scanner
}

// startOracle starts the program. It skips the test if the C library is not available.
//
// t is the test. The program stops at its end. record gets a copy of all answers.
func startOracle(t testing.TB, record io.Writer) *oracle {
	t.Helper()
	cmd := exec.Command(filepath.Join(reference(t), "bin", "oracle"))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		cmd.Wait()
	})
	return newOracle(t, in, io.TeeReader(out, record))
}

// reference returns the directory of the C library. It skips the test t if the
// library is not available.
func reference(t testing.TB) string {
	t.Helper()
	dir := os.Getenv("IMAGELIBS_REFERENCE")
	if dir == "" {
		t.Skip("the C library is not available: IMAGELIBS_REFERENCE is empty")
	}
	return filepath.Join(dir, "harfbuzz")
}

// request sends one request and returns the lines of the answer.
//
// The parameters are a format and its values. The file oracle.c describes the
// requests.
func (o *oracle) request(format string, args ...any) []string {
	o.t.Helper()
	fmt.Fprintf(o.in, format+"\n", args...)
	line := func() string {
		if !o.out.Scan() {
			o.t.Fatalf("no answer for "+format+": %v", append(args, o.out.Err())...)
		}
		return o.out.Text()
	}
	n, err := strconv.Atoi(line())
	if err != nil {
		o.t.Fatal(err)
	}
	lines := make([]string, n)
	for i := range lines {
		lines[i] = line()
	}
	return lines
}

// oracleGlyph has the metrics of one glyph.
type oracleGlyph struct {
	horizontal, vertical, x, y Position
	hasExtents                 bool
	extents                    GlyphExtents
}

// oracleMetrics gives the metrics that the C library measured.
type oracleMetrics struct {
	*oracle
	chars      map[rune]GID
	variations map[[2]rune]GID
	glyphs     []oracleGlyph
	kerning    bool
}

func (m *oracleMetrics) NominalGlyph(char rune) (GID, bool) {
	g, ok := m.chars[char]
	return g, ok
}

func (m *oracleMetrics) VariationGlyph(char, selector rune) (GID, bool) {
	g, ok := m.variations[[2]rune{char, selector}]
	return g, ok
}

// glyph returns the metrics of a glyph, which are zero if there is no such glyph.
func (m *oracleMetrics) glyph(g GID) oracleGlyph {
	if int(g) < len(m.glyphs) {
		return m.glyphs[g]
	}
	return oracleGlyph{}
}

func (m *oracleMetrics) HorizontalAdvance(g GID) Position { return m.glyph(g).horizontal }
func (m *oracleMetrics) VerticalAdvance(g GID) Position   { return m.glyph(g).vertical }
func (m *oracleMetrics) VerticalOrigin(g GID) (x, y Position) {
	return m.glyph(g).x, m.glyph(g).y
}

func (m *oracleMetrics) Extents(g GID) (GlyphExtents, bool) {
	return m.glyph(g).extents, m.glyph(g).hasExtents
}

func (m *oracleMetrics) ContourPoint(g GID, index uint16) (x, y Position, ok bool) {
	var found int
	fmt.Sscan(m.request("point %d %d", g, index)[0], &found, &x, &y)
	return x, y, found != 0
}

func (m *oracleMetrics) Kerning(first, second GID) Position {
	if !m.kerning {
		return 0
	}
	return Position((first*7+second*13)%64) - 32
}

// font opens a font with the C library and with this package.
//
// path and index select the font. size is its size. If a scale is zero, the font
// uses font units. If kerning is true, the metrics have synthetic kerning.
func (o *oracle) font(path string, index int, size Size, kerning bool) *Font {
	flag := 0
	if kerning {
		flag = 1
	}
	lines := o.request("font %s\t%d %d %d %d %d %g %d", path, index, size.XScale, size.YScale, size.XPPEM, size.YPPEM, size.Points, flag)
	var glyphs, upem int
	fmt.Sscan(lines[0], &glyphs, &upem)
	m := &oracleMetrics{oracle: o, chars: map[rune]GID{}, variations: map[[2]rune]GID{}, kerning: kerning}
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		n := make([]int, len(f)-1)
		for i := range n {
			n[i], _ = strconv.Atoi(f[i+1])
		}
		switch f[0] {
		case "c":
			m.chars[rune(n[0])] = GID(n[1])
		case "v":
			m.variations[[2]rune{rune(n[0]), rune(n[1])}] = GID(n[2])
		case "g":
			m.glyphs = append(m.glyphs, oracleGlyph{
				Position(n[0]), Position(n[1]), Position(n[2]), Position(n[3]), n[4] != 0,
				GlyphExtents{Position(n[5]), Position(n[6]), Position(n[7]), Position(n[8])},
			})
		}
	}
	if size.XScale == 0 {
		size.XScale = int32(upem)
	}
	if size.YScale == 0 {
		size.YScale = int32(upem)
	}
	face := NewFace(func(tag string) []byte {
		data, _ := hex.DecodeString(o.request("table %s", tag)[0])
		return data
	}, glyphs, upem)
	return NewFont(face, m, size)
}

// sample is one text and its settings.
type sample struct {
	direction, script, language string
	flags                       Options
	level                       ClusterLevel
	invisible                   GID
	features                    []string
	before, text, after         []rune
}

var directions = map[string]Direction{
	"ltr": LeftToRight, "rtl": RightToLeft, "ttb": TopToBottom, "btt": BottomToTop,
}

// shape shapes the text with this package. The result has the format of the C program.
//
// b is a buffer that the function can use. font is the font.
func (s sample) shape(b *Buffer, font *Font) []string {
	b.Clear()
	b.AddRunes(slices.Concat(s.before, s.text, s.after), len(s.before), len(s.text))
	for i := range b.Info {
		b.Info[i].Cluster -= len(s.before)
	}
	b.Flags, b.ClusterLevel, b.Invisible = s.flags, s.level, s.invisible
	b.Props.Direction = directions[s.direction]
	if s.script != "" {
		b.Props.Script, _ = language.ParseScript(s.script)
	}
	b.Props.Language = language.NewLanguage("en")
	if s.language != "" {
		b.Props.Language = language.NewLanguage(s.language)
	}
	b.GuessSegmentProperties()
	var features []Feature
	for _, f := range s.features {
		if feature, err := ParseFeature(f); err == nil {
			features = append(features, feature)
		}
	}
	b.Shape(font, features)
	lines := make([]string, len(b.Info))
	for i, info := range b.Info {
		p := b.Pos[i]
		lines[i] = fmt.Sprint(info.Glyph, info.Cluster, p.XAdvance, p.YAdvance, p.XOffset, p.YOffset, info.Mask&glyphFlagDefined)
	}
	return lines
}

// request shapes the text with the C library.
func (s sample) request(o *oracle) []string {
	list := func(text []rune) string {
		var numbers []string
		for _, r := range text {
			numbers = append(numbers, strconv.Itoa(int(r)))
		}
		return strings.Join(numbers, ",")
	}
	word := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	return o.request("shape %s %s %s %d %d %d %s %s %s %s", word(s.direction), word(s.script), word(s.language), s.flags,
		s.level, s.invisible, word(strings.Join(s.features, ",")), word(list(s.before)), word(list(s.text)), word(list(s.after)))
}

// compare shapes a text with both libraries and reports a difference.
//
// t is the test. b is a buffer that the function can use. font is the font. The
// result tells if the glyphs are equal.
func (s sample) compare(t *testing.T, o *oracle, b *Buffer, font *Font) bool {
	t.Helper()
	want, got := s.request(o), s.shape(b, font)
	if slices.Equal(want, got) {
		return true
	}
	t.Errorf("%+v\nC:  %s\nGo: %s", s, strings.Join(want, " | "), strings.Join(got, " | "))
	return false
}

// upstreamCase is one test of the C library.
type upstreamCase struct {
	font  string
	index int
	size  Size
	sample
}

// parseCase reads one line of a test file of the C library. It reports false if
// the test uses a function that this package does not have.
//
// dir is the directory of the test file. line is the line.
func parseCase(dir, line string) (c upstreamCase, ok bool) {
	fields := strings.Split(line, ";")
	if len(fields) < 4 {
		return c, false
	}
	c.font = filepath.Join(dir, fields[0])
	if _, err := os.Stat(c.font); err != nil {
		return c, false // A comment, or a font of a commercial system.
	}
	points := func(list string) (text []rune) {
		for _, p := range strings.Split(list, ",") {
			n, _ := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(p), "U+"), 16, 32)
			text = append(text, rune(n))
		}
		return text
	}
	c.text = points(fields[2])
	// Some options have a space before the value.
	options := strings.ReplaceAll(strings.Join(strings.Fields(fields[1]), "="), "=--", " --")
	for _, option := range strings.Fields(options) {
		name, value, _ := strings.Cut(strings.ReplaceAll(option, "\"", ""), "=")
		n, _ := strconv.Atoi(value)
		switch name {
		case "--direction":
			c.direction = map[byte]string{'l': "ltr", 'r': "rtl", 't': "ttb", 'b': "btt"}[value[0]]
		case "--script":
			c.script = value
		case "--language":
			c.language = value
		case "--features":
			c.features = strings.Split(value, ",")
		case "--cluster-level":
			c.level = ClusterLevel(n)
		case "--face-index":
			c.index = n
		case "--font-size":
			c.size.XScale, c.size.YScale = int32(n), int32(n)
		case "--font-ptem":
			c.size.Points = float32(n)
		case "--bot":
			c.flags |= Bot
		case "--eot":
			c.flags |= Eot
		case "--remove-default-ignorables":
			c.flags |= RemoveDefaultIgnorables
		case "--unicodes-before":
			c.before = points(value)
		case "--unicodes-after":
			c.after = points(value)
		case "--no-glyph-names", "--no-positions", "--no-clusters", "--ned", "--font-funcs", "--single-par", "--show-flags", "--show-extents":
		default:
			return c, false
		}
	}
	// The result of a test with "*" is not important. Its font is damaged.
	return c, len(c.text) > 0 && fields[3] != "*"
}

// TestUpstreamCases runs the texts of the tests of the C library. It uses the
// fonts of these tests. Each group of texts for one font is a unit of work.
func TestUpstreamCases(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(reference(t), "data", "*", "tests", "*.tests"))
	groups := map[string][]upstreamCase{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(data)) {
			if c, ok := parseCase(filepath.Dir(file), strings.TrimSpace(line)); ok {
				groups[c.font] = append(groups[c.font], c)
			}
		}
	}
	if len(groups) == 0 {
		t.Fatal("there are no tests")
	}
	forEachFont(t, slices.Collect(maps.Keys(groups)), func(o *oracle, b *Buffer, path string) {
		var font *Font
		var current upstreamCase
		for _, c := range groups[path] {
			if font == nil || c.index != current.index || c.size != current.size {
				font, current = o.font(path, c.index, c.size, false), c
			}
			if !c.compare(t, o, b, font) {
				t.Log(path)
			}
		}
	})
}

// forEachFont calls a function for each font file. It uses all processors.
//
// t is the test. paths has the files. use gets a program and a buffer for the
// comparison, and a file.
func forEachFont(t *testing.T, paths []string, use func(o *oracle, b *Buffer, path string)) {
	fonts := make(chan string)
	var wait sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		o, b := startOracle(t, io.Discard), NewBuffer()
		wait.Go(func() {
			for path := range fonts {
				use(o, b, path)
			}
		})
	}
	for _, path := range paths {
		fonts <- path
	}
	close(fonts)
	wait.Wait()
}

// TestSystemFonts shapes texts with the fonts in the directories of the variable
// IMAGELIBS_FONTS. It uses the size and the settings of a program that shows text.
func TestSystemFonts(t *testing.T) {
	var paths []string
	for _, dir := range filepath.SplitList(os.Getenv("IMAGELIBS_FONTS")) {
		filepath.WalkDir(dir, func(path string, _ fs.DirEntry, _ error) error {
			switch strings.ToLower(filepath.Ext(path)) {
			case ".ttf", ".otf", ".ttc":
				paths = append(paths, path)
			}
			return nil
		})
	}
	if len(paths) == 0 {
		t.Skip("the variable IMAGELIBS_FONTS has no directory with fonts")
	}
	forEachFont(t, paths, func(o *oracle, b *Buffer, path string) {
		for i, size := range []Size{{}, {XScale: 1536, YScale: 1536, XPPEM: 24, YPPEM: 24, Points: 24}, {XScale: 3000, YScale: 2000}} {
			font := o.font(path, 0, size, i > 0)
			for _, text := range damageTexts {
				for _, s := range []sample{
					{text: []rune(text)},
					{text: []rune(text), direction: "ttb", flags: Bot | Eot},
					{text: []rune(text), level: Characters, features: []string{"-kern", "smcp", "-liga", "dlig", "vert", "vkna"}},
				} {
					if !s.compare(t, o, b, font) {
						t.Log(path)
						return
					}
				}
			}
		}
	})
}
