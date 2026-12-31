# Technical details of webp

## Origin

| Part | Origin |
| --- | --- |
| Headers, `Demuxer`, `Mux` and `AnimationDecoder` | [libwebp](https://github.com/webmproject/libwebp) 1.6.0, commit `4fa21912`, directories `src/dec`, `src/demux` and `src/mux` |
| `AnimationEncoder` | libwebp 1.6.0, `src/mux/anim_encode.c` |
| `internal/lossless`, the encoder for lossless pictures | libwebp 1.6.0, directories `src/enc`, `src/dsp` and `src/utils` |
| `internal/lossy`, the encoder for lossy pictures | libwebp 1.6.0, directories `src/enc` and `src/dsp` |
| `internal/alpha`, the encoder for transparency | libwebp 1.6.0, `src/enc/alpha_enc.c`, `src/dsp/filters.c` and `src/utils` |
| `internal/yuv`, the conversion between RGB and YUV | libwebp 1.6.0, `src/enc/picture_{csp,tools}_enc.c` and the directory `sharpyuv` |
| `internal/cmath`, the functions `log`, `exp` and `pow` | [Arm Optimized Routines](https://github.com/ARM-software/optimized-routines) 24.01 |
| Pixels | The dependency [go-webp](https://github.com/kolesa-team/go-webp) 2.1.0 |

go-webp gives the same pixels as libwebp and has vector code for x86-64 and ARM64. For that reason, this module does not contain a second decoder. Its encoder makes files that are different from the files of libwebp, thus this module has its own encoder.

## Use

```go
// Decode a picture. A row can have space at its end.
width, height, err := webp.DecodedSize(file, nil)
pixels := make([]byte, 4*width*height)
err = webp.DecodeRGBA(file, pixels, 4*width, nil)

// Compress a picture. The usual quality is 75.
options := webp.NewEncodeOptions()
options.Quality = 80
file, err = webp.EncodeRGBA(pixels, width, height, 4*width, options)

// Compress a picture without loss.
options = webp.NewEncodeOptions()
err = options.SetLosslessLevel(6) // From 0, the fastest, to 9, the smallest file.
file, err = webp.EncodeRGBA(pixels, width, height, 4*width, options)

// Decode an animation.
animation, err := webp.NewAnimationDecoder(file, false)
for {
	canvas, timestamp, err := animation.Next()
	if err == io.EOF {
		break
	}
}

// Make an animation from complete pictures.
encoder, err := webp.NewAnimationEncoder(width, height, nil)
for i, picture := range pictures {
	err = encoder.Add(picture, 4*width, 100*i, options) // Each picture stays for 100 ms.
}
err = encoder.SetEnd(100 * len(pictures))
file, err = encoder.Assemble()

// Change the metadata.
mux, err := webp.ReadMux(file)
err = mux.SetChunk("ICCP", profile)
file, err = mux.Assemble()
```

`DecodeYUV` gives the planes of a lossy picture without a conversion. `EncodeYUV` compresses such planes. `Planes.Simplify` gives one color to each transparent area.

`SetPreset` selects good options for a photo, a drawing, an icon or a text. Set `TargetSize` and `Passes` to get a file with a given size.

## The lossy encoder

`EncodeRGBA` and `EncodeYUV` make the same file as libwebp, byte for byte. These are the steps:

1. `yuv.FromRGBA` converts the pixels. It calculates the average of the colors of 2x2 pixels with linear values. `convertSharp` is the slow method, which corrects the planes until the decoder gives almost the same picture.
2. `encoder.analyze` divides the macroblocks into 4 segments. Each segment has its own quantizers. With `Threads`, goroutines examine different rows. The result does not change.
3. `cursor.compress` finds the modes and the coefficients of each macroblock:
   - The methods 0 to 2 look only at the error of the prediction (`refine`).
   - The methods from 3 compress the block with each mode and calculate its cost (`pick16`, `pick4` and `pickColor`).
   - The methods 5 and 6 also select smaller coefficients that make the file smaller (`quantizeTrellis`).
4. `encodeTokens` keeps all decisions in memory and calculates the best probabilities before it writes them. `encodeDirect` needs less memory. It uses a separate pass for the probabilities.
5. `alpha.Encode` compresses the transparency with the lossless encoder. With `Threads`, this occurs in a separate goroutine.

Some parts copy errors in libwebp, because the files must be equal. Comments in `cost.go` and `tokens.go` identify them.

These are the results of `BenchmarkEncodeLossy` with one thread, for the same picture and processor as in the table for lossless pictures.

| Method | This module | libwebp with SSE4.1 |
| --- | --- | --- |
| 0 | 44 MB/s | 125 MB/s |
| 2 | 25 MB/s | 79 MB/s |
| 4 | 9.8 MB/s | 34 MB/s |
| 6 | 7.5 MB/s | 15 MB/s |

The time is in many small functions, such as `forwardTransform`, `inverseTransform` and `matrix.quantize`. Vector code would make them faster.

## The lossless encoder

`EncodeRGBA` makes the same file as libwebp, byte for byte. These are the steps:

1. `analyze` estimates the size for each combination of transforms, and selects one or more to try. With `Threads`, each attempt runs in its own goroutine. The result does not change.
2. The transforms make the values of the pixels small: a palette, a subtraction of green, 14 predictors and the subtraction of a part of a channel.
3. `tokenizer` finds copies of earlier pixels. `optimizeTokens` then calculates the cheapest combination of copies and single pixels.
4. `selectHistograms` divides the picture into groups of tiles. Each group has its own Huffman codes.

Costs are integers with 23 binary digits after the point. `cmath.Log` calculates the logarithm of large numbers, because `math.Log` rounds some results differently from C.

These are the results of `BenchmarkEncodeLossless` with one thread, for a picture with 420x330 pixels on an Intel Xeon with 2.1 GHz. The version of libwebp uses SSE4.1.

| Level | This module | libwebp |
| --- | --- | --- |
| 0 | 31 MB/s | 68 MB/s |
| 2 | 6.2 MB/s | 10.4 MB/s |
| 6 | 1.9 MB/s | 2.8 MB/s |
| 8 | 1.0 MB/s | 1.3 MB/s |

Most of the time is in the calculation of entropy, in `statsOfSum` and `combinedShannonEntropy`.

## The animation encoder

`AnimationEncoder` makes the same file as libwebp, byte for byte. These are the steps for each picture:

1. `canvas.shrink` finds the area that is different from the previous picture. If there is none, only the duration of the last frame increases.
2. The encoder compares two disposals of the previous frame: keep its pixels, or remove them. `MinimizeSize` tries both. If not, the smaller area wins.
3. Pixels that did not change become transparent, if the frame can be mixed with the pixels below it (`canBlend`). Such a frame needs less space.
4. With `AllowMixed`, the number of colors selects lossless or lossy compression, or both.
5. With `MaxKeyDistance`, the encoder also makes a key frame, and selects the best position for it later. For this reason, some frames wait in memory.

`BenchmarkCompose` measures the speed. An animation with 10 pictures of 320x240 pixels needs approximately 0.1 seconds.

## Differences from libwebp

- The order of the bytes in a pixel is always R, G, B, A. The color values are not multiplied with the alpha value.
- `DecodeYUV` does not accept a lossless picture, because it has no such planes.
- `Demuxer` and `Mux` keep parts of the input and do not copy it. Do not change the input while you use them.
- `Mux` accepts more than one chunk with a name that the format does not define. libwebp accepts only one.
- `EncodeOptions` has no fields for statistics, for a progress function, or for the compressed picture. `SmoothSegments`, `Dithering` and `SharpYUV` replace the bits of `preprocessing`.
- A target size or a target signal-to-noise ratio needs a value of more than 1 for `Passes`, as in libwebp.
- `AnimationEncoder.SetEnd` sets the end of the last picture. In libwebp, this is a call with the picture `NULL`. A nil value for `AnimationOptions` gives a transparent background color, and libwebp uses white. Most players ignore this color.
- The function `WebPAnimEncoderRefineRect` is not available.
- `Frame` numbers start with 0. In libwebp they start with 1.

## Tests

Use `make test-reference M=webp` to compare the module with the C library. `reference.sh` builds libwebp without vector code, and the program `oracle`, which runs the functions of the library.

- `TestAgainstC` reads 40,000 damaged files and 24 correct files. The structure, the errors and the files that `Mux` writes must be equal.
- `TestDecodeAgainstC` decodes pictures with 11 sets of options. All pixels and planes must be equal.
- `TestLosslessAgainstC` compresses synthetic pictures with all methods and different options. All files must be equal.
- `TestLossyAgainstC` compresses synthetic pictures, as pixels and as planes, with all methods, all presets and random options. All files must be equal.
- `TestLossyRoundTrip` and `TestTargetSize` examine the quality and the size of lossy files.
- `TestComposeAgainstC` makes 192 random animations with different options. All files must be equal.
- `TestComposeRoundTrip` decodes animations again. Each picture must appear at the correct time.
- `TestLosslessRoundTrip` compresses pictures with the levels from 0 to 9 and decodes them again. All pixels must be equal.
