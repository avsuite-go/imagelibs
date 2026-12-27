package lcms

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

const oracleMaxChannels = 16

// formatterExists reports whether a stock formatter matches typ/dir/flags.
func formatterExists(typ uint32, dir FormatterDirection, flags uint32) bool {
	f := GetFormatter(typ, dir, flags)
	return f.Fmt16 != nil || f.FmtFloat != nil
}

// ---------------------------------------------------------------------------
// Go-side drivers mirroring the harness unpack/pack loops.
// ---------------------------------------------------------------------------

// goUnpack16 runs the 16-bit input formatter for typ over in, one call per
// pixel, and returns nPixels*16 uint16 working values (little-endian bytes).
func goUnpack16(typ uint32, nPixels, stride int, in []byte) []byte {
	info := &FormatterInfo{InputFormat: typ, OutputFormat: typ}
	f := GetFormatter(typ, FormatterInput, PackFlags16Bits)
	if f.Fmt16 == nil {
		return nil
	}
	out := make([]byte, 0, nPixels*oracleMaxChannels*2)
	pos := 0
	for p := 0; p < nPixels; p++ {
		vals := make([]uint16, oracleMaxChannels)
		var sub []byte
		if pos <= len(in) {
			sub = in[pos:]
		}
		pos += f.Fmt16(info, vals, sub, stride)
		var tmp [oracleMaxChannels * 2]byte
		for i, v := range vals {
			binary.LittleEndian.PutUint16(tmp[i*2:], v)
		}
		out = append(out, tmp[:]...)
	}
	return out
}

func goUnpackFloat(typ uint32, nPixels, stride int, in []byte) []byte {
	info := &FormatterInfo{InputFormat: typ, OutputFormat: typ}
	f := GetFormatter(typ, FormatterInput, PackFlagsFloat)
	if f.FmtFloat == nil {
		return nil
	}
	out := make([]byte, 0, nPixels*oracleMaxChannels*4)
	pos := 0
	for p := 0; p < nPixels; p++ {
		vals := make([]float32, oracleMaxChannels)
		var sub []byte
		if pos <= len(in) {
			sub = in[pos:]
		}
		pos += f.FmtFloat(info, vals, sub, stride)
		var tmp [oracleMaxChannels * 4]byte
		for i, v := range vals {
			binary.LittleEndian.PutUint32(tmp[i*4:], math.Float32bits(v))
		}
		out = append(out, tmp[:]...)
	}
	return out
}

// goPack16 runs the 16-bit output formatter for typ over the working arrays in
// (nPixels*16 uint16), returning an outLen-byte output buffer.
func goPack16(typ uint32, nPixels, stride, outLen int, in []byte) []byte {
	info := &FormatterInfo{InputFormat: typ, OutputFormat: typ}
	f := GetFormatter(typ, FormatterOutput, PackFlags16Bits)
	if f.Fmt16 == nil {
		return nil
	}
	out := make([]byte, outLen)
	pos := 0
	for p := 0; p < nPixels; p++ {
		vals := make([]uint16, oracleMaxChannels)
		for i := range vals {
			vals[i] = binary.LittleEndian.Uint16(in[(p*oracleMaxChannels+i)*2:])
		}
		var sub []byte
		if pos <= len(out) {
			sub = out[pos:]
		}
		pos += f.Fmt16(info, vals, sub, stride)
	}
	return out
}

func goPackFloat(typ uint32, nPixels, stride, outLen int, in []byte) []byte {
	info := &FormatterInfo{InputFormat: typ, OutputFormat: typ}
	f := GetFormatter(typ, FormatterOutput, PackFlagsFloat)
	if f.FmtFloat == nil {
		return nil
	}
	out := make([]byte, outLen)
	pos := 0
	for p := 0; p < nPixels; p++ {
		vals := make([]float32, oracleMaxChannels)
		for i := range vals {
			vals[i] = math.Float32frombits(binary.LittleEndian.Uint32(in[(p*oracleMaxChannels+i)*4:]))
		}
		var sub []byte
		if pos <= len(out) {
			sub = out[pos:]
		}
		pos += f.FmtFloat(info, vals, sub, stride)
	}
	return out
}

// ---------------------------------------------------------------------------
// Test-case description.
// ---------------------------------------------------------------------------

