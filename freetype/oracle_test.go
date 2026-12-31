// Use of this source code is governed by the FreeType Project License in the LICENSE file.

package freetype

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"go/format"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/avsuite-go/imagelibs/freetype/internal/sfnt"
)

// oracle is a process of the program reference/oracle.c, which uses the C library.
type oracle struct {
	t   testing.TB
	in  io.Writer
	out *bufio.Reader
}

// startOracle starts the program. It skips the test if the C library is not available.
//
// Parameters:
//   - t: the test. The program stops at its end.
func startOracle(t testing.TB) *oracle {
	t.Helper()
	dir := os.Getenv("IMAGELIBS_REFERENCE")
	if dir == "" {
		t.Skip("the C library is not available: IMAGELIBS_REFERENCE is empty")
	}
	cmd := exec.Command(filepath.Join(dir, "freetype", "bin", "oracle"))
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
	return &oracle{t, in, bufio.NewReaderSize(out, 1<<16)}
}

// request sends one request. The second result is false if the C library reports an error.
//
// Parameters:
//   - command, settings: refer to oracle.c.
//   - data: the data.
func (o *oracle) request(command, settings string, data []byte) (string, bool) {
	o.t.Helper()
	go func() {
		fmt.Fprintf(o.in, "%s %d %s\n", command, len(data), settings)
		o.in.Write(data)
	}()
	var status, size int
	if _, err := fmt.Fscanf(o.out, "%d %d\n", &status, &size); err != nil {
		o.t.Fatalf("no answer for %s %s: %v", command, settings, err)
	}
	result := make([]byte, size)
	if _, err := io.ReadFull(o.out, result); err != nil {
		o.t.Fatal(err)
	}
	return string(result), status == 1
}

// checksum calculates a checksum of numbers in the same way as oracle.c.
func checksum(values any) uint64 {
	h := fnv.New64a()
	binary.Write(h, binary.LittleEndian, values)
	return h.Sum64()
}

// describeFont returns the same text as the function describe_font in oracle.c.
func describeFont(f *Font) string {
	var b strings.Builder
	i := f.Info()
	flags := 0
	for bit, set := range map[int]bool{0: i.Scalable, 2: i.FixedWidth, 3: i.SFNT, 5: i.Vertical, 6: i.HasKerning, 13: i.Tricky} {
		if set {
			flags |= 1 << bit
		}
	}
	number := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	fmt.Fprintf(&b, "format %s\nfamily %s\nstyle %s\n", i.Format, i.Family, i.Style)
	fmt.Fprintf(&b, "faces %d glyphs %d flags %d bold %d italic %d\n", i.Faces, i.Glyphs, flags, number(i.Bold), number(i.Italic))
	if i.Scalable {
		fmt.Fprintf(&b, "em %d box %d %d %d %d line %d %d %d advance %d underline %d %d\n", i.UnitsPerEM, i.Box.XMin,
			i.Box.YMin, i.Box.XMax, i.Box.YMax, i.Ascender, i.Descender, i.Height, i.MaxAdvance, i.UnderlinePosition, i.UnderlineThickness)
	}
	active := f.Charmap()
	for _, m := range i.Charmaps {
		f.SetCharmap(m)
		var values []uint32
		for code, g := f.FirstChar(); g != 0; code, g = f.NextChar(code) {
			values = append(values, code, uint32(g))
		}
		count := len(values) / 2
		for code := range uint32(0x11000) {
			values = append(values, uint32(f.GlyphIndex(code)))
		}
		fmt.Fprintf(&b, "charmap %d %d %08x active=%d count=%d sum=%016x\n", m.Platform, m.ID, uint32(m.Encoding),
			number(m == active), count, checksum(values))
	}
	f.SetCharmap(active)
	h := fnv.New64a()
	for g := 0; i.HasNames && g < i.Glyphs; g++ {
		io.WriteString(h, f.GlyphName(g)+"\x00")
	}
	fmt.Fprintf(&b, "names %d %016x\n", number(i.HasNames), h.Sum64())
	return b.String()
}

