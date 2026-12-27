package jxl

// Orient changes the frame to its orientation for display. Call it only one time for a frame.
//
// Parameters:
//   - orientation: the orientation in the image header, from 1 to 8 as in Exif.
func (f *Frame) Orient(orientation int) {
	if orientation <= 1 {
		return
	}
	f.Materialize()
	// The color planes of a gray frame are the same plane, which must not turn more than one time.
	done := map[*Plane]*Plane{}
	turn := func(p *Plane) *Plane {
		if p == nil {
			return nil
		}
		if done[p] == nil {
			done[p] = p.orient(orientation)
		}
		return done[p]
	}
	for c, p := range f.Color {
		f.Color[c] = turn(p)
	}
	// The canvas can use the slice of the extra channels again, so it must not change.
	extra := make([]*Plane, len(f.EC))
	for i, p := range f.EC {
		extra[i] = turn(p)
	}
	f.EC = extra
	if orientation > 4 {
		f.Width, f.Height = f.Height, f.Width
	}
}

// orient returns a rotated or mirrored copy of the plane. The parameter is the same as for Frame.Orient.
func (p *Plane) orient(orientation int) *Plane {
	// The first pixel of the source, and the steps in it for one pixel to the right and one pixel down in the result.
	last := p.W - 1
	bottom := (p.H - 1) * p.W
	var start, right, down int
	switch orientation {
	case 2:
		start, right, down = last, -1, p.W
	case 3:
		start, right, down = bottom+last, -1, -p.W
	case 4:
		start, right, down = bottom, 1, -p.W
	case 5:
		start, right, down = 0, p.W, 1
	case 6:
		start, right, down = bottom, -p.W, 1
	case 7:
		start, right, down = bottom+last, -p.W, -1
	case 8:
		start, right, down = last, p.W, -1
	}
	result := newPlane(p.W, p.H)
	if orientation > 4 {
		result.W, result.H = p.H, p.W
	}
	ParallelRows(result.H, func(first, end int) {
		for y := first; y < end; y++ {
			from := start + y*down
			for x := range result.Row(y) {
				result.Pix[y*result.W+x] = p.Pix[from]
				from += right
			}
		}
	})
	return result
}
