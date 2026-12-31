// Package ass draws subtitles in the formats Advanced SubStation Alpha (ASS) and SubStation
// Alpha (SSA). It is a port of the C library libass to Go, and gives the same pictures.
//
// Read a script with [Parse], or make a [Track] with [NewTrack] and add the events of a
// stream to it. Then [NewRenderer] makes a [Renderer], which gives the pictures for each
// time. The package does not open fonts. Your program supplies them with an [Engine].
package ass

import "github.com/avsuite-go/imagelibs/ass/internal/outline"

// Engine finds fonts and arranges text. This package does not have these functions
// itself, thus you can connect it to the libraries of your choice.
type Engine interface {
	// Select returns the best font for a request, or nil. It always returns the same
	// value for the same font and the same request.
	//
	// The font must have the character char. If char is 0, all fonts are permitted.
	Select(request FontRequest, char rune) Face

	// Script returns the script of a character.
	Script(char rune) Script

	// Levels returns the embedding level of each character of a paragraph, as the
	// Unicode Bidirectional Algorithm (UAX #9) tells. It also returns the direction of
	// the paragraph. If brackets is true, the rule N0 for pairs of brackets applies.
	Levels(text []rune, direction Direction, brackets bool) ([]uint8, Direction)

	// Order returns the indexes of the characters of a line in the visual order, from
	// left to right. levels and direction are the results of Levels.
	Order(text []rune, levels []uint8, direction Direction) []int

	// Present replaces the characters of a text with their presentation forms: joined
	// Arabic letters, and mirrored brackets. Only the simple layout uses it.
	Present(text []rune, levels []uint8)
}

// Direction is the direction of a paragraph.
type Direction uint8

const (
	Automatic Direction = iota // The first character with a direction decides.
	LeftToRight
	RightToLeft
)

// FontRequest describes a font.
type FontRequest struct {
	Family   string
	Weight   uint32 // 400 is a usual font, and 700 is a bold font.
	Slant    uint32 // 0 is a font with upright letters, and 100 is an italic font.
	Vertical bool   // The text goes down, and the characters of East Asia stay upright.
}

// EmSize is the size of all fonts in pixels: the distance between the highest and the
// lowest position of the letters. The renderer changes the size of the outlines.
const EmSize = 256

// Face is an open font with the size [EmSize], without hints.
type Face interface {
	// Info returns the properties of the font.
	Info() *FaceInfo

	// Index returns the glyph of a character, or 0. If all is true, the function also
	// examines the character maps that the font does not normally use.
	Index(char rune, all bool) int

	// Glyph returns the outline of a glyph, or false if the font has no such outline.
	// If bold is true, the function makes the glyph bolder. If slant is true, it makes
	// an italic glyph from an upright one.
	Glyph(index int, bold, slant bool) (Glyph, bool)

	// Shape finds the glyphs for a part of a text, and their positions.
	Shape(run *Run) []PlacedGlyph
}

// FaceInfo has the properties of a font. The unit of the dimensions is 1/64 pixel.
type FaceInfo struct {
	Weight uint32
	Bold   bool
	Italic bool

	Ascent             int32 // The height above the baseline.
	Descent            int32 // The depth below the baseline. It is usually positive.
	TypographicDescent int32 // The field sTypoDescender. It is usually negative.

	Underline Decoration
	StrikeOut Decoration
}

// Decoration is a line that belongs to the text.
type Decoration struct {
	Position  int32 // The height of the center above the baseline.
	Thickness int32 // The line is not visible if this is 0.
}

// Point is a point of the outline of a glyph. The y axis goes up.
type Point = outline.Point

// Kind is the type of a point.
type Kind = outline.Kind

const (
	OnCurve          = outline.OnCurve
	QuadraticControl = outline.QuadraticControl
	CubicControl     = outline.CubicControl
)

// Glyph is the outline of a glyph. The unit is 1/64 pixel.
type Glyph struct {
	Contours      [][]Point
	Clockwise     bool  // The filled area is at the right side of the contours, as in a TrueType font.
	Advance       int32 // The distance to the next glyph in horizontal text.
	LinearAdvance int32 // The distance in vertical text, without rounding to pixels.
	Height        int32 // The distance in vertical text.
}

// Run is a part of a text that has only one font, one script and one direction.
type Run struct {
	Text        []rune // The part, with its context.
	Start, End  int    // The position of the part.
	Script      Script
	Language    string // A code such as "en". It can be empty.
	RightToLeft bool
	Kerning     bool // Use the kerning of the font.
	Ligatures   bool // Use the ligatures of the font.
}

// PlacedGlyph is a glyph with its position. The unit is 1/64 pixel. The y axis goes
// up.
type PlacedGlyph struct {
	Index    int
	Cluster  int // The index in Run.Text of the first character that the glyph shows.
	OffsetX  int32
	OffsetY  int32
	AdvanceX int32
	AdvanceY int32
}
