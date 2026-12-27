# Technical details

This module is a port of libjpeg-turbo 3.2.2 to pure Go. The import path is `github.com/avsuite-go/imagelibs/jpeg`. It uses only the standard library.

## Decode a picture

```go
d := jpeg.NewDecoder(data)
header, err := d.ReadHeader() // optional
out, err := d.Start(jpeg.DecodeOptions{})
stride := out.Width * out.Components
pixels := make([]byte, stride*out.Height)
rows, err := d.ReadRows(pixels, stride, out.Height)
err = d.Finish()
```

- Use `ReadRows` for a precision of 8 bits or less, and `ReadRows16` for more bits. `ReadRows` can read a part of the rows.
- `Header` contains the application markers, such as EXIF data and ICC profiles. The decoder does not interpret them.
- `Decoder.Offset` gives the position after the picture. Use it for files that contain more than one picture.
- Set `Decoder.OnWarning` to get a text for each problem that does not stop the decoder.
- Examine the size in the header before you allocate memory. A small damaged file can declare a very large picture. A progressive picture also needs memory for all its coefficients.
- Set `MaxScans` for files from an unknown source. A small file with many scans can use much processor time.

## Encode a picture

```go
e, err := jpeg.NewEncoder(w, jpeg.EncodeOptions{
    Width: 640, Height: 480, Components: 3, InputColor: jpeg.ColorRGB, Quality: 90,
})
err = e.WriteMarker(0xFE, []byte("A comment"))
err = e.WriteRows(pixels, stride, 480)
err = e.Close()
```

- The encoder writes a sequential picture with standard Huffman tables immediately. In the other modes, it stores the coefficients and writes the scans when you call `Close`.
- Set `ForceJFIF` to keep the pixel density for a color space that usually has no JFIF marker.

Errors have two types. `FormatError` tells that the data is incorrect or not supported. `UsageError` tells that a call or an option is incorrect.

## Functions

| Function | Decoder | Encoder |
| --- | --- | --- |
| Sequential and progressive pictures, 8 and 12 bits | Yes | Yes |
| Lossless pictures, 2 to 16 bits | Yes | Yes |
| Huffman coding and arithmetic coding | Yes | Yes |
| Gray, RGB, YCbCr, CMYK, YCCK and unknown color spaces | Yes | Yes |
| Accurate, fast and floating-point transforms | Yes | Yes |
| Restart markers | Yes | Yes |
| Scale from 1/8 to 16/8 | Yes | |
| Smooth upsampling and block smoothing | Yes | |
| Color palettes with two algorithms and three dither methods | Yes | |
| Optimized Huffman tables | | Yes |

These parts of the C library are not in the port:

- Output with 16 bits for each pixel (RGB565).
- Lossless transforms of the coefficients, such as in `jpegtran`.
- Access to raw components, and functions to skip rows or to cut the rows.
- Output of a progressive picture before all its scans are complete.
- Palettes that the program supplies.
- Output with 12 bits for a file with 8 bits.
- The filter that makes the input of the encoder smooth (`smoothing_factor`).
- The TurboJPEG interface.

## Results

- For correct files, the pixels are equal to the pixels of the C library. The vector code of the C library can give a difference of 1 or 2 in some samples for the floating-point transform. The port always gives the result of the plain C code.
- For damaged files, the port gives the pixels and the errors of the plain C code. The text and the number of the warnings can be different.
- For a palette with YCbCr colors, the C library uses weights from outside a table. The port uses the weights 2, 3 and 1.
- The files of the encoder are equal byte for byte to the files of the C library.

## Structure

| File | Contents |
| --- | --- |
| `decoder.go`, `encoder.go` | The interfaces for programs |
| `header.go`, `source.go`, `markerwriter.go` | Markers |
| `layout.go` | Sizes of components, scans and MCUs, for the decoder and the encoder |
| `bitreader.go`, `huffdec.go`, `phuffdec.go`, `arithdec.go` | Entropy decoders |
| `bitwriter.go`, `huffenc.go`, `phuffenc.go`, `arithenc.go` | Entropy encoders |
| `idct.go`, `idct_sizes.go`, `fdct.go` | Transforms |
| `losslessdec.go`, `losslessenc.go` | Lossless pictures |
| `pipeline.go`, `smoothing.go`, `upsample.go`, `colordec.go` | From coefficients to pixels |
| `blocksink.go` | From pixels to coefficients |
| `quant1.go`, `quant2.go` | Color palettes |
| `dct_vector.go`, `color_vector.go`, `kernels_plain.go` | Vector code, and its replacement for other processors |

Each stage is an interface with some implementations, such as `inverseDCT`, `upsampler`, `colorConverter` and `scanEncoder`. The constructor of a stage selects the implementation. The stages have a type parameter for samples with 8 or 16 bits, thus both sizes use the same code.

## Vector code

The accurate 8x8 transforms and the conversion between RGB and YCbCr have vector code for 8-bit samples. It uses vectors with 128 bits on x86-64 (with AVX2) and on ARM64. The build needs `GOEXPERIMENT=simd`. Without it, the module uses plain Go code and gives the same results.

The vector code for the inverse transform uses numbers with 32 bits. If a coefficient is so large that an overflow is possible, the plain code calculates the block.

## Speed

The table shows millions of pixels for each second. The picture is synthetic and has 1920x1080 pixels, RGB and a quality of 85. The processor is a virtual Intel Xeon, and all programs use one thread. The values of the C library come from `tjbench`. The measurements change by about 10 percent, and more for the encoder with optimized tables, which the table does not show.

| Mode | Go, vector code | Go, plain | C, plain | C, vector code |
| --- | --- | --- | --- | --- |
| Decode 4:2:0 | 113 | 62 | 151 | 260 |
| Decode 4:4:4 | 80 | 39 | 99 | 154 |
| Decode progressive | 51 | 38 | 71 | 87 |
| Decode arithmetic | 22 | 19 | 26 | 28 |
| Decode lossless | 34 | 34 | 57 | 57 |
| Encode 4:2:0 | 90 | 64 | 73 | 344 |
| Encode 4:4:4 | 57 | 38 | 40 | 196 |
| Encode progressive | 23 | 21 | 24 | 52 |
| Encode arithmetic | 23 | 21 | 24 | 30 |
| Encode lossless | 36 | 36 | 13 | 13 |

Use `make bench M=jpeg` from the root directory of the repository to measure the Go code.

## Tests

- `make test M=jpeg` runs the tests that do not need the C library. They compare the files and the pixels of all modes with fixed checksums.
- `make test-reference M=jpeg` builds the C library and compares the results directly. The program `reference/reference.c` calls the C library.
- `go test -fuzz FuzzDecode` in this directory examines the decoder with random changes of files.

The checksums are correct only if the comparison with the C library has no failures. If you change them, run `make test-reference M=jpeg` first.

## Licence

The licence of the Independent JPEG Group and the Modified BSD License apply. [LICENSE](LICENSE) has the conditions, and [README.ijg](README.ijg) is the original file, without changes. Each source file names its original files.
