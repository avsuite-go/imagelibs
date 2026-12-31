// Package bidi puts text with different directions in the visual order.
//
// It has the Unicode Bidirectional Algorithm (UAX #9) and the presentation forms
// of the Arabic letters. The results are equal to those of the library FriBidi, but
// the package does not contain code of FriBidi.
package bidi

import "slices"

// Level is the embedding level of a character. The direction of an odd level is
// from right to left.
type Level uint8

const maxLevel Level = 125

// IsRightToLeft tells if the direction of the level is from right to left.
func (l Level) IsRightToLeft() bool { return l&1 != 0 }

// class returns the strong class for the direction of the level.
func (l Level) class() Class { return Class(l & 1) }

// Direction is the direction of a paragraph.
type Direction uint8

const (
	Automatic Direction = iota // The first strong character gives the direction
	LeftToRight
	RightToLeft
)

// level returns the level of a paragraph with this direction.
func (d Direction) level() Level {
	if d == RightToLeft {
		return 1
	}
	return 0
}

// Paragraph finds the levels of the characters of a paragraph. The zero value is
// ready for use. A program can use one value for many paragraphs, which saves
// memory. It is not safe for use by two goroutines at the same time.
type Paragraph struct {
	Direction Direction // The direction, or Automatic if the paragraph has no strong character
	Classes   []Class   // The class of each character
	Levels    []Level   // The level of each character

	separator int     // The index of the first paragraph separator, or the number of characters
	initial   []Class // The classes after the rules X1 to X8
	classes   []Class // The classes that the rules change
	explicit  []Level // The level of each character after the rules X1 to X8
	matches   []int32 // The index of the PDI of each isolate, or of the isolate of each PDI, or -1
	next      []int32 // The next character of the isolating run sequence, or -1
	starts    []int32 // The first character of each isolating run sequence
	run       []int32 // The characters of one isolating run sequence
	open      []openBracket
	pairs     []bracketPair
}

// status is one item of the stack for explicit levels.
type status struct {
	level    Level
	override Class // L, R or ON
	isolate  bool
}

// Analyze finds the levels of a paragraph.
//
// text is the paragraph. direction is its direction. brackets tells if the two
// brackets of a pair get the same direction (rule N0).
func (p *Paragraph) Analyze(text []rune, direction Direction, brackets bool) {
	n := len(text)
	p.Classes = slices.Grow(p.Classes[:0], n)[:n]
	p.Levels = slices.Grow(p.Levels[:0], n)[:n]
	for i, r := range text {
		p.Classes[i] = ClassOf(r)
	}
	p.matchIsolates()
	p.Direction = direction
	if direction == Automatic {
		p.Direction = p.firstStrong(0, n)
	}
	base := p.Direction.level()

	p.explicitLevels(base)
	p.explicit = append(p.explicit[:0], p.Levels...)
	p.initial = append(p.initial[:0], p.classes...)
	p.resolveSequences(text, base, brackets)

	resetWhitespace(p.Classes, p.Levels, base)
}

// matchIsolates finds the PDI of each isolate (BD9).
func (p *Paragraph) matchIsolates() {
	p.matches = slices.Grow(p.matches[:0], len(p.Classes))[:len(p.Classes)]
	open := p.run[:0]
	for i, c := range p.Classes {
		p.matches[i] = -1
		switch {
		case initiators.has(c):
			open = append(open, int32(i))
		case c == PDI && len(open) > 0:
			start := open[len(open)-1]
			open = open[:len(open)-1]
			p.matches[i], p.matches[start] = start, int32(i)
		case c == B:
			open = open[:0]
		}
	}
	p.run = open[:0]
}

// firstStrong returns the direction of the first strong character (P2 and P3).
//
// start and end select a part of the paragraph.
func (p *Paragraph) firstStrong(start, end int) Direction {
	for i := start; i < end; i++ {
		switch c := p.Classes[i]; {
		case c == L:
			return LeftToRight
		case c == R || c == AL:
			return RightToLeft
		case initiators.has(c):
			if p.matches[i] < 0 {
				return Automatic
			}
			i = int(p.matches[i])
		}
	}
	return Automatic
}

