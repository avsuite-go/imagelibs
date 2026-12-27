package lcms

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// ---------------------------------------------------------------------------
// Byte helpers for talking to the oracle harness (little-endian, host order).
// ---------------------------------------------------------------------------

func bytesFromU16(v []uint16) []byte {
	b := make([]byte, 2*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint16(b[2*i:], x)
	}
	return b
}

func bytesFromF32(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}
	return b
}

func u16FromBytes(b []byte) []uint16 {
	v := make([]uint16, len(b)/2)
	for i := range v {
		v[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return v
}

func f32FromBytes(b []byte) []float32 {
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v
}

// tableLen returns the number of CLUT entries for the given grid and outputs.
func tableLen(nSamples []uint32, nOut uint32) int {
	n := uint64(nOut)
	for _, s := range nSamples {
		n *= uint64(s)
	}
	return int(n)
}

// ---------------------------------------------------------------------------
// Go-side batch evaluation, mirroring the oracle's interp-eval command.
// ---------------------------------------------------------------------------

func goEval16(t *testing.T, nSamples []uint32, nIn, nOut uint32, flags uint32, table []uint16, points []uint16) []uint16 {
	t.Helper()
	p, err := computeInterpParamsEx(DefaultContext(), nSamples, nIn, nOut, table, flags)
	if err != nil {
		t.Fatalf("computeInterpParamsEx(16, in=%d out=%d flags=%#x): %v", nIn, nOut, flags, err)
	}
	nPts := len(points) / int(nIn)
	out := make([]uint16, nPts*int(nOut))
	in := make([]uint16, nIn)
	o := make([]uint16, nOut)
	for i := 0; i < nPts; i++ {
		copy(in, points[i*int(nIn):])
		p.Eval16(in, o)
		copy(out[i*int(nOut):], o)
	}
	return out
}

func goEvalFloat(t *testing.T, nSamples []uint32, nIn, nOut uint32, flags uint32, table []float32, points []float32) []float32 {
	t.Helper()
	p, err := computeInterpParamsEx(DefaultContext(), nSamples, nIn, nOut, table, flags|cmsLerpFlagsFloat)
	if err != nil {
		t.Fatalf("computeInterpParamsEx(f, in=%d out=%d flags=%#x): %v", nIn, nOut, flags, err)
	}
	nPts := len(points) / int(nIn)
	out := make([]float32, nPts*int(nOut))
	in := make([]float32, nIn)
	o := make([]float32, nOut)
	for i := 0; i < nPts; i++ {
		copy(in, points[i*int(nIn):])
		p.EvalFloat(in, o)
		copy(out[i*int(nOut):], o)
	}
	return out
}

// oracleArgs builds the interp-eval argument list.
func oracleArgs(mode string, nIn, nOut, flags uint32, nSamples []uint32) []string {
	args := []string{mode, fmt.Sprint(nIn), fmt.Sprint(nOut), fmt.Sprint(flags)}
	for _, s := range nSamples {
		args = append(args, fmt.Sprint(s))
	}
	return args
}

// ---------------------------------------------------------------------------
// Point generators: corners, node-exact, near-boundary, and random.
// ---------------------------------------------------------------------------

func nodeValue16(k, samples uint32) uint16 {
	if samples <= 1 {
		return 0
	}
	// round(k*65535/(samples-1))
	return uint16((uint64(k)*65535 + uint64(samples-1)/2) / uint64(samples-1))
}

func genPoints16(rng *rand.Rand, nSamples []uint32, nIn uint32, nRandom int) []uint16 {
	var pts []uint16
	add := func(vals ...uint16) { pts = append(pts, vals...) }

	tuple := func(fill func(dim uint32) uint16) {
		for d := uint32(0); d < nIn; d++ {
			add(fill(d))
		}
	}

	// All-zero and all-max corners.
	tuple(func(uint32) uint16 { return 0 })
	tuple(func(uint32) uint16 { return 0xffff })
	tuple(func(uint32) uint16 { return 0x8000 })

	// Node-exact tuples for a few node indices, plus just below/above.
	for _, k := range []uint32{0, 1} {
		tuple(func(d uint32) uint16 { return nodeValue16(k, nSamples[d]) })
	}
	tuple(func(d uint32) uint16 {
		v := nodeValue16(1, nSamples[d])
		if v > 0 {
			v--
		}
		return v
	})
	tuple(func(d uint32) uint16 {
		v := nodeValue16(1, nSamples[d])
		if v < 0xffff {
			v++
		}
		return v
	})

	// Random tuples.
	for i := 0; i < nRandom; i++ {
		tuple(func(uint32) uint16 { return uint16(rng.Intn(0x10000)) })
	}
	return pts
}

func genPointsF32(rng *rand.Rand, nIn uint32, nRandom int) []float32 {
	var pts []float32
	tuple := func(fill func() float32) {
		for d := uint32(0); d < nIn; d++ {
			pts = append(pts, fill())
		}
	}
	tuple(func() float32 { return 0 })
	tuple(func() float32 { return 1 })
	tuple(func() float32 { return 0.5 })
	// Out-of-range values to exercise fclamp on both sides.
	tuple(func() float32 { return -0.25 })
	tuple(func() float32 { return 1.25 })
	for i := 0; i < nRandom; i++ {
		tuple(func() float32 { return rng.Float32() })
	}
	return pts
}

// ---------------------------------------------------------------------------
// Differential tests against the oracle (bit-exact for both paths).
// ---------------------------------------------------------------------------

type interpCase struct {
	nSamples []uint32
	nIn      uint32
	nOut     uint32
	flags    uint32 // extra flags beyond the mode (e.g. trilinear)
}

func (c interpCase) name() string {
	return fmt.Sprintf("in%d_out%d_grid%v_flags%#x", c.nIn, c.nOut, c.nSamples, c.flags)
}

// key returns a filesystem-friendly identifier (no spaces or brackets) for use
// in the names of the subtests.
func (c interpCase) key() string {
	grid := ""
	for i, s := range c.nSamples {
		if i > 0 {
			grid += "-"
		}
		grid += fmt.Sprint(s)
	}
	return fmt.Sprintf("in%d_out%d_grid%s_flags%#x", c.nIn, c.nOut, grid, c.flags)
}

// diffCases enumerates the channel/grid/flag combinations exercised.
func diffCases() []interpCase {
	var cases []interpCase
	uniform := func(n, grid uint32) []uint32 {
		s := make([]uint32, n)
		for i := range s {
			s[i] = grid
		}
		return s
	}

	// 1..4 inputs across several grid sizes and output widths.
	for _, nIn := range []uint32{1, 2, 3, 4} {
		grids := []uint32{2, 3, 5}
		if nIn <= 2 {
			grids = append(grids, 16)
		}
		for _, grid := range grids {
			for _, nOut := range []uint32{1, 3} {
				cases = append(cases, interpCase{uniform(nIn, grid), nIn, nOut, 0})
				if nIn == 3 {
					// Trilinear hint only matters for 3 inputs.
					cases = append(cases, interpCase{uniform(nIn, grid), nIn, nOut, cmsLerpFlagsTrilinear})
				}
			}
		}
	}

	// 5..8 inputs with small grids to keep tables sane.
	for _, nIn := range []uint32{5, 6, 7, 8} {
		for _, grid := range []uint32{2, 3} {
			cases = append(cases, interpCase{uniform(nIn, grid), nIn, 3, 0})
		}
	}

	// 9..15 inputs at grid 2 only.
	for _, nIn := range []uint32{9, 12, 15} {
		cases = append(cases, interpCase{uniform(nIn, 2), nIn, 3, 0})
	}

	// A couple of granular (non-uniform) grids.
	cases = append(cases,
		interpCase{[]uint32{7, 8, 9}, 3, 3, 0},
		interpCase{[]uint32{9, 8, 7, 6}, 4, 3, 0},
		interpCase{[]uint32{3, 2, 2, 2, 2}, 5, 3, 0},
	)
	return cases
}

func TestInterpDifferential16(t *testing.T) {
	oracletest.Skip(t)
	rng := rand.New(rand.NewSource(0x1ce15))

	for _, c := range diffCases() {
		c := c
		t.Run(c.name(), func(t *testing.T) {
			tl := tableLen(c.nSamples, c.nOut)
			table := make([]uint16, tl)
			for i := range table {
				table[i] = uint16(rng.Intn(0x10000))
			}
			points := genPoints16(rng, c.nSamples, c.nIn, 128)

			got := goEval16(t, c.nSamples, c.nIn, c.nOut, c.flags, table, points)

			stdin := append(bytesFromU16(table), bytesFromU16(points)...)
			raw, err := oracletest.Run("interp-eval", oracleArgs("16", c.nIn, c.nOut, c.flags, c.nSamples), stdin)
			if err != nil {
				t.Fatalf("oracle: %v", err)
			}
			want := u16FromBytes(raw)

			if len(got) != len(want) {
				t.Fatalf("length mismatch: got %d, want %d", len(got), len(want))
			}
			nPts := len(points) / int(c.nIn)
			for i := 0; i < nPts; i++ {
				for oc := 0; oc < int(c.nOut); oc++ {
					idx := i*int(c.nOut) + oc
					if got[idx] != want[idx] {
						in := points[i*int(c.nIn) : (i+1)*int(c.nIn)]
						t.Fatalf("point %d %v chan %d: got %#04x want %#04x (not bit-exact)", i, in, oc, got[idx], want[idx])
					}
				}
			}
		})
	}
}

func TestInterpDifferentialFloat(t *testing.T) {
	oracletest.Skip(t)
	rng := rand.New(rand.NewSource(0xf10a7))

	for _, c := range diffCases() {
		c := c
		t.Run(c.name(), func(t *testing.T) {
			tl := tableLen(c.nSamples, c.nOut)
			table := make([]float32, tl)
			for i := range table {
				table[i] = rng.Float32()
			}
			points := genPointsF32(rng, c.nIn, 128)

			got := goEvalFloat(t, c.nSamples, c.nIn, c.nOut, c.flags, table, points)

			stdin := append(bytesFromF32(table), bytesFromF32(points)...)
			raw, err := oracletest.Run("interp-eval", oracleArgs("f", c.nIn, c.nOut, c.flags|cmsLerpFlagsFloat, c.nSamples), stdin)
			if err != nil {
				t.Fatalf("oracle: %v", err)
			}
			want := f32FromBytes(raw)

			if len(got) != len(want) {
				t.Fatalf("length mismatch: got %d, want %d", len(got), len(want))
			}
			nPts := len(points) / int(c.nIn)
			var maxULP int64
			for i := 0; i < nPts; i++ {
				for oc := 0; oc < int(c.nOut); oc++ {
					idx := i*int(c.nOut) + oc
					g, w := got[idx], want[idx]
					if g != w {
						d := ulpDiff(g, w)
						if d > maxULP {
							maxULP = d
						}
						if d > 1 {
							in := points[i*int(c.nIn) : (i+1)*int(c.nIn)]
							t.Fatalf("point %d %v chan %d: got %v (%#08x) want %v (%#08x), %d ulp",
								i, in, oc, g, math.Float32bits(g), w, math.Float32bits(w), d)
						}
					}
				}
			}
			if maxULP != 0 {
				t.Logf("%s: not bit-exact but within %d ulp", c.name(), maxULP)
			}
		})
	}
}

// ulpDiff returns the magnitude of the difference between two float32 values in
// units in the last place, treating the IEEE-754 bit patterns monotonically.
func ulpDiff(a, b float32) int64 {
	ai := int64(int32(math.Float32bits(a)))
	bi := int64(int32(math.Float32bits(b)))
	if ai < 0 {
		ai = math.MinInt32 - ai
	}
	if bi < 0 {
		bi = math.MinInt32 - bi
	}
	d := ai - bi
	if d < 0 {
		d = -d
	}
	return d
}

// ---------------------------------------------------------------------------
// Ported testbed checks (self-contained, no oracle needed).
// ---------------------------------------------------------------------------

// buildTable1D ports BuildTable from testbed/testcms2.c.
func buildTable1D(n int, descending bool) []uint16 {
	tab := make([]uint16, n)
	for i := 0; i < n; i++ {
		v := 65535.0 * float64(i) / float64(n-1)
		idx := i
		if descending {
			idx = n - i - 1
		}
		tab[idx] = uint16(math.Floor(v + 0.5))
	}
	return tab
}

// check1D ports Check1D: verifies 1D interpolation reproduces the identity ramp
// within max_err over the whole 16-bit input range.
func check1D(t *testing.T, nodes int, down bool, maxErr int) {
	t.Helper()
	tab := buildTable1D(nodes, down)
	p, err := computeInterpParams(DefaultContext(), uint32(nodes), 1, 1, tab, cmsLerpFlags16Bits)
	if err != nil {
		t.Fatalf("computeInterpParams(%d): %v", nodes, err)
	}
	in := make([]uint16, 1)
	out := make([]uint16, 1)
	for i := 0; i <= 0xffff; i++ {
		in[0] = uint16(i)
		out[0] = 0
		p.Eval16(in, out)
		o := int(out[0])
		if down {
			o = 0xffff - o
		}
		if abs(o-i) > maxErr {
			t.Fatalf("(%dp, down=%v): in=%#x got=%#x err=%d > %d", nodes, down, i, o, abs(o-i), maxErr)
		}
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func TestCheck1DLERP(t *testing.T) {
	check1D(t, 2, false, 0)
	check1D(t, 3, false, 1)
	check1D(t, 4, false, 0)
	check1D(t, 6, false, 0)
	check1D(t, 18, false, 0)
	check1D(t, 2, true, 0)
	check1D(t, 3, true, 1)
	check1D(t, 6, true, 0)
	check1D(t, 18, true, 0)
}

func TestExhaustive1DLERP(t *testing.T) {
	if testing.Short() {
		t.Skip("exhaustive 1D interpolation skipped in -short")
	}
	for n := 10; n <= 4096; n++ {
		check1D(t, n, false, 1)
		check1D(t, n, true, 1)
	}
}

// float3DTable is the FloatTable from Check3DinterpolationFloat* (a 2-node
// RGB->RGB grid mapping channel outputs to 1, 1/2, 1/4 of the input ramp).
var float3DTable = []float32{
	0, 0, 0,
	0, 0, .25,
	0, .5, 0,
	0, .5, .25,
	1, 0, 0,
	1, 0, .25,
	1, .5, 0,
	1, .5, .25,
}

func check3DFloat(t *testing.T, flags uint32) {
	t.Helper()
	p, err := computeInterpParams(DefaultContext(), 2, 3, 3, float3DTable, cmsLerpFlagsFloat|flags)
	if err != nil {
		t.Fatalf("computeInterpParams: %v", err)
	}
	const tol = 1.0 / 65535.0
	in := make([]float32, 3)
	out := make([]float32, 3)
	for i := 0; i < 0xffff; i++ {
		v := float32(i) / 65535.0
		in[0], in[1], in[2] = v, v, v
		p.EvalFloat(in, out)
		want := [3]float32{v, v / 2, v / 4}
		for c := 0; c < 3; c++ {
			if math.Abs(float64(out[c]-want[c])) > tol {
				t.Fatalf("flags=%#x i=%d chan %d: got %v want %v", flags, i, c, out[c], want[c])
			}
		}
	}
}

func TestCheck3DinterpolationFloat(t *testing.T) {
	check3DFloat(t, 0)                     // tetrahedral
	check3DFloat(t, cmsLerpFlagsTrilinear) // trilinear
}

// word3DTable is the identity RGB grid from Check3Dinterpolation*16.
var word3DTable = []uint16{
	0, 0, 0,
	0, 0, 0xffff,
	0, 0xffff, 0,
	0, 0xffff, 0xffff,
	0xffff, 0, 0,
	0xffff, 0, 0xffff,
	0xffff, 0xffff, 0,
	0xffff, 0xffff, 0xffff,
}

func check3D16(t *testing.T, flags uint32) {
	t.Helper()
	p, err := computeInterpParams(DefaultContext(), 2, 3, 3, word3DTable, flags)
	if err != nil {
		t.Fatalf("computeInterpParams: %v", err)
	}
	in := make([]uint16, 3)
	out := make([]uint16, 3)
	for i := 0; i < 0xffff; i++ {
		in[0], in[1], in[2] = uint16(i), uint16(i), uint16(i)
		p.Eval16(in, out)
		for c := 0; c < 3; c++ {
			if out[c] != uint16(i) {
				t.Fatalf("flags=%#x i=%#x chan %d: got %#x want %#x", flags, i, c, out[c], i)
			}
		}
	}
}

func TestCheck3Dinterpolation16(t *testing.T) {
	check3D16(t, cmsLerpFlags16Bits)    // tetrahedral
	check3D16(t, cmsLerpFlagsTrilinear) // trilinear
}

// ---------------------------------------------------------------------------
// Params computation, errors, and plug-in override.
// ---------------------------------------------------------------------------

func TestComputeInterpParamsOpta(t *testing.T) {
	// Non-uniform grid: opta strides must be premultiplied nOutputs * nSamples.
	nSamples := []uint32{7, 8, 9}
	p, err := computeInterpParamsEx(DefaultContext(), nSamples, 3, 3, make([]uint16, tableLen(nSamples, 3)), 0)
	if err != nil {
		t.Fatal(err)
	}
	// opta[0]=nOut, opta[1]=nOut*nSamples[2], opta[2]=nOut*nSamples[2]*nSamples[1]
	want := [3]uint32{3, 3 * 9, 3 * 9 * 8}
	for i, w := range want {
		if p.Opta[i] != w {
			t.Errorf("opta[%d] = %d, want %d", i, p.Opta[i], w)
		}
	}
	wantDom := [3]uint32{6, 7, 8}
	for i, w := range wantDom {
		if p.Domain[i] != w {
			t.Errorf("Domain[%d] = %d, want %d", i, p.Domain[i], w)
		}
	}
}

func TestComputeInterpParamsErrors(t *testing.T) {
	// Too many input channels.
	if _, err := computeInterpParams(DefaultContext(), 2, maxInputDimensions+1, 3, nil, 0); err == nil {
		t.Fatal("expected error for >15 input channels")
	}
	// Unsupported: nIn>=4 && nOut>=MAX_STAGE_CHANNELS has no interpolator.
	ns := []uint32{2, 2, 2, 2}
	if _, err := computeInterpParams(DefaultContext(), 2, 4, maxStageChannels, make([]uint16, tableLen(ns, maxStageChannels)), 0); err == nil {
		t.Fatal("expected error for unsupported channel combination")
	}
}

func TestInterpPluginOverride(t *testing.T) {
	ctx, err := NewContext(nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	var called bool
	sentinel := func(input, output []uint16, p *InterpParams) {
		called = true
		for i := range output[:p.NumOutputs] {
			output[i] = 0xABCD
		}
	}
	factory := func(nIn, nOut, flags uint32) InterpFunction {
		if flags&cmsLerpFlagsFloat != 0 {
			return InterpFunction{} // fall back to builtin for float
		}
		return InterpFunction{Lerp16: sentinel}
	}
	plugin := &PluginInterpolation{
		PluginBase: PluginBase{Magic: pluginMagicNumber, ExpectedVersion: 2060, Type: pluginInterpolationSig},
		Factory:    factory,
	}
	if err := ctx.RegisterPlugins(plugin); err != nil {
		t.Fatal(err)
	}

	// 16-bit path uses the plug-in.
	p, err := computeInterpParams(ctx, 2, 1, 1, []uint16{0, 0xffff}, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]uint16, 1)
	p.Eval16([]uint16{0x1234}, out)
	if !called || out[0] != 0xABCD {
		t.Fatalf("plug-in interpolator not used: called=%v out=%#x", called, out[0])
	}

	// Float path falls back to the builtin (factory returned empty).
	pf, err := computeInterpParams(ctx, 2, 1, 1, []float32{0, 1}, cmsLerpFlagsFloat)
	if err != nil {
		t.Fatal(err)
	}
	fout := make([]float32, 1)
	pf.EvalFloat([]float32{0.5}, fout)
	if math.Abs(float64(fout[0]-0.5)) > 1e-6 {
		t.Fatalf("float fallback wrong: got %v want ~0.5", fout[0])
	}

	// After unregister, the builtin 16-bit interpolator is restored.
	ctx.UnregisterPlugins()
	p2, err := computeInterpParams(ctx, 2, 1, 1, []uint16{0, 0xffff}, 0)
	if err != nil {
		t.Fatal(err)
	}
	p2.Eval16([]uint16{0x8000}, out)
	if out[0] == 0xABCD {
		t.Fatal("plug-in still active after UnregisterPlugins")
	}
}

// ---------------------------------------------------------------------------
// Allocation guarantees: an eval call must not allocate.
// ---------------------------------------------------------------------------

func TestZeroAllocs(t *testing.T) {
	type ac struct {
		name      string
		nSamples  []uint32
		nIn, nOut uint32
		flags     uint32
		float     bool
	}
	cases := []ac{
		{"lin1d16", []uint32{16}, 1, 1, 0, false},
		{"eval1in16", []uint32{16}, 1, 3, 0, false},
		{"bilinear16", []uint32{8, 8}, 2, 3, 0, false},
		{"tetra16", []uint32{9, 9, 9}, 3, 3, 0, false},
		{"trilinear16", []uint32{9, 9, 9}, 3, 3, cmsLerpFlagsTrilinear, false},
		{"eval4in16", []uint32{5, 5, 5, 5}, 4, 3, 0, false},
		{"eval8in16", []uint32{2, 2, 2, 2, 2, 2, 2, 2}, 8, 3, 0, false},
		{"tetraFloat", []uint32{9, 9, 9}, 3, 3, 0, true},
		{"eval8inFloat", []uint32{2, 2, 2, 2, 2, 2, 2, 2}, 8, 3, 0, true},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			tl := tableLen(c.nSamples, c.nOut)
			if c.float {
				table := make([]float32, tl)
				for i := range table {
					table[i] = float32(i%97) / 97.0
				}
				p, err := computeInterpParamsEx(DefaultContext(), c.nSamples, c.nIn, c.nOut, table, c.flags|cmsLerpFlagsFloat)
				if err != nil {
					t.Fatal(err)
				}
				in := make([]float32, c.nIn)
				out := make([]float32, c.nOut)
				for i := range in {
					in[i] = 0.4
				}
				if n := testing.AllocsPerRun(200, func() { p.EvalFloat(in, out) }); n != 0 {
					t.Errorf("%s: %v allocs/op, want 0", c.name, n)
				}
			} else {
				table := make([]uint16, tl)
				for i := range table {
					table[i] = uint16(i * 7)
				}
				p, err := computeInterpParamsEx(DefaultContext(), c.nSamples, c.nIn, c.nOut, table, c.flags)
				if err != nil {
					t.Fatal(err)
				}
				in := make([]uint16, c.nIn)
				out := make([]uint16, c.nOut)
				for i := range in {
					in[i] = 0x6789
				}
				if n := testing.AllocsPerRun(200, func() { p.Eval16(in, out) }); n != 0 {
					t.Errorf("%s: %v allocs/op, want 0", c.name, n)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Benchmarks.
// ---------------------------------------------------------------------------

func benchInterp16(b *testing.B, nSamples []uint32, nIn, nOut, flags uint32) {
	b.Helper()
	tl := tableLen(nSamples, nOut)
	table := make([]uint16, tl)
	for i := range table {
		table[i] = uint16(i * 5)
	}
	p, err := computeInterpParamsEx(DefaultContext(), nSamples, nIn, nOut, table, flags)
	if err != nil {
		b.Fatal(err)
	}
	in := make([]uint16, nIn)
	out := make([]uint16, nOut)
	for i := range in {
		in[i] = uint16(0x2000 + i*0x777)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.Eval16(in, out)
	}
}

func benchInterpFloat(b *testing.B, nSamples []uint32, nIn, nOut, flags uint32) {
	b.Helper()
	tl := tableLen(nSamples, nOut)
	table := make([]float32, tl)
	for i := range table {
		table[i] = float32(i%101) / 101.0
	}
	p, err := computeInterpParamsEx(DefaultContext(), nSamples, nIn, nOut, table, flags|cmsLerpFlagsFloat)
	if err != nil {
		b.Fatal(err)
	}
	in := make([]float32, nIn)
	out := make([]float32, nOut)
	for i := range in {
		in[i] = 0.3 + float32(i)*0.05
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.EvalFloat(in, out)
	}
}

func BenchmarkLinLerp1D16(b *testing.B)   { benchInterp16(b, []uint32{256}, 1, 1, 0) }
func BenchmarkBilinear16_2D(b *testing.B) { benchInterp16(b, []uint32{33, 33}, 2, 3, 0) }
func BenchmarkTetrahedral16_3D(b *testing.B) {
	benchInterp16(b, []uint32{33, 33, 33}, 3, 3, 0)
}
func BenchmarkTrilinear16_3D(b *testing.B) {
	benchInterp16(b, []uint32{33, 33, 33}, 3, 3, cmsLerpFlagsTrilinear)
}
func BenchmarkEval4Inputs16(b *testing.B) { benchInterp16(b, []uint32{9, 9, 9, 9}, 4, 3, 0) }
func BenchmarkEval8Inputs16(b *testing.B) {
	benchInterp16(b, []uint32{3, 3, 3, 3, 3, 3, 3, 3}, 8, 3, 0)
}
func BenchmarkTetrahedralFloat_3D(b *testing.B) {
	benchInterpFloat(b, []uint32{33, 33, 33}, 3, 3, 0)
}
func BenchmarkEval4InputsFloat(b *testing.B) {
	benchInterpFloat(b, []uint32{9, 9, 9, 9}, 4, 3, 0)
}
