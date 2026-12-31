package bidi

import (
	"cmp"
	"slices"
)

// maxOpenBrackets is the size of the stack in the definition BD16.
const maxOpenBrackets = 63

// openBracket is an opening bracket without a closing bracket.
type openBracket struct {
	closing  rune
	position int
}

// bracketPair has the positions of two brackets in the isolating run sequence.
type bracketPair struct{ first, last int }

// resolveSequence applies the rules W1 to W7, N0 to N2, I1 and I2 to the isolating
// run sequence in p.run.
//
// The parameters are those of Analyze. base is the level of the paragraph.
func (p *Paragraph) resolveSequence(text []rune, base Level, brackets bool) {
	level := p.Levels[p.run[0]]
	before := max(level, p.neighbour(int(p.run[0]), -1, base)).class()
	last := p.run[len(p.run)-1]
	after := base
	if !initiators.has(p.Classes[last]) {
		after = p.neighbour(int(last), 1, base)
	}
	afterClass := max(level, after).class()

	p.resolveWeak(before)
	if brackets {
		p.resolveBrackets(text, level.class(), p.context(int(p.run[0]), level.class()))
	}
	p.resolveNeutral(level.class(), before, afterClass)
	for _, i := range p.run {
		switch c := p.classes[i]; {
		case c == L:
			p.Levels[i] = level + level&1
		case c == R:
			p.Levels[i] = level | 1
		default: // The numbers EN and AN
			p.Levels[i] = (level + 2) &^ 1
		}
	}
}

// neighbour returns the level of the character near another one. It is the level
// of the paragraph if there is no such character.
//
// i is the index of the other character. step is -1 for the character before it or
// 1 for the character after it. base is the level of the paragraph.
func (p *Paragraph) neighbour(i, step int, base Level) Level {
	for i += step; i >= 0 && i < len(p.Classes); i += step {
		if !removed.has(p.Classes[i]) {
			return p.explicit[i]
		}
	}
	if p.separator < len(p.Classes) {
		return 0
	}
	return base
}

// context returns the class of the last strong character before a sequence, for the
// rule N0. The library FriBidi also uses the text before the sequence, if it is in
// the same isolate.
//
// i is the index of the first character of the sequence. embedding is the class of
// its level, which is the result if there is no strong character.
func (p *Paragraph) context(i int, embedding Class) Class {
	for i--; i >= 0; i-- {
		switch c := p.initial[i]; {
		case initiators.has(p.Classes[i]):
			return embedding
		case p.Classes[i] == PDI && p.matches[i] >= 0:
			i = int(p.matches[i])
		case strong.has(c) || c == EN || c == AN:
			class, _ := strongClass(p.classes[i])
			return class
		}
	}
	return embedding
}

// resolveWeak applies the rules W1 to W7.
//
// before is the class at the start of the sequence.
func (p *Paragraph) resolveWeak(before Class) {
	previous := before // The class of the character before, after the rule W1
	lastStrong := before
	for _, i := range p.run {
		c := p.classes[i]
		if c == NSM { // W1
			c = previous
			if isolates.has(c) {
				c = ON
			}
			if strong.has(c) {
				p.initial[i] = c
			}
		}
		previous = c
		switch {
		case strong.has(c):
			lastStrong = c
			if c == AL { // W3
				c = R
			}
		case c == EN && lastStrong == AL: // W2
			c = AN
		}
		p.classes[i] = c
	}

	n := len(p.run)
	for k := 1; k+1 < n; k++ { // W4
		left, right := p.classes[p.run[k-1]], p.classes[p.run[k+1]]
		c := p.classes[p.run[k]]
		if left == right && (left == EN && (c == ES || c == CS) || left == AN && c == CS) {
			p.classes[p.run[k]] = left
		}
	}
	for k := 0; k < n; k++ {
		switch p.classes[p.run[k]] {
		case ES, CS: // W6
			p.classes[p.run[k]] = ON
		case ET: // W5
			end := k + 1
			for end < n && p.classes[p.run[end]] == ET {
				end++
			}
			replacement := ON
			if k > 0 && p.classes[p.run[k-1]] == EN || end < n && p.classes[p.run[end]] == EN {
				replacement = EN
			}
			for ; k < end; k++ {
				p.classes[p.run[k]] = replacement
			}
			k--
		}
	}
	lastStrong = before
	for _, i := range p.run { // W7
		switch c := p.classes[i]; {
		case c == L || c == R:
			lastStrong = c
		case c == EN && lastStrong == L:
			p.classes[i] = L
		}
	}
}

