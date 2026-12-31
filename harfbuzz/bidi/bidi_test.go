package bidi

import (
	"bufio"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// sample is a paragraph for a comparison.
type sample struct {
	direction Direction
	brackets  bool
	text      []rune
}

// request returns the request for the program reference/bidi.c.
func (s sample) request() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%c %d", "NLR"[s.direction], map[bool]int{true: 1}[s.brackets])
	for _, r := range s.text {
		fmt.Fprintf(&b, " %X", r)
	}
	return b.String()
}

// describe returns the results for the paragraph in the format of the program
// reference/bidi.c.
//
// p is a paragraph that the function can use.
func (s sample) describe(p *Paragraph) string {
	numbers := func(format string, n int, at func(i int) any) string {
		list := make([]string, n)
		for i := range list {
			list[i] = fmt.Sprintf(format, at(i))
		}
		return strings.Join(list, " ")
	}
	n := len(s.text)
	p.Analyze(s.text, s.direction, s.brackets)
	parts := []string{"NLR"[p.Direction : p.Direction+1]}
	parts = append(parts, numbers("%d", n, func(i int) any { return p.Levels[i] }))

	text := slices.Clone(s.text)
	Shape(text, p.Levels)
	parts = append(parts, numbers("%X", n, func(i int) any { return text[i] }))
	line := p.Line(0, n)
	line.ResetEnd()
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	visual := slices.Clone(text)
	Reorder(line, visual, false)
	Reorder(line, order, false)
	parts = append(parts, numbers("%X", n, func(i int) any { return visual[i] }), numbers("%d", n, func(i int) any { return order[i] }))
	Reorder(line, text, true)
	parts = append(parts, numbers("%X", n, func(i int) any { return text[i] }))
	return strings.Join(parts, "|")
}

// interesting has characters of all classes and joining types.
var interesting = []rune{
	'a', 'b', 'é', 0x05D0, 0x05D1, 0x05B0, 0x0627, 0x0628, 0x0644, 0x0645, 0x0622, 0x0640, 0x0621, 0x064E, 0x0651,
	'1', '2', '+', '-', '$', '%', 0x0661, 0x0662, ',', '.', ':', 0x2029, '\n', '\t', ' ', ' ', '!', '(', ')', '[', ']', '<', '{', '}',
	0x2329, 0x232A, 0x3008, 0x3009, 0x0300, 0x200B, 0x200C, 0x200D, 0x200E, 0x200F, 0x061C, 0x00AD, 0xFEFF,
	0x202A, 0x202B, 0x202C, 0x202D, 0x202E, 0x2066, 0x2067, 0x2068, 0x2069, 0x0712, 0x07CA, 0x1820, 0xA872, 0x10AC5, 0x1E900, 0x10D01,
}

// randomSample returns a paragraph with random characters.
func randomSample(random *rand.Rand) sample {
	s := sample{direction: Direction(random.IntN(3)), brackets: random.IntN(4) > 0}
	alphabet := interesting
	if random.IntN(2) == 0 {
		// A small alphabet gives longer sequences.
		alphabet = nil
		for range 2 + random.IntN(6) {
			alphabet = append(alphabet, interesting[random.IntN(len(interesting))])
		}
	}
	for range random.IntN(12 + 30*random.IntN(2)) {
		s.text = append(s.text, alphabet[random.IntN(len(alphabet))])
	}
	// The library FriBidi can make a pair of brackets that are in two isolates.
	if s.brackets && len(slices.DeleteFunc(slices.Clone(s.text), func(r rune) bool { return !initiators.has(ClassOf(r)) })) > 1 {
		s.brackets = false
	}
	// The library FriBidi has different rules for the control characters after a
	// paragraph separator, because a text must have only one paragraph.
	separator := slices.IndexFunc(s.text, func(r rune) bool { return ClassOf(r) == B })
	if separator < 0 {
		return s
	}
	for i, r := range s.text {
		c := ClassOf(r)
		if isolates.has(c) || i > separator && (removed.has(c) || c == NSM && ClassOf(s.text[i-1]) == B) {
			s.text[i] = 'a'
		}
	}
	return s
}

