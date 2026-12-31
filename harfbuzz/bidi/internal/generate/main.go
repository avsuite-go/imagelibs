// Command generate writes the Unicode data of the package bidi.
//
// Usage: go run ./internal/generate DIRECTORY > data.go
//
// DIRECTORY has these files of the Unicode Character Database: BidiBrackets.txt,
// BidiMirroring.txt, DerivedBidiClass.txt, DerivedJoiningType.txt and
// UnicodeData.txt.
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"go/format"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// classes has the names of the bidirectional classes, in the order of the package bidi.
var classes = []string{
	"L", "R", "AL", "EN", "ES", "ET", "AN", "CS", "NSM", "BN", "B", "S", "WS", "ON",
	"LRE", "LRO", "RLE", "RLO", "PDF", "LRI", "RLI", "FSI", "PDI",
}

// longClasses has the names of the comments "@missing".
var longClasses = map[string]string{
	"Left_To_Right": "L", "Right_To_Left": "R", "Arabic_Letter": "AL", "European_Terminator": "ET",
}

// joiningTypes has the names of the joining types, in the order of the package bidi.
var joiningTypes = []string{"U", "R", "D", "C", "T", "L"}

const (
	runes     = 0x110000
	blockSize = 256
	// firstLamAlef is the first ligature of the letters lam and alef. A text must
	// use these ligatures. The ligatures before it are optional.
	firstLamAlef = 0xFEF5
)

// readFields calls a function for each line of a data file.
//
// path is the file. use gets the first and the last character of the line, and the
// other fields.
func readFields(path string, use func(first, last int, fields []string)) {
	file, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()
	for lines := bufio.NewScanner(file); lines.Scan(); {
		line, missing := strings.CutPrefix(lines.Text(), "# @missing: ")
		if !missing {
			line, _, _ = strings.Cut(line, "#")
		}
		fields := strings.Split(line, ";")
		if len(fields) < 2 {
			continue
		}
		for i := range fields {
			fields[i] = strings.TrimSpace(fields[i])
		}
		from, to, isRange := strings.Cut(fields[0], "..")
		if !isRange {
			to = from
		}
		use(hex(from), hex(to), fields[1:])
	}
}

// hex reads a hexadecimal number.
func hex(s string) int {
	n, err := strconv.ParseInt(s, 16, 32)
	if err != nil {
		log.Fatal(err)
	}
	return int(n)
}

// index returns the index of a name in a list.
func index(names []string, name string) byte {
	i := slices.Index(names, name)
	if i < 0 {
		log.Fatalf("unknown value %q", name)
	}
	return byte(i)
}

// properties returns the class and the joining type of each character. The joining
// type is in the three most significant bits.
//
// dir is the directory with the data files.
func properties(dir string) []byte {
	out := make([]byte, runes)
	readFields(filepath.Join(dir, "DerivedBidiClass.txt"), func(first, last int, fields []string) {
		name := fields[0]
		if short, ok := longClasses[name]; ok {
			name = short
		}
		for r := first; r <= last; r++ {
			out[r] = index(classes, name)
		}
	})
	readFields(filepath.Join(dir, "DerivedJoiningType.txt"), func(first, last int, fields []string) {
		if fields[0] == "Non_Joining" {
			return
		}
		for r := first; r <= last; r++ {
			out[r] |= index(joiningTypes, fields[0]) << 5
		}
	})
	return out
}

// writeProperties writes the properties as a table with two levels.
func writeProperties(out *bytes.Buffer, values []byte) {
	blocks := map[string]int{}
	var data []byte
	fmt.Fprintf(out, "// propertyIndex has the block of propertyBlocks for each group of %d characters.\nvar propertyIndex = [%d]uint8{", blockSize, runes/blockSize)
	for i := 0; i < runes; i += blockSize {
		block := string(values[i : i+blockSize])
		n, ok := blocks[block]
		if !ok {
			n = len(blocks)
			blocks[block] = n
			data = append(data, block...)
		}
		if i%(32*blockSize) == 0 {
			out.WriteByte('\n')
		}
		fmt.Fprintf(out, "%d, ", n)
	}
	fmt.Fprintf(out, "\n}\n\n// propertyBlocks has the class of each character in the lower five bits, and its\n// joining type in the other bits.\nvar propertyBlocks = [...]uint8{")
	for i, b := range data {
		if i%32 == 0 {
			out.WriteByte('\n')
		}
		fmt.Fprintf(out, "%d, ", b)
	}
	out.WriteString("\n}\n\n")
}