type packCase struct {
	name   string
	typ    uint32
	float  bool // float engine (CMS_PACK_FLAGS_FLOAT)
	planar bool
	// layout for buffer sizing:
	nChan  int
	extra  int
	comp   int // component bytes: 1,2,4,8
	pixels int
}

// pixelBytes is the chunky per-pixel byte count.
func (c packCase) pixelBytes() int { return (c.nChan + c.extra) * c.comp }

// stride returns the byte plane-stride for planar cases (0 for chunky).
func (c packCase) stride() int {
	if c.planar {
		return c.pixels * c.comp
	}
	return 0
}

// bufLen is the input (unpack) / output (pack) buffer size in bytes.
func (c packCase) bufLen() int {
	if c.planar {
		return (c.nChan + c.extra) * c.stride()
	}
	return c.pixels * c.pixelBytes()
}

func packCases() []packCase {
	const N = 7
	cs := []packCase{
		// 8-bit integer, chunky.
		{"GRAY_8", colorspaceSH(PTGray) | channelsSH(1) | bytesSH(1), false, false, 1, 0, 1, N},
		{"GRAY_8_REV", colorspaceSH(PTGray) | channelsSH(1) | bytesSH(1) | flavorSH(1), false, false, 1, 0, 1, N},
		{"GRAYA_8", colorspaceSH(PTGray) | extraSH(1) | channelsSH(1) | bytesSH(1), false, false, 1, 1, 1, N},
		{"RGB_8", colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(1), false, false, 3, 0, 1, N},
		{"BGR_8", colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(1) | doswapSH(1), false, false, 3, 0, 1, N},
		{"RGBA_8", colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(1), false, false, 3, 1, 1, N},
		{"ARGB_8", colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(1) | swapfirstSH(1), false, false, 3, 1, 1, N},
		{"ABGR_8", colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(1) | doswapSH(1), false, false, 3, 1, 1, N},
		{"BGRA_8", colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(1) | doswapSH(1) | swapfirstSH(1), false, false, 3, 1, 1, N},
		{"RGBA_8_PREMUL", colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(1) | premulSH(1), false, false, 3, 1, 1, N},
		{"CMYK_8", colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(1), false, false, 4, 0, 1, N},
		{"CMYK_8_REV", colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(1) | flavorSH(1), false, false, 4, 0, 1, N},
		{"KYMC_8", colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(1) | doswapSH(1), false, false, 4, 0, 1, N},
		{"KCMY_8", colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(1) | swapfirstSH(1), false, false, 4, 0, 1, N},
		{"CMYK5_8", colorspaceSH(PTMCH5) | channelsSH(5) | bytesSH(1), false, false, 5, 0, 1, N},
		{"CMYK6_8", colorspaceSH(PTMCH6) | channelsSH(6) | bytesSH(1), false, false, 6, 0, 1, N},
		{"CMYK7_8", colorspaceSH(PTMCH7) | channelsSH(7) | bytesSH(1), false, false, 7, 0, 1, N},

		// 16-bit integer, chunky.
		{"GRAY_16", colorspaceSH(PTGray) | channelsSH(1) | bytesSH(2), false, false, 1, 0, 2, N},
		{"GRAY_16_SE", colorspaceSH(PTGray) | channelsSH(1) | bytesSH(2) | endian16SH(1), false, false, 1, 0, 2, N},
		{"RGB_16", colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(2), false, false, 3, 0, 2, N},
		{"RGB_16_SE", colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(2) | endian16SH(1), false, false, 3, 0, 2, N},
		{"BGR_16", colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(2) | doswapSH(1), false, false, 3, 0, 2, N},
		{"RGBA_16", colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(2), false, false, 3, 1, 2, N},
		{"ABGR_16", colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(2) | doswapSH(1), false, false, 3, 1, 2, N},
		{"RGBA_16_PREMUL", colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(2) | premulSH(1), false, false, 3, 1, 2, N},
		{"CMYK_16", colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(2), false, false, 4, 0, 2, N},
		{"CMYK_16_SE", colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(2) | endian16SH(1), false, false, 4, 0, 2, N},
		{"KYMC_16", colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(2) | doswapSH(1), false, false, 4, 0, 2, N},
		{"CMYK6_16", colorspaceSH(PTMCH6) | channelsSH(6) | bytesSH(2), false, false, 6, 0, 2, N},

		// Lab/XYZ special encodings (16-bit engine).
		{"LabV2_8", typeLabV2_8, false, false, 3, 0, 1, N},
		{"ALabV2_8", typeALabV2_8, false, false, 3, 1, 1, N},
		{"LabV2_16", typeLabV2_16, false, false, 3, 0, 2, N},
		{"Lab_DBL", typeLabDBL, false, false, 3, 0, 8, N},
		{"XYZ_DBL", typeXYZDBL, false, false, 3, 0, 8, N},
		{"Lab_FLT", typeLabFLT, false, false, 3, 0, 4, N},
		{"XYZ_FLT", typeXYZFLT, false, false, 3, 0, 4, N},
		{"GRAY_DBL", typeGrayDBL, false, false, 1, 0, 8, N},
		{"RGB_DBL", floatSH(1) | colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(0), false, false, 3, 0, 8, N},
		{"CMYK_DBL", floatSH(1) | colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(0), false, false, 4, 0, 8, N},
		{"RGB_FLT_to16", floatSH(1) | colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(4), false, false, 3, 0, 4, N},

		// half-float (16-bit engine).
		{"RGB_HALF_to16", floatSH(1) | colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(2), false, false, 3, 0, 2, N},

		// Planar (16-bit engine).
		{"RGB_8_PLANAR", colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(1) | planarSH(1), false, true, 3, 0, 1, N},
		{"RGBA_8_PLANAR", colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(1) | planarSH(1), false, true, 3, 1, 1, N},
		{"RGB_16_PLANAR", colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(2) | planarSH(1), false, true, 3, 0, 2, N},
		{"CMYK_16_PLANAR", colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(2) | planarSH(1), false, true, 4, 0, 2, N},

		// float engine.
		{"RGB_FLT", floatSH(1) | colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(4), true, false, 3, 0, 4, N},
		{"RGBA_FLT", floatSH(1) | colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(4), true, false, 3, 1, 4, N},
		{"RGBA_FLT_PREMUL", floatSH(1) | colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(4) | premulSH(1), true, false, 3, 1, 4, N},
		{"BGR_FLT", floatSH(1) | colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(4) | doswapSH(1), true, false, 3, 0, 4, N},
		{"CMYK_FLT", floatSH(1) | colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(4), true, false, 4, 0, 4, N},
		{"GRAY_FLT", floatSH(1) | colorspaceSH(PTGray) | channelsSH(1) | bytesSH(4), true, false, 1, 0, 4, N},
		{"RGB_8_toFloat", colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(1), true, false, 3, 0, 1, N},
		{"RGBA_8_toFloat", colorspaceSH(PTRGB) | extraSH(1) | channelsSH(3) | bytesSH(1), true, false, 3, 1, 1, N},
		{"RGB_16_toFloat", colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(2), true, false, 3, 0, 2, N},
		{"RGB_DBL_toFloat", floatSH(1) | colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(0), true, false, 3, 0, 8, N},
		{"Lab_FLT_toFloat", typeLabFLT, true, false, 3, 0, 4, N},
		{"XYZ_FLT_toFloat", typeXYZFLT, true, false, 3, 0, 4, N},
		{"Lab_DBL_toFloat", typeLabDBL, true, false, 3, 0, 8, N},
		{"XYZ_DBL_toFloat", typeXYZDBL, true, false, 3, 0, 8, N},
		{"LabV2_8_toFloat", typeLabV2_8, true, false, 3, 0, 1, N},
		{"RGB_HALF_toFloat", floatSH(1) | colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(2), true, false, 3, 0, 2, N},
		{"CMYK_HALF_toFloat", floatSH(1) | colorspaceSH(PTCMYK) | channelsSH(4) | bytesSH(2), true, false, 4, 0, 2, N},
	}
	return cs
}

