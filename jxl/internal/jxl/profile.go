// This file is a port of parts of lib/jxl/cms/jxl_cms_internal.h, tone_mapping.h and transfer_functions.h of libjxl
// 0.13.0. The profiles are identical to those of libjxl, byte for byte. The calculations thus use the same precision as
// libjxl, and explicit conversions to float32 prevent fused operations.

package jxl

import (
	"crypto/md5"
	"encoding/binary"
	"math"
	"strconv"
)

// The luminance of the brightest pixel in nits: the maximum of PQ, and the values that the profiles for HDR images use.
const (
	pqPeak           = 10000
	profilePQTarget  = 250
	profileHLGSource = 300
	profileHLGTarget = 80
)

// lutPoints is the number of points on each side of the color table for HDR images.
const lutPoints = 9

// SynthesizeICC makes the ICC profile that libjxl makes for an encoding. It has version 4.4.
//
// Parameters:
//   - c: the encoding. It must not be one with an ICC profile.
//
// It returns nil if no profile can describe the encoding.
func SynthesizeICC(c *ColourEncoding) []byte {
	if c.WantICC || c.ColourSpace > CSGrey || c.TransferFunction == TFUnknown {
		return nil
	}
	white := c.WhiteXY()
	toD50, ok := adaptToD50(white)
	if !ok {
		return nil
	}
	p := profileWriter{}
	p.add(mlucTag(c.profileName()), "desc")
	p.add(mlucTag("CC0"), "cprt")
	if c.ColourSpace == CSGrey {
		factor := float64(float32(1 / white[1]))
		p.add(xyzTag(float32(white[0]*factor), 1, float32((1-white[0]-white[1])*factor)), "wtpt")
		p.add(curveTag(c), "kTRC")
		return p.finish("GRAY", "XYZ ", c.RenderingIntent)
	}
	toXYZ, ok := primariesToXYZ(c.profilePrimaries(), white)
	if !ok {
		return nil
	}
	p.add(xyzTag(0.964203, 1, 0.824905), "wtpt")
	p.add(chadTag(toD50), "chad")
	primaries, transfer, hasCICP := c.CICP()
	if hasCICP && c.TransferFunction != TFGamma {
		p.add([]byte{'c', 'i', 'c', 'p', 0, 0, 0, 0, primaries, transfer, 0, 1}, "cicp")
	}
	m := toD50.mul(&toXYZ)
	for i, name := range [...]string{"rXYZ", "gXYZ", "bXYZ"} {
		p.add(xyzTag(m[0][i], m[1][i], m[2][i]), name)
	}
	if hasCICP && (c.TransferFunction == TFPQ || c.TransferFunction == TFHLG) {
		// Programs that know the cicp tag use it. All other programs get the tone mapping of this table.
		p.add(hdrTableTag(c.TransferFunction, &toXYZ, &m), "A2B0")
		p.add(noTableTag(), "B2A0")
		return p.finish("RGB ", "Lab ", c.RenderingIntent)
	}
	p.add(curveTag(c), "rTRC", "gTRC", "bTRC")
	return p.finish("RGB ", "XYZ ", c.RenderingIntent)
}

// profilePrimaries returns the primaries that libjxl uses in profiles. Those of sRGB are not the rounded values of the
// standard.
func (c *ColourEncoding) profilePrimaries() [3][2]float64 {
	if c.Primaries == PrimSRGB {
		return [3][2]float64{{0.639998686, 0.330010138}, {0.300003784, 0.600003357}, {0.150002046, 0.059997204}}
	}
	return c.PrimariesXY()
}

// profileWriter collects the tags of a profile.
type profileWriter struct {
	count uint32
	// table has the names, the positions in data and the sizes of the tags.
	table, data []byte
}

// add appends a tag.
//
// Parameters:
//   - tag: the contents.
//   - names: the names. All of them refer to the same contents.
func (p *profileWriter) add(tag []byte, names ...string) {
	for len(tag)%4 != 0 {
		tag = append(tag, 0)
	}
	for _, name := range names {
		p.table = append(p.table, name...)
		p.table = binary.BigEndian.AppendUint32(p.table, uint32(len(p.data)))
		p.table = binary.BigEndian.AppendUint32(p.table, uint32(len(tag)))
		p.count++
	}
	p.data = append(p.data, tag...)
}

