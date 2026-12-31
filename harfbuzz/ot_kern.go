package harfbuzz

import "github.com/avsuite-go/imagelibs/harfbuzz/internal/layout"

// pairKerner gives the correction of the distance between two glyphs.
type pairKerner interface {
	// kernPair returns the correction for a pair of glyphs that follow each other.
	kernPair(left, right GID) Position
}

// tableKerning takes the corrections from a table of the font, in font units.
type tableKerning struct{ layout.SimpleKerns }

func (t tableKerning) kernPair(left, right GID) Position { return Position(t.KernPair(left, right)) }

// fontKerning takes the corrections from the metrics of the font, in the scale of
// the font.
type fontKerning struct{ Metrics }

func (f fontKerning) kernPair(left, right GID) Position { return f.Kerning(left, right) }

func kern(driver pairKerner, crossStream bool, font *Font, buffer *Buffer, kernMask GlyphMask, scale bool) {

	var c otApplyContext

	c.reset(1, font, buffer)
	c.setLookupMask(kernMask)
	c.setLookupProps(uint32(otIgnoreMarks))
	skippyIter := &c.iterInput
	horizontal := buffer.Props.Direction.isHorizontal()
	info := buffer.Info
	pos := buffer.Pos
	for idx := 0; idx < len(pos); {
		if info[idx].Mask&kernMask == 0 {
			idx++
			continue
		}

		skippyIter.resetFast(idx)
		if !skippyIter.next() {
			idx++
			continue
		}

		i := idx
		j := skippyIter.idx

		rawKern := driver.kernPair(info[i].Glyph, info[j].Glyph)
		kern := rawKern

		if rawKern == 0 {
			goto skip
		}

		if horizontal {
			if scale {
				kern = font.x.scaled(int16(rawKern))
			}
			if crossStream {
				pos[j].YOffset = kern
				buffer.scratchFlags |= bsfHasGPOSAttachment
			} else {
				kern1 := kern >> 1
				kern2 := kern - kern1
				pos[i].XAdvance += kern1
				pos[j].XAdvance += kern2
				pos[j].XOffset += kern2
			}
		} else {
			if scale {
				kern = font.y.scaled(int16(rawKern))
			}
			if crossStream {
				pos[j].XOffset = kern
				buffer.scratchFlags |= bsfHasGPOSAttachment
			} else {
				kern1 := kern >> 1
				kern2 := kern - kern1
				pos[i].YAdvance += kern1
				pos[j].YAdvance += kern2
				pos[j].YOffset += kern2
			}
		}

		buffer.unsafeToBreak(i, j+1)

	skip:
		idx = skippyIter.idx
	}
}

// otApplyFallbackKern uses the kerning from the metrics of the font. The shaper
// does this only for horizontal text and if no table of the font did it.
//
// font is the font. buffer has the glyphs.
func (sp *otShapePlan) otApplyFallbackKern(font *Font, buffer *Buffer) {
	if !buffer.Props.Direction.isHorizontal() {
		return
	}
	reverse := buffer.Props.Direction.isBackward()

	if reverse {
		buffer.Reverse()
	}

	kern(fontKerning{font.metrics}, false, font, buffer, sp.kernMask, false)

	if reverse {
		buffer.Reverse()
	}
}
