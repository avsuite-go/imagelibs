package lossy

import "encoding/binary"

// rowSize is the number of bytes from one row to the next in all working buffers.
const rowSize = 32

// block has the 16 samples or coefficients of 4x4 pixels.
type block [16]int16

// clip8 limits a value to the range of a byte.
//
// Parameters:
//   - v: the value.
func clip8(v int32) uint8 {
	if uint32(v) < 256 {
		return uint8(v)
	}
	return uint8(^v >> 31) // 0 for a negative value, or 255.
}

// row4 returns 4 bytes of a buffer as an array.
//
// Parameters:
//   - p: the buffer.
//   - y: the row.
func row4(p []byte, y int) *[4]byte { return (*[4]byte)(p[y*rowSize:]) }

// forwardTransform calculates the cosine transform of the difference between two blocks (4x4 pixels).
//
// Parameters:
//   - src, ref: the source and its prediction.
//   - out: receives the coefficients.
func forwardTransform(src, ref []byte, out *block) {
	var t [16]int32
	for i := range 4 {
		s, r, t := row4(src, i), row4(ref, i), (*[4]int32)(t[4*i:])
		d0, d1 := int32(s[0])-int32(r[0]), int32(s[1])-int32(r[1])
		d2, d3 := int32(s[2])-int32(r[2]), int32(s[3])-int32(r[3])
		a0, a1, a2, a3 := d0+d3, d1+d2, d1-d2, d0-d3
		t[0] = (a0 + a1) * 8
		t[1] = (a2*2217 + a3*5352 + 1812) >> 9
		t[2] = (a0 - a1) * 8
		t[3] = (a3*2217 - a2*5352 + 937) >> 9
	}
	for i := range 4 {
		a0, a1, a2, a3 := t[i]+t[12+i], t[4+i]+t[8+i], t[4+i]-t[8+i], t[i]-t[12+i]
		out[i] = int16((a0 + a1 + 7) >> 4)
		v := (a2*2217 + a3*5352 + 12000) >> 16
		if a3 != 0 {
			v++
		}
		out[4+i] = int16(v)
		out[8+i] = int16((a0 - a1 + 7) >> 4)
		out[12+i] = int16((a3*2217 - a2*5352 + 51000) >> 16)
	}
}

// mulCos and mulSin multiply a value by the constants of the inverse transform, sqrt(2)*cos(pi/8) and sqrt(2)*sin(pi/8).
//
// Parameters:
//   - v: the value.
func mulCos(v int32) int32 { return v*20091>>16 + v }
func mulSin(v int32) int32 { return v * 35468 >> 16 }

// inverseTransform adds the inverse cosine transform to a prediction (4x4 pixels).
//
// Parameters:
//   - ref: the prediction.
//   - in: the coefficients.
//   - dst: receives the pixels.
func inverseTransform(ref []byte, in *block, dst []byte) {
	var t [16]int32
	for i := range 4 {
		in0, in4, in8, in12 := int32(in[i]), int32(in[4+i]), int32(in[8+i]), int32(in[12+i])
		a, b := in0+in8, in0-in8
		c, d := mulSin(in4)-mulCos(in12), mulCos(in4)+mulSin(in12)
		t := (*[4]int32)(t[4*i:])
		t[0], t[1], t[2], t[3] = a+d, b+c, b-c, a-d
	}
	for i := range 4 {
		dc := t[i] + 4
		a, b := dc+t[8+i], dc-t[8+i]
		c, d := mulSin(t[4+i])-mulCos(t[12+i]), mulCos(t[4+i])+mulSin(t[12+i])
		r, p := row4(ref, i), row4(dst, i)
		p[0] = clip8(int32(r[0]) + (a+d)>>3)
		p[1] = clip8(int32(r[1]) + (b+c)>>3)
		p[2] = clip8(int32(r[2]) + (b-c)>>3)
		p[3] = clip8(int32(r[3]) + (a-d)>>3)
	}
}

// forwardTransformDC transforms the first coefficients of 16 blocks (Walsh-Hadamard transform).
//
// Parameters:
//   - in: the 16 blocks.
//   - out: receives the coefficients.
func forwardTransformDC(in *[16]block, out *block) {
	var t [16]int32
	for i := range 4 {
		v0, v1, v2, v3 := int32(in[4*i][0]), int32(in[4*i+1][0]), int32(in[4*i+2][0]), int32(in[4*i+3][0])
		a0, a1, a2, a3 := v0+v2, v1+v3, v1-v3, v0-v2
		t[4*i], t[4*i+1], t[4*i+2], t[4*i+3] = a0+a1, a3+a2, a3-a2, a0-a1
	}
	for i := range 4 {
		a0, a1, a2, a3 := t[i]+t[8+i], t[4+i]+t[12+i], t[4+i]-t[12+i], t[i]-t[8+i]
		out[i] = int16((a0 + a1) >> 1)
		out[4+i] = int16((a3 + a2) >> 1)
		out[8+i] = int16((a3 - a2) >> 1)
		out[12+i] = int16((a0 - a1) >> 1)
	}
}