// strongClass returns the class for the rules N0 to N2. Numbers are the same as R.
// The result is false if the class c is neutral.
func strongClass(c Class) (Class, bool) {
	switch c {
	case L:
		return L, true
	case R, EN, AN:
		return R, true
	}
	return c, false
}

// findPairs finds the pairs of brackets (BD16). The result is in p.pairs.
func (p *Paragraph) findPairs(text []rune) {
	p.open, p.pairs = p.open[:0], p.pairs[:0]
	for position, i := range p.run {
		if p.classes[i] != ON || p.Classes[i] != ON {
			continue
		}
		closing := brackets[text[i]]
		if closing == 0 || p.afterNeutralMark(position) {
			continue
		}
		if closing > 0 {
			if len(p.open) == maxOpenBrackets {
				p.pairs = p.pairs[:0]
				return
			}
			p.open = append(p.open, openBracket{closing, position})
			continue
		}
		for k := len(p.open) - 1; k >= 0; k-- {
			if p.open[k].closing == -closing {
				p.pairs = append(p.pairs, bracketPair{p.open[k].position, position})
				p.open = p.open[:k]
				break
			}
		}
	}
	slices.SortFunc(p.pairs, func(a, b bracketPair) int { return cmp.Compare(a.first, b.first) })
}

// afterNeutralMark tells if the character before a position is a mark with a
// neutral class. The library FriBidi uses such a mark and the neutral characters
// after it as one item. Thus it ignores a bracket after the mark.
//
// position is the position in the sequence.
func (p *Paragraph) afterNeutralMark(position int) bool {
	k := position - 1
	for k >= 0 && p.initial[p.run[k]] == NSM {
		k--
	}
	return k >= 0 && k < position-1 && p.initial[p.run[k]] == ON
}

// resolveBrackets applies the rule N0.
//
// text is the paragraph. embedding is the class of the level of the sequence.
// context is the last strong class before it.
func (p *Paragraph) resolveBrackets(text []rune, embedding, context Class) {
	p.findPairs(text)
	next := 0 // The variable context is for the text before this position
	for _, pair := range p.pairs {
		for ; next < pair.first; next++ {
			if c, ok := strongClass(p.classes[p.run[next]]); ok {
				context = c
			}
		}
		found := ON
		for _, i := range p.run[pair.first+1 : pair.last] {
			if c, ok := strongClass(p.classes[i]); ok {
				found = c
				if c == embedding {
					break
				}
			}
		}
		if found == ON {
			continue
		}
		if found != embedding && context != found {
			found = embedding
		}
		p.setBracket(text, pair.first, found)
		p.setBracket(text, pair.last, found)
	}
}

// setBracket changes the class of a bracket and of the marks after it. The library
// FriBidi also changes the neutral characters after these marks.
//
// text is the paragraph. position is the position of the bracket. c is the class.
func (p *Paragraph) setBracket(text []rune, position int, c Class) {
	p.classes[p.run[position]] = c
	p.initial[p.run[position]] = c // The function context needs it
	for k := position + 1; k < len(p.run); k++ {
		i, previous := p.run[k], p.run[k-1]
		if p.initial[i] == NSM {
			p.classes[i] = c
			continue
		}
		afterMark := p.initial[previous] == NSM
		if k == position+1 || p.initial[i] != ON || !afterMark && (brackets[text[i]] != 0 || brackets[text[previous]] != 0) {
			break
		}
		p.classes[i] = c
	}
}

// resolveNeutral applies the rules N1 and N2.
//
// embedding is the class of the level of the sequence. before and after are the
// classes at its start and its end.
func (p *Paragraph) resolveNeutral(embedding, before, after Class) {
	left := before
	for k := 0; k < len(p.run); k++ {
		if c, ok := strongClass(p.classes[p.run[k]]); ok {
			left = c
			continue
		}
		end, right := k+1, after
		for ; end < len(p.run); end++ {
			if c, ok := strongClass(p.classes[p.run[end]]); ok {
				right = c
				break
			}
		}
		replacement := embedding
		if left == right {
			replacement = left
		}
		for ; k < end; k++ {
			p.classes[p.run[k]] = replacement
		}
		k--
	}
}
