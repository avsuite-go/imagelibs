// Ported from libass 0.17.5: ass_parse.c.
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>

package ass

import (
	"strings"

	"github.com/avsuite-go/imagelibs/ass/internal/cmath"
)

// maxArguments is the largest number of arguments of a tag. Tags with more arguments
// are not correct.
const maxArguments = 7

// argument is the position of an argument in the text.
type argument struct{ start, end int }

// call is a tag with its arguments.
type call struct {
	text      string // The full text of the event. A number can continue after its argument.
	arguments [maxArguments + 1]argument
	count     int
	hasTags   bool    // The last argument contains tags.
	part      float64 // The part of a change that is complete, from 0 to 1.
}

// add adds an argument if it is not empty.
func (a *call) add(start, end int) {
	for end > start && (a.text[end-1] == ' ' || a.text[end-1] == '\t') {
		end--
	}
	if a.count <= maxArguments && end > start {
		a.arguments[a.count] = argument{start, end}
		a.count++
	}
}

// from returns the text from the start of an argument to the end of the event. It
// is empty if there is no such argument.
func (a *call) from(i int) string {
	if i >= a.count {
		return ""
	}
	return a.text[a.arguments[i].start:]
}

// value returns the text of an argument.
func (a *call) value(i int) string { return a.from(i)[:a.arguments[i].end-a.arguments[i].start] }

// number returns an argument as a number.
func (a *call) number(i int) float64 { return parseFloat(a.from(i)) }

// integer returns an argument as a whole number.
func (a *call) integer(i int) int32 { return parseInt32(a.from(i), 10) }

// hexadecimal returns the first argument as a hexadecimal number.
func (a *call) hexadecimal() int32 { return parseInt32(strings.TrimLeft(a.from(0), "&H"), 16) }

// animate changes a value toward the first argument.
func (a *call) animate(v *float64) { a.animateTo(v, a.number(0)) }

// animateTo changes a value.
//
// Parameters:
//   - v: the value.
//   - to: the value at the end of the change.
func (a *call) animateTo(v *float64, to float64) { *v = blend(to, *v, a.part) }

// flag returns the first argument if it is 0 or 1. If not, it returns another value.
//
// Parameters:
//   - fallback: the other value.
func (a *call) flag(fallback int32) int32 {
	if v := a.integer(0); a.count > 0 && (v == 0 || v == 1) {
		return v
	}
	return fallback
}

// tag is a command in the text that changes the style.
type tag struct {
	name  string
	group bool // All arguments must be in parentheses.
	apply func(c *context, a *call)
}

// numberTag makes a tag that changes one number.
//
// Parameters:
//   - name: the name of the tag.
//   - field: returns the number.
//   - fallback: returns the value for a tag without an argument.
func numberTag(name string, field func(*look) *float64, fallback func(*Style) float64) tag {
	return tag{name, false, func(c *context, a *call) {
		if v := field(&c.look); a.count > 0 {
			a.animate(v)
		} else {
			*v = fallback(c.style)
		}
	}}
}

// positive changes a tag so that the numbers cannot become negative.
//
// Parameters:
//   - t: the tag.
//   - fields: return the numbers.
func positive(t tag, fields ...func(*look) *float64) tag {
	apply := t.apply
	t.apply = func(c *context, a *call) {
		apply(c, a)
		for _, field := range fields {
			if v := field(&c.look); a.count > 0 && *v < 0 {
				*v = 0
			}
		}
	}
	return t
}

// both makes a tag that has the function of two other tags.
//
// Parameters:
//   - name: the name of the tag.
//   - first, second: the other tags.
func both(name string, first, second tag) tag {
	return tag{name, false, func(c *context, a *call) {
		first.apply(c, a)
		second.apply(c, a)
	}}
}

// scaleTag makes a tag that changes the size in one direction. The unit of its
// argument is one percent.
//
// Parameters: see [numberTag].
func scaleTag(name string, field func(*look) *float64, fallback func(*Style) float64) tag {
	return positive(tag{name, false, func(c *context, a *call) {
		if v := field(&c.look); a.count > 0 {
			a.animateTo(v, a.number(0)/100)
		} else {
			*v = fallback(c.style)
		}
	}}, field)
}

