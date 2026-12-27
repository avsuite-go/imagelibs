// Use of this source code is governed by the BSD license in the LICENSE file.

//go:build !goexperiment.simd

package openjpeg

// The functions in this file replace the ones in vector_simd.go if there are no vector
// instructions. They tell that no element is done.

func subQuarterVector([]int32, []int32, []int32) int                   { return 0 }
func addQuarterVector([]int32, []int32, []int32) int                   { return 0 }
func subHalfVector([]int32, []int32, []int32) int                      { return 0 }
func addHalfVector([]int32, []int32, []int32) int                      { return 0 }
func addScaledVector([]float32, []float32, []float32, float32) int     { return 0 }
func multiplyVector([]float32, float32) int                            { return 0 }
func halveVector([]int32, []int32) int                                 { return 0 }
func dequantizeVector([]float32, []int32, float32) int                 { return 0 }
func toFloatVector([]float32, []int32) int                             { return 0 }
func addClampVector([]int32, []int32, int32, int32, int32) int         { return 0 }
func rctForwardVector([]int32, []int32, []int32) int                   { return 0 }
func rctInverseVector([]int32, []int32, []int32) int                   { return 0 }
func ictForwardVector([]float32, []float32, []float32) int             { return 0 }
func ictInverseVector([]float32, []float32, []float32) int             { return 0 }
func roundClampVector([]int32, []float32, int32, float32, float32) int { return 0 }
