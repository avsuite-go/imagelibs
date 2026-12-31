# ass

This library draws styled subtitles. It is a Go version of [libass](https://github.com/libass/libass), the free library that most video players use for this.

**This is not the official project.** The authors of libass do not make or endorse it.

## What you can do

- Show subtitles in the formats ASS and SSA, with their fonts, colors, edges and shadows.
- Show effects: moving and turning text, soft edges, shapes, masks and karaoke.
- Show text in all scripts, also from right to left and from top to bottom.
- Get pictures for any time, in any video size.

## Why use it

- **Same pictures as the original:** the tests compare it with libass 0.17.5 on random scripts, and all pixels are equal.
- **Works with your font library:** give it the shapes of the letters from any source. [freetype](../freetype/README.md) and [harfbuzz](../harfbuzz/README.md) are good partners.
- **Safe with damaged files:** a wrong script does not stop your program.
- **Easy to install:** your program needs no C compiler and no installed libraries.

## Limits

- The library does not open or find fonts. Your program does this.
- It does not change the letters for small text on screens (hinting).

## Get it

```
go get github.com/avsuite-go/imagelibs/ass
```

## Licence

ISC, and similar short licences for some parts. You can use the library in commercial products with closed source code. [LICENSE](LICENSE) has the texts.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
