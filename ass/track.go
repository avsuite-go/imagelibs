// Ported from libass 0.17.5: ass.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>

package ass

import (
	"errors"
	"math"
	"slices"
	"strings"
)

// ErrFormat tells that a text is not a subtitle script.
var ErrFormat = errors.New("ass: the text is not a subtitle script")

// Alignment is the position of a text in the picture. It is a sum of one horizontal
// and one vertical value.
type Alignment int32

const (
	AlignLeft   Alignment = 1
	AlignCenter Alignment = 2
	AlignRight  Alignment = 3
	AlignBottom Alignment = 0
	AlignTop    Alignment = 4
	AlignMiddle Alignment = 8
)

// horizontal returns the horizontal part.
func (a Alignment) horizontal() Alignment { return a & 3 }

// vertical returns the vertical part.
func (a Alignment) vertical() Alignment { return a & 12 }

// keypadAlignment converts the position of a key on a numeric keypad.
//
// Parameters:
//   - key: the number of the key, from 1 to 9.
func keypadAlignment(key int32) Alignment {
	switch {
	case key == math.MinInt32:
		key = 2
	case key < 0:
		key = -key
	}
	result := Alignment((key-1)%3) + 1
	switch {
	case key <= 3:
		return result | AlignBottom
	case key <= 6:
		return result | AlignMiddle
	}
	return result | AlignTop
}

// Style has the properties of a text that the text itself does not change.
type Style struct {
	Name           string
	FontName       string
	FontSize       float64
	Primary        Color // The color of the letters.
	Secondary      Color // The color of the letters before their time in a song.
	Outline        Color // The color of the edge.
	Back           Color // The color of the shadow.
	Bold           int32 // 0, 1, or a weight from 100 to 900.
	Italic         int32 // 0 or 1.
	Underline      int32 // 0 or 1.
	StrikeOut      int32 // 0 or 1.
	ScaleX, ScaleY float64
	Spacing        float64 // The additional distance between two letters.
	Angle          float64 // The rotation in degrees.
	BorderStyle    int32   // 1 for an edge, 3 for a box, or 4 for a box around all lines.
	OutlineWidth   float64
	Shadow         float64 // The distance of the shadow.
	Alignment      Alignment
	MarginL        int32
	MarginR        int32
	MarginV        int32
	Encoding       int32 // -1 finds the direction of each paragraph.
	Blur           float64
	Justify        Alignment // The position of a line in the text. 0 uses Alignment.
}

// Event is a text that is visible for some time.
type Event struct {
	Start    int64 // In milliseconds.
	Duration int64 // In milliseconds.
	Order    int32 // The number of the event in the file.
	Layer    int32
	Style    int // The index in the list Styles.
	Name     string
	MarginL  int32
	MarginR  int32
	MarginV  int32
	Effect   string
	Text     string
}

// Matrix tells how the colors of a script were converted for the video.
type Matrix uint8

const (
	MatrixDefault Matrix = iota // The script has no value.
	MatrixUnknown               // The script has a value that is not known.
	MatrixNone                  // The colors do not need a conversion.
	MatrixBT601TV
	MatrixBT601PC
	MatrixBT709TV
	MatrixBT709PC
	MatrixSMPTE240MTV
	MatrixSMPTE240MPC
	MatrixFCCTV
	MatrixFCCPC
)

// matrices has the names of the values of Matrix.
var matrices = map[string]Matrix{
	"none": MatrixNone, "tv.601": MatrixBT601TV, "pc.601": MatrixBT601PC, "tv.709": MatrixBT709TV, "pc.709": MatrixBT709PC,
	"tv.240m": MatrixSMPTE240MTV, "pc.240m": MatrixSMPTE240MPC, "tv.fcc": MatrixFCCTV, "pc.fcc": MatrixFCCPC,
}

// parseMatrix converts the field "YCbCr Matrix".
func parseMatrix(s string) Matrix {
	s = strings.Trim(s, blanks)
	if s == "" {
		return MatrixDefault
	}
	if m, ok := matrices[lowerASCII(s)]; ok {
		return m
	}
	return MatrixUnknown
}

// Attachment is a font file in a script.
type Attachment struct {
	Name string
	Data []byte
}

// version is the version of the format.
type version uint8

const (
	versionUnknown version = iota
	version4Plus           // Advanced SubStation Alpha
	version4               // SubStation Alpha
)

// section is a part of a script.
type section uint8