// styleColors returns the colors of a style in the order of the field colors of look.
func styleColors(s *Style) [4]Color { return [4]Color{s.Primary, s.Secondary, s.Outline, s.Back} }

// colorTag makes a tag that changes a color but not its transparency.
//
// Parameters:
//   - name: the name of the tag.
//   - i: the index of the color.
func colorTag(name string, i int) tag {
	return tag{name, false, func(c *context, a *call) {
		if a.count > 0 {
			c.colors[i].blendColor(reverseColor(a.hexadecimal()), a.part)
		} else {
			c.colors[i].blendColor(styleColors(c.style)[i], 1)
		}
	}}
}

// transparencyTag makes a tag that changes the transparency of colors.
//
// Parameters:
//   - name: the name of the tag.
//   - colors: the indexes of the colors.
func transparencyTag(name string, colors ...int) tag {
	return tag{name, false, func(c *context, a *call) {
		for _, i := range colors {
			if a.count > 0 {
				c.colors[i].blendTransparency(a.hexadecimal(), a.part)
			} else {
				c.colors[i].blendTransparency(int32(styleColors(c.style)[i].Transparency()), 1)
			}
		}
	}}
}

// karaokeTag makes a tag that starts the next word of a song.
//
// Parameters:
//   - name: the name of the tag.
//   - kind: tells how the color changes.
func karaokeTag(name string, kind karaokeKind) tag {
	return tag{name, false, func(c *context, a *call) {
		duration := 100.0
		if a.count > 0 {
			duration = a.number(0)
		}
		c.karaoke.kind = kind
		c.karaoke.delay += c.karaoke.duration
		c.karaoke.duration = toInt32(duration * 10)
	}}
}

// clipTag makes a tag that hides parts of the text.
//
// Parameters:
//   - name: the name of the tag.
//   - inverse: hide the inner part.
func clipTag(name string, inverse bool) tag {
	return tag{name, true, func(c *context, a *call) {
		switch {
		case a.count == len(c.clip):
			for i := range c.clip {
				c.clip[i] = toInt32(blend(float64(a.integer(i)), float64(c.clip[i]), a.part))
			}
			c.inverseClip = inverse
		case c.vectorClip.text == "" && (a.count == 1 || a.count == 2):
			c.vectorClip = vectorClip{text: a.value(a.count - 1), scale: 1, inverse: inverse}
			if a.count == 2 {
				c.vectorClip.scale = a.integer(0)
			}
		}
	}}
}

// These functions return the fields of a look or a style for the tags.
var (
	borderX = func(l *look) *float64 { return &l.borderX }
	borderY = func(l *look) *float64 { return &l.borderY }
	shadowX = func(l *look) *float64 { return &l.shadowX }
	shadowY = func(l *look) *float64 { return &l.shadowY }
	scaleX  = func(l *look) *float64 { return &l.scaleX }
	scaleY  = func(l *look) *float64 { return &l.scaleY }
	rotateZ = func(l *look) *float64 { return &l.rotateZ }

	styleOutline = func(s *Style) float64 { return s.OutlineWidth }
	styleShadow  = func(s *Style) float64 { return s.Shadow }
	styleScaleX  = func(s *Style) float64 { return s.ScaleX }
	styleScaleY  = func(s *Style) float64 { return s.ScaleY }
	styleAngle   = func(s *Style) float64 { return s.Angle }
	zero         = func(*Style) float64 { return 0 }

	borderXTag = positive(numberTag("xbord", borderX, styleOutline), borderX)
	borderYTag = positive(numberTag("ybord", borderY, styleOutline), borderY)
	shadowXTag = numberTag("xshad", shadowX, styleShadow)
	shadowYTag = numberTag("yshad", shadowY, styleShadow)
)

