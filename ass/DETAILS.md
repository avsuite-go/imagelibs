# Technical details of ass

## Origin

The module is a port of [libass](https://github.com/libass/libass) 0.17.5. It uses the plain C code as the source, and not the vector code. The package `internal/linebreak` is a port of the line breaks in [libunibreak](https://github.com/adah1972/libunibreak) 6.1.

libass uses three more libraries: FreeType, HarfBuzz and FriBidi. This module does not contain them, because modules of this repository do not import each other. The interface `Engine` has their functions.

## Use

```go
track, err := ass.Parse(script, nil)
renderer := ass.NewRenderer(track, engine, ass.Config{Width: 1920, Height: 1080})
for _, image := range renderer.Render(milliseconds) {
	// Put image.Color on the frame. image.Pix has the coverage of each pixel.
}
```

| Name | Use |
| --- | --- |
| `Parse` | Reads a complete script |
| `NewTrack`, `Track.AddEvent` | Read the start of a script, and then each event from a stream |
| `Track.Fonts` | The fonts that the script contains. Give them to your engine |
| `Track.Matrix` | Tells how to convert the colors for the video |
| `Engine` | Finds fonts, scripts of characters and the direction of text. Your program implements it |
| `Face` | Gives the outlines and the positions of the glyphs of one font |
| `LegacyArabic` | Converts characters for old Arabic fonts of Windows |
| `Renderer.Render` | Returns the images for a time. Draw them in their order |

The transparency is the last byte of `Color`. The value 0 is a color without transparency.

A `Renderer` keeps the results of earlier frames, thus the next frame is faster. Use it in one goroutine at a time. Do not change the pixels of an `Image`.

[ffmpeg-go](https://github.com/avsuite-go/ffmpeg) has an engine that uses the modules `freetype` and `harfbuzz` in its directory `internal/subtitle`.

## Structure

| File or package | Contents |
| --- | --- |
| `track.go` | Reads scripts |
| `tags.go`, `effects.go` | Commands in the text, and the effects of an event |
| `state.go`, `text.go` | The current style, and the glyphs of an event |
| `shaper.go`, `font.go` | Groups the text for the engine, and connects the fonts |
| `wrap.go` | Lines, and their positions |
| `project.go`, `bitmap.go` | Rotation, and the bitmaps of the letters, edges and shadows |
| `image.go`, `render.go` | Masks, fades, karaoke, and the order and the places of the events |
| `internal/outline` | Shapes, and the edges around them |
| `internal/raster` | Draws outlines, and makes bitmaps less sharp |
| `internal/linebreak` | Line breaks of the annex 14 of the Unicode Standard |
| `internal/fixed` | Conversions of numbers |
| `internal/cmath` | Functions that give the same results on all processors |

The Go compiler can calculate `a*b + c` with one rounding on ARM64. Then the result is different from the C library. Thus write `float64(a*b) + c`.

## Differences from libass

- These settings of the C library are not available: margins, scale of the fonts, position and spacing of the lines, forced styles and hints. The renderer always uses their default values.
- A style with the font size 0 has no visible text. The C library shows its letters with a wrong size.
- The renderer does not draw a bitmap with more than 64 million pixels.

## Files that you do not trust

A damaged script gives a wrong picture, but it does not stop the program. A script can have many events at the same time, or very large letters. Thus set a limit for the number of events and for the time if you do not trust a script. A frame with large letters that turn can need one second and some hundred megabytes.

## Tests

| Test | Contents |
| --- | --- |
| `TestGolden` | Compares checksums of random scripts. It does not need the C library |
| `TestDrawings`, `TestText` | Compare random scripts with the C library |
| `TestDamagedScripts` | Compares scripts with random errors with the C library |
| `FuzzRender` | Draws damaged scripts |
| `internal/linebreak`: `TestReference` | Compares random texts with libunibreak |

The tests use the font `testdata/box.ttf`, which shows a rectangle for each character. `reference/box.py` makes this font. The file `engine_test.go` has a simple engine with the same results. The tests of ffmpeg-go compare real fonts.

`reference.sh` builds the C libraries:

```
make reference M=ass
IMAGELIBS_REFERENCE=$PWD/.reference go test ./ass/...
```

## Speed

The time for a frame with 1920x1080 pixels on one core of an x86-64 processor:

| Frame | Time |
| --- | --- |
| Two lines that do not move | 0.06 ms |
| A line that moves | 0.03 ms |
| A line with a soft edge that turns and grows | 1.8 ms |
| A large shape that turns | 0.13 ms |

`make bench M=ass` measures the module.