const (
	sectionNone section = iota
	sectionInfo
	sectionStyles
	sectionEvents
	sectionFonts
)

// These are the usual lists of fields.
const (
	styleFormat = "Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, " +
		"Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, " +
		"MarginV, Encoding"
	styleFormat4 = "Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, TertiaryColour, BackColour, Bold, Italic, " +
		"BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, AlphaLevel, Encoding"
	eventFormat  = "Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text"
	eventFormat4 = "Marked, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text"
)

// fieldList is the list of the fields in the lines of a section. A script can also
// have an empty list.
type fieldList struct {
	names string
	known bool
}

// Track is a subtitle script.
type Track struct {
	Styles []Style // The first style is always the default one of this package.
	Events []Event
	Fonts  []Attachment

	PlayResX, PlayResY     int // The size of the coordinate system of the script.
	LayoutResX, LayoutResY int // The size of the video that the script was made for.
	WrapStyle              int32
	ScaledBorders          bool // The width of the edges is in units of the coordinate system.
	Kerning                bool
	Language               string // A code with two letters.
	Matrix                 Matrix

	// These functions are not in the original format.
	WrapUnicode  bool // Lines can end at all positions that the rules of Unicode permit.
	PairBrackets bool // The two brackets of a pair have the same direction.
	WholeText    bool // Changes of the style have no effect on the direction of the text.

	version      version
	section      section
	defaultStyle int
	styleFormat  fieldList
	eventFormat  fieldList
	headers      header
	seen         map[int32]bool // The numbers of the events. Refer to isRepeated.
	fontName     string
	fontText     []byte
	inFont       bool
}

// NewTrack reads the start of a script that has no events. Use AddEvent to add the
// events.
//
// Parameters:
//   - text: the script. It can be empty.
//   - overrides: values that replace those of the script, such as "PlayResX=640"
//     or "Default.FontSize=20". A field without the name of a style changes all
//     styles.
func NewTrack(text []byte, overrides []string) *Track {
	t := &Track{
		Styles: []Style{{
			Name: "Default", FontName: "Arial", FontSize: 18,
			Primary: 0xFFFFFF00, Secondary: 0x00FFFF00, Outline: 0, Back: 0x80,
			Bold: 200, ScaleX: 1, ScaleY: 1, BorderStyle: 1, OutlineWidth: 2, Shadow: 3,
			Alignment: AlignBottom | AlignCenter, MarginL: 20, MarginR: 20, MarginV: 20,
		}},
	}
	t.read(string(text))
	if !t.eventFormat.known {
		t.useEventFormat()
	}
	t.override(overrides)
	return t
}

// Parse reads a script.
//
// Parameters:
//   - text: the script, with the encoding UTF-8.
//   - overrides: see [NewTrack].
func Parse(text []byte, overrides []string) (*Track, error) {
	t := NewTrack(text, overrides)
	if t.version == versionUnknown {
		return nil, ErrFormat
	}
	for i := range t.Events {
		t.Events[i].Order = int32(i)
	}
	return t, nil
}

// useEventFormat selects the usual list of fields for the events.
func (t *Track) useEventFormat() {
	t.section, t.eventFormat = sectionEvents, fieldList{eventFormat, true}
	if t.version == version4 {
		t.eventFormat.names = eventFormat4
	}
}

// AddEvent adds an event in the format of a Matroska file. This format has no time,
// and the first two fields are always the number of the event and the layer. The
// function ignores an event with a number that it already got.
//
// Parameters:
//   - text: the event.
//   - start, duration: the time in milliseconds.
func (t *Track) AddEvent(text string, start, duration int64) {
	text, _, _ = strings.Cut(text, "\x00")
	order, ok := nextToken(&text)
	if !ok {
		return
	}
	number, _ := parseInt(order, 10)
	event := Event{Start: start, Order: int32(number)}
	if t.isRepeated(event.Order) {
		return
	}
	layer, ok := nextToken(&text)
	if !ok {
		return
	}
	event.Layer = parseField(layer)
	const unusedFields = 3 // The layer, the start and the end.
	if t.readEvent(&event, text, unusedFields) {
		event.Start, event.Duration = start, duration
		t.Events = append(t.Events, event)
	}
}

