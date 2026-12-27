# jxl

This library reads and writes JPEG XL pictures and animations. It is a Go version of [libjxl](https://github.com/libjxl/libjxl), and most of its code comes from [gojxl](https://github.com/bdrtr/gojxl).

**This is not the official project.** The authors of libjxl and gojxl do not make or endorse it.

## What you can do

- Make pictures smaller with a small loss of quality, or without any loss.
- Make JPEG files about 20 % smaller, and get the same files back later.
- Read and write animations, transparent pictures, and pictures with a high dynamic range.
- Keep color profiles and camera data.

## Why use it

- **Correct pictures:** the tests compare it with libjxl 0.13 in both directions, and it reads the official test files correctly.
- **Small files:** in our tests, lossless files were 1 to 17 % smaller than those of libjxl. Files with loss were usually smaller at a similar quality.
- **Easy to install:** your program needs no C compiler and no installed libraries.

It is slower than libjxl: reading a picture takes 2 to 7 times as long.

## Get it

```
go get github.com/avsuite-go/imagelibs/jxl
```

## Licence

BSD, the same as libjxl. You can use it in commercial products with closed source code. [LICENSE](LICENSE) has the text and the names of the authors.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
