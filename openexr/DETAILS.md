# Technical details of openexr

## Origin

The module is a port of [OpenEXR](https://github.com/AcademySoftwareFoundation/openexr) 3.5.5 and of the type `half` from [Imath](https://github.com/AcademySoftwareFoundation/Imath). Each file has a line with the name of its C or C++ file. The reader has the behavior of the C library `OpenEXRCore`. The writer has the behavior of the C++ classes `OutputFile` and `RgbaOutputFile`.

## Use

```go
f, err := openexr.Open(data, &openexr.Options{MaxWidth: 20000, MaxHeight: 20000})
part := f.Parts[0]
var c openexr.Chunk
for i := range part.Chunks() {
	err := part.ReadChunk(i, &c)         // Rows c.Y to c.Y+c.Height-1, or a tile.
	red := c.Float32s(nil, channel, row) // Or c.Row, which gives the bytes.
}
```

- A chunk has 1 to 256 rows, or it is one tile. `Part.Tile` gives the number of the chunk for a tile and a smaller copy.
- More than one goroutine can call `ReadChunk` for the same part, each with its own `Chunk`. The reader does not start goroutines.
- A chunk with an error does not have an effect on the other chunks.
- Set the limits for files that you do not trust.

`Encode` writes scan lines with any channels. A function of the caller puts the samples into each chunk. `EncodeRGBA` writes colors, or brightness and color differences.

| Method | Rows | Loss | Contents of a chunk |
| --- | --- | --- | --- |
| `None` | 1 | No | The samples |
| `RLE` | 1 | No | Runs of equal bytes |
| `ZIPS`, `ZIP` | 1, 16 | No | Deflate |
| `PIZ` | 32 | No | Wavelet transform and Huffman codes |
| `PXR24` | 16 | Only 32-bit numbers | Differences with 24 bits, and Deflate |
| `B44`, `B44A` | 32 | Only 16-bit numbers | 14 bytes for each block of 4×4 samples. `B44A` has 3 bytes for a flat block |
| `DWAA`, `DWAB` | 32, 256 | Yes | Cosine transform and Huffman codes |

## Structure

| Files | Contents |
| --- | --- |
| `header.go`, `tiles.go`, `layout.go` | Attributes, tiles, and the positions of the samples in a chunk |
| `reader.go`, `writer.go`, `rgba.go` | Files, chunks and colors |
| `compression.go` | The interface `codec`, and Deflate |
| `rle.go`, `pxr24.go`, `piz.go`, `b44.go`, `dwa.go` | One codec for each method |
| `wavelet.go`, `huffman.go`, `dct.go`, `dwablock.go`, `quantize.go` | The parts of the codecs |
| `half.go` | The type `Half` |

Each method is a type with the functions `compress` and `decompress`. The types that use Deflate include the type `deflater`. The wavelet transform is one function with a type parameter for the two types of steps.

## Differences from OpenEXR

- **Deflate:** the C library uses libdeflate, and the module uses `compress/flate`. The compressed bytes are different, but the samples are equal. The other parts of a file have the same bytes. Thus, files with the methods `None`, `RLE`, `PIZ`, `B44` and `B44A` are equal to those of the C library.
- **Cosine transform:** the C library has different functions for each processor, and their results differ in the last bits. The module always gives the result of the function for AVX.
- **Infinity and NaN with `DWAA` and `DWAB`:** the bits of a NaN after the transform depend on the processor.
- **Damaged Huffman codes:** on x86 processors, the C library accepts some damaged chunks and gives incorrect samples. The module reports an error, as the C library does on other processors.
- **Damaged Deflate data:** the package `compress/flate` rejects some unusual codes that libdeflate accepts.
- **Damaged headers:** the C library ignores an attribute with an error and continues with the next one. The module does the same.

`ReadChunk` returns `ErrUnsupported` for deep data and for the methods `HTJ2K256`, `HTJ2K32`, `LJ2K` and `ZSTD`.

## Tests

`make test-reference M=openexr` builds the C library and the program `oracle`, which reads and writes files with it. The tests compare these files:

- Pictures with all methods, with all types of samples, with sampling, with negative positions, and with random bits.
- Tiles, smaller copies, and files with more than one part.
- Files from the module, which the C library reads.
- 4,000 damaged files. Both libraries must accept the same headers and the same chunks. During development, this test used 120,000 files.

On processors other than x86, the tests permit a small difference for `DWAA` and `DWAB`.

`make test` does not need the C library. It compares hashes that come from results that were equal to the C library. `FuzzRead` and `FuzzEncode` make sure that incorrect files and unusual samples do not stop the program.

After a change of a calculation, look for new fused operations in the ARM64 code. An explicit conversion, such as `float32(a*b) + c`, prevents them.

## Speed

Times for a picture of 1024×1024 pixels with four channels of the type `Half`, on an Intel Xeon processor with one thread:

| Method | Read, C | Read, Go | Write, C | Write, Go |
| --- | --- | --- | --- | --- |
| `RLE` | 15 ms | 14 ms | 24 ms | 27 ms |
| `ZIPS` | 22 ms | 50 ms | 63 ms | 90 ms |
| `ZIP` | 20 ms | 20 ms | 72 ms | 37 ms |
| `PIZ` | 23 ms | 42 ms | 49 ms | 59 ms |
| `PXR24` | 16 ms | 38 ms | 58 ms | 64 ms |
| `B44` | 11 ms | 10 ms | 21 ms | 42 ms |
| `DWAA` | 19 ms | 48 ms | 91 ms | 98 ms |
| `DWAB` | 19 ms | 39 ms | 83 ms | 87 ms |

`make bench M=openexr` measures these times. For `PXR24`, `ZIP` and `ZIPS`, most of the time is necessary for Deflate. For `PIZ`, most of the time is necessary for the Huffman codes. With 4 goroutines, the writer needs approximately one third of the time.
