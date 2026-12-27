// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2008, 2011-2012, Centre National d'Etudes Spatiales (CNES), FR
// Copyright (c) 2012, CS Systemes d'Information, France
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/mct.c

package openjpeg

import (
	"iter"
	"math"
)

// customTransform is a component transform with a matrix of the user.
type customTransform struct {
	matrix []float32 // Rows of the matrix, one for each output component.
	norms  []float64 // Norms of the columns of the decoder matrix, for the encoder.
}

// Norms of the components for the standard transforms.
var (
	rctNorms = []float64{1.732, .8292, .8292}
	ictNorms = []float64{1.732, 1.805, 1.573}
)

// transformRows calls a function for each row of the first 3 planes.
//
// Parameters:
//   - workers: largest number of goroutines.
//   - p: the planes. They have the same size.
//   - f: the function.
func transformRows[T sample](workers int, p []plane[T], f func(c0, c1, c2 []T)) {
	parallel(workers, p[0].height(), 32, func(rows iter.Seq[int]) {
		for y := range rows {
			f(p[0].row(y), p[1].row(y), p[2].row(y))
		}
	})
}

// decode multiplies the samples of all the components with the matrix.
//
// Parameters:
//   - workers: largest number of goroutines.
//   - p: the planes. They have the same size.
func (t *customTransform) decode(workers int, p []plane[float32]) {
	parallel(workers, p[0].height(), 8, func(rows iter.Seq[int]) {
		in := make([]float32, len(p))
		for y := range rows {
			for x := range p[0].width() {
				for i := range p {
					in[i] = p[i].row(y)[x]
				}
				for i := range p {
					var sum float32
					for j, v := range t.matrix[i*len(p):][:len(p)] {
						sum += float32(v * in[j])
					}
					if sum != sum {
						sum = -math.MaxFloat32 // NaN. The result is then the smallest sample.
					}
					p[i].row(y)[x] = sum
				}
			}
		}
	})
}

// encode multiplies the samples of all the components with the matrix, in fixed-point
// arithmetic with 13 fractional bits.
//
// Parameters:
//   - workers: largest number of goroutines.
//   - p: the planes. They have the same size.
func (t *customTransform) encode(workers int, p []plane[int32]) {
	matrix := make([]int32, len(t.matrix))
	for i, v := range t.matrix {
		matrix[i] = int32(v * (1 << 13))
	}
	parallel(workers, p[0].height(), 8, func(rows iter.Seq[int]) {
		in := make([]int64, len(p))
		for y := range rows {
			for x := range p[0].width() {
				for i := range p {
					in[i] = int64(p[i].row(y)[x])
				}
				for i := range p {
					var sum int32
					for j, v := range matrix[i*len(p):][:len(p)] {
						sum += int32((int64(v)*in[j] + 1<<12) >> 13)
					}
					p[i].row(y)[x] = sum
				}
			}
		}
	})
}

// columnNorms calculates the norms of the columns of a square matrix.
//
// Parameters:
//   - m: the matrix.
//   - n: number of rows.
func columnNorms(m []float32, n int) []float64 {
	norms := make([]float64, n)
	for i := range norms {
		for j := range n {
			v := float64(m[j*n+i])
			norms[i] += float64(v * v)
		}
		norms[i] = math.Sqrt(norms[i])
	}
	return norms
}
