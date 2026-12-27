# Technical details of webp

## Origin

| Part | Origin |
| --- | --- |
| Headers, `Demuxer`, `Mux` and `AnimationDecoder` | [libwebp](https://github.com/webmproject/libwebp) 1.6.0, commit `4fa21912`, directories `src/dec`, `src/demux` and `src/mux` |
| Pixels | The dependency [go-webp](https://github.com/kolesa-team/go-webp) 2.1.0 |

go-webp gives the same pixels as libwebp and has vector code for x86-64 and ARM64. For that reason, this module does not contain a second decoder.

## Use

```go
// Decode a picture. A row can have space at its end.
width, height, err := webp.DecodedSize(file, nil)
pixels := make([]byte, 4*width*height)
err = webp.DecodeRGBA(file, pixels, 4*width, nil)

// Decode an animation.
animation, err := webp.NewAnimationDecoder(file, false)
for {
	canvas, timestamp, err := animation.Next()
	if err == io.EOF {
		break
	}
}

// Change the metadata.
mux, err := webp.ReadMux(file)
err = mux.SetChunk("ICCP", profile)
file, err = mux.Assemble()
```

`DecodeYUV` gives the planes of a lossy picture without a conversion.

## Differences from libwebp

- The order of the bytes in a pixel is always R, G, B, A. The color values are not multiplied with the alpha value.
- `DecodeYUV` does not accept a lossless picture, because it has no such planes.
- `Demuxer` and `Mux` keep parts of the input and do not copy it. Do not change the input while you use them.
- `Mux` accepts more than one chunk with a name that the format does not define. libwebp accepts only one.
- `Frame` numbers start with 0. In libwebp they start with 1.

## Tests

Use `make test-reference M=webp` to compare the module with the C library. `reference.sh` builds libwebp without vector code, and the program `oracle`, which runs the functions of the library.

- `TestAgainstC` reads 40,000 damaged files and 24 correct files. The structure, the errors and the files that `Mux` writes must be equal.
- `TestDecodeAgainstC` decodes pictures with 11 sets of options. All pixels and planes must be equal.