// ---------------------------------------------------------------------------
// Input generation (format-aware to avoid NaN/Inf in float formats).
// ---------------------------------------------------------------------------

// genUnpackInput builds a deterministic input buffer for the unpack side.
func genUnpackInput(c packCase, rng *rand.Rand) []byte {
	n := c.bufLen()
	buf := make([]byte, n)
	comp := c.comp
	isFloatBytes := tFloat(c.typ) != 0
	switch {
	case isFloatBytes && comp == 8: // double
		for i := 0; i+8 <= n; i += 8 {
			binary.LittleEndian.PutUint64(buf[i:], math.Float64bits(rng.Float64()*1.3-0.1))
		}
	case isFloatBytes && comp == 4: // float32
		for i := 0; i+4 <= n; i += 4 {
			binary.LittleEndian.PutUint32(buf[i:], math.Float32bits(float32(rng.Float64()*1.3-0.1)))
		}
	case isFloatBytes && comp == 2: // half
		for i := 0; i+2 <= n; i += 2 {
			binary.LittleEndian.PutUint16(buf[i:], float2Half(float32(rng.Float64()*1.3-0.1)))
		}
	default: // integer bytes
		for i := range buf {
			buf[i] = byte(rng.Intn(256))
		}
	}
	return buf
}

// genPackWorking builds the working-array bytes fed to the pack side.
func genPackWorking(c packCase, rng *rand.Rand) []byte {
	if c.float {
		buf := make([]byte, c.pixels*oracleMaxChannels*4)
		for i := 0; i+4 <= len(buf); i += 4 {
			binary.LittleEndian.PutUint32(buf[i:], math.Float32bits(float32(rng.Float64())))
		}
		return buf
	}
	buf := make([]byte, c.pixels*oracleMaxChannels*2)
	for i := 0; i+2 <= len(buf); i += 2 {
		binary.LittleEndian.PutUint16(buf[i:], uint16(rng.Intn(0x10000)))
	}
	return buf
}