// writePairs writes a table that connects characters.
//
// name and comment describe the table. pairs has the characters.
func writePairs(out *bytes.Buffer, name, comment string, pairs map[int]int) {
	fmt.Fprintf(out, "// %s %s\nvar %s = map[rune]rune{\n", name, comment, name)
	for _, r := range slices.Sorted(maps.Keys(pairs)) {
		fmt.Fprintf(out, "%#x: %#x,\n", r, pairs[r])
	}
	out.WriteString("}\n\n")
}

// writeForms writes the presentation forms of the Arabic letters and ligatures.
//
// dir is the directory with the data files.
func writeForms(out *bytes.Buffer, dir string) {
	forms := []string{"<isolated>", "<final>", "<initial>", "<medial>"}
	letters := map[string]*[4]int{}
	readFields(filepath.Join(dir, "UnicodeData.txt"), func(r, _ int, fields []string) {
		form, letter, ok := strings.Cut(fields[4], " ")
		if i := slices.Index(forms, form); ok && i >= 0 {
			if letters[letter] == nil {
				letters[letter] = &[4]int{}
			}
			// Some letters have two characters for one form. The first one is usual.
			if letters[letter][i] == 0 {
				letters[letter][i] = r
			}
		}
	})
	fmt.Fprintf(out, "// letterForms has the presentation forms of the Arabic letters.\nvar letterForms = map[rune]forms{\n")
	keys := slices.Sorted(maps.Keys(letters))
	for _, k := range keys {
		if !strings.Contains(k, " ") {
			fmt.Fprintf(out, "0x%s: {%#x, %#x, %#x, %#x},\n", k, letters[k][0], letters[k][1], letters[k][2], letters[k][3])
		}
	}
	fmt.Fprintf(out, "}\n\n// ligatureForms has the ligatures of the letters lam and alef.\nvar ligatureForms = map[[2]rune]forms{\n")
	for _, k := range keys {
		if first, second, ok := strings.Cut(k, " "); ok && letters[k][0] >= firstLamAlef {
			fmt.Fprintf(out, "{0x%s, 0x%s}: {%#x, %#x, %#x, %#x},\n", first, second, letters[k][0], letters[k][1], letters[k][2], letters[k][3])
		}
	}
	out.WriteString("}\n")
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: generate DIRECTORY")
	}
	dir := os.Args[1]
	var out bytes.Buffer
	out.WriteString("// Code generated by internal/generate from the Unicode Character Database. DO NOT EDIT.\n\npackage bidi\n\n")
	writeProperties(&out, properties(dir))

	mirrors, brackets := map[int]int{}, map[int]int{}
	readFields(filepath.Join(dir, "BidiMirroring.txt"), func(first, _ int, fields []string) {
		if fields[0] != "<none>" {
			mirrors[first] = hex(fields[0])
		}
	})
	writePairs(&out, "mirrors", "has the mirror image of a character.", mirrors)
	// The value of an opening bracket is its closing bracket. Two pairs of brackets
	// are equivalent: U+2329 and U+3008.
	equivalent := strings.NewReplacer("2329", "3008", "232A", "3009")
	readFields(filepath.Join(dir, "BidiBrackets.txt"), func(first, _ int, fields []string) {
		switch closing := hex(equivalent.Replace(fields[0])); fields[1] {
		case "o":
			brackets[first] = closing
		case "c":
			brackets[first] = -hex(equivalent.Replace(fmt.Sprintf("%04X", first)))
		}
	})
	writePairs(&out, "brackets", "has the closing bracket of each opening bracket. The value of a closing bracket\n// is its negative number. Equivalent brackets have the same value.", brackets)
	writeForms(&out, dir)

	source, err := format.Source(out.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	os.Stdout.Write(source)
}
