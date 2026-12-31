package harfbuzz

// https://developer.apple.com/documentation/coretext/1508745-ctfontcreatewithgraphicsfont
const coretextDefaultFontSize = 12.

func (font *Font) getHTracking(track float32) Position {
	ptem := font.size.Points
	if ptem <= 0. {
		ptem = coretextDefaultFontSize
	}
	tr := font.face.tables.Trak.Horiz.GetTracking(ptem, track)
	return font.x.rounded(tr)
}

func (font *Font) getVTracking(track float32) Position {
	ptem := font.size.Points
	if ptem <= 0. {
		ptem = coretextDefaultFontSize
	}
	tr := font.face.tables.Trak.Vert.GetTracking(ptem, track)
	return font.y.rounded(tr)
}

// track defaults to 0
func (c *aatApplyContext) applyTrak(track float32) {
	ptem := c.font.size.Points
	if ptem <= 0. {
		// https://developer.apple.com/documentation/coretext/1508745-ctfontcreatewithgraphicsfont
		ptem = coretextDefaultFontSize
	}

	buffer := c.buffer
	if buffer.Props.Direction.isHorizontal() {
		advanceToAdd := c.font.getHTracking(track)
		iter, count := buffer.graphemesIterator()
		for start, _ := iter.next(); start < count; start, _ = iter.next() {
			buffer.Pos[start].XAdvance += advanceToAdd
		}

	} else {
		advanceToAdd := c.font.getVTracking(track)
		iter, count := buffer.graphemesIterator()
		for start, _ := iter.next(); start < count; start, _ = iter.next() {
			buffer.Pos[start].YAdvance += advanceToAdd
		}
	}
}
