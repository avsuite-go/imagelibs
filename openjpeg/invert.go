// Copyright (c) 2008, Jerome Fimes, Communications & Systemes <jerome.fimes@c-s.fr>
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/invert.c

package openjpeg

import "math"

// invertMatrix calculates the inverse of a square matrix with Gauss-Jordan elimination. The
// result is false if there is no inverse.
//
// Parameters:
//   - m: the matrix, in rows. The function does not change it.
//   - n: number of rows.
func invertMatrix(m []float32, n int) ([]float32, bool) {
	// Each row has the matrix on the left and the identity on the right. The steps that
	// change the left part into the identity change the right part into the inverse.
	rows := make([][]float64, n)
	for i := range rows {
		rows[i] = make([]float64, 2*n)
		for j := range n {
			rows[i][j] = float64(m[i*n+j])
		}
		rows[i][n+i] = 1
	}
	for k := range rows {
		// The largest element of the column gives the smallest rounding errors.
		best := k
		for i := k; i < n; i++ {
			if math.Abs(rows[i][k]) > math.Abs(rows[best][k]) {
				best = i
			}
		}
		rows[k], rows[best] = rows[best], rows[k]
		pivot := rows[k][k]
		if pivot == 0 || math.IsNaN(pivot) || math.IsInf(pivot, 0) {
			return nil, false
		}
		for j := range rows[k] {
			rows[k][j] /= pivot
		}
		for i := range rows {
			if factor := rows[i][k]; i != k && factor != 0 {
				for j := range rows[i] {
					rows[i][j] -= float64(factor * rows[k][j])
				}
			}
		}
	}
	inverse := make([]float32, 0, n*n)
	for _, row := range rows {
		for _, v := range row[n:] {
			inverse = append(inverse, float32(v))
		}
	}
	return inverse, true
}
