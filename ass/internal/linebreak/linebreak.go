// Package linebreak finds the positions at which a line of text can end. It obeys the
// annex 14 of the Unicode Standard, with the data of Unicode 15.
//
// The package is a port of the C library libunibreak.
package linebreak

import (
	"slices"
	"strings"
)

// Break tells if a line can end after a character.
type Break uint8

const (
	Must    Break = iota // A new line must start.
	Allowed              // A new line can start.
	No                   // A new line cannot start.
	End                  // The character is the last one.
)

// class is the property of a character that the rules use.
type class uint8

const (
	unknown class = iota // There is no character.

	// These classes are in the table actions.
	op  // Opening punctuation
	cl  // Closing punctuation
	cp  // Closing parenthesis
	qu  // Quotation
	gl  // Glue
	ns  // Character that cannot start a line
	ex  // Exclamation
	sy  // Symbol with a possible break after it
	is  // Separator in a number
	pr  // Prefix of a number
	po  // Suffix of a number
	nu  // Digit
	al  // Letter
	hl  // Hebrew letter
	id  // Ideograph
	in  // Character that stays with its neighbors
	hy  // Hyphen
	ba  // Break after
	bb  // Break before
	b2  // Break on the two sides
	zw  // Space without a width
	cm  // Mark
	wj  // Character that connects words
	h2  // Korean syllable without a last consonant
	h3  // Korean syllable with a last consonant
	jl  // First consonant
	jv  // Vowel
	jt  // Last consonant
	ri  // Half of a flag
	eb  // Emoji with variants
	em  // Variant of an emoji
	zwj // Character that connects two characters
	cb  // Object

	ai // Letter or ideograph
	bk // End of a line
	cj // Small Japanese letter
	cr // Carriage return
	lf // Line feed
	nl // Next line
	sa // Letter of a script without spaces
	sg // Surrogate
	space
	xx // No data

	sp = space
)

// languageClass is a character whose class depends on the language.
type languageClass struct {
	char  rune
	class class
}

// These quotation marks open or close a quotation.
var (
	guillemets = []languageClass{{'«', op}, {'»', cl}, {'‘', op}, {'“', op}, {'”', cl}, {'‹', op}, {'›', cl}}

	languages = map[string][]languageClass{
		"en": {{'‘', op}, {'“', op}, {'”', cl}},
		"de": {{'«', cl}, {'»', op}, {'‘', cl}, {'’', gl}, {'“', cl}, {'‹', cl}, {'›', op}},
		"es": guillemets,
		"fr": guillemets,
		"ru": {{'«', op}, {'»', cl}, {'“', cl}},
		"zh": {{'‘', op}, {'’', cl}, {'“', op}, {'”', cl}},
	}
)

// breaker has the state of the algorithm between two characters.
type breaker struct {
	special   []languageClass
	ambiguous class // The replacement for the class ai.
	small     class // The replacement for the class cj.

	current, next, last class
	nextWide, lastWide  bool // The character is as wide as it is high.
	afterJoiner         bool // The rule LB8a applies.
	afterHebrew         bool // The rule LB21a applies.
	indicators          int  // The number of flag halves.
}

// classOf returns the class of a character.
func (b *breaker) classOf(char rune) class {
	for _, s := range b.special {
		if s.char == char {
			return s.class
		}
	}
	i, _ := slices.BinarySearchFunc(classes[:], char, func(r classRange, char rune) int { return int(r.last) - int(char) })
	return classes[i].class
}

// resolve replaces a class that is not in the table actions.
func (b *breaker) resolve(c class) class {
	switch c {
	case ai:
		return b.ambiguous
	case cj:
		return b.small
	case sa, sg, xx:
		return al
	}
	return c
}

// isWide tells if a character is as wide as it is high.
func isWide(char rune) bool {
	i, _ := slices.BinarySearchFunc(wide[:], char, func(r [2]rune, char rune) int { return int(r[1]) - int(char) })
	return i < len(wide) && wide[i][0] <= char
}

// startLine sets the state for the first character of a line.
//
// Parameters:
//   - c: the class of the character.
func (b *breaker) startLine(c class) {
	b.current, b.next = c, c
	switch c {
	case lf, nl:
		b.current = bk
	case space:
		b.current = wj
	}
}

// mustBreak tells if a new line must start after the current character.
func (b *breaker) mustBreak() bool { return b.current == bk || b.current == cr && b.next != lf }

// advance goes to the next character. It returns the break before this character.
func (b *breaker) advance(char rune) Break {
	switch b.last { // LB9: a mark has the class of the character before it.
	case bk, cr, lf, nl, space, zw, unknown:
		b.last = b.next
	default:
		if b.next != cm && b.next != zwj {
			b.last = b.next
		}
	}
	if b.last == cm || b.last == zwj { // LB10
		b.last = al
	}
	b.next = b.classOf(char)
	b.lastWide, b.nextWide = b.nextWide, isWide(char)

	result := No
	switch {
	case b.mustBreak(): // LB4 and LB5
		result = Must
		b.startLine(b.resolve(b.next))
	case b.next == space: // LB7
	case b.next == bk || b.next == lf || b.next == nl: // LB6
		b.current = bk
	case b.next == cr:
		b.current = cr
	default:
		b.next = b.resolve(b.next)
		result = b.lookUp()
	}
	b.afterJoiner = b.next == zwj
	return result
}

// lookUp finds the break with the table actions.
func (b *breaker) lookUp() Break {
	result := No
	switch action := actions[b.current-1][b.next-1]; action {
	case '-':
		result = Allowed
	case 's':
		if b.last == space {
			result = Allowed
		}
	case 'm', 'x':
		if b.last != space {
			return No // The mark becomes a part of the current character.
		}
		if action == 'm' {
			result = Allowed
		}
	}
	if b.afterJoiner { // LB8a
		result = No
	}
	if b.afterHebrew && (b.current == hy || b.current == ba) { // LB21a
		result = No
		b.afterHebrew = false
	} else {
		b.afterHebrew = b.current == hl
	}

	word := func(c class) bool { return c == al || c == hl || c == nu }
	switch {
	case word(b.last) && b.next == op && !b.nextWide, b.last == cp && !b.lastWide && word(b.next): // LB30
		result = No
	case b.current == ri: // LB30a
		b.indicators++
		if b.indicators == 2 && b.next == ri {
			result = Allowed
			b.indicators = 0
		}
	default:
		b.indicators = 0
	}
	b.current = b.next
	return result
}

// Find returns the break after each character of a text.
//
// Parameters:
//   - text: the text.
//   - language: a code such as "en". It can be empty. The suffix "-strict" does not
//     permit a break before small Japanese letters.
func Find(text []rune, language string) []Break {
	breaks := make([]Break, len(text))
	if len(text) == 0 {
		return breaks
	}
	code := language[:min(2, len(language))]
	b := &breaker{special: languages[code], ambiguous: al, small: id}
	if code == "zh" || code == "ja" || code == "ko" {
		b.ambiguous = id
	}
	if strings.HasSuffix(language, "-strict") {
		b.small = ns
	}
	first := b.classOf(text[0])
	b.afterJoiner = first == zwj
	b.startLine(b.resolve(first))
	for i, char := range text[1:] {
		breaks[i] = b.advance(char)
	}
	breaks[len(text)-1] = End
	if b.mustBreak() {
		breaks[len(text)-1] = Must
	}
	return breaks
}