// startOracle starts the program reference/bidi.c, which uses the C library. The
// result gives the answer for a paragraph.
func startOracle(t *testing.T) func(s sample) string {
	dir := os.Getenv("IMAGELIBS_REFERENCE")
	if dir == "" {
		t.Skip("the C library is not available: IMAGELIBS_REFERENCE is empty")
	}
	cmd := exec.Command(filepath.Join(dir, "harfbuzz", "bin", "bidi"))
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
	answers := bufio.NewScanner(out)
	answers.Buffer(nil, 1<<20)
	return func(s sample) string {
		io.WriteString(in, s.request()+"\n")
		if !answers.Scan() {
			t.Fatal("no answer for ", s.request())
		}
		return answers.Text()
	}
}

// compare compares the results for paragraphs with those of the C library.
//
// next returns the paragraphs. It returns false after the last one.
func compare(t *testing.T, next func() (sample, bool)) {
	oracle := startOracle(t)
	var p Paragraph
	for failures := 0; failures < 10; {
		s, ok := next()
		if !ok {
			return
		}
		if s.describe(&p) == oracle(s) {
			continue
		}
		failures++
		// Remove characters while the results are different.
		for i := 0; i < len(s.text); {
			shorter := s
			shorter.text = slices.Delete(slices.Clone(s.text), i, i+1)
			if shorter.describe(&p) != oracle(shorter) {
				s, i = shorter, 0
			} else {
				i++
			}
		}
		t.Errorf("%s\nC:  %s\nGo: %s", s.request(), oracle(s), s.describe(&p))
	}
}

// TestRandomTexts compares paragraphs with random characters.
func TestRandomTexts(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	count := 0
	compare(t, func() (sample, bool) {
		count++
		return randomSample(random), count <= 60_000
	})
}

// TestGolden compares a checksum of the results with that of results that are equal
// to those of the C library. Thus it does not need the C library.
func TestGolden(t *testing.T) {
	const want = 0xa0787cc5e6008d8c
	random := rand.New(rand.NewPCG(1, 2))
	hash := fnv.New64a()
	var p Paragraph
	for range 5000 {
		io.WriteString(hash, randomSample(random).describe(&p))
	}
	if got := hash.Sum64(); got != want {
		t.Errorf("got %#x, want %#x", got, uint64(want))
	}
}

// FuzzParagraph makes sure that no text stops the program and that the order keeps
// all characters.
func FuzzParagraph(f *testing.F) {
	f.Add("abc אבג (123) لا\u2067x\u2069", uint8(0))
	f.Fuzz(func(t *testing.T, text string, options uint8) {
		runes := []rune(text)
		var p Paragraph
		p.Analyze(runes, Direction(options%3), options&4 != 0)
		Shape(runes, p.Levels)
		order := make([]int, len(runes))
		for i := range order {
			order[i] = i
		}
		line := p.Line(0, len(runes))
		line.ResetEnd()
		Reorder(line, order, options&8 != 0)
		slices.Sort(order)
		for i, n := range order {
			if i != n {
				t.Fatal("the order does not have the character ", i)
			}
		}
	})
}

// BenchmarkParagraph measures the work for one line of a subtitle.
func BenchmarkParagraph(b *testing.B) {
	for name, text := range map[string]string{
		"latin":  "The quick brown fox (it is 3 years old) jumps over the lazy dog.",
		"arabic": "السلام عليكم (abc 123) ورحمة الله وبركاته",
	} {
		b.Run(name, func(b *testing.B) {
			runes, visual := []rune(text), []rune(text)
			var p Paragraph
			b.SetBytes(int64(len(runes)))
			b.ReportAllocs()
			for b.Loop() {
				p.Analyze(runes, Automatic, true)
				copy(visual, runes)
				Shape(visual, p.Levels)
				Reorder(p.Line(0, len(visual)), visual, true)
			}
		})
	}
}

func Example() {
	text := []rune("abc (\u05D0\u05D1\u05D2) 123")
	var p Paragraph
	p.Analyze(text, RightToLeft, true)
	Shape(text, p.Levels)
	Reorder(p.Line(0, len(text)), text, false)
	fmt.Printf("%+q\n", string(text))
	// Output: "123 (\u05d2\u05d1\u05d0) abc"
}
