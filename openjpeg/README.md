# openjpeg

This library opens and makes JPEG 2000 pictures. Cinemas, archives, hospitals and satellites use this format. The library is a Go version of [OpenJPEG](https://www.openjpeg.org/), the free JPEG 2000 library that most programs use.

**This is not the official project.** The authors of OpenJPEG do not make or endorse it.

## What you can do

- Open JPEG 2000 pictures, also those in the newer high-throughput format.
- Open a small version or only a part of a very large picture, without decoding all of it.
- Save pictures without any loss, or as small files with the size or the quality that you select.
- Make pictures for digital cinema and for film masters.
- Use pictures with 1 to 31 bits for each color, with transparency, and with color profiles.

## Why use it

- **Same results as the original:** the tests compare more than 2,500 pictures with OpenJPEG 2.5.4, and all are equal.
- **Same results on each computer:** Intel, AMD and ARM processors give the same pictures.
- **Easy to install:** your program needs no C compiler and no installed libraries.
- **Fast enough to replace the original:** with one processor core, it needs 10 to 60 percent more time than the C version. It uses all cores of your computer.

## Limits

The library opens high-throughput pictures, but it cannot save them. The original has the same limit.

## Get it

```
go get github.com/avsuite-go/imagelibs/openjpeg
```

## Licence

BSD (2 clauses), the same as OpenJPEG. You can use it in commercial products with closed source code. [LICENSE](LICENSE) has the text and the names of the authors.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
