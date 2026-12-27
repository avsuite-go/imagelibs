# Technical details of lcms

## Origin

| Part | Origin |
| --- | --- |
| The library | [golittlecms](https://github.com/mgilbir/golittlecms), commit `f6af7cfe`, a port of Little CMS 2.19 |
| The changes of version 2.20 | [Little CMS](https://github.com/mm2/Little-CMS), commit `7717fce0` |
| `internal/cmath` | [Arm Optimized Routines](https://github.com/ARM-software/optimized-routines) 24.01 |

Do not use code from the directory `plugins` of Little CMS. It has GPL version 3.

## Differences from golittlecms

- The package name is `lcms`. Before, it was `lcms2`.
- `pow`, `exp` and `log` come from `internal/cmath`. The functions of the Go package `math` round some results differently from C.
- The detection of the black point uses transforms, as in C. Before, it used an approximation.
- Floating point Lab input adds its offset with 32-bit precision, as in C.
- An explicit conversion prevents each fused operation. Thus ARM64 gives the same results as x86-64.
- The tests get the expected results from the C library when they run. There are no recorded results.

## Differences from Little CMS

- The plug-in type for profile headers and the user data of a profile, which are new in version 2.20, are not available.
- `sin`, `cos` and `atan` come from the Go package `math`. The last digits of CIECAM02 values, LCh angles and some color differences can be different from C.

## Use

```go
input, err := lcms.OpenProfileFromMem(iccBytes)
output, err := lcms.Create_sRGBProfile()
transform, err := lcms.CreateTransform(input, lcms.TypeRGB8, output, lcms.TypeRGBA8, lcms.IntentPerceptual, 0)
transform.DoTransform(source, destination, pixelCount)
```

You can use one transform in more than one goroutine at the same time. The function `DoTransformLineStride` uses rows with padding and separate color planes.

## Tests

Use `make test-reference M=lcms` to compare the module with the C library. `reference.sh` builds Little CMS and two programs:

| Program | Function |
| --- | --- |
| `oracle` | Runs single functions of the library |
| `sweep` | Runs a list of color transforms |

`TestSweep` runs 3,025 transforms with 2,000 pixels each. It uses 11 profiles with all pairs of their pixel formats. All bytes must be equal, also for floating point formats.

The C build uses `pow`, `exp` and `log` from Arm Optimized Routines. Without them, the results of the C library depend on the C library of the operating system.

After a change of a calculation, look for new fused operations in the ARM64 code. The tests on ARM64 in CI find those that change a result.