// tags has all tags except \t. The first tag whose name is the start of the text
// applies, thus a long name must be before a short one.
var tags = [...]tag{
	borderXTag,
	borderYTag,
	shadowXTag,
	shadowYTag,
	numberTag("fax", func(l *look) *float64 { return &l.shearX }, zero),
	numberTag("fay", func(l *look) *float64 { return &l.shearY }, zero),
	clipTag("iclip", true),
	{"blur", false, (*context).setBlur},
	scaleTag("fscx", scaleX, styleScaleX),
	scaleTag("fscy", scaleY, styleScaleY),
	{"fsc", false, func(c *context, _ *call) { c.scaleX, c.scaleY = c.style.ScaleX, c.style.ScaleY }},
	numberTag("fsp", func(l *look) *float64 { return &l.spacing }, func(s *Style) float64 { return s.Spacing }),
	{"fs", false, (*context).setFontSize},
	both("bord", borderXTag, borderYTag),
	{"move", true, (*context).move},
	numberTag("frx", func(l *look) *float64 { return &l.rotateX }, zero),
	numberTag("fry", func(l *look) *float64 { return &l.rotateY }, zero),
	numberTag("frz", rotateZ, styleAngle),
	numberTag("fr", rotateZ, styleAngle),
	{"fn", false, (*context).setFamily},
	transparencyTag("alpha", 0, 1, 2, 3),
	{"an", false, func(c *context, a *call) {
		if v := a.integer(0); v >= 1 && v <= 9 {
			c.align(keypadAlignment(v))
		} else {
			c.align(c.style.Alignment)
		}
	}},
	{"a", false, func(c *context, a *call) {
		switch v := a.integer(0); {
		case v < 1 || v > 11:
			c.align(c.style.Alignment)
		case v&3 == 0:
			c.align(AlignTop | AlignLeft) // This value is not permitted, but older programs accept it.
		default:
			c.align(Alignment(v))
		}
	}},
	{"pos", true, func(c *context, a *call) {
		if a.count == 2 {
			c.place(a.number(0), a.number(1))
		}
	}},
	{"fade", true, (*context).setFade},
	{"fad", true, (*context).setFade},
	{"org", true, func(c *context, a *call) {
		if a.count == 2 && !c.hasOrigin {
			c.originX, c.originY = a.number(0), a.number(1)
			c.hasOrigin, c.fixedPlace = true, true
		}
	}},
	{changeTag, true, nil},
	clipTag("clip", false),
	colorTag("c", 0),
	colorTag("1c", 0),
	colorTag("2c", 1),
	colorTag("3c", 2),
	colorTag("4c", 3),
	transparencyTag("1a", 0),
	transparencyTag("2a", 1),
	transparencyTag("3a", 2),
	transparencyTag("4a", 3),
	{"r", false, func(c *context, a *call) {
		if a.count > 0 {
			c.reset(c.track.lookUpStyle(a.value(0)))
		} else {
			c.reset(nil)
		}
	}},
	{"be", false, func(c *context, a *call) {
		const maxBoxBlur = 127
		if a.count == 0 {
			c.boxBlur = 0
			return
		}
		c.boxBlur = min(max(toInt32(blend(a.number(0), float64(c.boxBlur), a.part)+0.5), 0), maxBoxBlur)
	}},
	{"b", false, func(c *context, a *call) {
		c.bold = a.integer(0)
		if a.count == 0 || c.bold != 0 && c.bold != 1 && c.bold < 100 {
			c.bold = c.style.Bold
		}
		c.updateFont()
	}},
	{"i", false, func(c *context, a *call) {
		c.italic = a.flag(c.style.Italic)
		c.updateFont()
	}},
	{"kt", false, func(c *context, a *call) {
		c.karaoke.delay, c.karaoke.duration, c.karaoke.reset = toInt32(a.number(0)*10), 0, true
	}},
	karaokeTag("kf", karaokeSweep),
	karaokeTag("K", karaokeSweep),
	karaokeTag("ko", karaokeOutline),
	karaokeTag("k", karaokeFill),
	positive(both("shad", shadowXTag, shadowYTag), shadowX, shadowY),
	{"s", false, func(c *context, a *call) { c.strikeOut = a.flag(c.style.StrikeOut) != 0 }},
	{"u", false, func(c *context, a *call) { c.underline = a.flag(c.style.Underline) != 0 }},
	{"pbo", false, func(c *context, a *call) { c.baseline = a.number(0) }},
	{"p", false, func(c *context, a *call) { c.drawing = max(a.integer(0), 0) }},
	{"q", false, func(c *context, a *call) {
		if c.wrapStyle = a.integer(0); a.count == 0 || c.wrapStyle < 0 || c.wrapStyle > 3 {
			c.wrapStyle = c.track.WrapStyle
		}
	}},
	{"fe", false, func(c *context, a *call) {
		if c.encoding = a.integer(0); a.count == 0 {
			c.encoding = c.style.Encoding
		}
	}},
}

