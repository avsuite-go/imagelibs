// Copyright (C) 1996-2025 by David Turner, Robert Wilhelm, and Werner Lemberg.
// Copyright 2007-2014 Adobe Systems Incorporated.
// Use of this source code is governed by the FreeType Project License in the LICENSE file.
// Ported from src/psaux/psblues.c of FreeType 2.14.3.

package postscript

import "github.com/avsuite-go/imagelibs/freetype/internal/fixed"

// These numbers have the format 16.16.
const (
	emTop      = 880 << 16  // the top of the em box of ideographic fonts
	emBottom   = -120 << 16 // the bottom of the em box
	minCounter = one / 2    // the minimum distance between two hints
	maxBoost   = 39322      // 0.6, the maximum change of the position of a flat edge
)

// zone is a range of heights where many glyphs have an edge.
type zone struct {
	bottom, top int32 // in font units
	flat        int32 // the edge that is not for round shapes
	flatPixel   int32 // the position of the flat edge in pixels
	isBottom    bool  // the zone is for the bottom edges of the glyphs
}

// blues has the zones of a font for one scale.
type blues struct {
	scale             int32
	zones             []zone
	suppressOvershoot bool // round shapes have the same height as flat shapes
	blueShift, fuzz   int32
	hasEmBox          bool // use the em box as hints
	emTop, emBottom   hint
}

// newBlues calculates the zones of a font.
//
// Parameters:
//   - p: the properties of the font.
//   - scale: the vertical scale from font units to pixels.
func newBlues(p *Private, scale int32) *blues {
	b := &blues{scale: scale, blueShift: toFixed(p.BlueShift), fuzz: toFixed(p.BlueFuzz)}
	v := &p.BlueValues
	if p.LanguageGroup == 1 && (v.Count == 0 || v.Count == 4 && v.Edges[0] < emBottom && v.Edges[1] < emBottom &&
		v.Edges[2] > emTop && v.Edges[3] > emTop) {
		b.hasEmBox = true
		b.emBottom = hint{flags: ghostBottom | locked | synthetic, cs: emBottom - 1, scale: scale}
		b.emBottom.ds = round(mul(b.emBottom.cs, scale)) - minCounter
		b.emTop = hint{flags: ghostTop | locked | synthetic, cs: emTop + 1, scale: scale}
		b.emTop.ds = round(mul(b.emTop.cs, scale)) + minCounter
		return b
	}

	maxHeight := int32(0)
	add := func(z *Zones, isBottom func(i int) bool) {
		for i := 0; i < z.Count; i += 2 {
			n := zone{bottom: z.Edges[i], top: z.Edges[i+1], isBottom: isBottom(i)}
			height := n.top - n.bottom
			if height < 0 {
				continue
			}
			maxHeight = max(maxHeight, height)
			n.flat = n.bottom
			if n.isBottom {
				n.flat = n.top
			}
			b.zones = append(b.zones, n)
		}
	}
	add(v, func(i int) bool { return i == 0 })
	add(&p.OtherBlues, func(int) bool { return true })
	for i := range b.zones {
		b.zones[i].useFamily(p, div(one, scale))
	}

	blueScale := int32(fixed.Div(p.BlueScale, 1000<<16))
	if maxHeight > 0 {
		blueScale = min(blueScale, div(one, maxHeight))
	}
	boost := int32(0)
	if scale < blueScale {
		b.suppressOvershoot = true
		boost = min(maxBoost-int32(fixed.MulDiv(maxBoost, int64(scale), int64(blueScale))), 0x7FFF)
	}
	for i := range b.zones {
		z := &b.zones[i]
		if z.isBottom {
			z.flatPixel = round(mul(z.flat, scale) - boost)
		} else {
			z.flatPixel = round(mul(z.flat, scale) + boost)
		}
	}
	return b
}

// useFamily moves the flat edge to the edge of the font family, if the distance is less than one pixel.
//
// Parameters:
//   - p: the properties of the font.
//   - pixel: the size of a pixel in font units.
func (z *zone) useFamily(p *Private, pixel int32) {
	flat, best := z.flat, int32(0x7FFFFFFF)
	try := func(edge int32) bool {
		if d := abs(flat - edge); d < best && d < pixel {
			z.flat, best = edge, d
		}
		return best == 0
	}
	family, other := &p.FamilyBlues, &p.FamilyOtherBlues
	if !z.isBottom {
		for i := 2; i < family.Count && !try(family.Edges[i]); i += 2 {
		}
		return
	}
	for i := 0; i < other.Count && !try(other.Edges[i+1]); i += 2 {
	}
	if family.Count >= 2 {
		try(family.Edges[1])
	}
}

// capture moves the two edges of a stem to a zone, if one of them is in a zone. The result tells if this happened.
func (b *blues) capture(bottom, top *hint) bool {
	for i := range b.zones {
		z := &b.zones[i]
		edge := top
		if z.isBottom {
			edge = bottom
		}
		if z.isBottom && !edge.isBottom() || !z.isBottom && !edge.isTop() ||
			edge.cs < z.bottom-b.fuzz || edge.cs > z.top+b.fuzz {
			continue
		}
		pixel := round(edge.ds)
		switch {
		case b.suppressOvershoot:
			pixel = z.flatPixel
		case z.isBottom && z.top-edge.cs >= b.blueShift:
			pixel = min(pixel, z.flatPixel-one)
		case !z.isBottom && edge.cs-z.bottom >= b.blueShift:
			pixel = max(pixel, z.flatPixel+one)
		}
		move := pixel - edge.ds
		for _, h := range []*hint{bottom, top} {
			if h.valid() {
				h.ds += move
				h.flags |= locked
			}
		}
		return true
	}
	return false
}