// describeGlyph returns the same text as the function describe_glyph in oracle.c.
//
// Parameters:
//   - f: the font.
//   - g: the glyph.
//   - o: the options.
//   - full: write all points and pixels.
func describeGlyph(f *Font, g int, o LoadOptions, full bool) string {
	var b strings.Builder
	fmt.Fprint(&b, g)
	glyph, err := f.Load(g, o)
	if err != nil {
		return b.String() + " error\n"
	}
	m := &glyph.Metrics
	fmt.Fprintf(&b, " size=%d,%d bearing=%d,%d advance=%d,%d,%d vertical=%d,%d,%d linear=%d,%d delta=%d,%d", m.Width,
		m.Height, m.BearingX, m.BearingY, m.Advance, glyph.Advance.X, glyph.Advance.Y, m.VertBearingX, m.VertBearingY,
		m.VertAdvance, m.LinearAdvance, m.LinearVertAdvance, m.LeftSideDelta, m.RightSideDelta)
	if glyph.Bitmap == nil {
		b.WriteString(describeOutline(&glyph.Outline, full))
	}
	if o.Unscaled {
		return b.String() + "\n"
	}
	bitmap, err := glyph.Render(true)
	if err != nil {
		return b.String() + " too large\n"
	}
	if full {
		for y := range bitmap.Height {
			fmt.Fprintf(&b, " %x", bitmap.Pix[y*bitmap.Width:][:bitmap.Width])
		}
	}
	fmt.Fprintf(&b, " bitmap=%d,%d,%d,%d,%016x\n", bitmap.Left, bitmap.Top, bitmap.Width, bitmap.Height, checksum(bitmap.Pix))
	return b.String()
}

// describeOutline returns the same text as the function describe_outline in oracle.c.
//
// Parameters:
//   - o: the outline.
//   - full: write all points.
func describeOutline(o *Outline, full bool) string {
	var b strings.Builder
	var values []int32
	for i, p := range o.Points {
		tag := int32(o.Tags[i] & 3)
		values = append(values, int32(p.X), int32(p.Y), tag)
		if full {
			fmt.Fprintf(&b, " (%d,%d,%d)", p.X, p.Y, tag)
		}
	}
	for _, end := range o.Contours {
		values = append(values, int32(end))
		if full {
			fmt.Fprintf(&b, " end=%d", end)
		}
	}
	flags := 0
	for bit, flag := range map[int]int{2: FlagEvenOdd, 4: FlagReverseFill, 64: FlagOverlap} {
		if o.Flags&flag != 0 {
			flags |= bit
		}
	}
	box, _ := o.Box()
	fmt.Fprintf(&b, " outline=%d,%d,%d,%016x box=%d,%d,%d,%d", len(o.Points), len(o.Contours), flags, checksum(values),
		box.XMin, box.YMin, box.XMax, box.YMax)
	return b.String()
}

// describeTables returns the same text as the function describe_tables in oracle.c.
func describeTables(f *Font) string {
	var b strings.Builder
	i := f.Info()
	postScript := 0
	if i.PostScript {
		postScript = 1
	}
	if o := i.OS2; o != nil {
		fmt.Fprintln(&b, "os2", o.Weight, o.Selection, o.StrikeoutSize, o.StrikeoutPosition, o.Ascender, o.Descender,
			o.LineGap, o.WindowsAscender, o.WindowsDescender)
	}
	for _, n := range i.Names {
		fmt.Fprintf(&b, "name %d %d %d %d %d %016x\n", n.Platform, n.Encoding, n.Language, n.ID, len(n.Text), checksum(n.Text))
	}
	fmt.Fprintf(&b, "postscript %s %d\n", i.PostScriptName, postScript)
	var glyphs []uint32
	for code := range uint32(0x3000) {
		for selector := uint32(0xFE00); selector < 0xFE10; selector += 5 {
			glyphs = append(glyphs, uint32(f.VariantIndex(code, selector)))
		}
	}
	fmt.Fprintf(&b, "variants %016x\n", checksum(glyphs))
	return b.String()
}

// describeShapes returns the same text as the function describe_shapes in oracle.c.
//
// Parameters:
//   - f: the font.
//   - g: the glyph.
//   - o: the options.
//   - strength: the strength of the change.
func describeShapes(f *Font, g int, o LoadOptions, strength int64) string {
	var b strings.Builder
	fmt.Fprint(&b, g)
	if advance, err := f.Advance(g); err == nil {
		fmt.Fprintf(&b, " advance=%d", advance)
	}
	glyph, err := f.Load(g, o)
	if err != nil || glyph.Bitmap != nil {
		return b.String() + " no outline\n"
	}
	describe := func(change func(g *Glyph) error) {
		thicker := glyph.Clone()
		if change(thicker) != nil {
			b.WriteString(" error")
		} else {
			b.WriteString(describeOutline(&thicker.Outline, false))
		}
	}
	for _, inside := range []bool{false, true} {
		describe(func(g *Glyph) error { return g.StrokeBorder(strength, inside) })
	}
	describe(func(g *Glyph) error { return g.Embolden(strength) })
	return b.String() + "\n"
}

