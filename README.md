# imagelibs

This repository has Go versions of the image and font libraries that many programs use. They need no C compiler and no installed libraries.

[ffmpeg-go](https://github.com/avsuite-go/ffmpeg) and [PictureMagic](https://github.com/avsuite-go/picturemagic) use these libraries, and you can use them in your own Go programs.

**These are not the official projects.** The authors of the original libraries do not make or endorse them.

## Status

All libraries are ready to use. The project is new, so their functions can still change.

| Library | Use |
| --- | --- |
| [FreeType](freetype/README.md) | Fonts and letters |
| [HarfBuzz](harfbuzz/README.md) | Lines of text in all scripts, such as Arabic and Hindi |
| [libass](ass/README.md) | Subtitles with styles and effects |
| [libwebp](webp/README.md) | WebP pictures and animations |
| [Little CMS](lcms/README.md) | Color profiles |
| [libjpeg-turbo](jpeg/README.md) | JPEG pictures |
| [OpenEXR](openexr/README.md) | Pictures with a large range of brightness, for film and 3D |
| [OpenJPEG](openjpeg/README.md) | JPEG 2000 pictures |
| [libjxl](jxl/README.md) | JPEG XL pictures and animations |

## Why use it

- **Easy to install:** your program stays one file, with nothing else to set up.
- **Easy to include:** each library is separate, so you get only the parts that you use.
- **Same results:** the tests compare each library with its C version.

## Get the full speed

JPEG, JPEG 2000 and JPEG XL pictures are faster if you build your program with this setting:

```sh
GOEXPERIMENT=simd go build
```

The results are the same without it.

## Licence

Each library has the licence of its original. All of them permit use in commercial products with closed source code. [LICENSING.md](LICENSING.md) tells you what you must do.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