// changeTag is the name of the tag \t, which contains other tags.
const changeTag = "t"

// setBlur is the tag \blur.
func (c *context) setBlur(a *call) {
	const maxRadius = 100
	if a.count == 0 {
		c.blur = 0
		return
	}
	a.animate(&c.blur)
	c.blur = min(max(c.blur, 0), maxRadius)
}

// setFontSize is the tag \fs. A size with a sign is relative to the current size.
func (c *context) setFontSize(a *call) {
	size := 0.0
	if a.count > 0 {
		size = a.number(0)
		if sign := a.from(0)[0]; sign == '+' || sign == '-' {
			size = c.fontSize * (1 + float64(a.part*size)/10)
		} else {
			size = blend(size, c.fontSize, a.part)
		}
	}
	if size <= 0 {
		size = c.style.FontSize
	}
	c.fontSize = size
}

// setFamily is the tag \fn.
func (c *context) setFamily(a *call) {
	c.family = c.style.FontName
	if a.count > 0 && a.value(0) != "0" {
		c.family = strings.TrimLeft(a.value(0), blanks)
	}
	c.updateFont()
}

// align changes the alignment. Only the first tag of an event has an effect.
func (c *context) align(to Alignment) {
	if !c.hasAlign {
		c.alignment, c.hasAlign = to, true
	}
}

// place gives the event a position. Only the first tag of an event has an effect.
//
// Parameters:
//   - x, y: the position in the coordinate system of the script.
func (c *context) place(x, y float64) {
	if c.motion&motionPlaced == 0 {
		c.positionX, c.positionY = x, y
		c.motion |= motionPlaced
		c.fixedPlace = true
	}
}

// move is the tag \move, which moves the event along a line.
func (c *context) move(a *call) {
	if a.count != 4 && a.count != 6 {
		return
	}
	x1, y1, x2, y2 := a.number(0), a.number(1), a.number(2), a.number(3)
	start, end := a.integer(4), a.integer(5)
	if start > end {
		start, end = end, start
	}
	if start <= 0 && end <= 0 {
		start, end = 0, int32(c.event.Duration)
	}
	part := 0.0
	switch now := int32(c.time()); {
	case now <= start:
	case now >= end:
		part = 1
	default:
		part = float64(now-start) / float64(end-start)
	}
	c.place(float64(part*(x2-x1))+x1, float64(part*(y2-y1))+y1)
}

// setFade is the tag \fade, which changes the transparency during the event. Only the
// first tag of an event has an effect.
func (c *context) setFade(a *call) {
	var levels [3]int32
	var times [4]int32
	switch a.count {
	case 2:
		levels = [3]int32{0xFF, 0, 0xFF}
		times = [4]int32{-1, a.integer(0), a.integer(1), -1}
	case 7:
		for i := range levels {
			levels[i] = a.integer(i)
		}
		for i := range times {
			times[i] = a.integer(i + len(levels))
		}
	default:
		return
	}
	if times[0] == -1 && times[3] == -1 {
		times[0], times[3] = 0, int32(c.event.Duration)
		times[2] = times[3] - times[2]
	}
	if !c.hasFade {
		c.fade, c.hasFade = int(fadeLevel(c.time(), times, levels)), true
	}
}