// isRepeated tells if there is an event with a number. It also remembers the number.
func (t *Track) isRepeated(order int32) bool {
	const limit = 10 << 23 // The original program does not remember larger numbers, and forgets all after one.
	remember := func(order int32) (known bool) {
		if order < 0 || order >= limit {
			t.seen = nil
			return false
		}
		if t.seen == nil {
			t.seen = map[int32]bool{}
		}
		known = t.seen[order]
		t.seen[order] = true
		return known
	}
	if t.seen == nil {
		for i := range t.Events {
			if remember(t.Events[i].Order); t.seen == nil {
				break
			}
		}
	}
	if t.seen == nil {
		return slices.ContainsFunc(t.Events, func(e Event) bool { return e.Order == order })
	}
	return remember(order)
}

// read reads the lines of a script.
func (t *Track) read(text string) {
	const byteOrderMark = "\uFEFF"
	text, _, _ = strings.Cut(text, "\x00")
	for {
		for {
			rest := strings.TrimPrefix(strings.TrimLeft(text, "\r\n"), byteOrderMark)
			if len(rest) == len(text) {
				break
			}
			text = rest
		}
		if text == "" {
			break
		}
		end := strings.IndexAny(text, "\r\n")
		if end < 0 {
			end = len(text)
		}
		t.readLine(strings.TrimLeft(text[:end], blanks))
		text = text[end:]
	}
	t.endFont() // The format has no mark for the end of a font.
}

// sections has the first line of each section. The version is versionUnknown if the
// line does not give it.
var sections = [...]struct {
	title   string
	section section
	version version
}{
	{"[Script Info]", sectionInfo, versionUnknown},
	{"[V4 Styles]", sectionStyles, version4},
	{"[V4+ Styles]", sectionStyles, version4Plus},
	{"[Events]", sectionEvents, versionUnknown},
	{"[Fonts]", sectionFonts, versionUnknown},
}

// readLine reads one line of a script.
func (t *Track) readLine(line string) {
	for _, s := range sections {
		if hasPrefixFold(line, s.title) {
			t.section = s.section
			if s.version != versionUnknown {
				t.version = s.version
			}
			return
		}
	}
	switch t.section {
	case sectionInfo:
		t.readInfo(line)
	case sectionStyles:
		t.readStyleLine(line)
	case sectionEvents:
		t.readEventLine(line)
	case sectionFonts:
		t.readFontLine(line)
	}
}

// header is a set of fields of the section "Script Info".
type header uint32

const (
	headerPlayResX header = 1 << iota
	headerPlayResY
	headerScaledBorders
	headerScriptType
	headerFFmpeg // A comment tells that FFmpeg wrote the file.
	headerOther
)

// headerFields has the fields of the section "Script Info" that an override can
// change.
var headerFields = [...]struct {
	name string
	flag header
	set  func(t *Track, value string)
}{
	{"PlayResX", headerPlayResX, func(t *Track, v string) { t.PlayResX = int(parseField(v)) }},
	{"PlayResY", headerPlayResY, func(t *Track, v string) { t.PlayResY = int(parseField(v)) }},
	{"LayoutResX", headerOther, func(t *Track, v string) { t.LayoutResX = int(parseField(v)) }},
	{"LayoutResY", headerOther, func(t *Track, v string) { t.LayoutResY = int(parseField(v)) }},
	{"Timer", headerOther, func(*Track, string) {}}, // It has no effect, but it is a field.
	{"WrapStyle", headerOther, func(t *Track, v string) { t.WrapStyle = parseField(v) }},
	{"ScaledBorderAndShadow", headerScaledBorders, func(t *Track, v string) { t.ScaledBorders = parseBool(v) }},
	{"Kerning", headerOther, func(t *Track, v string) { t.Kerning = parseBool(v) }},
	{"YCbCr Matrix", headerOther, func(t *Track, v string) { t.Matrix = parseMatrix(v) }},
}

// readInfo reads one line of the section "Script Info".
func (t *Track) readInfo(line string) {
	if strings.HasPrefix(line, "; Script generated by FFmpeg/Lavc") {
		t.headers |= headerFFmpeg
		return
	}
	name, value, ok := strings.Cut(line, ":")
	if !ok {
		return
	}
	switch name {
	case "Language":
		t.headers |= headerOther
		start := 0
		for isSpace(at(value, start)) {
			start++
		}
		t.Language = value[start:min(start+2, len(value))]
	case "ScriptType":
		t.headers |= headerScriptType
		t.readVersion(value)
	}
	for _, f := range headerFields {
		if name == f.name {
			t.headers |= f.flag
			f.set(t, value)
		}
	}
}

