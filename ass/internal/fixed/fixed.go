// Ported from libass 0.17.5: ass_utils.h.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>

// Package fixed converts between floating-point numbers and numbers with a fixed
// number of bits after the binary point.
package fixed

import "math"

// Round returns the nearest whole number, and the even one if two are equally
// near. If the result has no int64 value, it is the smallest one, as on an x86
// processor.
func Round(v float64) int64 {
	if v >= -(1<<63) && v < 1<<63 {
		return int64(math.RoundToEven(v))
	}
	return math.MinInt64 // Also if v is not a number.
}

// D6 converts v to a number with 6 bits after the binary point.
func D6(v float64) int32 { return int32(Round(v * (1 << 6))) }

// FromD6 converts a number with 6 bits after the binary point.
func FromD6(v int32) float64 { return float64(float64(v) / (1 << 6)) }
