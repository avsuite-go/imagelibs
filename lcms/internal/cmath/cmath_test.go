package cmath

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// special has the values with their own code paths.
var special = []float64{
	0, math.Copysign(0, -1), 1, -1, 2, -2, 0.5, -0.5, 3, -3, 1e-320, -1e-320, 1e308, -1e308, 1e-20, -1e-20,
	709.8, -745.2, -708.5, math.MaxFloat64, math.SmallestNonzeroFloat64, math.Inf(1), math.Inf(-1), math.NaN(),
}

// functions has each function with a source of arguments. The functions with one argument ignore the second one.
var functions = []struct {
	name      string
	call      func(x, y float64) float64
	arguments func(r *rand.Rand) (x, y float64)
}{
	{"pow", Pow, func(r *rand.Rand) (float64, float64) {
		return math.Exp(40 * (r.Float64() - 0.5)), 20 * (r.Float64() - 0.5)
	}},
	{"pow", Pow, func(r *rand.Rand) (float64, float64) { return r.Float64(), 3 * r.Float64() }},
	{"pow", Pow, func(r *rand.Rand) (float64, float64) {
		return special[r.IntN(len(special))], special[r.IntN(len(special))]
	}},
	{"exp", one(Exp), func(r *rand.Rand) (float64, float64) { return 1500 * (r.Float64() - 0.5), 0 }},
	{"exp", one(Exp), func(r *rand.Rand) (float64, float64) { return special[r.IntN(len(special))], 0 }},
	{"log", one(Log), func(r *rand.Rand) (float64, float64) { return math.Float64frombits(r.Uint64() >> 1), 0 }},
	{"log", one(Log), func(r *rand.Rand) (float64, float64) { return 0.9 + 0.2*r.Float64(), 0 }},
	{"log", one(Log), func(r *rand.Rand) (float64, float64) { return special[r.IntN(len(special))], 0 }},
}

// one changes a function with one argument to a function with two arguments.
//
// Parameters:
//   - f: the function.
func one(f func(float64) float64) func(x, y float64) float64 {
	return func(x, _ float64) float64 { return f(x) }
}

// TestAgainstC compares the functions with the C code that they are ported from. The results must be equal.
func TestAgainstC(t *testing.T) {
	oracletest.Skip(t)
	const count = 100_000
	for i, f := range functions {
		r := rand.New(rand.NewPCG(uint64(i), 1))
		var stdin []byte
		arguments := make([][2]float64, count)
		for j := range arguments {
			x, y := f.arguments(r)
			arguments[j] = [2]float64{x, y}
			stdin = binary.NativeEndian.AppendUint64(stdin, math.Float64bits(x))
			if f.name == "pow" {
				stdin = binary.NativeEndian.AppendUint64(stdin, math.Float64bits(y))
			}
		}
		want, err := oracletest.Run("math", []string{f.name}, stdin)
		if err != nil {
			t.Fatal(err)
		}
		if len(want) != 8*count {
			t.Fatalf("%s: got %d bytes from C, want %d", f.name, len(want), 8*count)
		}
		failures := 0
		for j, a := range arguments {
			g, w := f.call(a[0], a[1]), math.Float64frombits(binary.NativeEndian.Uint64(want[8*j:]))
			// The bits of a value that is not a number are different on each processor.
			if math.Float64bits(g) != math.Float64bits(w) && !(math.IsNaN(g) && math.IsNaN(w)) && failures < 5 {
				t.Errorf("%s(%g, %g) = %x, C gives %x", f.name, a[0], a[1], g, w)
				failures++
			}
		}
	}
}

// BenchmarkPow measures Pow, which most tone curves use.
func BenchmarkPow(b *testing.B) {
	for i := range b.N {
		Pow(float64(i&1023)/1024, 2.2)
	}
}