// finish returns the profile.
//
// Parameters:
//   - space, connection: the names of the color space and of the connection space.
//   - intent: the rendering intent.
func (p *profileWriter) finish(space, connection string, intent uint32) []byte {
	const headerSize = 128
	start := headerSize + 4 + len(p.table)
	icc := make([]byte, headerSize, start+len(p.data))
	binary.BigEndian.PutUint32(icc, uint32(start+len(p.data)))
	copy(icc[4:], "jxl ")
	binary.BigEndian.PutUint32(icc[8:], 0x04400000)
	copy(icc[12:], "mntr")
	copy(icc[16:], space)
	copy(icc[20:], connection)
	// The date is always December 1, 2019.
	copy(icc[24:], []byte{2019 >> 8, 2019 & 255, 0, 12, 0, 1})
	copy(icc[36:], "acspAPPL")
	copy(icc[68:], []byte{0, 0, 0xf6, 0xd6, 0, 1, 0, 0, 0, 0, 0xd3, 0x2d})
	copy(icc[80:], "jxl ")
	icc = binary.BigEndian.AppendUint32(icc, p.count)
	for i := 4; i < len(p.table); i += 12 {
		position := p.table[i:]
		binary.BigEndian.PutUint32(position, binary.BigEndian.Uint32(position)+uint32(start))
	}
	icc = append(append(icc, p.table...), p.data...)
	// The profile ID is the checksum with an intent of 0.
	id := md5.Sum(icc)
	copy(icc[84:], id[:])
	binary.BigEndian.PutUint32(icc[64:], intent)
	return icc
}

// appendS15 appends numbers with 16 bits after the binary point.
func appendS15(b []byte, values ...float32) []byte {
	for _, v := range values {
		b = binary.BigEndian.AppendUint32(b, uint32(int32(math.Round(float64(v*65536)))))
	}
	return b
}

// xyzTag returns a tag with one color.
func xyzTag(x, y, z float32) []byte { return appendS15([]byte("XYZ \x00\x00\x00\x00"), x, y, z) }

// chadTag returns the tag for the chromatic adaptation.
func chadTag(m matrix32) []byte {
	b := []byte("sf32\x00\x00\x00\x00")
	for _, row := range m {
		b = appendS15(b, row[:]...)
	}
	return b
}

// mlucTag returns a tag with a text in English. The text must be ASCII.
func mlucTag(text string) []byte {
	b := []byte("mluc\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00\x00\x0cenUS")
	b = binary.BigEndian.AppendUint32(b, uint32(len(text)*2))
	b = binary.BigEndian.AppendUint32(b, 28)
	for _, r := range []byte(text) {
		b = append(b, 0, r)
	}
	return b
}

// parametricTag returns a tag with a parametric curve.
//
// Parameters:
//   - kind: the type of the function, which gives the number of parameters.
//   - parameters: the parameters.
func parametricTag(kind byte, parameters ...float32) []byte {
	return appendS15([]byte{'p', 'a', 'r', 'a', 0, 0, 0, 0, 0, kind, 0, 0}, parameters...)
}

// curveTag returns the tag for the transfer function of an encoding.
func curveTag(c *ColourEncoding) []byte {
	switch c.TransferFunction {
	case TFGamma:
		return parametricTag(0, float32(1/c.Gamma))
	case TFLinear:
		return parametricTag(3, 1, 1, 0, 1, 0)
	case TFDCI:
		return parametricTag(3, 2.6, 1, 0, 1, 0)
	case TF709:
		return parametricTag(3, 1.0/0.45, 1.0/1.099, 0.099/1.099, 1.0/4.5, 0.081)
	case TFSRGB:
		return parametricTag(3, 2.4, 1.0/1.055, 0.055/1.055, 1.0/12.92, 0.04045)
	}
	const entries = 64
	b := binary.BigEndian.AppendUint32([]byte("curv\x00\x00\x00\x00"), entries)
	for i := range entries {
		y := min(max(float64(hdrToLinear(c.TransferFunction, float32(i)/(entries-1))), 0), 1)
		b = binary.BigEndian.AppendUint16(b, uint16(math.Round(float64(float32(y*65535)))))
	}
	return b
}

