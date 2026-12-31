# Technical details of jxl

## Origin

| Part | Origin |
| --- | --- |
| The directory `internal` | [gojxl](https://github.com/bdrtr/gojxl) v0.2.1, which follows and ports [libjxl](https://github.com/libjxl/libjxl) |
| The dictionary in `internal/brotli` | [Brotli](https://github.com/google/brotli) |
| `internal/jxl/profile.go` | A port of the ICC writer of libjxl 0.13.0 |
| The public functions, `linear.go`, `half.go`, `orient.go` | Written for this module |

The first line of each file from gojxl gives its original path.

### Why gojxl

| | gojxl 0.2.1 | gen2brain/jxl 0.2.3 |
| --- | --- | --- |
| Source | libjxl | jxl-rs |
| Vector code | Go package `simd/archsimd` | Go assembly |
| Restores JPEG files | Yes | No |
| Writes animations | Yes | No |
| Licence | BSD, 3 clauses | BSD, 3 clauses |

The data for gen2brain/jxl is from its documentation. Only gojxl was measured against libjxl.

The file `PATENTS` of libjxl gives patent rights only for libjxl, and not for other programs such as this one.

## Use

Decode the frames of a picture or an animation:

```go
decoder, err := jxl.NewDecoder(data, jxl.DecodeOptions{})
info := decoder.Info()
stride := 4 * info.Width
pixels := make([]byte, stride*info.Height)
for {
	frame, err := decoder.Next()
	if err == io.EOF {
		break
	}
	err = frame.Read(pixels, stride, jxl.PixelFormat{Channels: 4, Type: jxl.Uint8})
	// frame.Duration is the time in ticks of info.Animation.
}
```

Encode one picture. Use `NewEncoder` for an animation:

```go
err := jxl.Encode(w, jxl.Image{Pixels: pixels, Stride: stride}, jxl.EncodeOptions{
	Width: width, Height: height, Format: jxl.PixelFormat{Channels: 4, Type: jxl.Uint8},
	Distance: jxl.DistanceFromQuality(90),
})
```

- The samples are in the color space that `Info.Color` gives. Set `DecodeOptions.SRGB` to get sRGB.
- `Decoder.Encoding` gives the color space in numbers. `Decoder.Profile` gives it as an ICC profile, also for sRGB. If the file contains no profile, the result is identical to that of libjxl.
- The encoder keeps each byte of an ICC profile. If a decoder can make the same profile from the numbers of the color space, the file contains only the numbers.
- Set `ColorSpace.Short` to get the numbers also if they are only almost equal to the profile. libjxl always does this.
- `ColorSpace.Encoding` gives a color space with any primaries and any white point to the encoder.
- `EncodeJPEG` compresses a JPEG file without loss, and `RestoreJPEG` gives the same file back.
- `SetMaxThreads` limits the number of threads.
- An image can have 2^28 pixels. Set `DecodeOptions.MaxPixels` to change the limit for data that you do not trust.

## Limits

- Lossy compression always uses VarDCT. The modular mode is only for lossless files.
- The encoder does not write extra channels other than alpha.
- The decoder converts CMYK images to sRGB. libjxl gives the CMYK samples.
- For images in XYB with an ICC profile, the values are limited to the range of the profile if its curves are tables.
- `EncodeJPEG` returns `ErrUnsupported` for files that JPEG XL cannot store. Examples are files with arithmetic coding, four color channels, or a quantization table that no channel uses.
- `EncodeJPEG` also has a limit of 2^24 blocks of 8x8 samples.
- The encoder changes the scale of the effort of libjxl to that of gojxl. Thus some efforts give the same result.
- 32-bit samples use an effort of 4 or more, and no weighted predictor.
- The vector code needs `GOEXPERIMENT=simd` and a processor with AVX2. All other processors use plain Go code.

## Differences from gojxl

- The blending source of an extra channel depends on the blending mode of that channel. Before, it depended on the mode of the colors, which is not correct.
- Lossless files can have 16-bit and 32-bit floating point samples, also with infinite values and NaN.
- The file always contains the number of bits per sample that the caller gives. Before, the encoder decreased it if the samples permitted that.
- BT.709 and parametric ICC curves continue below 0 and above 1 in the same way as in libjxl.
- Infinite values become white in 8-bit samples on all processors. Before, they became black on ARM64.
- The caller can set the largest number of pixels.
- The environment variables for tests are not available.

## Tests

Use `make test-reference M=jxl` to compare the module with libjxl 0.13.0. `reference.sh` builds libjxl and the program `jxlref`, which decodes and encodes files with it.

- `TestDecodeReference` decodes files that libjxl made with 8 pixel formats and 19 settings.
- `TestEncodeReference` decodes the files of this module with libjxl.
- `TestJPEGReference` exchanges compressed JPEG files with libjxl.
- `TestConformance` decodes the [official test files](https://github.com/libjxl/conformance). It runs only if the variable `JXL_CONFORMANCE` contains their directory `testcases`. Do this after a change of the decoder.

| Comparison | Largest permitted difference |
| --- | --- |
| Lossless files | 1e-7, because the two decoders round a division differently |
| Lossy files | 1e-3 |
| Official test files | 1e-4 (root mean square) |

The test does not compare the official file `cmyk_layers`, because of the different color space.

`FuzzDecode`, `FuzzEncode` and `FuzzJPEG` look for damaged data that causes a panic, and for files with a loss. Add `-fuzzminimizetime 1x`, because Go otherwise uses most of the time to make the inputs shorter.

## Speed and size

These are results for two photos of the official test files, with 4 threads and AVX2. Speeds are in megapixels per second. Each decoder reads the file of its own encoder. The quality is that of SSIMULACRA 2.

The file `cafe`, which has many small details:

| Distance, effort | Size (libjxl) | Quality (libjxl) | Encode (libjxl) | Decode (libjxl) |
| --- | --- | --- | --- | --- |
| 0, 1 | 2385 kB (2585 kB) | Lossless | 17.5 (211) | 21 (148) |
| 0, 3 | 2222 kB (2239 kB) | Lossless | 8.5 (24.8) | 16 (48) |
| 0, 7 | 2065 kB (2158 kB) | Lossless | 3.8 (2.8) | 10 (21) |
| 1, 1 | 430 kB (527 kB) | 87.0 (88.6) | 15.3 (39.2) | 49 (134) |
| 1, 3 | 431 kB (482 kB) | 86.8 (88.6) | 11.1 (40.1) | 55 (114) |
| 1, 7 | 535 kB (453 kB) | 88.5 (86.0) | 7.3 (8.2) | 47 (116) |

The file `progressive`, which has large smooth areas:

| Distance, effort | Size (libjxl) | Quality (libjxl) | Encode (libjxl) | Decode (libjxl) |
| --- | --- | --- | --- | --- |
| 0, 1 | 1712 kB (2059 kB) | Lossless | 23.0 (389) | 35 (152) |
| 0, 3 | 1512 kB (1517 kB) | Lossless | 10.4 (29.7) | 18 (51) |
| 0, 7 | 1249 kB (1272 kB) | Lossless | 4.4 (5.6) | 11 (24) |
| 1, 1 | 174 kB (223 kB) | 87.0 (88.0) | 22.8 (53.5) | 68 (168) |
| 1, 3 | 171 kB (208 kB) | 88.4 (88.0) | 17.8 (50.4) | 64 (150) |
| 1, 7 | 165 kB (208 kB) | 88.8 (89.5) | 10.8 (10.3) | 63 (155) |
| 3, 7 | 86 kB (106 kB) | 77.9 (81.5) | 11.5 (5.9) | 49 (138) |

The decoder of lossless files uses most of its time in `decodeChannel`, and the decoder of lossy files in the filter `epfRow4`. `make bench M=jxl` measures the module with a synthetic picture.