// ---------------------------------------------------------------------------
// Float-aware comparison.
// ---------------------------------------------------------------------------

func floatsClose32(a, b float32) bool {
	if a == b {
		return true
	}
	if math.IsNaN(float64(a)) && math.IsNaN(float64(b)) {
		return true
	}
	d := math.Abs(float64(a) - float64(b))
	return d <= 1e-5*(1+math.Abs(float64(a)))
}

func floatsClose64(a, b float64) bool {
	if a == b {
		return true
	}
	if math.IsNaN(a) && math.IsNaN(b) {
		return true
	}
	d := math.Abs(a - b)
	return d <= 1e-9*(1+math.Abs(a))
}

// compareResult compares Go and oracle output for a case. mode controls how the
// bytes are interpreted: for float working arrays / float output buffers a ulp
// tolerance is allowed, otherwise bytes must be exactly equal.
func compareResult(t *testing.T, label string, got, want []byte, asFloat32, asFloat64 bool) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: length mismatch got %d want %d", label, len(got), len(want))
	}
	switch {
	case asFloat64:
		for i := 0; i+8 <= len(got); i += 8 {
			g := math.Float64frombits(binary.LittleEndian.Uint64(got[i:]))
			w := math.Float64frombits(binary.LittleEndian.Uint64(want[i:]))
			if !floatsClose64(g, w) {
				t.Fatalf("%s: f64 at %d: got %v want %v", label, i, g, w)
			}
		}
	case asFloat32:
		for i := 0; i+4 <= len(got); i += 4 {
			g := math.Float32frombits(binary.LittleEndian.Uint32(got[i:]))
			w := math.Float32frombits(binary.LittleEndian.Uint32(want[i:]))
			if !floatsClose32(g, w) {
				t.Fatalf("%s: f32 at %d: got %v want %v", label, i, g, w)
			}
		}
	default:
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: byte mismatch\n got=%x\nwant=%x", label, got, want)
		}
	}
}

// isFloatOutputBytes reports whether the packed output bytes are floats and, if
// so, the component width.
func packOutputFloatKind(c packCase) (f32, f64 bool) {
	if tFloat(c.typ) == 0 {
		return false, false
	}
	switch c.comp {
	case 8:
		return false, true
	case 4:
		return true, false
	}
	return false, false // half is compared as exact bytes
}

// unpackFloatKind: the working array for float unpack is compared as float32.
func unpackFloatCompare(c packCase) (f32, f64 bool) {
	if c.float {
		return true, false
	}
	return false, false
}

// ---------------------------------------------------------------------------
// Differential test against the oracle.
// ---------------------------------------------------------------------------

