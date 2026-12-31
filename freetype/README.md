# freetype

This library opens font files and draws their letters. It is a Go version of [FreeType](https://freetype.org), the free library that draws the text on Linux, on Android, and in most games and browsers.

**This is not the official project.** The authors of FreeType do not make or endorse it.

## What you can do

- Open fonts from Windows, macOS, Linux and web pages: TrueType, OpenType, PostScript Type 1 and WOFF.
- Draw letters with smooth edges at each size, and turn or stretch them.
- Make small text sharp and easy to read, also with fonts that are not prepared for small sizes.
- Make letters bolder, or draw only their border.
- Get the shapes of the letters, for logos and vector pictures.
- Find the letter for each character, and the correct distances between the letters.

## Why use it

- **Same results as the original:** the tests compare each letter of more than 200 fonts with FreeType 2.14.3, and all are equal.
- **Same results on each computer:** Intel, AMD and ARM processors give the same letters.
- **Safe with damaged files:** a wrong font gives an error, and does not stop your program.
- **Easy to install:** your program needs no C compiler and no installed libraries.

## Limits

- Fonts with many weights in one file (variable fonts) have only their standard weight.
- Color pictures, such as emoji, are not available.
- Old bitmap fonts for X11 and Windows are not available.
- The library draws letters, and not lines of text. For scripts that connect their letters, such as Arabic, also use [harfbuzz](../harfbuzz/README.md).

## Get it

```
go get github.com/avsuite-go/imagelibs/freetype
```

## Licence

FreeType Project License. You can use the library in commercial products with closed source code. Your documentation must say that the product uses FreeType. [LICENSE](LICENSE) has the text, and [NOTICE](NOTICE) has the sentence that you can use.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
