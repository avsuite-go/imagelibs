# openexr

This library opens and makes OpenEXR pictures. Film studios, visual effects programs and 3D programs use this format, because it can hold much brighter and darker colors than a usual picture. The library is a Go version of [OpenEXR](https://openexr.com/), the library that most of these programs use.

**This is not the official project.** The Academy Software Foundation and the authors of OpenEXR do not make or endorse it.

## What you can do

- Open pictures from film, visual effects and 3D programs.
- Read any additional data in a picture, such as depth, object numbers or many light layers.
- Open files with more than one picture, with tiles, and with smaller copies of the same picture.
- Open only a part of a very large picture.
- Save pictures without any loss, or as small files with the quality that you select.

## Why use it

- **Same results as the original:** the tests compare hundreds of pictures with OpenEXR 3.5.5, and all have the same pixels.
- **Easy to install:** your program needs no C compiler and no installed libraries.
- **Safe with damaged files:** a damaged file gives an error and does not stop your program.
- **Fast:** it uses all cores of your computer to save a picture.

## Limits

- The library cannot open or save deep pictures, which have more than one sample for each pixel.
- It cannot open three rare types of compression: HTJ2K, LJ2K and ZSTD.
- It opens pictures with tiles and with more than one part, but it cannot save them.

## Get it

```
go get github.com/avsuite-go/imagelibs/openexr
```

## Licence

BSD (3 clauses), the same as OpenEXR. You can use it in commercial products with closed source code. [LICENSE](LICENSE) has the text and the names of the authors.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
