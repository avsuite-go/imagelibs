package linebreak

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// digits converts breaks to a text with one digit for each break. The digits are the
// constants of the C library.
func digits(breaks []Break) string {
	var b strings.Builder
	for _, v := range breaks {
		b.WriteByte("0124"[v])
	}
	return b.String()
}

// TestFind examines the breaks of usual texts.
func TestFind(t *testing.T) {
	for text, want := range map[string]string{
		"":              "",
		"a":             "4",
		"two words":     "222122224",
		"a\nb":          "204",
		"well-known":    "2222122224",
		"(a) 1,000.5 %": "2221222222214",
		"日本語。":          "1124",
		"a\u00A0b":      "224",
	} {
		if got := digits(Find([]rune(text), "")); got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
	}
}

// TestReference compares random texts with libunibreak.
func TestReference(t *testing.T) {
	directory := os.Getenv("IMAGELIBS_REFERENCE")
	if directory == "" {
		t.Skip("IMAGELIBS_REFERENCE is empty")
	}
	r := rand.New(rand.NewPCG(1, 2))
	languages := []string{"", "", "en", "de", "fr", "es", "ru", "zh", "ja", "ja-strict", "ko", "zh-strict", "enx", "en-GB"}
	var input bytes.Buffer
	var want []string
	for range 20000 {
		text := make([]rune, 1+r.IntN(12))
		for i := range text {
			switch r.IntN(4) {
			case 0:
				text[i] = rune(1 + r.IntN(0x17F))
			case 1:
				text[i] = rune(r.IntN(0x110000))
			default:
				c := &classes[r.IntN(len(classes))]
				text[i] = c.last // All classes are frequent.
			}
		}
		language := languages[r.IntN(len(languages))]
		if language == "" {
			input.WriteString("-")
		}
		fmt.Fprint(&input, language, " ", len(text))
		for _, char := range text {
			fmt.Fprint(&input, " ", char)
		}
		input.WriteByte('\n')
		want = append(want, fmt.Sprintf("%s %q %s", language, text, digits(Find(text, language))))
	}
	command := exec.Command(filepath.Join(directory, "ass", "bin", "breaks"))
	command.Stdin = &input
	out, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(out))
	if len(lines) != len(want) {
		t.Fatalf("%d answers for %d texts", len(lines), len(want))
	}
	failures := 0
	for i, line := range lines {
		if !strings.HasSuffix(want[i], " "+line) {
			if failures++; failures <= 5 {
				t.Errorf("%s, want %s", want[i], line)
			}
		}
	}
	if failures > 0 {
		t.Errorf("%d of %d texts are different", failures, len(want))
	}
}
