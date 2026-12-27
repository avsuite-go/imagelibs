# imagelibs

This repository has Go versions of the image libraries that many programs use. They need no C compiler and no installed libraries.

[ffmpeg-go](https://github.com/avsuite-go/ffmpeg) and [PictureMagic](https://github.com/avsuite-go/picturemagic) use these libraries, and you can use them in your own Go programs.

**These are not the official projects.** The authors of the original libraries do not make or endorse them.

## Status

The project is at an early stage. All libraries in this table are ready to use.

| Library | Use | Status |
| --- | --- | --- |
| [libwebp](webp/README.md) | WebP pictures and animations | Ready |
| [Little CMS](lcms/README.md) | Color profiles | Ready |
| [libjpeg-turbo](jpeg/README.md) | JPEG pictures | Ready |
| [OpenJPEG](openjpeg/README.md) | JPEG 2000 pictures | Ready |
| [libjxl](jxl/README.md) | JPEG XL pictures and animations | Ready |

## Why use it

- **Easy to install:** your program stays one file, with nothing else to set up.
- **Easy to include:** each library is separate, so you get only the parts that you use.
- **Same results:** the tests compare each library with its C version.

## Licence

Each library has the licence of its original. All of them permit use in commercial products with closed source code. [LICENSING.md](LICENSING.md) tells you what you must do.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
