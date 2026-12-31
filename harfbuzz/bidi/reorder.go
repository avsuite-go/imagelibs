package bidi

import "slices"

// resetWhitespace gives the level of the paragraph to separators, to the white
// space before them, and to the white space at the end (L1).
//
// classes and levels are those of a paragraph or a line. base is the level of the
// paragraph.
func resetWhitespace(classes []Class, levels []Level, base Level) {
	const whitespace = isolates | removed | 1<<WS
	reset := true
	for i, c := range slices.Backward(classes) {
		switch {
		case separators.has(c):
			reset = true
		case !whitespace.has(c):
			reset = false
		}
		if reset {
			levels[i] = base
		}
	}
}

// Line is a line of a paragraph.
type Line struct {
	Classes   []Class // The class of each character
	Levels    []Level // The level of each character
	Direction Direction
}

// Line returns a line of the paragraph.
//
// start and end select its characters.
func (p *Paragraph) Line(start, end int) Line {
	return Line{p.Classes[start:end], p.Levels[start:end], p.Direction}
}

// ResetEnd gives the level of the paragraph to the white space at the end of the
// line (L1). It changes the field Levels. Call it before Reorder.
func (l Line) ResetEnd() { resetWhitespace(l.Classes, l.Levels, l.Direction.level()) }

// Reorder puts the items of a line in the visual order (L2).
//
// l is the line. items has one item for each character. marksAfterBase tells if a
// mark must stay after its base character (L3).
func Reorder[T any](l Line, items []T, marksAfterBase bool) {
	if marksAfterBase {
		for i := len(l.Levels) - 1; i > 0; i-- {
			if !l.Levels[i].IsRightToLeft() || l.Classes[i] != NSM {
				continue
			}
			// Put the marks in the opposite order. The next step changes it again.
			end, level := i+1, l.Levels[i]
			for i--; i > 0 && l.Levels[i] == level && (l.Classes[i] == NSM || removed.has(l.Classes[i])); i-- {
			}
			if l.Levels[i] != level {
				i++
			}
			slices.Reverse(items[i:end])
		}
	}
	highest := Level(0)
	for _, level := range l.Levels {
		highest = max(highest, level)
	}
	for level := highest; level > 0; level-- {
		for i := 0; i < len(items); i++ {
			if l.Levels[i] < level {
				continue
			}
			end := i + 1
			for end < len(items) && l.Levels[end] >= level {
				end++
			}
			slices.Reverse(items[i:end])
			i = end
		}
	}
}