func TestFormattersDifferential(t *testing.T) {
	oracletest.Skip(t)

	for _, c := range packCases() {
		c := c
		t.Run(c.name, func(t *testing.T) {
			rng := rand.New(rand.NewSource(int64(c.typ) ^ 0x9e3779b9))
			mode := "16"
			if c.float {
				mode = "f"
			}
			stride := c.stride()

			flag := PackFlags16Bits
			if c.float {
				flag = PackFlagsFloat
			}
			hasIn := formatterExists(c.typ, FormatterInput, flag)
			hasOut := formatterExists(c.typ, FormatterOutput, flag)

			// ---- unpack ----
			if hasIn {
				in := genUnpackInput(c, rng)
				args := []string{mode, fmt.Sprintf("%d", c.typ), fmt.Sprintf("%d", c.pixels), fmt.Sprintf("%d", stride)}
				wantU, err := oracletest.Run("unpack", args, in)
				if err != nil {
					t.Fatalf("oracle unpack: %v", err)
				}
				var gotU []byte
				if c.float {
					gotU = goUnpackFloat(c.typ, c.pixels, stride, in)
				} else {
					gotU = goUnpack16(c.typ, c.pixels, stride, in)
				}
				f32, f64 := unpackFloatCompare(c)
				compareResult(t, "unpack", gotU, wantU, f32, f64)
			}

			// ---- pack ---- (some formats, e.g. premul float, have no stock
			// output formatter; C returns NULL there and so do we).
			if hasOut {
				work := genPackWorking(c, rng)
				outLen := c.bufLen()
				pargs := []string{mode, fmt.Sprintf("%d", c.typ), fmt.Sprintf("%d", c.pixels), fmt.Sprintf("%d", stride), fmt.Sprintf("%d", outLen)}
				wantP, err := oracletest.Run("pack", pargs, work)
				if err != nil {
					t.Fatalf("oracle pack: %v", err)
				}
				var gotP []byte
				if c.float {
					gotP = goPackFloat(c.typ, c.pixels, stride, outLen, work)
				} else {
					gotP = goPack16(c.typ, c.pixels, stride, outLen, work)
				}
				pf32, pf64 := packOutputFloatKind(c)
				compareResult(t, "pack", gotP, wantP, pf32, pf64)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Unit checks that don't need the oracle.
// ---------------------------------------------------------------------------

func TestGetFormatterZeroChannels(t *testing.T) {
	// A format with zero channels yields the zero formatter.
	f := GetFormatter(bytesSH(1), FormatterInput, PackFlags16Bits)
	if f.Fmt16 != nil || f.FmtFloat != nil {
		t.Fatalf("expected nil formatter for zero-channel format")
	}
}

func TestFormatterIsFloatIs8bit(t *testing.T) {
	rgb8 := colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(1)
	if FormatterIsFloat(rgb8) {
		t.Fatal("RGB_8 must not be float")
	}
	if !FormatterIs8bit(rgb8) {
		t.Fatal("RGB_8 must be 8-bit")
	}
	if !FormatterIsFloat(typeLabFLT) {
		t.Fatal("Lab_FLT must be float")
	}
}

func TestUnrollRGB8Basic(t *testing.T) {
	typ := colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(1)
	in := []byte{0x10, 0x20, 0x30}
	got := goUnpack16(typ, 1, 0, in)
	want := []uint16{0x1010, 0x2020, 0x3030}
	for i, w := range want {
		g := binary.LittleEndian.Uint16(got[i*2:])
		if g != w {
			t.Fatalf("channel %d: got %04x want %04x", i, g, w)
		}
	}
}

func TestFormatterPluginOverride(t *testing.T) {
	ctx, err := NewContext(nil, nil)
	if err != nil {
		t.Fatalf("NewContext: %v", err)
	}
	called := false
	sentinel := Formatter{Fmt16: func(info *FormatterInfo, v []uint16, b []byte, s int) int { return 0 }}
	plugin := NewPluginFormatters(func(typ uint32, dir FormatterDirection, flags uint32) Formatter {
		called = true
		if dir == FormatterInput {
			return sentinel
		}
		return Formatter{}
	})
	if err := ctx.RegisterPlugins(plugin); err != nil {
		t.Fatalf("register: %v", err)
	}
	typ := colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(1)
	f := ctx.GetFormatter(typ, FormatterInput, PackFlags16Bits)
	if !called {
		t.Fatal("factory was not consulted")
	}
	if f.Fmt16 == nil {
		t.Fatal("expected the plugin formatter")
	}
	// Output still falls back to stock (plugin declined).
	fo := ctx.GetFormatter(typ, FormatterOutput, PackFlags16Bits)
	if fo.Fmt16 == nil {
		t.Fatal("expected stock output formatter fallback")
	}
	ctx.UnregisterPlugins()
	if ctx.GetFormatter(typ, FormatterInput, PackFlags16Bits).Fmt16 == nil {
		t.Fatal("expected stock formatter after unregister")
	}
}

// ---------------------------------------------------------------------------
// Fuzz: random TYPE + random buffer through unpack then pack must not panic.
// ---------------------------------------------------------------------------

func FuzzFormatters(f *testing.F) {
	f.Add(uint32(colorspaceSH(PTRGB)|channelsSH(3)|bytesSH(1)), uint32(1), []byte{1, 2, 3, 4})
	f.Add(uint32(typeLabDBL), uint32(0), make([]byte, 32))
	f.Add(uint32(0xffffffff), uint32(1), []byte{9, 9, 9})

	f.Fuzz(func(t *testing.T, typ, flags uint32, data []byte) {
		mode16 := flags&1 == 0
		info := &FormatterInfo{InputFormat: typ, OutputFormat: typ}
		stride := 0
		if len(data) > 0 {
			stride = int(data[0])
		}

		// Unpack a couple of pixels from data, then pack them back. Any format
		// (including nonsensical ones) must never panic; unknown formats yield
		// a nil formatter and are skipped.
		if mode16 {
			fin := GetFormatter(typ, FormatterInput, PackFlags16Bits)
			fout := GetFormatter(typ, FormatterOutput, PackFlags16Bits)
			vals := make([]uint16, oracleMaxChannels)
			if fin.Fmt16 != nil {
				buf := data
				for p := 0; p < 3 && len(buf) > 0; p++ {
					d := fin.Fmt16(info, vals, buf, stride)
					if d <= 0 || d > len(buf) {
						break
					}
					buf = buf[d:]
				}
			}
			if fout.Fmt16 != nil {
				out := make([]byte, 128)
				fout.Fmt16(info, vals, out, stride)
			}
		} else {
			fin := GetFormatter(typ, FormatterInput, PackFlagsFloat)
			fout := GetFormatter(typ, FormatterOutput, PackFlagsFloat)
			vals := make([]float32, oracleMaxChannels)
			if fin.FmtFloat != nil {
				buf := data
				for p := 0; p < 3 && len(buf) > 0; p++ {
					d := fin.FmtFloat(info, vals, buf, stride)
					if d <= 0 || d > len(buf) {
						break
					}
					buf = buf[d:]
				}
			}
			if fout.FmtFloat != nil {
				out := make([]byte, 128)
				fout.FmtFloat(info, vals, out, stride)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// Benchmarks.
// ---------------------------------------------------------------------------

func BenchmarkUnpackRGB8(b *testing.B) {
	typ := colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(1)
	info := &FormatterInfo{InputFormat: typ, OutputFormat: typ}
	f := GetFormatter(typ, FormatterInput, PackFlags16Bits)
	const n = 256
	in := make([]byte, n*3)
	vals := make([]uint16, oracleMaxChannels)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := in
		for p := 0; p < n; p++ {
			d := f.Fmt16(info, vals, buf, 0)
			buf = buf[d:]
		}
	}
}

func BenchmarkPackRGB8(b *testing.B) {
	typ := colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(1)
	info := &FormatterInfo{InputFormat: typ, OutputFormat: typ}
	f := GetFormatter(typ, FormatterOutput, PackFlags16Bits)
	const n = 256
	out := make([]byte, n*3)
	vals := make([]uint16, oracleMaxChannels)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := out
		for p := 0; p < n; p++ {
			d := f.Fmt16(info, vals, buf, 0)
			buf = buf[d:]
		}
	}
}

func BenchmarkUnpackFloat(b *testing.B) {
	typ := floatSH(1) | colorspaceSH(PTRGB) | channelsSH(3) | bytesSH(4)
	info := &FormatterInfo{InputFormat: typ, OutputFormat: typ}
	f := GetFormatter(typ, FormatterInput, PackFlagsFloat)
	const n = 256
	in := make([]byte, n*3*4)
	vals := make([]float32, oracleMaxChannels)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := in
		for p := 0; p < n; p++ {
			d := f.FmtFloat(info, vals, buf, 0)
			buf = buf[d:]
		}
	}
}