// loadFlags returns the flags of the C library for options.
func loadFlags(o LoadOptions) int {
	flags := [...]int{TargetNormal: 0, TargetLight: 1 << 16, TargetMono: 2 << 16}[o.Target]
	for bit, set := range map[int]bool{0: o.Unscaled, 1: o.NoHinting, 3: o.NoBitmap, 5: o.ForceAutoHint, 15: o.NoAutoHint} {
		if set {
			flags |= 1 << bit
		}
	}
	return flags
}

// sameText reports the first line that is different.
//
// Parameters:
//   - t: the test.
//   - what: describes the text.
//   - got, want: the text of the module and the text of the C library.
//
// The result is true if there is no difference.
func sameText(t *testing.T, what, got, want string) bool {
	t.Helper()
	if got == want {
		return true
	}
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range min(len(g), len(w)) {
		if g[i] != w[i] {
			t.Errorf("%s, line %d:\n got %s\nwant %s", what, i, g[i], w[i])
			return false
		}
	}
	t.Errorf("%s: got %d lines, want %d", what, len(g), len(w))
	return false
}

// testFonts returns the font files for the comparison: the files in the directory testdata, the files that reference.sh
// downloads, and the files in the directories of the variable IMAGELIBS_FONTS.
func testFonts(t testing.TB) []string {
	t.Helper()
	dirs := []string{"testdata"}
	if dir := os.Getenv("IMAGELIBS_REFERENCE"); dir != "" {
		dirs = append(dirs, filepath.Join(dir, "freetype", "fonts"))
	}
	dirs = append(dirs, filepath.SplitList(os.Getenv("IMAGELIBS_FONTS"))...)
	var files []string
	for _, dir := range dirs {
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				switch strings.ToLower(filepath.Ext(path)) {
				case ".ttf", ".otf", ".ttc", ".otc", ".pfb", ".pfa", ".t1", ".woff", ".cff":
					files = append(files, path)
				}
			}
			return nil
		})
	}
	return files
}

// comparison is one size and one set of options for the comparison with the C library.
type comparison struct {
	name    string
	options LoadOptions
	size    [4]int // the width, the height and the resolutions
	line    int    // the distance from the descender to the ascender. It replaces the size.
	matrix  [6]int
}

var comparisons = []comparison{
	{name: "unscaled", options: LoadOptions{Unscaled: true}, size: [4]int{768}},
	{name: "plain", options: LoadOptions{NoHinting: true}, size: [4]int{640, 0, 90, 90}},
	{name: "light", options: LoadOptions{Target: TargetLight, NoBitmap: true}, size: [4]int{768}},
	{name: "light small", options: LoadOptions{Target: TargetLight}, size: [4]int{9 * 64, 0, 72, 72}},
	{name: "light large", options: LoadOptions{Target: TargetLight}, size: [4]int{48*64 + 21, 0, 100, 100}},
	{name: "mono", options: LoadOptions{Target: TargetMono}, size: [4]int{13 * 64}},
	{name: "normal", size: [4]int{16 * 64}},
	{name: "normal wide", size: [4]int{11 * 64, 17 * 64, 96, 72}},
	{name: "auto", options: LoadOptions{ForceAutoHint: true}, size: [4]int{14 * 64}},
	{name: "auto mono", options: LoadOptions{ForceAutoHint: true, Target: TargetMono}, size: [4]int{12 * 64}},
	{name: "line", line: 24*64 + 13},
	{name: "line plain", options: LoadOptions{NoHinting: true}, line: 100 * 64},
	{name: "rotated", options: LoadOptions{Target: TargetLight}, size: [4]int{20 * 64}, matrix: [6]int{56756, -32768, 32768, 56756, 100, -30}},
}

// TestAgainstReference compares the properties and the glyphs of fonts with the C library.
func TestAgainstReference(t *testing.T) {
	startOracle(t)
	for _, path := range testFonts(t) {
		file, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Parallel()
			compareFile(t, file, nil)
		})
	}
	if *update {
		writeGolden(t)
	}
}