// noTableTag returns a table that does not change the colors. Some programs need it adjacent to the other table.
func noTableTag() []byte {
	b := make([]byte, 32)
	copy(b, "mBA ")
	b[8], b[9], b[15] = 3, 3, 32
	for range 3 {
		b = append(b, parametricTag(0, 1)...)
	}
	return b
}

// hdrTableTag returns the table that converts HDR colors to the CIELAB color space for a display with a low luminance.
//
// Parameters:
//   - transfer: TFPQ or TFHLG.
//   - toXYZ: the matrix from linear RGB to XYZ.
//   - toD50: the same matrix with an adaptation to D50.
func hdrTableTag(transfer uint32, toXYZ, toD50 *matrix32) []byte {
	b := []byte{'m', 'f', 't', '1', 0, 0, 0, 0, 3, 3, lutPoints, 0}
	b = appendS15(b, 1, 0, 0, 0, 1, 0, 0, 0, 1)
	identity := func() {
		for range 3 {
			for i := range 256 {
				b = append(b, byte(i))
			}
		}
	}
	identity()
	var linear [lutPoints]float32
	for i := range linear {
		linear[i] = hdrToLinear(transfer, float32(i)*(1.0/(lutPoints-1)))
	}
	toneMap := newPQToneMapper(toXYZ[1]).apply
	if transfer == TFHLG {
		toneMap = hlgToneMapper(toXYZ[1])
	}
	for _, red := range linear {
		for _, green := range linear {
			for _, blue := range linear {
				rgb := mapGamut(toneMap([3]float32{red, green, blue}), toXYZ[1])
				lab := encodeLab(rgb, toD50)
				b = append(b, lab[:]...)
			}
		}
	}
	identity()
	return b
}

// encodeLab converts linear RGB to CIELAB with 8 bits for each sample.
//
// Parameters:
//   - rgb: the color.
//   - toD50: the matrix from linear RGB to XYZ with the white point D50.
func encodeLab(rgb [3]float32, toD50 *matrix32) [3]byte {
	white := [3]float32{0.964212, 1, 0.825188}
	var f [3]float32
	for i, row := range toD50 {
		x := dot32(row, rgb) / white[i]
		const delta = float32(6.0 / 29)
		if x <= delta*delta*delta {
			f[i] = float32(x*(1/(3*delta*delta))) + 4.0/29
		} else {
			f[i] = float32(math.Cbrt(float64(x)))
		}
	}
	round := func(v float32) byte { return byte(math.Round(float64(v))) }
	return [3]byte{
		round(255 * min(max(float32(1.16*f[1])-0.16, 0), 1)),
		round(128 + min(max(500*(f[0]-f[1]), -128), 127)),
		round(128 + min(max(200*(f[1]-f[2]), -128), 127)),
	}
}

// hdrToLinear converts a PQ or HLG sample to linear light from 0 to 1.
//
// Parameters:
//   - transfer: TFPQ or TFHLG.
//   - v: the sample, from 0 to 1.
func hdrToLinear(transfer uint32, v float32) float32 {
	if transfer == TFPQ {
		return pqDecode(pqPeak, float64(v))
	}
	const a, c = 0.17883277, 0.5599107295
	e := float64(v)
	if e <= 0.5 {
		return float32(e * e * (1.0 / 3))
	}
	return float32((math.Exp((e-c)*(1/a)) + (1 - 4*a)) * (1.0 / 12))
}

// The constants of the PQ transfer function.
const (
	pqM1 = 2610.0 / 16384
	pqM2 = 2523.0 / 4096 * 128
	pqC1 = 3424.0 / 4096
	pqC2 = 2413.0 / 4096 * 32
	pqC3 = 2392.0 / 4096 * 32
)