// inverseTransformDC is the inverse of forwardTransformDC, as the decoder calculates it.
//
// Parameters:
//   - in: the coefficients.
//   - out: the 16 blocks whose first coefficient changes.
func inverseTransformDC(in *block, out *[16]block) {
	var t [16]int32
	for i := range 4 {
		in0, in4, in8, in12 := int32(in[i]), int32(in[4+i]), int32(in[8+i]), int32(in[12+i])
		a0, a1, a2, a3 := in0+in12, in4+in8, in4-in8, in0-in12
		t[i], t[4+i], t[8+i], t[12+i] = a0+a1, a3+a2, a0-a1, a3-a2
	}
	for i := range 4 {
		dc := t[4*i] + 3
		a0, a1, a2, a3 := dc+t[4*i+3], t[4*i+1]+t[4*i+2], t[4*i+1]-t[4*i+2], dc-t[4*i+3]
		out[4*i][0] = int16((a0 + a1) >> 3)
		out[4*i+1][0] = int16((a3 + a2) >> 3)
		out[4*i+2][0] = int16((a0 - a1) >> 3)
		out[4*i+3][0] = int16((a3 - a2) >> 3)
	}
}

// squaredError returns the sum of the squared differences between two areas.
//
// Parameters:
//   - a, b: the areas.
//   - width, height: the size.
func squaredError(a, b []byte, width, height int) (sum int64) {
	for y := range height {
		p, q := a[y*rowSize:][:width], b[y*rowSize:][:width]
		var row int32
		for x, v := range p {
			d := int32(v) - int32(q[x])
			row += d * d
		}
		sum += int64(row)
	}
	return sum
}

// texture returns the weighted sum of the frequencies of a block (4x4 pixels). The Hadamard transform gives the
// frequencies.
//
// Parameters:
//   - p: the pixels.
func texture(p []byte) (sum int32) {
	var t [16]int32
	for i := range 4 {
		v := row4(p, i)
		v0, v1, v2, v3 := int32(v[0]), int32(v[1]), int32(v[2]), int32(v[3])
		a0, a1, a2, a3 := v0+v2, v1+v3, v1-v3, v0-v2
		t := (*[4]int32)(t[4*i:])
		t[0], t[1], t[2], t[3] = a0+a1, a3+a2, a3-a2, a0-a1
	}
	for i := range 4 {
		a0, a1, a2, a3 := t[i]+t[8+i], t[4+i]+t[12+i], t[4+i]-t[12+i], t[i]-t[8+i]
		w := &textureWeights[i]
		sum += w[0]*abs(a0+a1) + w[1]*abs(a3+a2) + w[2]*abs(a3-a2) + w[3]*abs(a0-a1)
	}
	return sum
}

// textureWeights has the importance of each frequency, in columns.
var textureWeights = [4][4]int32{{38, 32, 20, 9}, {32, 28, 17, 7}, {20, 17, 10, 4}, {9, 7, 4, 2}}

// textures calls texture for the 16 blocks of 16x16 pixels.
//
// Parameters:
//   - p: the pixels.
func textures(p []byte) (all [16]int32) {
	for i, offset := range lumaBlocks {
		all[i] = texture(p[offset:])
	}
	return all
}

// textureError returns the difference between two textures.
//
// Parameters:
//   - a, b: results of the function texture.
func textureError(a, b int32) int64 { return int64(abs(a-b) >> 5) }

// abs returns the absolute value of a number.
//
// Parameters:
//   - v: the number.
func abs(v int32) int32 {
	sign := v >> 31
	return v ^ sign - sign
}

// isOneColor tells if all of 16x16 pixels are equal.
//
// Parameters:
//   - p: the pixels.
func isOneColor(p []byte) bool {
	want := uint64(p[0]) * 0x0101010101010101
	for y := range 16 {
		row := p[y*rowSize:][:16]
		if binary.LittleEndian.Uint64(row) != want || binary.LittleEndian.Uint64(row[8:]) != want {
			return false
		}
	}
	return true
}

// copyArea copies pixels between two buffers.
//
// Parameters:
//   - dst, src: the buffers.
//   - width, height: the size of the area.
func copyArea(dst, src []byte, width, height int) {
	for y := range height {
		copy(dst[y*rowSize:][:width], src[y*rowSize:])
	}
}

// squaredError4 returns the sum of the squared differences between two blocks (4x4 pixels).
//
// Parameters:
//   - a, b: the blocks.
func squaredError4(a, b []byte) int64 {
	var sum int32
	for y := range 4 {
		p, q := row4(a, y), row4(b, y)
		d0, d1 := int32(p[0])-int32(q[0]), int32(p[1])-int32(q[1])
		d2, d3 := int32(p[2])-int32(q[2]), int32(p[3])-int32(q[3])
		sum += d0*d0 + d1*d1 + d2*d2 + d3*d3
	}
	return int64(sum)
}
