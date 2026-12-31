// Ported from libass 0.17.5: ass_parse.c and ass_render.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>

package ass

import (
	"math"
	"strings"

	"github.com/avsuite-go/imagelibs/ass/internal/fixed"
)

// startEffect reads the field Effect of the event, which can move the text.
func (c *context) startEffect() {
	effect := c.event.Effect
	var values []int32
	for rest := effect; len(values) < 4; {
		_, after, ok := strings.Cut(rest, ";")
		if !ok {
			break
		}
		value, _ := parseInt(after, 10)
		values, rest = append(values, int32(value)), after
	}

	// speed converts the time for a movement of one unit. It is at least 1 ms for each
	// pixel of the video that the script was made for.
	speed := func(delay int32, original, script int) float64 {
		scale := float64(original) / float64(script)
		return float64(c.time()) / (float64(int32(max(float64(delay)/scale, 1))) * scale)
	}
	width, height := c.layoutSize()
	switch down := strings.HasPrefix(effect, "Scroll down;"); {
	case strings.HasPrefix(effect, "Banner;"):
		c.reverse = len(values) >= 2 && values[1] != 0
		c.shift = speed(values[0], width, c.track.PlayResX)
		c.motion |= motionHorizontal
		c.fixedPlace = true
		c.wrapStyle = wrapNever
	case (down || strings.HasPrefix(effect, "Scroll up;")) && len(values) >= 3:
		c.reverse = down
		c.shift = speed(values[2], height, c.track.PlayResY)
		c.scrollY0, c.scrollY1 = min(values[0], values[1]), max(values[0], values[1])
		c.motion |= motionVertical
		c.fixedPlace = true
	}
}

// placeKaraoke finds the positions where the colors of the words of a song change.
// The function changes the fields kind and duration of all glyphs. The new value of
// duration is the distance from the glyph to the position.
func (c *context) placeKaraoke() {
	const nowhere = 100000000 // This position is not in the picture.
	now := c.time()
	kind := karaokeNone
	clock, delay, reset := int32(0), int32(0), false
	start := -1
	for i := 0; i <= len(c.glyphs); i++ {
		if i < len(c.glyphs) && !c.glyphs[i].startsRun {
			if k := &c.glyphs[i].karaoke; k.reset {
				reset, delay = true, k.delay
			} else {
				// A word that does not start a run belongs to the previous word, but the next
				// word starts later.
				delay += k.delay
			}
			continue
		}
		if start < 0 {
			start = i
			continue
		}
		word := c.glyphs[start:i]
		start = i

		first := word[0].karaoke
		if first.kind != karaokeNone {
			kind = first.kind
		}
		if kind == karaokeNone {
			continue
		}
		if first.reset {
			clock = 0
		}
		begin := int64(clock + first.delay)
		end := begin + int64(first.duration)
		clock = delay
		if !reset {
			clock += int32(end)
		}
		delay, reset = 0, false
		if kind != karaokeSweep {
			end = begin
		}

		position := int32(nowhere)
		switch {
		case now < begin:
			position = -nowhere
		case now < end:
			position = sweep(word, float64(now-begin)/float64(end-begin))
		}
		for j := range word {
			word[j].karaoke.kind = kind
			word[j].karaoke.duration = position - word[j].position.X
		}
	}
}

// sweep returns the position where the color of a word changes.
//
// Parameters:
//   - word: the glyphs of the word. If the text is upside down, the function
//     exchanges their colors.
//   - part: the part of the time that is over.
func sweep(word []glyph, part float64) int32 {
	first, last := 0, len(word)-1
	for first < last && word[first].skip {
		first++
	}
	for first < last && word[last].skip {
		last--
	}
	start, end := word[first].position.X, word[last].position.X+word[last].advance.X
	if angle := math.Mod(word[0].rotateZ, 360); angle > 90 && angle < 270 {
		part = 1 - part
		for i := range word {
			colors := &word[i].colors
			colors[0], colors[1] = colors[1], colors[0]
		}
	}
	return start + int32(fixed.Round(float64(end-start)*part))
}
