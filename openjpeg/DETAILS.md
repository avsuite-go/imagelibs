# Technical details of openjpeg

## Origin

The module is a direct port of [OpenJPEG](https://github.com/uclouvain/openjpeg) 2.5.4. Each file has a line with the name of its C file. The port also has two corrections that came after this version: the component transform numbers in the MCO segment, and the check of the packet sizes.

There are other Go libraries for JPEG 2000. This table compares them with the C library for an RGB picture of 2048×2048 pixels with one thread:

| Library | Decode, reversible | Decode, irreversible | Largest difference from C |
| --- | --- | --- | --- |
| OpenJPEG (C) | 1090 ms | 162 ms | 0 |
| seehuhn.de/go/jpx | 2171 ms | 577 ms | 1 |
| mrjoshuak/go-jpeg2000 | 3463 ms | 1538 ms | 48 |
| go-images/jpeg2000 | 2986 ms | 419 ms | 2 |

None of them gives the same bytes as the C encoder. Thus this module does not use them.

## Use

```go
picture, err := openjpeg.Decode(data)              // A JP2 file or a raw code stream.
data, err := openjpeg.Encode(picture, nil)         // Without loss.
data, err = openjpeg.Encode(picture, &openjpeg.EncodeOptions{
	Raw: true, Irreversible: true, Rates: []float32{40, 20, 10},
})
```

`NewDecoder` reads only the headers. Then you can use `Header`, `Info`, and more than one call of `Decode` with different options:

| Option | Function |
| --- | --- |
| `Reduce` | Ignores the highest resolutions |
| `Layers` | Ignores the last quality layers |
| `Area` | Decodes only a part of the picture |
| `Components` | Decodes only some components, without a component transform |
| `Lenient` | Accepts a stream that is not complete |
| `MaxSamples` | Limits the memory. Set it for files that you do not trust |

A `Component` has its own size, distance between samples, precision and sign. `ReadBytes` and `WriteBytes` convert the samples from and to bytes. A `ByteLayout` has an offset, a step between samples and a stride between rows, thus it describes packed pixels and separate planes.

`DecodeInto` uses the memory of the samples again. Use it for a sequence of pictures.

## Structure

| Files | Contents |
| --- | --- |
| `decoder.go`, `tiledec.go` | Options of the decoder, decoding of the tiles |
| `encoder.go`, `profile.go`, `tileenc.go`, `rate.go` | Options and profiles, encoding of the tiles, selection of the quality layers |
| `jp2.go`, `jp2enc.go` | JP2 files |
| `codestream.go`, `streamwriter.go` | Marker segments |
| `tile.go`, `packetiter.go`, `tagtree.go`, `bitio.go`, `t2dec.go`, `t2enc.go` | Parts of a tile, order of the packets, packets |
| `t1.go`, `t1dec.go`, `t1enc.go`, `mq.go`, `ht.go` | Code blocks and arithmetic coding |
| `dwt.go`, `mct.go`, `invert.go`, `vector*.go` | Wavelet and component transforms |

The encoder and the decoder have the same types for tiles, bands and precincts. A type parameter selects the kind of code block. The two wavelet transforms are lists of lifting steps, and one function does the steps for rows and columns.

The encoder and the decoder use many goroutines. The result does not change with the number of goroutines.

## Differences from OpenJPEG

The module does not have these functions of the C library:

- Region of interest in the encoder. The decoder supports it.
- Writing of streams in blocks and access to the index of the code stream.
- The old number constants for the cinema modes. Use `Profile`.

The C encoder has defects for some options. The module gives a correct stream for them, thus its result is different:

| Option or picture | Defect of the C encoder |
| --- | --- |
| Tiles, and a component with a different size | The length of a row can be incorrect, and the samples move |
| Tiles with `Rates` or `Quality` | Empty bands contain code blocks of the tile before, and change the selection of the layers |
| Lines of one pixel at odd positions | The transform of an empty resolution changes coefficients. The picture then has errors |
| Tile-parts and empty resolutions | The stream contains too many packets |
| Tile-parts by precinct with a positional order | The parts do not have the correct packets |
| Tile-parts with progression changes | The parts use the order of an incorrect change |
| Progression changes that contain the same packets | The packets are in the stream two times |
| `MaxComponentSize` without a cinema profile | The limit applies to the sum of the components |
| IMF profiles without `MaxComponentSize` | The limit of the size applies only to the first component |
| `Matrix` | The numbers are not correct, and the C decoder rejects the stream |
| Precincts that become smaller than 2 samples | The size is not permitted by the standard |
| More than 255 tile-parts in a tile | The number of the parts is incorrect. The module reports an error |
| JP2 file, and components that differ only in their sign | The file has no box with the bit depths |
| JP2 file with a color profile, CMYK, or more than one opacity channel | The file has no channel definitions |

The decoder accepts more files than the C library: custom component transforms, comments in tile headers, and streams without an end marker. It does not decode a picture with more than 2^30 samples, unless you increase `MaxSamples`.

A pixel value that is too large for its precision becomes the largest permitted value.

## Tests

`make test-reference M=openjpeg` builds the C library and the program `oracle`, which encodes and decodes pictures with the C library. The tests use random pictures and options, and compare all bytes of the streams and all samples.

The build uses the option `-O2`, but not the CMake build type `Release`. `Release` has the option `-ffast-math`. The C library then gives a difference of 1 for some samples of irreversible pictures. The build also uses `-fsigned-char`. Without this option, the C encoder on ARM reads negative samples of 8 bits or less incorrectly if the picture has tiles.

`make test` does not need the C library. It compares hashes that come from results that were equal to the C library.

To decode a directory with files, and to compare the results with the C library, use this command:

```
OPENJPEG_CORPUS=/path/to/files IMAGELIBS_REFERENCE=$PWD/.reference go test -run Corpus ./openjpeg
```

These collections were tested:

| Collection | Result |
| --- | --- |
| [aous72/jp2k_test_codestreams](https://github.com/aous72/jp2k_test_codestreams) | All equal |
| [uclouvain/openjpeg-data](https://github.com/uclouvain/openjpeg-data) | All equal, but for two damaged files. `broken.jpc` has more than 2^30 samples. `issue226.j2k` is not complete, and only the C library reports an error |

`FuzzDecode` and `FuzzEncode` make sure that incorrect files and options do not stop the program. Add `-fuzzminimizetime 10x`, because the usual value makes the tests very slow.

After a change of a calculation, look for new fused operations in the ARM64 code. An explicit conversion, such as `float64(a*b) + c`, prevents them.

## Speed

Times for an RGB picture of 1024×1024 pixels on an Intel Xeon processor with 4 cores. The C library uses one thread.

| Operation | C | Go, one goroutine | Go, 4 goroutines |
| --- | --- | --- | --- |
| Encode, reversible | 449 ms | 553 ms | 147 ms |
| Encode, irreversible, ratio 10 | 412 ms | 523 ms | 138 ms |
| Decode, reversible | 358 ms | 551 ms | 141 ms |
| Decode, irreversible, ratio 10 | 90 ms | 99 ms | 29 ms |

`make bench M=openjpeg` measures these times. Most of the time is necessary for the arithmetic coding of the code blocks. The Go package `simd` makes the wavelet and component transforms faster. Without `GOEXPERIMENT=simd`, the results are the same.
