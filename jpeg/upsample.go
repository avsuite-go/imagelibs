// Ported to Go from libjpeg-turbo 3.2.2: src/jdsample.c
//
// Copyright (C) 1991-1996, Thomas G. Lane.
// Copyright 2009 Pierre Ossman <ossman@cendio.se> for Cendio AB
// Copyright (C) 2010, 2015-2016, 2022, 2024-2026, D. R. Commander.
// Copyright (C) 2015, Google, Inc.
// Copyright (C) 2019-2020, Arm Limited.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// upsampler gives the rows of a component with the full resolution.
type upsampler[S sample] interface {
	// row returns row y of the output. The result is valid until the next call.
	row(y int) []S
}

// newUpsampler selects the upsampler for a component. The second result tells if it needs rows of the adjacent iMCU
// rows.
//
// Parameters: d is the decoder; c is the component; p is the plane that gets the samples of the component.
func newUpsampler[S sample](d *Decoder, c *component, p *plane[S]) (upsampler[S], bool, error) {
	// The size of a group of samples before and after this stage.
	hIn, vIn := c.H*c.idctSize/d.minIDCT, c.V*c.idctSize/d.minIDCT
	smooth := !d.opts.PlainUpsampling && d.minIDCT > 1
	if hIn == d.maxH && vIn == d.maxV {
		return &fullSize[S]{p}, false, nil
	}
	if d.maxH%hIn != 0 || d.maxV%vIn != 0 {
		return nil, false, FormatError("fractional sampling factors are not supported")
	}
	h, v := d.maxH/hIn, d.maxV/vIn
	buf := make([]S, (c.width+1)*h)
	if smooth {
		wide := c.width > 2
		switch {
		case h == 2 && v == 1 && wide:
			return &smoothH2V1[S]{p, buf, c.width}, false, nil
		case h == 1 && v == 2:
			return &smoothH1V2[S]{p, buf, c.width}, true, nil
		case h == 2 && v == 2 && wide:
			return &smoothH2V2[S]{p, buf, c.width}, true, nil
		}
	}
	return &replicator[S]{p, buf, c.width, h, v}, false, nil
}

// fullSize is for a component that already has the full resolution.
type fullSize[S sample] struct{ in *plane[S] }

// row implements upsampler.
func (u *fullSize[S]) row(y int) []S { return u.in.row(y) }

// replicator repeats each sample.
type replicator[S sample] struct {
	in    *plane[S]
	buf   []S
	width int // number of input samples in a row
	h, v  int // horizontal and vertical number of repetitions
}

// row implements upsampler.
func (u *replicator[S]) row(y int) []S {
	in := u.in.row(y / u.v)[:u.width]
	if u.h == 2 {
		out := u.buf[:2*len(in)]
		for x, s := range in {
			out[2*x], out[2*x+1] = s, s
		}
		return u.buf
	}
	for x, s := range in {
		out := u.buf[x*u.h:][:u.h]
		for i := range out {
			out[i] = s
		}
	}
	return u.buf
}

// smoothH2V1 doubles the width. Each output sample is 3/4 of the nearest and 1/4 of the next input sample.
type smoothH2V1[S sample] struct {
	in    *plane[S]
	buf   []S
	width int
}

// row implements upsampler.
func (u *smoothH2V1[S]) row(y int) []S {
	in := u.in.row(y)[:u.width]
	out := u.buf[:2*len(in)]
	n := len(in)
	out[0] = in[0]
	out[1] = S((int(in[0])*3 + int(in[1]) + 2) >> 2)
	// The two rounding values are different. This prevents a systematic error.
	interpolateH2V1(out, in)
	out[2*n-2] = S((int(in[n-1])*3 + int(in[n-2]) + 1) >> 2)
	out[2*n-1] = in[n-1]
	return u.buf
}

// interpolateH2V1 calculates all output samples but the first two and the last two.
//
// Parameters: out gets the samples; in holds the input samples.
func interpolateH2V1[S sample](out, in []S) {
	for x := 1; x < len(in)-1; x++ {
		v := int(in[x]) * 3
		out[2*x] = S((v + int(in[x-1]) + 1) >> 2)
		out[2*x+1] = S((v + int(in[x+1]) + 2) >> 2)
	}
}

// smoothH1V2 doubles the height with the same weights.
type smoothH1V2[S sample] struct {
	in    *plane[S]
	buf   []S
	width int
}

// adjacentRows returns the nearest and the second nearest input row for an output row with double height.
//
// Parameters: p is the plane; y is the number of the output row.
func adjacentRows[S sample](p *plane[S], y int) (near, far []S) {
	near = p.row(y / 2)
	if y&1 == 0 {
		return near, p.row(y/2 - 1)
	}
	return near, p.row(y/2 + 1)
}

// row implements upsampler.
func (u *smoothH1V2[S]) row(y int) []S {
	near, far := adjacentRows(u.in, y)
	near, far = near[:u.width], far[:u.width]
	bias := y&1 + 1
	out := u.buf[:u.width]
	for x := range out {
		out[x] = S((int(near[x])*3 + int(far[x]) + bias) >> 2)
	}
	return u.buf
}

// smoothH2V2 doubles the width and the height with the same weights in both directions.
type smoothH2V2[S sample] struct {
	in    *plane[S]
	buf   []S
	width int
}

// row implements upsampler.
func (u *smoothH2V2[S]) row(y int) []S {
	near, far := adjacentRows(u.in, y)
	near, far = near[:u.width], far[:u.width]
	n := u.width
	out := u.buf[:2*n]
	first := int(near[0])*3 + int(far[0])
	second := int(near[1])*3 + int(far[1])
	out[0] = S((first*4 + 8) >> 4)
	out[1] = S((first*3 + second + 7) >> 4)
	interpolateH2V2(out, near, far)
	last := int(near[n-1])*3 + int(far[n-1])
	before := int(near[n-2])*3 + int(far[n-2])
	out[2*n-2] = S((last*3 + before + 8) >> 4)
	out[2*n-1] = S((last*4 + 7) >> 4)
	return u.buf
}

// interpolateH2V2 calculates all output samples but the first two and the last two.
//
// Parameters: out gets the samples; near and far are the nearest and the second nearest input row.
func interpolateH2V2[S sample](out, near, far []S) {
	last := int(near[0])*3 + int(far[0])
	this := int(near[1])*3 + int(far[1])
	for x := 1; x < len(near)-1; x++ {
		next := int(near[x+1])*3 + int(far[x+1])
		out[2*x] = S((this*3 + last + 8) >> 4)
		out[2*x+1] = S((this*3 + next + 7) >> 4)
		last, this = this, next
	}
}