// isolateDirection returns the direction of the first strong character after an
// isolate (X5c). The library FriBidi does not stop at the end of the isolate if there
// is an isolate after it that contains a strong character.
//
// i is the index of the isolate.
func (p *Paragraph) isolateDirection(i int) Direction {
	depth := 0
	for _, c := range p.Classes[i+1:] {
		switch {
		case initiators.has(c):
			depth++
		case c == PDI:
			depth--
		case depth == 0 && c == L:
			return LeftToRight
		case depth == 0 && (c == R || c == AL):
			return RightToLeft
		}
	}
	return Automatic
}

// explicitLevels applies the rules X1 to X8.
//
// base is the level of the paragraph.
func (p *Paragraph) explicitLevels(base Level) {
	p.classes = append(p.classes[:0], p.Classes...)
	p.separator = len(p.Classes)
	var stack [maxLevel + 2]status
	stack[0] = status{base, ON, false}
	top, overflowIsolates, overflowEmbeddings, validIsolates := 0, 0, 0, 0

	// push adds an item to the stack if its level is not too high.
	push := func(rightToLeft bool, override Class, isolate bool) bool {
		level := (stack[top].level + 2) &^ 1
		if rightToLeft {
			level = (stack[top].level + 1) | 1
		}
		if level > maxLevel || overflowIsolates > 0 || overflowEmbeddings > 0 {
			return false
		}
		top++
		stack[top] = status{level, override, isolate}
		return true
	}

	for i, c := range p.Classes {
		p.Levels[i] = stack[top].level
		switch c {
		case LRE, RLE, LRO, RLO:
			override := ON
			switch c {
			case LRO:
				override = L
			case RLO:
				override = R
			}
			if !push(c == RLE || c == RLO, override, false) && overflowIsolates == 0 {
				overflowEmbeddings++
			}
		case PDF:
			switch {
			case overflowIsolates > 0:
			case overflowEmbeddings > 0:
				overflowEmbeddings--
			case !stack[top].isolate && top > 0:
				top--
			}
		case LRI, RLI, FSI:
			if stack[top].override != ON {
				p.classes[i] = stack[top].override
			}
			rightToLeft := c == RLI
			if c == FSI {
				rightToLeft = p.isolateDirection(i) == RightToLeft
			}
			if push(rightToLeft, ON, true) {
				validIsolates++
			} else {
				overflowIsolates++
			}
		case PDI:
			if overflowIsolates > 0 {
				overflowIsolates--
			} else if validIsolates > 0 {
				overflowEmbeddings = 0
				for !stack[top].isolate {
					top--
				}
				top--
				validIsolates--
			}
			p.Levels[i] = stack[top].level
			if p.matches[i] < 0 {
				p.classes[i] = ON
			} else if stack[top].override != ON {
				p.classes[i] = stack[top].override
			}
		case B:
			// The library FriBidi does not start a new paragraph here. The level
			// of all other characters is zero.
			clear(p.Levels[i:])
			p.separator = i
			return
		case BN:
		default:
			if stack[top].override != ON {
				p.classes[i] = stack[top].override
			}
		}
	}
}

// resolveSequences applies the rules X9 and X10, and calls the other rules for each
// isolating run sequence.
//
// The parameters are those of Analyze. base is the level of the paragraph.
func (p *Paragraph) resolveSequences(text []rune, base Level, brackets bool) {
	n := len(text)
	p.next = slices.Grow(p.next[:0], n)[:n]
	p.starts = p.starts[:0]
	previous := -1 // The last character that is not removed
	for i, c := range p.Classes {
		p.next[i] = -1
		if removed.has(c) {
			continue
		}
		switch start := p.matches[i]; {
		case previous >= 0 && p.Levels[previous] == p.Levels[i]:
			p.next[previous] = int32(i)
		case c == PDI && start >= 0 && p.next[start] < 0:
			p.next[start] = int32(i)
		default:
			p.starts = append(p.starts, int32(i))
		}
		previous = i
	}
	for _, start := range p.starts {
		p.run = p.run[:0]
		for i := start; i >= 0; i = p.next[i] {
			p.run = append(p.run, i)
		}
		p.resolveSequence(text, base, brackets)
	}

	// The removed characters get the level of the character before them.
	level := base
	for i, c := range p.Classes {
		if removed.has(c) {
			if i > p.separator {
				level = 0
			}
			p.Levels[i] = level
		}
		level = p.Levels[i]
	}
}
