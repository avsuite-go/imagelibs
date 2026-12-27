// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2010-2011, Kaori Hagihara
// Copyright (c) 2011-2012, Centre National d'Etudes Spatiales (CNES), France
// Copyright (c) 2012, CS Systemes d'Information, France
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/jp2.c

package openjpeg

import "math"

// box writes a box of a JP2 file.
//
// Parameters:
//   - kind: the type of the box.
//   - content: writes the content.
func (w *byteWriter) box(kind int, content func()) {
	start := len(w.data)
	w.uints(4, 0, kind)
	content()
	w.setUint(start, len(w.data)-start, 4)
}

// writeFileHeader writes all boxes before the code stream, and the start of the box for the
// code stream.
//
// Parameters:
//   - w: the output.
//   - img: the picture.
//   - p: the plan.
func writeFileHeader(w *byteWriter, img *Image, p *encodePlan) {
	w.box(boxSignature, func() { w.uint(signature, 4) })
	w.box(boxFileType, func() { w.uints(4, brandJP2, 0, brandJP2) })
	w.box(boxHeader, func() {
		sameDepth := true
		for i := range p.comps {
			sameDepth = sameDepth && p.comps[i].depth() == p.comps[0].depth()
		}
		w.box(boxImage, func() {
			w.uints(4, p.height(), p.width())
			w.uint(len(p.comps), 2)
			depth := 255 // Refer to the next box.
			if sameDepth {
				depth = p.comps[0].depth()
			}
			w.uints(1, depth, 7, 0, 0)
		})
		if !sameDepth {
			w.box(boxBitDepth, func() {
				for i := range p.comps {
					w.uint(p.comps[i].depth(), 1)
				}
			})
		}
		w.box(boxColor, func() {
			if len(img.ICCProfile) > 0 {
				w.uints(1, 2, 0, 0)
				w.data = append(w.data, img.ICCProfile...)
				return
			}
			w.uints(1, 1, 0, 0)
			w.uint(enumeratedColors[img.colorSpace()], 4)
		})
		if channels := img.channelDefinitions(); channels != nil {
			w.box(boxChannels, func() {
				w.uint(len(channels), 2)
				for _, c := range channels {
					w.uints(2, c.component, int(c.kind), c.color)
				}
			})
		}
	})
	w.uints(4, 0, boxStream)
}

// finishFile sets the size of the box for the code stream.
//
// Parameters:
//   - w: the output.
//   - start: position of the code stream.
func finishFile(w *byteWriter, start int) {
	n := len(w.data) - start + 8
	if n > math.MaxUint32 {
		n = 0 // The box goes until the end of the file.
	}
	w.setUint(start-8, n, 4)
}

// colorSpace gives the color space for the file. If the picture has none, the number of
// components selects it.
func (img *Image) colorSpace() ColorSpace {
	if _, ok := enumeratedColors[img.ColorSpace]; ok {
		return img.ColorSpace
	}
	if len(img.Components) < 3 {
		return ColorGray
	}
	return ColorSRGB
}

// channelDefinitions tells what each component is. The result is nil if the file does not
// need this data: there is no component for the opacity, or the color components are not the
// first ones.
func (img *Image) channelDefinitions() []channelDefinition {
	colors := 3
	switch img.colorSpace() {
	case ColorGray:
		colors = 1
	case ColorCMYK:
		colors = 4
	}
	hasOpacity := false
	var out []channelDefinition
	for i := range img.Components {
		d := channelDefinition{component: i, kind: img.Components[i].Kind}
		switch d.kind {
		case ChannelOpacity, ChannelPremultipliedAlpha:
			if i < colors {
				return nil
			}
			hasOpacity = true // The color 0 means the full picture.
		default:
			if d.kind = ChannelColor; i < colors {
				d.color = i + 1
			} else {
				d.kind, d.color = ChannelUnspecified, 65535
			}
		}
		out = append(out, d)
	}
	if !hasOpacity || len(out) <= colors {
		return nil
	}
	return out
}