// fadeLevel returns the transparency at a time.
//
// Parameters:
//   - now: the time.
//   - times: the start and the end of the two changes.
//   - levels: the transparency before, between and after the changes.
func fadeLevel(now int64, times [4]int32, levels [3]int32) int32 {
	between := func(i int) int32 {
		part := float64(int32(now)-times[i]) / float64(times[i+1]-times[i])
		return toInt32(blend(float64(levels[i/2+1]), float64(levels[i/2]), part))
	}
	switch {
	case now < int64(times[0]):
		return levels[0]
	case now < int64(times[1]):
		return between(0)
	case now < int64(times[2]):
		return levels[1]
	case now < int64(times[3]):
		return between(2)
	}
	return levels[2]
}

// change reads the times of the tag \t, and returns the part of the change that is
// complete.
//
// Parameters:
//   - times: the number of arguments before the tags.
func (c *context) change(a *call, times int) float64 {
	start, end, exponent := int32(0), int32(0), 1.0
	switch times {
	case 3:
		start, end, exponent = a.integer(0), a.integer(1), a.number(2)
	case 2:
		start, end = toInt32(a.number(0)), toInt32(a.number(1))
	case 1:
		exponent = a.number(0)
	}
	c.fixedPlace = true
	if end == 0 {
		end = int32(c.event.Duration)
	}
	switch now := int32(c.time()); {
	case now < start:
		return 0
	case now >= end:
		return 1
	default:
		return cmath.Pow(float64(now-start)/float64(end-start), exponent)
	}
}

// lookUpStyle returns the last style with a name, or nil.
func (t *Track) lookUpStyle(name string) *Style {
	for i := len(t.Styles) - 1; i >= 0; i-- {
		if t.Styles[i].Name == name {
			return &t.Styles[i]
		}
	}
	return nil
}

// readArguments reads the arguments in parentheses.
//
// Parameters:
//   - q: the position after the left parenthesis.
//   - end: the end of the tags.
//
// Results: the position after the arguments.
func (a *call) readArguments(q, end int) int {
	s := a.text
	for {
		if q != end {
			for at(s, q) == ' ' || at(s, q) == '\t' {
				q++
			}
		}
		r := q
		for r != end && s[r] != ',' && s[r] != '\\' && s[r] != ')' {
			r++
		}
		if at(s, r) == ',' {
			a.add(q, r)
			q = r + 1
			continue
		}
		if at(s, r) == '\\' {
			// The tags in a tag contain commas, thus they are always the last argument.
			a.hasTags = true
			if i := strings.IndexByte(s[r:end], ')'); i >= 0 {
				r += i
			} else {
				r = end
			}
		}
		a.add(q, r)
		if r != end { // The right parenthesis can be missing.
			r++
		}
		return r
	}
}

// applyTags reads the tags in a pair of braces.
//
// Parameters:
//   - s: the text of the event.
//   - p, end: the start and the end of the tags.
//   - part: the part of the change that is complete.
//   - nested: the tags are in the tag \t.
func (c *context) applyTags(s string, p, end int, part float64, nested bool) {
	for p < end {
		for p != end && s[p] != '\\' {
			p++
		}
		if at(s, p) != '\\' {
			break
		}
		p++
		if p != end {
			for at(s, p) == ' ' || at(s, p) == '\t' {
				p++
			}
		}
		q := p
		for q != end && s[q] != '(' && s[q] != '\\' {
			q++
		}
		if q == p {
			continue
		}
		a := call{text: s, part: part}
		nameEnd := q
		if at(s, q) == '(' {
			q = a.readArguments(q+1, end)
		}
		t := findTag(s[p:])
		if t == nil {
			p = q
			continue
		}
		if !t.group {
			a.add(p+len(t.name), nameEnd)
		}
		if t.name != changeTag {
			t.apply(c, &a)
			p = q
			continue
		}
		p = q
		times := a.count - 1
		changed := c.change(&a, times)
		if nested {
			part = changed
		}
		if times < 0 || times > 3 || !a.hasTags {
			continue
		}
		if last := a.arguments[times]; last.end < end {
			c.applyTags(s, last.start, last.end, changed, true)
		} else {
			// No other tag can follow.
			p, part, nested = last.start, changed, true
		}
	}
}

// findTag returns the tag at the start of a text, or nil.
func findTag(s string) *tag {
	for i := range tags {
		if strings.HasPrefix(s, tags[i].name) {
			return &tags[i]
		}
	}
	return nil
}
