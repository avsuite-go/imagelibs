# Technical details

## Modules

One repository contains one Go module for each library. The file `go.work` connects them.

| Directory | Contents |
| --- | --- |
| `ass` | Styled subtitles, a port of libass. See [its details](ass/DETAILS.md) |
| `freetype` | Fonts and their glyphs, a port of FreeType. See [its details](freetype/DETAILS.md) |
| `harfbuzz` | Selection and positions of glyphs for a text, a port of HarfBuzz. See [its details](harfbuzz/DETAILS.md) |
| `jpeg` | JPEG pictures, a port of libjpeg-turbo. See [its details](jpeg/DETAILS.md) |
| `jxl` | JPEG XL pictures and animations, a port of libjxl. See [its details](jxl/DETAILS.md) |
| `lcms` | Color profiles and transforms, a port of Little CMS. See [its details](lcms/DETAILS.md) |
| `openexr` | OpenEXR pictures, a port of OpenEXR. See [its details](openexr/DETAILS.md) |
| `openjpeg` | JPEG 2000 pictures, a port of OpenJPEG. See [its details](openjpeg/DETAILS.md) |
| `webp` | WebP pictures, a port of libwebp. See [its details](webp/DETAILS.md) |
| `tools` | Programs for development and CI |

Obey these rules. The program `modcheck` makes sure of the first five in CI:

- A module must not use cgo.
- A module must not import another module of this repository, ffmpeg-go or PictureMagic.
- A module has a `LICENSE` file with the licence of the original library, and `LICENSING.md` has a link to it.
- A module has a `README.md` file for users. Put the technical information in a separate `DETAILS.md` file.
- If two modules need the same internal package, each module has a copy, and all copies are equal. Add the package to `sharedPackages` in `modcheck`.
- A module compiles without `go.work`, because other projects use it that way.

## Add a module

1. Make a directory with the short name of the library, such as `webp`.
2. Add `go.mod`. The module path is `github.com/avsuite-go/imagelibs/` and the name of the directory.
3. Add `LICENSE` and `README.md`.
4. Add the directory to `go.work`, to the table in `LICENSING.md`, and to the tables in `README.md` and on this page.
5. Add `reference.sh` if the tests compare the module with a C library. The next section tells you how.

CI finds the module automatically. Do not change the workflow files.

## Comparison with the C library

The file `reference.sh` of a module builds the C library. It gets one argument, the directory where it must install the library. Use a fixed version of the source and check its SHA-256 checksum. Use the compiler option `-ffp-contract=off`. Without it, the results on ARM can be different from those on x86.

The environment variable `IMAGELIBS_REFERENCE` holds the directory with all C libraries. The library of a module is in the subdirectory with the name of the module. A test must skip the comparison if the variable is empty.

`scripts/reference.sh` runs these files. It builds a library again only if `reference.sh` or a file in the directory `reference` of the module changed. Put the C programs that the tests use in that directory.

## Build and test

Install the Go version that `go.work` gives. Then use these commands:

| Command | Function |
| --- | --- |
| `make build` | Build all modules |
| `make test` | Examine and test all modules |
| `make test-reference` | Test all modules and compare them with the C libraries |
| `make bench` | Run the benchmarks |
| `make check` | Check the format and the rules for modules |

Add `M=webp` to use only one module. `make` enables the vector package of Go. Set `GOEXPERIMENT=nosimd` to use only plain Go code.

## Vector code

A module cannot enable the vector package of Go for the programs that import it. If you do not use `make`, set `GOEXPERIMENT=simd` in the build command of the program, or one time with `go env -w GOEXPERIMENT=simd`. Without this, the libraries use plain Go code and give the same results. When the program runs, the libraries find out if the processor has the necessary instructions.

| Module | Processors with vector code |
| --- | --- |
| `jpeg` | x86-64 with AVX2, ARM64 |
| `jxl` | x86-64 with AVX2 and FMA |
| `openjpeg` | All processors that the package `simd` supports |

The other modules have only plain Go code. The repository has no assembly code.

## CI

- A pull request tests only the changed packages and the packages that import them. The program `affected` finds them. A change of a workflow or of the Go version tests all modules.
- A merge to main tests all modules, and also builds them for Windows and macOS.
- Each test runs on x86-64 and ARM64 processors, with vector code and with plain Go code.
- CI keeps the compiled Go packages and the C libraries in a cache. Each module has its own cache.
