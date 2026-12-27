//src: jidctint.c jfdctint.c jdcolor.c jccolor.c

//go:build !goexperiment.simd || !(amd64 || arm64)

package jpeg

// withVectorIDCT returns t, because there is no vector code for this processor.
//
// Parameters: t is the transform.
func withVectorIDCT[S sample](t *slowIDCT[S]) inverseDCT[S] { return t }

// withVectorFDCT returns t, because there is no vector code for this processor.
//
// Parameters: t is the transform; the quantization table is not necessary.
func withVectorFDCT[S sample](t *intFDCT[S, int16], _ *QuantTable) forwardDCT[S] { return t }

// yccRowToRGB converts the first pixels of a row from YCbCr to RGB with vector code and returns their number. There is
// no vector code for this processor.
func yccRowToRGB[S sample](_, _, _, _ []S) int { return 0 }

// rgbRowToYCC converts the first pixels of a row from RGB to YCbCr with vector code and returns their number. There is
// no vector code for this processor.
func rgbRowToYCC[S sample](_, _, _, _ []S) int { return 0 }
