# webp

This library opens WebP pictures and animations, saves pictures, and changes the information that is stored with them. It is a Go version of Google's [libwebp](https://developers.google.com/speed/webp), which browsers and image programs use.

**This is not the official project.** Google and the authors of go-webp do not make or endorse it.

## What you can do

- Open WebP pictures, with and without transparency.
- Open a part of a picture, or make it larger or smaller while you open it.
- Save pictures as very small files. You select the quality, or the size of the file.
- Save pictures without loss of quality, or with changes that are difficult to see. You select between speed and a small file.
- Play animations frame by frame.
- Read, add and remove color profiles, camera data and other metadata.
- Put compressed frames together to make an animation, or take frames out of it.

The library cannot make a complete animation from pictures yet. That is the next step.

## Why use it

- **Same results as the original:** the tests compare each picture and each saved file with libwebp 1.6.0, and all of them are equal.
- **Safe with damaged files:** the tests also compare the behavior for thousands of damaged files.
- **Easy to install:** your program needs no C compiler and no installed libraries.

## Get it

```
go get github.com/avsuite-go/imagelibs/webp
```

## Licence

BSD with three clauses, the same as libwebp. A small part has the MIT License. You can use the library in commercial products with closed source code. [LICENSE](LICENSE) has the text, and [PATENTS](PATENTS) has a permission from Google to use its patents.

The library uses [go-webp](https://github.com/kolesa-team/go-webp), which has the MIT License. Include that text also if you distribute a program.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
