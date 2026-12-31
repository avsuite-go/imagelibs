// Ported from libass 0.17.5: ass_render.c and ass_parse.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>

package ass

import "strings"

// These types and functions keep the current style while the renderer reads the text
// of an event.

// animated is a number that a tag can change slowly.
type animated = float64

// look has the properties that the letters of a run have in common.
type look struct {
	font             *font
	fontSize         float64
	colors           [4]Color // The letters, the letters of a song before their time, the edge and the shadow.
	boxBlur          int32    // The number of times to use the box filter.
	blur             animated // The radius of the Gaussian filter.
	shadowX, shadowY animated
	rotateX, rotateY animated // Degrees, as rotateZ.
	rotateZ          animated
	shearX, shearY   animated
	scaleX, scaleY   animated
	borderStyle      int32
	borderX, borderY animated
	spacing          animated
	bold, italic     int32
	underline        bool
	strikeOut        bool
}

// These are the values of the field borderStyle that are not a usual edge.
const (
	borderBox        = 3 // Each run has a box.
	borderBackground = 4 // All lines together have one box.
)

// karaoke has the time of a word in a song.
type karaoke struct {
	kind     karaokeKind
	duration int32 // In milliseconds. After placeKaraoke, it is the position of the change.
	delay    int32 // The time between the previous word and this one.
	reset    bool  // The time starts again at the start of the event.
}

// karaokeKind tells how the color changes.
type karaokeKind uint8

const (
	karaokeNone    karaokeKind = iota
	karaokeFill                // The full word changes its color.
	karaokeSweep               // The color changes from left to right.
	karaokeOutline             // The edge becomes visible.
)

// motion tells how an event gets its position. The values are bits.
type motion uint8

const (
	motionPlaced     motion = 1 << iota // A tag gives the position.
	motionHorizontal                    // The text moves to the left or to the right.
	motionVertical                      // The text moves up or down.
)

// vectorClip is a drawing that hides parts of the text.
type vectorClip struct {
	text    string // There is no clip if this is empty.
	scale   int32
	inverse bool // Hide the inner part.
}

// context has the state for one event.
type context struct {
	*Renderer
	event *Event
	style *Style // The current style, which the tag \r can change.

	look
	family     string
	encoding   int32
	fade       int
	alignment  Alignment
	justify    Alignment
	wrapStyle  int32
	karaoke    karaoke
	drawing    int32 // The scale of the drawings. The text is usual text if it is 0.
	baseline   float64
	hasFade    bool
	hasAlign   bool
	fixedPlace bool // The event does not move away from other events.

	motion           motion
	reverse          bool // The movement is to the right or down.
	shift            float64
	scrollY0         int32
	scrollY1         int32
	positionX        float64
	positionY        float64
	hasOrigin        bool
	originX, originY float64

	clip        [4]int32 // The left, top, right and bottom side.
	inverseClip bool
	vectorClip  vectorClip

	glyphs   []glyph
	source   []rune // The characters of the glyphs.
	text     []rune // The same, but with presentation forms in the simple layout.
	lines    []line
	height   float64
	borders  borders
	levels   []uint8
	bases    []Direction // The directions of the paragraphs.
	order    []int
	whole    bool // Changes of the style have no effect on the direction.
	combined []*combined
}

// newContext returns the state at the start of an event.
//
// Parameters:
//   - event: the event.
func (r *Renderer) newContext(event *Event) *context {
	c := &context{
		Renderer: r, event: event, wrapStyle: r.track.WrapStyle,
		clip: [4]int32{0, 0, int32(r.track.PlayResX), int32(r.track.PlayResY)},
	}
	c.startEffect()
	c.reset(nil)
	c.alignment, c.justify = c.style.Alignment, c.style.Justify
	return c
}

// reset selects a style and removes all changes that the tags made.
//
// Parameters:
//   - style: the style, or nil for the style of the event.
func (c *context) reset(style *Style) {
	if style == nil {
		style = &c.track.Styles[c.event.Style]
	}
	c.style = style
	c.look = look{
		fontSize: style.FontSize, colors: [4]Color{style.Primary, style.Secondary, style.Outline, style.Back},
		underline: style.Underline != 0, strikeOut: style.StrikeOut != 0, bold: style.Bold, italic: style.Italic,
		borderStyle: style.BorderStyle, borderX: style.OutlineWidth, borderY: style.OutlineWidth,
		scaleX: style.ScaleX, scaleY: style.ScaleY, spacing: style.Spacing, blur: style.Blur,
		shadowX: style.Shadow, shadowY: style.Shadow, rotateZ: style.Angle,
	}
	c.encoding = style.Encoding
	c.family = style.FontName
	c.updateFont()
}

// updateFont opens the font for the current style.
func (c *context) updateFont() {
	request := FontRequest{Weight: uint32(c.bold), Slant: uint32(c.italic)}
	switch c.bold {
	case 1, -1:
		request.Weight = 700
	case 0:
		request.Weight = 400
	}
	if c.italic == 1 {
		request.Slant = 100
	}
	request.Family, request.Vertical = strings.CutPrefix(c.family, "@")
	c.font = c.openFont(request)
}

// time returns the time since the start of the event in milliseconds.
func (c *context) time() int64 { return c.now - c.event.Start }
