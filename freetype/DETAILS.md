# Technical details of freetype

## Origin

The module is a direct port of [FreeType](https://gitlab.freedesktop.org/freetype/freetype) 2.14.3 with its default configuration, and without the optional libraries HarfBuzz, libpng, bzip2 and Brotli. Each file has a line with the names of its C files.

`golang.org/x/image/font/opentype` and the Go port `golang/freetype` do not have the automatic hinter and the Adobe engine of the C library. Their pictures are different, thus this module does not use them.

## Use

```go
font, err := freetype.Open(file, 0)
size, err := font.SetSize(12*64, 0, 96, 96) // 12 points at 96 dots per inch
glyph, err := font.Load(font.GlyphIndex('A'), freetype.LoadOptions{Target: freetype.TargetLight})
picture, err := glyph.Render(false)
```

The unit of most distances is 1/64 pixel. Scales and matrices have the format 16.16. The y axis goes up.

| Function | Use |
| --- | --- |
| `Open` | Reads a font. The second argument is the number of the font in a collection |
| `Info` | Names, box, lines, number of glyphs, character maps |
| `Attach` | Reads the kerning of a Type 1 font from an AFM file or a PFM file |
| `SelectEncoding`, `SetCharmap` | Select a character map. At the start, the Unicode map is active |
| `GlyphIndex`, `FirstChar`, `NextChar` | Find the glyphs of characters |
| `SetSize`, `SetTransform` | Set the size and a matrix for all glyphs |
| `Load` | Gives the outline and the metrics of a glyph with hints |
| `Glyph.Transform`, `Glyph.Render` | Change a glyph, and draw it with 256 gray levels |
| `Glyph.Clone`, `Glyph.Embolden` | Copy a glyph, and make its outline thicker |
| `Glyph.StrokeBorder` | Replaces the outline with one edge of a line with round corners that follows it |
| `Glyph.Outline` | Points, lines and curves. `Decompose` sends them to a `Sink` |
| `Kerning` | The correction of the distance between two glyphs |
| `VariantIndex` | Finds the glyph of a character with a variation selector |
| `Advance` | The width of a glyph without hints. It does not load the glyph, thus it is fast |
| `SetLineSize`, `SetLineMetrics` | Set the size from the height of a line, and replace this height |
| `Table` | The contents of a table, for a library such as [harfbuzz](../harfbuzz/DETAILS.md) |

`LoadOptions` has the load flags of the C library:

| Field | Flag |
| --- | --- |
| `Target: TargetLight` | `FT_LOAD_TARGET_LIGHT` |
| `Target: TargetMono` | `FT_LOAD_TARGET_MONO` |
| `Unscaled` | `FT_LOAD_NO_SCALE` |
| `NoHinting`, `NoAutoHint`, `ForceAutoHint` | `FT_LOAD_NO_HINTING`, `FT_LOAD_NO_AUTOHINT`, `FT_LOAD_FORCE_AUTOHINT` |
| `NoBitmap` | `FT_LOAD_NO_BITMAP` |

Do not use a `Font` in two goroutines at the same time. A `Glyph` is independent of its font.

## Structure

| Package | Contents |
| --- | --- |
| `freetype` | The public interface, selection of the format and of the hinter |
| `internal/font` | The types that all formats share, and the interface `Driver` |
| `internal/sfnt` | Tables of TrueType and OpenType files, collections, WOFF, character maps, kerning, bitmaps |
| `internal/truetype` | TrueType outlines and the interpreter for their instructions |
| `internal/cff` | Compact Font Format, versions 1 and 2 |
| `internal/type1` | Type 1 fonts, and the metrics files AFM and PFM |
| `internal/postscript` | The engine of Adobe that runs the programs of CFF glyphs and Type 1 glyphs, and applies their hints |
| `internal/psnames` | Names of glyphs, and character maps that use them |
| `internal/autofit` | The automatic hinter for Latin, CJK and other scripts |
| `internal/raster` | Conversion of outlines to gray levels |
| `internal/stroke` | Lines that follow an outline |
| `internal/outline`, `internal/fixed`, `internal/data` | Outlines, fixed-point numbers, safe access to files |

Each format implements `Driver`. The automatic hinter uses the same interface, thus it operates with all formats.

The engine for PostScript programs has one type for the two languages. `Program.Kind` selects the language.

## Selection of the hinter

The rules are the same as in the C library:

| Font | `TargetLight` | Other targets |
| --- | --- | --- |
| TrueType with instructions | Automatic hinter | Instructions of the font, version 40 |
| TrueType without instructions | Automatic hinter | Automatic hinter |
| TrueType that needs its instructions for correct shapes | Instructions | Instructions |
| CFF and Type 1 | Adobe engine | Adobe engine |

## Differences from FreeType

The module does not have these functions of the C library:

- Selection of a variable font instance or of the weights of a Multiple Master font. These fonts have their default values.
- The formats PCF, BDF, PFR, Windows FNT, Type 42, CID-keyed Type 1 and WOFF2.
- Pictures in the PNG and SVG formats, and colored layers.
- Stem darkening. It is off by default in the C library.
- The filters for LCD screens, the drawing of pictures with one bit for each pixel and the cache.
- Lines with corners and ends that are not round.
- Vertical text. The metrics are available in `Metrics`.
- The pedantic mode of the interpreter.

The operator `random` of CFF fonts gives the same sequence each time. The C library uses memory addresses for the start value.

## Files that you do not trust

All access to the file is through `internal/data` or has a check of the limits. A position outside the file gives the value 0 or an error. The interpreters have limits for the number of instructions, the same as in the C library. Set your own limit for the size of the text, because the memory for a picture increases with the square of the size.

## Tests

| Test | Contents |
| --- | --- |
| `TestGolden` | Compares the fonts in `testdata` with checksums. It does not need the C library |
| `TestAgainstReference` | Compares all glyphs with the C library: 11 combinations of sizes, targets and matrices, with metrics, outlines, pictures, kerning, names and character maps |
| `TestMetricsFile`, `TestType1Text`, `TestPureCFF` | Compare other types of files |
| `TestTables` | Compares the generated files with the tables of the C library |
| `TestDamagedFonts`, `FuzzOpen` | Open fonts with random changes |

`reference.sh` builds the C library, and downloads fonts for the comparison. The variable `IMAGELIBS_FONTS` adds directories with more fonts:

```
make reference M=freetype
IMAGELIBS_REFERENCE=$PWD/.reference IMAGELIBS_FONTS=/usr/share/fonts go test ./freetype
```

## Speed

This table has the time for one glyph with `TargetLight` on one core of an x86-64 processor:

| Font | Operation | C | Go |
| --- | --- | --- | --- |
| TrueType | Load | 1.6 µs | 2.9 µs |
| TrueType | Load and draw, 12 pixels | 3.2 µs | 5.3 µs |
| TrueType | Load and draw, 96 pixels | 9.5 µs | 13.5 µs |
| OpenType with CFF | Load | 1.5 µs | 2.3 µs |
| OpenType with CFF | Load and draw, 12 pixels | 2.4 µs | 4.2 µs |
| OpenType with CFF | Load and draw, 96 pixels | 8.8 µs | 12.3 µs |
| Type 1 | Load | 3.6 µs | 4.7 µs |
| Type 1 | Load and draw, 96 pixels | 10.7 µs | 14.9 µs |

`make bench M=freetype` measures the Go version.