// readVersion reads the version of the format.
func (t *Track) readVersion(value string) {
	const number = "4.00"
	value = strings.TrimRight(value, blanks)
	if len(value) < len(number) {
		return
	}
	version := version4
	if strings.HasSuffix(value, "+") {
		value, version = value[:len(value)-1], version4Plus
	}
	if strings.HasSuffix(value, number) {
		t.version = version
	}
}

// nextToken removes a field from the start of a list and returns it. It returns
// false if the list is empty.
//
// Parameters:
//   - list: the fields, with a comma between two of them.
func nextToken(list *string) (token string, ok bool) {
	s := strings.TrimLeft(*list, blanks)
	if s == "" {
		return "", false
	}
	token, *list, _ = strings.Cut(s, ",")
	return token, true
}

// nextField removes the name of a field from a list. The result has only small
// letters.
//
// Parameters:
//   - format: the names, with a comma between two of them.
func nextField(format *string) (name string, ok bool) {
	name, ok = nextToken(format)
	return lowerASCII(strings.TrimRight(name, blanks)), ok
}

// sameFormat tells if two lists have the same fields.
func sameFormat(a, b string) bool {
	next := func(s *string) (string, bool) {
		token, ok := nextToken(s)
		if token = strings.TrimRight(token, blanks); token == "Actor" {
			token = "Name"
		}
		return token, ok
	}
	for {
		x, moreA := next(&a)
		y, moreB := next(&b)
		if !moreA || !moreB {
			return moreA == moreB
		}
		if !equalFold(x, y) {
			return false
		}
	}
}

// checkFormat makes the size of the edges relative to the coordinate system if a
// list of fields is unusual. Older versions of the original always did this, and
// only they could read such files.
//
// Parameters:
//   - format: the list of the script.
//   - usual, usual4: the usual list for each version.
func (t *Track) checkFormat(format, usual, usual4 string) {
	if t.version != version4Plus {
		usual = usual4
	}
	if t.headers&headerScaledBorders == 0 && !sameFormat(format, usual) {
		t.ScaledBorders = true
	}
}

// styleFields has the fields of a style. The names have only small letters.
var styleFields = map[string]func(s *Style, value string){
	"fontname":        func(s *Style, v string) { s.FontName = v },
	"primarycolour":   func(s *Style, v string) { s.Primary = parseColor(v) },
	"secondarycolour": func(s *Style, v string) { s.Secondary = parseColor(v) },
	"outlinecolour":   func(s *Style, v string) { s.Outline = parseColor(v) },
	"backcolour":      func(s *Style, v string) { s.Back = parseColor(v) },
	"fontsize":        func(s *Style, v string) { s.FontSize = parseFloat(v) },
	"bold":            func(s *Style, v string) { s.Bold = parseField(v) },
	"italic":          func(s *Style, v string) { s.Italic = parseField(v) },
	"underline":       func(s *Style, v string) { s.Underline = parseField(v) },
	"strikeout":       func(s *Style, v string) { s.StrikeOut = parseField(v) },
	"spacing":         func(s *Style, v string) { s.Spacing = parseFloat(v) },
	"angle":           func(s *Style, v string) { s.Angle = parseFloat(v) },
	"borderstyle":     func(s *Style, v string) { s.BorderStyle = parseField(v) },
	"alignment":       func(s *Style, v string) { s.Alignment = Alignment(parseField(v)) },
	"marginl":         func(s *Style, v string) { s.MarginL = parseField(v) },
	"marginr":         func(s *Style, v string) { s.MarginR = parseField(v) },
	"marginv":         func(s *Style, v string) { s.MarginV = parseField(v) },
	"encoding":        func(s *Style, v string) { s.Encoding = parseField(v) },
	"scalex":          func(s *Style, v string) { s.ScaleX = parseFloat(v) },
	"scaley":          func(s *Style, v string) { s.ScaleY = parseFloat(v) },
	"outline":         func(s *Style, v string) { s.OutlineWidth = parseFloat(v) },
	"shadow":          func(s *Style, v string) { s.Shadow = parseFloat(v) },
}

// overrideFields has the additional fields of a style that only an override can
// change.
var overrideFields = map[string]func(s *Style, value string){
	"justify":    func(s *Style, v string) { s.Justify = Alignment(parseField(v)) },
	"blur":       func(s *Style, v string) { s.Blur = parseFloat(v) },
	"alphalevel": func(s *Style, v string) { s.setTransparency(parseField(v), parseField(v)) },
}

