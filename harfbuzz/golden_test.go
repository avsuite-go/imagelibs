package harfbuzz

import (
	"bufio"
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "write the answers in testdata again with the C library")

// ownFonts has the fonts in the directory testdata.
var ownFonts = []string{"arabic", "devanagari"}

// goldenSamples has the texts for the fonts in the directory testdata.
var goldenSamples = []sample{
	{text: []rune("office AVATo 1/2 é́")},
	{text: []rune("السلام عليكم بِسْمِ الله")},
	{text: []rune("السلام"), before: []rune("ع"), after: []rune("م"), flags: ProduceSafeToInsertTatweel},
	{text: []rune("שָׁלוֹם")},
	{text: []rune("क्षत्रिय र्कि हिन्दी ज्ञ द्ध्र्य"), language: "hi"},
	{text: []rune("क्‍ष क्‌ष ि"), level: Characters},
	{text: []rune("office हिन्दी السلام"), direction: "ttb"},
	{text: []rune("AVATo office"), features: []string{"-kern", "liga[7:9]=0"}},
	{text: []rune("กำ 한국어 ក្រ"), flags: RemoveDefaultIgnorables},
}

// TestGolden compares the package with recorded answers of the C library. Thus it does
// not need the C library. The flag -update records the answers again.
func TestGolden(t *testing.T) {
	for _, name := range ownFonts {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", name+".txt")
			var answers *oracle
			if *update {
				file, err := os.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				answers = startOracle(t, file)
			} else {
				file, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				answers = newOracle(t, io.Discard, bytes.NewReader(file))
			}
			for _, size := range []Size{{}, {XScale: 1536, YScale: 1536, XPPEM: 24, YPPEM: 24, Points: 24}} {
				font := answers.font(filepath.Join("testdata", name+".ttf"), 0, size, size.XPPEM > 0)
				b := NewBuffer()
				for _, s := range goldenSamples {
					s.compare(t, answers, b, font)
				}
			}
		})
	}
}

// FuzzShape shapes texts with damaged fonts. The program must not stop.
func FuzzShape(f *testing.F) {
	for _, name := range ownFonts {
		data, err := os.ReadFile(filepath.Join("testdata", name+".ttf"))
		if err != nil {
			f.Fatal(err)
		}
		for _, text := range damageTexts {
			f.Add(data, text)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte, text string) {
		// The time is proportional to the length of the text.
		if len(text) < 200 {
			shapeAll(readTables(data), text)
		}
	})
}

// BenchmarkShape measures the time for one line of text.
func BenchmarkShape(b *testing.B) {
	for name, text := range map[string]string{
		"arabic/latin":  "office AVATo fi office AVATo fi office",
		"arabic/arabic": "السلام عليكم السلام عليكم السلام عليكم",
		"devanagari/hi": "हिन्दी क्षत्रिय हिन्दी क्षत्रिय हिन्दी",
	} {
		b.Run(name, func(b *testing.B) {
			file, err := os.ReadFile(filepath.Join("testdata", filepath.Dir(name)+".txt"))
			if err != nil {
				b.Fatal(err)
			}
			font := newOracle(b, io.Discard, bytes.NewReader(file)).font("", 0, Size{}, false)
			buffer, runes := NewBuffer(), []rune(text)
			b.ReportAllocs()
			for b.Loop() {
				buffer.Clear()
				buffer.AddRunes(runes, 0, -1)
				buffer.GuessSegmentProperties()
				buffer.Shape(font, nil)
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(runes)), "ns/char")
		})
	}
}

// newOracle returns an oracle that gets the answers from a reader.
//
// t is the test. in gets the requests. out has the answers.
func newOracle(t testing.TB, in io.Writer, out io.Reader) *oracle {
	scanner := bufio.NewScanner(out)
	scanner.Buffer(nil, 1<<27)
	return &oracle{t, in, scanner}
}
