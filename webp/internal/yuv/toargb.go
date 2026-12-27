package yuv

// ToARGB converts the planes to pixels with the values alpha, red, green and blue, from the highest byte to the lowest. It
// interpolates U and V.
func (p *Picture) ToARGB() []uint32 {
	out := make([]uint32, p.Width*p.Height)
	uvHeight := (p.Height + 1) / 2
	for y := range p.Height {
		// Each row is between two rows of U and V. The row near is closer.
		near := y / 2
		far := max(0, min(near-1+y%2*2, uvHeight-1))
		p.convertRow(out[y*p.Width:][:p.Width], y, near*p.UVStride, far*p.UVStride)
	}
	return out
}

// convertRow converts one row of pixels.
//
// Parameters:
//   - dst: receives the pixels.
//   - y: the row.
//   - near, far: the positions of the two nearest rows in the planes U and V.
func (p *Picture) convertRow(dst []uint32, y, near, far int) {
	width := (p.Width + 1) / 2
	nearU, nearV, farU, farV := p.U[near:][:width], p.V[near:][:width], p.U[far:][:width], p.V[far:][:width]
	luma := p.Y[y*p.YStride:][:p.Width]
	for x := range dst {
		i := x / 2
		j := i - 1 + x%2*2 // The column on the other side of the pixel.
		var u, v int
		if j < 0 || j >= width {
			u, v = (3*int(nearU[i])+int(farU[i])+2)>>2, (3*int(nearV[i])+int(farV[i])+2)>>2
		} else {
			u = interpolate(int(nearU[i]), int(nearU[j]), int(farU[i]), int(farU[j]))
			v = interpolate(int(nearV[i]), int(nearV[j]), int(farV[i]), int(farV[j]))
		}
		dst[x] = 0xff000000 | toRGB(int(luma[x]), u, v)
	}
	if p.A != nil {
		for x, a := range p.A[y*p.AStride:][:p.Width] {
			dst[x] = dst[x]&0xffffff | uint32(a)<<24
		}
	}
}

// interpolate returns the weighted average of 4 values. The factors are 9, 3, 3 and 1. The order of the divisions changes
// the rounding.
//
// Parameters:
//   - a: the nearest value.
//   - b, c: the values next to it.
//   - d: the value at the opposite corner.
func interpolate(a, b, c, d int) int { return ((a+b+c+d+8+2*(b+c))>>3 + a) >> 1 }

// toRGB converts a color.
//
// Parameters:
//   - y, u, v: the color.
func toRGB(y, u, v int) uint32 {
	scaled := y * 19077 >> 8
	r := clip((scaled + v*26149>>8 - 14234) >> 6)
	g := clip((scaled - u*6419>>8 - v*13320>>8 + 8708) >> 6)
	b := clip((scaled + u*33050>>8 - 17685) >> 6)
	return uint32(r)<<16 | uint32(g)<<8 | uint32(b)
}