// compareFile compares all fonts of a file with the C library.
//
// Parameters:
//   - t: the test.
//   - file: the contents of the file.
//   - metrics: the contents of the metrics file for the font, or nil.
func compareFile(t *testing.T, file, metrics []byte) {
	t.Helper()
	o := startOracle(t)
	for index, faces := 0, 1; index < faces; index++ {
		want, ok := o.request("open", fmt.Sprint(index), file)
		f, err := Open(file, index)
		if (err == nil) != ok {
			t.Fatalf("font %d: got error %v, want success: %v", index, err, ok)
		}
		if err != nil {
			return
		}
		faces = f.Info().Faces
		if metrics != nil {
			want, ok = o.request("attach", "", metrics)
			if err := f.Attach(metrics); (err == nil) != ok {
				t.Fatalf("metrics: got error %v, want success: %v", err, ok)
			}
		}
		sameText(t, "font", describeFont(f), want)
		want, _ = o.request("tables", "", nil)
		sameText(t, "tables", describeTables(f), want)
		for _, c := range comparisons {
			compareGlyphs(t, o, f, c)
		}
	}
}

// fontsWith returns the test fonts whose names end with one of some suffixes. With the option -short, it returns only
// two fonts.
func fontsWith(t testing.TB, suffixes ...string) []string {
	var list []string
	for _, path := range testFonts(t) {
		if slices.Contains(suffixes, strings.ToLower(filepath.Ext(path))) {
			list = append(list, path)
		}
	}
	if testing.Short() {
		list = list[:min(2, len(list))]
	}
	return list
}

// TestMetricsFile compares Type 1 fonts that have a metrics file.
func TestMetricsFile(t *testing.T) {
	for _, path := range fontsWith(t, ".pfb") {
		file, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		afm, err := os.ReadFile(strings.TrimSuffix(path, filepath.Ext(path)) + ".afm")
		if err != nil {
			continue
		}
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Parallel()
			compareFile(t, file, afm)
		})
	}
}

// TestType1Text compares Type 1 fonts after a conversion to files without segments. The encrypted part is binary, or it
// has hexadecimal digits.
func TestType1Text(t *testing.T) {
	for _, path := range fontsWith(t, ".pfb") {
		file, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var plain, digits []byte
		for b := file; len(b) > 6 && b[0] == 0x80 && b[1] < 3; {
			size := int(binary.LittleEndian.Uint32(b[2:]))
			plain = append(plain, b[6:6+size]...)
			if b[1] == 1 {
				digits = append(digits, b[6:6+size]...)
			} else {
				digits = hex.AppendEncode(digits, b[6:6+size])
			}
			b = b[6+size:]
		}
		for name, file := range map[string][]byte{"binary": plain, "digits": digits} {
			t.Run(filepath.Base(path)+" "+name, func(t *testing.T) {
				t.Parallel()
				compareFile(t, file, nil)
			})
		}
	}
}

// TestPureCFF compares fonts with the Compact Font Format that are not in an OpenType font.
func TestPureCFF(t *testing.T) {
	for _, path := range fontsWith(t, ".otf") {
		file, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		tables, err := sfnt.Open(file, 0)
		if err != nil || tables.Table("CFF ") == nil {
			continue
		}
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Parallel()
			compareFile(t, tables.Table("CFF "), nil)
		})
	}
}

// apply sets the size and the transformation of a comparison. The result describes the size.
//
// Parameters:
//   - f: the font.
func (c *comparison) apply(f *Font) (string, error) {
	m := c.transformation()
	f.SetTransform(Matrix{XX: int64(m[0]), XY: int64(m[1]), YX: int64(m[2]), YY: int64(m[3])}, Vector{X: int64(m[4]), Y: int64(m[5])})
	s, err := f.SetSize(int64(c.size[0]), int64(c.size[1]), c.size[2], c.size[3])
	if c.line != 0 {
		s, err = f.SetLineSize(int64(c.line))
	}
	return fmt.Sprintf("%d %d %d %d %d %d %d %d\n", s.XPPEM, s.YPPEM, s.XScale, s.YScale, s.Ascender, s.Descender, s.Height,
		s.MaxAdvance), err
}

// transformation returns the numbers of the matrix and the distance. If there is no matrix, it does not change a glyph.
func (c *comparison) transformation() [6]int {
	if c.matrix == [6]int{} {
		return [6]int{One, 0, 0, One, 0, 0}
	}
	return c.matrix
}

// describeGlyphs describes glyphs of a font.
//
// Parameters:
//   - f: the font.
//   - step: the distance between two glyphs.
func (c *comparison) describeGlyphs(f *Font, step int) string {
	var b strings.Builder
	for g := 0; g < f.Info().Glyphs; g += step {
		b.WriteString(describeGlyph(f, g, c.options, false))
	}
	return b.String()
}