// pqDecode converts a PQ sample to linear light.
//
// Parameters:
//   - unit: the number of nits that the result 1 has.
//   - e: the sample, not negative.
func pqDecode(unit float32, e float64) float32 {
	if e == 0 {
		return 0
	}
	x := math.Pow(e, 1/pqM2)
	d := math.Pow(max(x-pqC1, 0)/(pqC2-float64(pqC3*x)), 1/pqM1)
	return float32(d * float64(pqPeak/unit))
}

// pqEncode converts nits to a PQ sample.
func pqEncode(nits float32) float32 {
	if nits == 0 {
		return 0
	}
	x := math.Pow(float64(nits)*float64(float32(1.0/pqPeak)), pqM1)
	return float32(math.Pow((pqC1+float64(x*pqC2))/(1+float64(x*pqC3)), pqM2))
}

// pqToneMapper reduces the luminance of PQ images as Report ITU-R BT.2408 specifies.
type pqToneMapper struct {
	luminances [3]float32
	// peak is the encoded maximum of PQ, and target is the maximum of the display as a part of it.
	peak, target float32
	// knee is the encoded value where the curve starts.
	knee float32
}

// newPQToneMapper makes a tone mapper.
//
// Parameters:
//   - luminances: the luminances of the primaries.
func newPQToneMapper(luminances [3]float32) *pqToneMapper {
	t := &pqToneMapper{luminances: luminances, peak: pqEncode(pqPeak)}
	t.target = pqEncode(profilePQTarget) * (1 / t.peak)
	t.knee = float32(1.5*t.target) - 0.5
	return t
}

// apply maps one linear color.
func (t *pqToneMapper) apply(rgb [3]float32) [3]float32 {
	luminance := pqPeak * dot32(t.luminances, rgb)
	e := min(1, pqEncode(luminance)*(1/t.peak))
	if e >= t.knee {
		// A Hermite spline connects the knee with the target.
		b := (e - t.knee) * (1 / max(1e-6, 1-t.knee))
		b2 := b * b
		b3 := b2 * b
		e = float32((float32(2*b3)-float32(3*b2)+1)*t.knee) +
			float32((b3-float32(2*b2)+b)*(1-t.knee)) +
			float32((float32(-2*b3)+float32(3*b2))*t.target)
	}
	mapped := min(max(pqDecode(1, float64(e*t.peak)), 0), profilePQTarget)
	const minimum = 1e-6
	if luminance <= minimum {
		gray := mapped * (1.0 / profilePQTarget)
		return [3]float32{gray, gray, gray}
	}
	factor := mapped / max(luminance, minimum) * (pqPeak / profilePQTarget)
	return [3]float32{rgb[0] * factor, rgb[1] * factor, rgb[2] * factor}
}

// hlgToneMapper returns a function that changes linear HLG colors for a display with a lower luminance.
//
// Parameters:
//   - luminances: the luminances of the primaries.
func hlgToneMapper(luminances [3]float32) func(rgb [3]float32) [3]float32 {
	stops := float32(math.Log2(float64(float32(profileHLGTarget) / profileHLGSource)))
	gamma := float32(math.Pow(float64(float32(1.111)), float64(stops)))
	return func(rgb [3]float32) [3]float32 {
		factor := float32(min(math.Pow(float64(dot32(luminances, rgb)), float64(gamma-1)), 1e9))
		return [3]float32{rgb[0] * factor, rgb[1] * factor, rgb[2] * factor}
	}
}

// mapGamut mixes a color with gray until all components are from 0 to 1.
//
// Parameters:
//   - rgb: the linear color.
//   - luminances: the luminances of the primaries.
func mapGamut(rgb, luminances [3]float32) [3]float32 {
	// This is a compromise between the same saturation and the same luminance.
	const preserveSaturation = 0.3
	luminance := dot32(luminances, rgb)
	var forSaturation, forLuminance float32
	for _, v := range rgb {
		difference := v - luminance
		inverse := float32(1)
		if difference != 0 {
			inverse = 1 / difference
		}
		ratio := v * inverse
		if difference < 0 {
			forSaturation = max(forSaturation, ratio)
		}
		if difference <= 0 {
			forLuminance = max(forLuminance, forSaturation)
		} else {
			forLuminance = max(forLuminance, ratio-inverse)
		}
	}
	mix := min(max(float32(preserveSaturation*(forSaturation-forLuminance))+forLuminance, 0), 1)
	peak := float32(1)
	for i, v := range rgb {
		rgb[i] = float32(mix*(luminance-v)) + v
		peak = max(peak, rgb[i])
	}
	for i := range rgb {
		rgb[i] *= 1 / peak
	}
	return rgb
}

