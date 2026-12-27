# jpeg

This library opens and makes JPEG pictures. It is a Go version of [libjpeg-turbo](https://libjpeg-turbo.org/), which most browsers and image programs use.

**This is not the official project.** The authors of libjpeg-turbo do not make or endorse it.

## What you can do

- Open almost all JPEG pictures, also those for print, for medical images and for archives.
- Open a large picture directly at a smaller size, which is much faster.
- Save pictures as small files, as files that become clear step by step in a browser, or without any loss.
- Read and write color profiles, camera data and comments.
- Get as much as possible from damaged pictures.

## Why use it

- **Same results as the original:** the tests compare more than 1400 pictures and files with libjpeg-turbo 3.2.2, and all are equal.
- **Safe with damaged files:** the tests also compare the results for more than 1300 damaged files.
- **Easy to install:** your program needs no C compiler and no installed libraries.
- **Fast enough for daily use:** it opens a large photo in some hundredths of a second. The original is two to four times faster for most pictures.

## Get it

```
go get github.com/avsuite-go/imagelibs/jpeg
```

## Licence

The licences of libjpeg-turbo, which permit use in commercial products with closed source code. If you distribute a program with this library, its documentation must contain this sentence:

> This software is based in part on the work of the Independent JPEG Group.

[LICENSE](LICENSE) has the text and the names of the authors.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
