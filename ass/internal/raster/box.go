// Ported from libass 0.17.5: ass_bitmap.c and c_be_blur.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>
// Copyright (C) 2011-2014 Yu Zhuohuang <yuzhuohuang@qq.com>

package raster

// boxBlur is a filter with the weights 1, 2 and 1 in the two directions.
type boxBlur struct {
	row    []uint16 // The current row after the horizontal filter.
	pixels []uint16 // The previous row after the horizontal filter.
	sums   []uint16 // The sums of the previous two rows.
}

// filterRow applies the horizontal filter.
//
// Parameters:
//   - out: receives the result.
//   - in: the row of the bitmap.
func filterRow(out []uint16, in []byte) {
	out = out[:len(in)]
	sum := uint16(in[0]) // The sum of the previous pixel and the current one.
	for x, next := range in[1:] {
		pair := uint16(in[x]) + uint16(next)
		out[x] = sum + pair
		sum = pair
	}
	out[len(in)-1] = sum + uint16(in[len(in)-1])
}

// apply filters a bitmap once.
func (f *boxBlur) apply(b *Bitmap) {
	filterRow(f.pixels, b.row(0))
	copy(f.sums, f.pixels)
	for y := 1; y < b.Height; y++ {
		filterRow(f.row, b.row(y))
		above := b.row(y - 1)
		row, pixels, sums := f.row[:len(above)], f.pixels[:len(above)], f.sums[:len(above)]
		for x, v := range row {
			sum := pixels[x] + v
			above[x] = byte((sums[x] + sum) >> 4)
			pixels[x], sums[x] = v, sum
		}
	}
	for x, row := 0, b.row(b.Height-1); x < len(row); x++ {
		row[x] = byte((f.sums[x] + f.pixels[x]) >> 4)
	}
}

// BoxBlur makes the bitmap less sharp. There must be some empty pixels at its edges.
//
// Parameters:
//   - count: the number of times to use the filter.
func (b *Bitmap) BoxBlur(count int) {
	if count <= 0 || len(b.Pix) == 0 {
		return
	}
	f := &boxBlur{make([]uint16, b.Width), make([]uint16, b.Width), make([]uint16, b.Width)}
	if count > 1 {
		// All passes but the last one use values from 0 to 64, as other programs do.
		for i, v := range b.Pix {
			b.Pix[i] = (v>>1 + 1) >> 1
		}
		for range count - 1 {
			f.apply(b)
		}
		for i, v := range b.Pix {
			if b.Pix[i] = v << 2; v > 32 {
				b.Pix[i]--
			}
		}
	}
	f.apply(b)
}