// matrix32 is a matrix with three rows. The products have an intermediate result with more precision.
type matrix32 [3][3]float32

var (
	bradford32        = matrix32{{0.8951, 0.2664, -0.1614}, {-0.7502, 1.7135, 0.0367}, {0.0389, -0.0685, 1.0296}}
	bradfordInverse32 = matrix32{
		{0.9869929, -0.1470543, 0.1599627}, {0.4323053, 0.5183603, 0.0492912}, {-0.0085287, 0.0400428, 0.9684867},
	}
)

// dot32 returns the scalar product.
func dot32(a, b [3]float32) float32 {
	return float32(a[0]*b[0]) + float32(a[1]*b[1]) + float32(a[2]*b[2])
}

// dot64 returns the scalar product with a precise intermediate result.
func dot64(a, b [3]float32) float32 {
	return float32(float64(a[0])*float64(b[0]) + float64(a[1])*float64(b[1]) + float64(a[2])*float64(b[2]))
}

// mul returns the product of two matrices.
func (m *matrix32) mul(n *matrix32) (product matrix32) {
	for x := range 3 {
		column := [3]float32{n[0][x], n[1][x], n[2][x]}
		for y := range m {
			product[y][x] = dot64(m[y], column)
		}
	}
	return product
}

// apply returns the product of a matrix and a vector.
func (m *matrix32) apply(v [3]float32) [3]float32 {
	return [3]float32{dot64(m[0], v), dot64(m[1], v), dot64(m[2], v)}
}

// scaleRows multiplies each row with one factor.
func (m matrix32) scaleRows(factors [3]float32) matrix32 {
	for y := range m {
		for x := range m[y] {
			m[y][x] *= factors[y]
		}
	}
	return m
}

// inverse returns the inverse matrix, and false if there is none.
func (m *matrix32) inverse() (result matrix32, ok bool) {
	at := func(y, x int) float64 { return float64(m[y%3][x%3]) }
	var cofactors [3][3]float64
	for y := range 3 {
		for x := range 3 {
			// The indices wrap around, and the result is transposed.
			cofactors[y][x] = float64(at(x+1, y+1)*at(x+2, y+2)) - float64(at(x+1, y+2)*at(x+2, y+1))
		}
	}
	determinant := at(0, 0)*cofactors[0][0] + at(0, 1)*cofactors[1][0] + at(0, 2)*cofactors[2][0]
	if math.Abs(determinant) < 1e-10 {
		return result, false
	}
	for y := range result {
		for x := range result[y] {
			result[y][x] = float32(cofactors[y][x] * (1 / determinant))
		}
	}
	return result, true
}

// whiteToXYZ converts the chromaticity of a white point to a color with the luminance 1. It returns false if the values
// are out of range.
func whiteToXYZ(white [2]float64) (xyz [3]float32, ok bool) {
	x, y := float32(white[0]), float32(white[1])
	if !(x >= 0 && x <= 1 && y > 0 && y <= 1) {
		return xyz, false
	}
	return [3]float32{x / y, 1, (1 - x - y) / y}, true
}

// adaptToD50 returns the matrix that adapts colors to the white point D50, and false if the white point is not correct.
//
// Parameters:
//   - white: the chromaticity of the white point.
func adaptToD50(white [2]float64) (matrix32, bool) {
	xyz, ok := whiteToXYZ(white)
	if !ok {
		return matrix32{}, false
	}
	from, to := bradford32.apply(xyz), bradford32.apply([3]float32{0.96422, 1, 0.82521})
	if from[0] == 0 || from[1] == 0 || from[2] == 0 {
		return matrix32{}, false
	}
	scaled := bradford32.scaleRows([3]float32{to[0] / from[0], to[1] / from[1], to[2] / from[2]})
	return bradfordInverse32.mul(&scaled), true
}