// setTransparency changes the transparency of all colors.
//
// Parameters:
//   - front: the value for the letters and the edges.
//   - back: the value for the shadow.
func (s *Style) setTransparency(front, back int32) {
	set := func(c *Color, v int32) { *c = *c&^0xFF | Color(min(max(v, 0), 0xFF)) }
	set(&s.Primary, front)
	set(&s.Secondary, front)
	set(&s.Outline, front)
	set(&s.Back, back)
}

// override applies the values that replace those of the script.
//
// Parameters:
//   - overrides: see [NewTrack].
func (t *Track) override(overrides []string) {
	for _, o := range overrides {
		equal := strings.LastIndexByte(o, '=')
		if equal < 0 {
			continue
		}
		name, value := lowerASCII(o[:equal]), o[equal+1:]
		for _, f := range headerFields {
			if equalFold(name, f.name) {
				f.set(t, value)
			}
		}
		dot := strings.LastIndexByte(name, '.')
		field := name[dot+1:]
		set := styleFields[field]
		if set == nil {
			set = overrideFields[field]
		}
		if set == nil {
			continue
		}
		for i := range t.Styles {
			if s := &t.Styles[i]; dot < 0 || equalFold(s.Name, name[:dot]) {
				set(s, value)
			}
		}
	}
}

// readStyleLine reads one line of the section for styles.
func (t *Track) readStyleLine(line string) {
	if format, ok := strings.CutPrefix(line, "Format:"); ok {
		t.styleFormat = fieldList{strings.TrimLeft(format, blanks), true}
		t.checkFormat(t.styleFormat.names, styleFormat, styleFormat4)
	} else if style, ok := strings.CutPrefix(line, "Style:"); ok {
		t.readStyle(style)
	}
}

// readStyle reads a style.
//
// Parameters:
//   - values: the values, in the order of the list styleFormat.
func (t *Track) readStyle(values string) {
	if !t.styleFormat.known {
		t.styleFormat = fieldList{styleFormat, true}
		if t.version == version4 {
			t.styleFormat.names = styleFormat4
		}
	}
	s := Style{ScaleX: 100, ScaleY: 100, FontName: "Arial"}
	transparency := int32(0)
	for format := t.styleFormat.names; ; {
		name, ok := nextField(&format)
		if !ok {
			break
		}
		value, ok := nextToken(&values)
		if !ok {
			break
		}
		switch set := styleFields[name]; {
		case name == "name":
			s.Name = strings.TrimLeft(value, "*")
		case name == "alphalevel":
			transparency = parseField(value)
		case set != nil:
			set(&s, value)
		}
		switch {
		case name == "backcolour" && t.version == version4:
			s.Outline = s.Back // The old version has one color for both.
		case name == "alignment" && t.version == version4Plus:
			s.Alignment = keypadAlignment(int32(s.Alignment))
		case name == "alignment" && s.Alignment == 8:
			s.Alignment = 3
		case name == "alignment" && s.Alignment == 4:
			s.Alignment = 11
		}
	}
	if t.version == version4 {
		s.setTransparency(transparency, 0x80)
	}
	s.ScaleX = max(s.ScaleX, 0) / 100
	s.ScaleY = max(s.ScaleY, 0) / 100
	s.Spacing = max(s.Spacing, 0)
	s.OutlineWidth = max(s.OutlineWidth, 0)
	s.Shadow = max(s.Shadow, 0)
	for _, flag := range []*int32{&s.Bold, &s.Italic, &s.Underline, &s.StrikeOut} {
		if *flag != 0 {
			*flag = 1
		}
	}
	if s.Name == "" {
		s.Name = "Default"
	}
	if s.Name == "Default" {
		t.defaultStyle = len(t.Styles)
	}
	t.Styles = append(t.Styles, s)
}

// findStyle returns the index of the last style with a name. If there is no such
// style, it returns the default style.
func (t *Track) findStyle(name string) int {
	name = strings.TrimLeft(name, "*")
	if equalFold(name, "Default") {
		name = "Default"
	}
	for i := len(t.Styles) - 1; i >= 0; i-- {
		if t.Styles[i].Name == name {
			return i
		}
	}
	return t.defaultStyle
}

// readEventLine reads one line of the section for events.
func (t *Track) readEventLine(line string) {
	if format, ok := strings.CutPrefix(line, "Format:"); ok {
		t.eventFormat = fieldList{strings.TrimLeft(format, blanks), true}
		t.checkFormat(t.eventFormat.names, eventFormat, eventFormat4)
		if t.isOldConversion() {
			t.ScaledBorders = true
		}
	} else if values, ok := strings.CutPrefix(line, "Dialogue:"); ok {
		if !t.eventFormat.known {
			t.useEventFormat()
		}
		var event Event
		if t.readEvent(&event, strings.TrimLeft(values, blanks), 0) {
			t.Events = append(t.Events, event)
		}
	}
}

