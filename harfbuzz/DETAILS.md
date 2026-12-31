# Technical details of harfbuzz

## Origin

The module is a fork of the shaper in [go-text/typesetting](https://github.com/go-text/typesetting) 0.3.5, which is a Go port of [HarfBuzz](https://github.com/harfbuzz/harfbuzz) 12.3.0. The results are the same as those of HarfBuzz 12.3.2.

The fork is necessary for these reasons:

- The original gives different results in some cases, for example with rounding, limits, kerning classes and Apple tables.
- The original stops the program for some damaged fonts, or uses all memory.
- The original has its own reader for font files and glyphs. This module gets the metrics from the interface `Metrics`. Thus they can have hints, as in programs that use HarfBuzz with FreeType.

The functions of the fork have the names and the comments of the original, so that you can compare them with the C code.

The package `bidi` is new. It implements the annex [UAX #9](https://www.unicode.org/reports/tr9/) and the data of Unicode 16. The tests compare its results with FriBidi 1.0.16, but it contains no code of FriBidi, because the licence of FriBidi is the LGPL. Do not read the source of FriBidi to change this package.

## Use

```go
face := harfbuzz.NewFace(table, glyphs, unitsPerEm) // table gives the contents of a font table
font := harfbuzz.NewFont(face, metrics, harfbuzz.Size{XScale: 24 * 64, YScale: 24 * 64, XPPEM: 24, YPPEM: 24})

buffer := harfbuzz.NewBuffer()
buffer.AddRunes([]rune("السلام"), 0, -1)
buffer.GuessSegmentProperties()
buffer.Shape(font, nil)
```

`Info` and `Pos` of the buffer then have the glyphs and the positions, in the order from left to right or from top to bottom.

| Name | Use |
| --- | --- |
| `NewFace` | Reads the layout tables. A `Face` has no size |
| `Metrics` | The characters and the dimensions of the glyphs. Your font library supplies them |
| `NewFont` | Connects a `Face`, a size and `Metrics` |
| `Buffer` | Has the text before `Shape`, and the glyphs after it |
| `Buffer.Props` | Direction, script and language. `GuessSegmentProperties` sets the direction and the script |
| `ParseFeature` | Reads a feature such as `-liga` or `kern[3:5]=0` |
| `bidi.Paragraph` | Finds the direction of each character of a paragraph |
| `bidi.Shape` | Replaces Arabic letters with their presentation forms, for fonts that have no layout tables |
| `bidi.Reorder` | Puts the characters or glyphs of a line in the visual order |

A `Face` and a `Font` do not change, thus goroutines can share them if the `Metrics` permit this. Use one `Buffer` in each goroutine.

A buffer keeps data for each `Face` that it used. If your program opens many fonts, make a new buffer from time to time.

## Structure

| Package | Contents |
| --- | --- |
| `harfbuzz` | The public interface and the shapers. The names of the files are similar to those of the C files |
| `bidi` | Direction of text, visual order and presentation forms |
| `language` | Codes of languages, and scripts of characters |
| `internal/tables` | Reads the OpenType and Apple tables. The files `_gen.go` come from a generator of go-text |
| `internal/layout` | Connects the tables of one font |
| `internal/unicodedata` | Categories, combining classes and decomposition of characters |
| `internal/ot` | Names of tables and features |
| `bidi/internal/generate` | Writes `bidi/data.go` from the files of the Unicode Character Database |

[Ragel](https://www.colm.net/open-source/ragel/) makes the files `ot_shape_*_machine.go` from the files `.rl`.

## Differences from HarfBuzz

- Variable fonts always have their default values.
- The mark `HB_GLYPH_FLAG_UNSAFE_TO_CONCAT` is not available.
- `GuessSegmentProperties` does not set the language. The C library uses the language of the user.
- `Metrics` has no origin for horizontal text. It is always 0.

## Differences from FriBidi

FriBidi does not agree with the rules of Unicode in these rare cases, and the package `bidi` obeys the rules:

- Control characters, isolates and marks immediately after a paragraph separator in the same text.
- A pair of brackets that are in two different isolates.

## Files that you do not trust

The parser ignores a table or a subtable that is damaged. Tables that overlap can describe much more data than the file has. Thus the parser stops when the number of items is too large for the size of the table. The limits for the number of operations, the depth of lookups and the length of the result are the same as in the C library.

The time increases with the length of the text. Set your own limit for texts that you do not trust.

## Tests

| Test | Contents |
| --- | --- |
| `TestGolden` | Compares the fonts in `testdata` with recorded answers of the C library. It does not need the C library |
| `TestUpstreamCases` | Compares the texts and the fonts of the tests of HarfBuzz with the C library |
| `TestSystemFonts` | Compares all fonts in the directories of the variable `IMAGELIBS_FONTS` with the C library |
| `TestDamagedFonts`, `FuzzShape` | Shape text with fonts that have random changes |
| `bidi`: `TestRandomTexts` | Compares random texts with FriBidi |
| `bidi`: `TestGolden`, `FuzzParagraph` | Compare a checksum, and examine the rules for all inputs |

`reference.sh` builds the C libraries:

```
make reference M=harfbuzz
IMAGELIBS_REFERENCE=$PWD/.reference IMAGELIBS_FONTS=/usr/share/fonts go test ./harfbuzz/...
```

For a fuzz test, use the option `-fuzzminimizetime 10x`. The fonts are large, and Go uses all of its time to make them smaller without this option.

## Speed

The time for a line of 38 characters on one core of an x86-64 processor:

| Text | Time |
| --- | --- |
| Latin | 4.5 µs |
| Arabic | 5.5 µs |
| Devanagari | 17 µs |
| Direction of a line with mixed text (`bidi`) | 2.5 µs |

`make bench M=harfbuzz` measures the module.