// primariesToXYZ returns the matrix from linear RGB to XYZ, and false if the chromaticities are not correct.
//
// Parameters:
//   - primaries: the chromaticities of red, green and blue.
//   - white: the chromaticity of the white point.
func primariesToXYZ(primaries [3][2]float64, white [2]float64) (matrix32, bool) {
	var m matrix32
	for i, p := range primaries {
		x, y := float32(p[0]), float32(p[1])
		m[0][i], m[1][i], m[2][i] = x, y, 1-x-y
	}
	xyz, ok := whiteToXYZ(white)
	inverse, regular := m.inverse()
	if !ok || !regular {
		return m, false
	}
	scale := inverse.apply(xyz)
	for y := range m {
		for x := range m[y] {
			m[y][x] *= scale[x]
		}
	}
	return m, true
}

// profileName returns the text in the profile of an encoding.
func (c *ColourEncoding) profileName() string {
	if name := c.commonName(); name != "" {
		return name
	}
	number := func(v float64) string { return strconv.FormatFloat(v, 'g', 6, 64) }
	pair := func(xy [2]float64) string { return number(xy[0]) + ";" + number(xy[1]) }
	name := map[uint32]string{CSRGB: "RGB_", CSGrey: "Gra_"}[c.ColourSpace]
	if c.WhitePoint == WPCustom {
		name += pair(c.White)
	} else {
		name += map[uint32]string{WPD65: "D65", WPE: "EER", WPDCI: "DCI"}[c.WhitePoint]
	}
	if c.ColourSpace == CSRGB {
		if c.Primaries == PrimCustom {
			name += "_" + pair(c.Red) + ";" + pair(c.Green) + ";" + pair(c.Blue)
		} else {
			name += map[uint32]string{PrimSRGB: "_SRG", Prim2100: "_202", PrimP3: "_DCI"}[c.Primaries]
		}
	}
	name += [...]string{"_Per_", "_Rel_", "_Sat_", "_Abs_"}[c.RenderingIntent&3]
	if c.TransferFunction == TFGamma {
		return name + "g" + number(c.Gamma)
	}
	return name + map[uint32]string{
		TFSRGB: "SRG", TFLinear: "Lin", TF709: "709", TFPQ: "PeQ", TFHLG: "HLG", TFDCI: "DCI",
	}[c.TransferFunction]
}

// commonName returns the name of a frequent color space, or an empty text.
func (c *ColourEncoding) commonName() string {
	near := func(a [2]float64, x, y float64) bool { return math.Abs(a[0]-x) < 3e-5 && math.Abs(a[1]-y) < 3e-5 }
	gamma := func(v float64) bool { return c.TransferFunction == TFGamma && math.Abs(c.Gamma-v) < 3e-5 }
	switch {
	case c.ColourSpace != CSRGB:
	case c.WhitePoint == WPD65 && c.TransferFunction == TFSRGB && c.Primaries == PrimSRGB:
		return "sRGB"
	case c.WhitePoint == WPD65 && c.TransferFunction == TFSRGB && c.Primaries == PrimP3:
		return "DisplayP3"
	case c.WhitePoint == WPD65 && c.TransferFunction == TFPQ && c.Primaries == Prim2100:
		return "Rec2100PQ"
	case c.WhitePoint == WPD65 && c.TransferFunction == TFHLG && c.Primaries == Prim2100:
		return "Rec2100HLG"
	case c.Primaries != PrimCustom:
	case c.WhitePoint == WPD65 && near(c.Red, 0.64, 0.33) && near(c.Green, 0.21, 0.71) && near(c.Blue, 0.15, 0.06) &&
		gamma(256.0/563):
		return "Adobe98"
	case c.WhitePoint == WPCustom && near(c.White, 0.345669, 0.358496) && near(c.Red, 0.734699, 0.265301) &&
		near(c.Green, 0.159597, 0.840403) && near(c.Blue, 0.036598, 0.000105) && gamma(1/1.8):
		return "ProPhoto"
	}
	return ""
}