// thickness is the strength of the change for describeShapes.
const thickness = 90

// describeShapes describes thicker outlines of the glyphs of a font.
//
// Parameters:
//   - f: the font.
//   - step: the distance between two glyphs.
func (c *comparison) describeShapes(f *Font, step int) string {
	var b strings.Builder
	for g := 0; g < f.Info().Glyphs; g += step {
		b.WriteString(describeShapes(f, g, c.options, thickness))
	}
	return b.String()
}

// describeKerning returns the kerning of some pairs of glyphs.
//
// Parameters:
//   - f: the font.
//   - step: the distance between two glyphs.
func describeKerning(f *Font, step int) string {
	var b strings.Builder
	glyphs := f.Info().Glyphs
	for left := 0; left < glyphs; left += step {
		for right := 0; right < glyphs; right += step {
			if k := f.Kerning(left, right); k != (Vector{}) {
				fmt.Fprintln(&b, left, right, k.X, k.Y)
			}
		}
	}
	return b.String()
}

// compareGlyphs compares glyphs and kerning of a font with the C library.
//
// Parameters:
//   - t: the test.
//   - o: the C library with the same font.
//   - f: the font.
//   - c: the options.
func compareGlyphs(t *testing.T, o *oracle, f *Font, c comparison) {
	t.Helper()
	o.request("matrix", strings.Trim(fmt.Sprint(c.transformation()), "[]"), nil)
	want, ok := o.request("size", strings.Trim(fmt.Sprint(c.size), "[]"), nil)
	if c.line != 0 {
		want, ok = o.request("line", fmt.Sprint(c.line), nil)
	}
	got, err := c.apply(f)
	if (err == nil) != ok {
		t.Errorf("%s: got error %v, want success: %v", c.name, err, ok)
	}
	if err != nil {
		return
	}
	sameText(t, c.name+" size", got, want)

	glyphs := f.Info().Glyphs
	step := 1
	if testing.Short() {
		step = glyphs/100 + 1
	}
	want, _ = o.request("glyphs", fmt.Sprintf("%d 0 %d %d 0", loadFlags(c.options), glyphs, step), nil)
	if got := c.describeGlyphs(f, step); !sameText(t, c.name, got, want) {
		showDifference(t, o, f, c, step, got, want)
	}
	want, _ = o.request("shapes", fmt.Sprintf("%d 0 %d %d %d", loadFlags(c.options), glyphs, 3*step, thickness), nil)
	sameText(t, c.name+" shapes", c.describeShapes(f, 3*step), want)
	step = glyphs/70 + 1
	want, _ = o.request("kerning", fmt.Sprintf("0 %d %d", glyphs, step), nil)
	sameText(t, c.name+" kerning", describeKerning(f, step), want)
}

// showDifference logs all points of the first glyph that is different, and the number of such glyphs.
//
// Parameters:
//   - t, o, f, c: the same as for compareGlyphs.
//   - step: the distance between two glyphs.
//   - got, want: the text of the module and the text of the C library.
func showDifference(t *testing.T, o *oracle, f *Font, c comparison, step int, got, want string) {
	t.Helper()
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	first, count := -1, 0
	for i := range min(len(g), len(w)) {
		if g[i] != w[i] {
			if first < 0 {
				first = i * step
			}
			count++
		}
	}
	full, _ := o.request("glyphs", fmt.Sprintf("%d %d %d 1 1", loadFlags(c.options), first, first+1), nil)
	t.Logf("%d of %d glyphs are different\n got %.3000s\nwant %.3000s", count, len(w)-1, describeGlyph(f, first, c.options, true), full)
}

// TestTables compares the generated files with the tables in the C library.
func TestTables(t *testing.T) {
	dir := os.Getenv("IMAGELIBS_REFERENCE")
	if dir == "" {
		t.Skip("the C library is not available: IMAGELIBS_REFERENCE is empty")
	}
	for table, path := range map[string]string{"psnames": "internal/psnames/tables.go",
		"glyphlist": "internal/psnames/glyphlist.txt", "autofit": "internal/autofit/tables.go"} {
		want, err := exec.Command(filepath.Join(dir, "freetype", "bin", "tables"), table).Output()
		if err == nil && filepath.Ext(path) == ".go" {
			want, err = format.Source(want)
		}
		if err != nil {
			t.Fatal(err)
		}
		if *update {
			if err := os.WriteFile(path, want, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is different. Run the test with the option -update", path)
		}
	}
}
