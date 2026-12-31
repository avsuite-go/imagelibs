package bidi

// Fill is the character at the position of a letter that is part of a ligature.
const Fill rune = 0xFEFF

// forms has the characters for the presentation forms of a letter. A form is zero
// if the letter does not have it. The index is a form.
type forms [4]rune

// form is a form of an Arabic letter. It is a set of two bits.
type form uint8

const (
	joinsBefore form = 1 // The letter connects with the letter before it
	joinsAfter  form = 2 // The letter connects with the letter after it
)

// connectsAfter tells if a letter can connect with the letter after it.
func (j joining) connectsAfter() bool {
	return j == dualJoining || j == joinCausing || j == leftJoining
}

// connectsBefore tells if a letter can connect with the letter before it.
func (j joining) connectsBefore() bool {
	return j == dualJoining || j == joinCausing || j == rightJoining
}

// Shape replaces characters with their presentation forms: Arabic letters with
// the form that connects with their neighbours, the letters lam and alef with a
// ligature, and characters such as brackets with their mirror image. It puts the
// character Fill at the position of a letter that is not necessary.
//
// text is a paragraph. The function changes it. levels has the level of each
// character.
func Shape(text []rune, levels []Level) {
	var last letter // The last letter that is not transparent
	last.index = -1
	for i, r := range text {
		class, j := properties(r)
		level := levels[i]
		// A control character is not important for the levels.
		control := removed.has(class)
		if last.index >= 0 && !control && !last.control && level != last.level {
			last.replace(text)
			last.index = -1
		}
		if m, ok := mirrors[r]; ok && level.IsRightToLeft() {
			text[i] = m
		}
		if j == transparent {
			continue
		}
		current := letter{i, 0, j, level, control}
		if last.index < 0 {
			last = current
			continue
		}
		if control {
			level = last.level
		}
		// In text from left to right, the letters have the visual order. Thus the
		// letter before another one has the smaller index only if the direction is
		// from right to left.
		if level.IsRightToLeft() && last.joining.connectsAfter() && j.connectsBefore() {
			last.form |= joinsAfter
			current.form = joinsBefore
		} else if !level.IsRightToLeft() && last.joining.connectsBefore() && j.connectsAfter() {
			last.form |= joinsBefore
			current.form = joinsAfter
		}
		ligature, ok := ligatureForms[[2]rune{text[last.index], r}]
		if ok && current.form == joinsBefore && last.index == i-1 {
			text[i-1], text[i] = Fill, ligature[last.form&joinsBefore]
			current.joining = nonJoining
		} else {
			last.replace(text)
		}
		last = current
	}
	if last.index >= 0 {
		last.replace(text)
	}
}

// letter is a letter of the text and its connections.
type letter struct {
	index   int
	form    form
	joining joining
	level   Level
	control bool // It is a control character
}

// replace replaces the letter with its presentation form.
//
// text is the text.
func (l letter) replace(text []rune) {
	if l.joining == nonJoining {
		return
	}
	if c := letterForms[text[l.index]][l.form]; c != 0 {
		text[l.index] = c
	}
}
