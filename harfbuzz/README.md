# harfbuzz

This library puts the letters of a text in the correct place. It is a Go version of [HarfBuzz](https://harfbuzz.github.io), the free library that most browsers, phones and office programs use for this.

**This is not the official project.** The authors of HarfBuzz do not make or endorse it.

## What you can do

- Show scripts that connect or move their letters, such as Arabic, Hindi, Thai, Khmer and Burmese.
- Use the special functions of a font: ligatures, small capitals, fractions and other forms of a letter.
- Get the correct distances between letters, and put accents at the correct position.
- Set text from left to right, from right to left, or from top to bottom.
- Mix languages with different directions in one line, such as English and Hebrew.

## Why use it

- **Same results as the original:** the tests compare it with HarfBuzz 12.3.2 on 4,500 texts in many scripts, and all are equal.
- **Works with your font library:** give it the tables and the sizes of a font from any source. [freetype](../freetype/README.md) is a good partner.
- **Safe with damaged files:** a wrong font does not stop your program.
- **Easy to install:** your program needs no C compiler and no installed libraries.

## Limits

- The library does not draw letters, open font files or divide a text into lines.
- Fonts with many weights in one file (variable fonts) have only their standard weight.

## Get it

```
go get github.com/avsuite-go/imagelibs/harfbuzz
```

## Licence

MIT and BSD (3 clauses), and the Unicode licence for the character data. You can use the library in commercial products with closed source code. [LICENSE](LICENSE) has the texts.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
