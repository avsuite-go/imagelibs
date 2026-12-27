# lcms

This library keeps colors correct when a picture moves between cameras, screens and printers. It is a Go version of [Little CMS](https://www.littlecms.com/), the color library that many image programs use.

**This is not the official project.** The authors of Little CMS and golittlecms do not make or endorse it.

## What you can do

- Read and write ICC color profiles.
- Convert pictures from one color profile to another, such as from RGB to CMYK for print.
- See on a screen how a print will look, and find the colors that a printer cannot make.
- Make profiles for common color spaces, such as sRGB.

## Why use it

- **Same colors as the original:** the tests compare thousands of color conversions with Little CMS 2.20, and all results are equal.
- **Same results on each computer:** Intel, AMD and ARM processors give the same colors.
- **Easy to install:** your program needs no C compiler and no installed libraries.
- **Fast enough to replace the original:** usual 8-bit and 16-bit pictures take about the same time as with the C version. Pictures with floating point numbers take about two times as long.

## Get it

```
go get github.com/avsuite-go/imagelibs/lcms
```

## Licence

MIT, the same as Little CMS. You can use it in commercial products with closed source code. [LICENSE](LICENSE) has the text and the names of the authors.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
