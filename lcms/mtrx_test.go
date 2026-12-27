package lcms

import (
	"math"
	"testing"
)

func mat3Close(a, b MAT3, tol float64) bool {
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			if math.Abs(a[i][j]-b[i][j]) > tol {
				return false
			}
		}
	}
	return true
}

func TestVEC3Ops(t *testing.T) {
	a := VEC3Init(1, 2, 3)
	b := VEC3Init(4, 5, 6)

	if got := VEC3Minus(a, b); got != (VEC3{-3, -3, -3}) {
		t.Errorf("VEC3Minus = %v, want [-3 -3 -3]", got)
	}
	// cross product of (1,2,3) x (4,5,6) = (-3, 6, -3)
	if got := VEC3Cross(a, b); got != (VEC3{-3, 6, -3}) {
		t.Errorf("VEC3Cross = %v, want [-3 6 -3]", got)
	}
	if got := VEC3Dot(a, b); got != 32 {
		t.Errorf("VEC3Dot = %v, want 32", got)
	}
	if got := VEC3Length(VEC3{3, 4, 0}); got != 5 {
		t.Errorf("VEC3Length = %v, want 5", got)
	}
	if got := VEC3Distance(VEC3{0, 0, 0}, VEC3{3, 4, 0}); got != 5 {
		t.Errorf("VEC3Distance = %v, want 5", got)
	}
}

func TestMAT3Identity(t *testing.T) {
	id := MAT3Identity()
	if !MAT3IsIdentity(id) {
		t.Fatal("MAT3Identity is not recognized as identity")
	}
	// A near-identity within tolerance still counts.
	near := id
	near[0][1] = 1.0 / 200000.0 // < 1/65535
	if !MAT3IsIdentity(near) {
		t.Error("near-identity within tolerance rejected")
	}
	near[0][1] = 1.0 / 100.0
	if MAT3IsIdentity(near) {
		t.Error("clearly non-identity accepted")
	}
}

func TestMAT3PerIdentity(t *testing.T) {
	m := MAT3{
		{1, 2, 3},
		{4, 5, 6},
		{7, 8, 10},
	}
	id := MAT3Identity()
	if got := MAT3Per(m, id); got != m {
		t.Errorf("m*I = %v, want %v", got, m)
	}
	if got := MAT3Per(id, m); got != m {
		t.Errorf("I*m = %v, want %v", got, m)
	}
}

func TestMAT3Inverse(t *testing.T) {
	m := MAT3{
		{1, 2, 3},
		{0, 1, 4},
		{5, 6, 0},
	}
	inv, ok := MAT3Inverse(m)
	if !ok {
		t.Fatal("invertible matrix reported singular")
	}
	// Known inverse of this matrix.
	want := MAT3{
		{-24, 18, 5},
		{20, -15, -4},
		{-5, 4, 1},
	}
	if !mat3Close(inv, want, 1e-9) {
		t.Errorf("inverse = %v, want %v", inv, want)
	}
	// m * m^-1 == I
	prod := MAT3Per(m, inv)
	if !mat3Close(prod, MAT3Identity(), 1e-9) {
		t.Errorf("m*m^-1 = %v, want identity", prod)
	}
}

func TestMAT3InverseSingular(t *testing.T) {
	// Rank-deficient matrix (row 3 = row1 + row2).
	m := MAT3{
		{1, 2, 3},
		{4, 5, 6},
		{5, 7, 9},
	}
	if _, ok := MAT3Inverse(m); ok {
		t.Error("singular matrix reported invertible")
	}
}

func TestMAT3Solve(t *testing.T) {
	m := MAT3{
		{2, 0, 0},
		{0, 3, 0},
		{0, 0, 4},
	}
	b := VEC3{2, 9, 8}
	x, ok := MAT3Solve(m, b)
	if !ok {
		t.Fatal("solve reported singular")
	}
	want := VEC3{1, 3, 2}
	for i := 0; i < 3; i++ {
		if math.Abs(x[i]-want[i]) > 1e-9 {
			t.Fatalf("solve x = %v, want %v", x, want)
		}
	}
	// Verify A*x == b.
	got := MAT3Eval(m, x)
	for i := 0; i < 3; i++ {
		if math.Abs(got[i]-b[i]) > 1e-9 {
			t.Fatalf("A*x = %v, want %v", got, b)
		}
	}

	if _, ok := MAT3Solve(MAT3{}, b); ok {
		t.Error("solve on zero matrix should be singular")
	}
}

func TestMAT3Eval(t *testing.T) {
	m := MAT3{
		{1, 0, 0},
		{0, 2, 0},
		{0, 0, 3},
	}
	if got := MAT3Eval(m, VEC3{5, 6, 7}); got != (VEC3{5, 12, 21}) {
		t.Errorf("MAT3Eval = %v, want [5 12 21]", got)
	}
}