// isOldConversion tells if an older version of FFmpeg made the script from a simpler
// format. Such a script has the size of its edges relative to the coordinate system,
// but it does not say so.
func (t *Track) isOldConversion() bool {
	return t.headers == headerScriptType|headerPlayResX|headerPlayResY|headerFFmpeg &&
		len(t.Styles) == 2 && strings.HasPrefix(t.Styles[1].Name, "Default")
}

// eventFields has the fields of an event. The names have only small letters.
var eventFields = map[string]func(t *Track, e *Event, value string){
	"layer":    func(_ *Track, e *Event, v string) { e.Layer = parseField(v) },
	"style":    func(t *Track, e *Event, v string) { e.Style = t.findStyle(v) },
	"name":     func(_ *Track, e *Event, v string) { e.Name = v },
	"actor":    func(_ *Track, e *Event, v string) { e.Name = v },
	"effect":   func(_ *Track, e *Event, v string) { e.Effect = v },
	"marginl":  func(_ *Track, e *Event, v string) { e.MarginL = parseField(v) },
	"marginr":  func(_ *Track, e *Event, v string) { e.MarginR = parseField(v) },
	"marginv":  func(_ *Track, e *Event, v string) { e.MarginV = parseField(v) },
	"start":    func(_ *Track, e *Event, v string) { e.Start = parseTime(v) },
	"end":      func(_ *Track, e *Event, v string) { e.Duration = parseTime(v) }, // readEvent subtracts the start.
	"duration": func(_ *Track, e *Event, v string) { e.Duration = parseTime(v) },
}

// readEvent reads an event. It returns false if the event has no text.
//
// Parameters:
//   - event: receives the values.
//   - values: the values, in the order of the list eventFormat.
//   - skip: the number of fields at the start of the list that values does not have.
func (t *Track) readEvent(event *Event, values string, skip int) bool {
	format := t.eventFormat.names
	for range skip {
		if _, ok := nextToken(&format); !ok {
			break
		}
	}
	for {
		name, ok := nextField(&format)
		if !ok {
			return false
		}
		if name == "text" {
			// The text is always the last field, because it can contain commas.
			event.Text = strings.TrimRight(values, blanks+"\r")
			event.Duration -= event.Start
			return true
		}
		value, ok := nextToken(&values)
		if !ok {
			return false
		}
		if set := eventFields[name]; set != nil {
			set(t, event, value)
		}
	}
}

// readFontLine reads one line of the section for fonts.
func (t *Track) readFontLine(line string) {
	if name, ok := strings.CutPrefix(line, "fontname:"); ok {
		t.endFont()
		t.fontName, t.inFont = strings.TrimLeft(name, blanks), true
	} else if t.inFont {
		t.fontText = append(t.fontText, line...)
	}
}

// endFont decodes the font that the script contains. Each character has 6 bits.
func (t *Track) endFont() {
	text := t.fontText
	if t.inFont && len(text) > 0 && len(text)%4 != 1 {
		data := make([]byte, 0, len(text)/4*3+2)
		for ; len(text) > 0; text = text[min(4, len(text)):] {
			value := uint32(0)
			group := text[:min(4, len(text))]
			for i, c := range group {
				value |= uint32((c-33)&63) << (6 * (3 - i))
			}
			data = append(data, []byte{byte(value >> 16), byte(value >> 8), byte(value)}[:len(group)-1]...)
		}
		t.Fonts = append(t.Fonts, Attachment{t.fontName, data})
	}
	t.fontName, t.fontText, t.inFont = "", nil, false
}

// setResolution selects a size for the coordinate system if the script has no
// complete size.
func (t *Track) setResolution() {
	switch x, y := t.PlayResX, t.PlayResY; {
	case x > 0 && y > 0:
	case x <= 0 && y <= 0:
		t.PlayResX, t.PlayResY = 384, 288
	case y <= 0 && x == 1280:
		t.PlayResY = 1024
	case y <= 0:
		t.PlayResY = max(1, (x-1)-(x-1)/4)
	case y == 1024:
		t.PlayResX = 1280
	default:
		t.PlayResX = min(y+y/3, math.MaxInt32)
	}
}
