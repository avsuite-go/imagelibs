// SPDX-License-Identifier: Unlicense OR BSD-3-Clause

package tables

// This file implements routines used to simplify acces to the tables
// data.

func (lk AATLoopkup0) Class(g GlyphID) (uint16, bool) {
	if int(g) >= len(lk.Values) {
		return 0, false
	}
	return lk.Values[g], true
}

func (lk AATLoopkup2) Class(g GlyphID) (uint16, bool) {
	i, ok := Search(len(lk.Records), g, func(i int) (first, last GlyphID) {
		return lk.Records[i].FirstGlyph, lk.Records[i].LastGlyph
	})
	if !ok {
		return 0, false
	}
	return lk.Records[i].Value, true
}

func (lk AATLoopkup4) Class(g GlyphID) (uint16, bool) {
	i, ok := Search(len(lk.Records), g, func(i int) (first, last GlyphID) {
		return lk.Records[i].FirstGlyph, lk.Records[i].LastGlyph
	})
	if !ok {
		return 0, false
	}
	return valueAt(lk.Records[i].Values, lk.Records[i].FirstGlyph, g)
}

func (lk AATLoopkup6) Class(g GlyphID) (uint16, bool) {
	i, ok := Search(len(lk.Records), g, func(i int) (first, last GlyphID) {
		return lk.Records[i].Glyph, lk.Records[i].Glyph
	})
	if !ok {
		return 0, false
	}
	return lk.Records[i].Value, true
}

func (lk AATLoopkup8Data) Class(g GlyphID) (uint16, bool) {
	return valueAt(lk.Values, lk.FirstGlyph, g)
}

func (lk AATLoopkup10) Class(g GlyphID) (uint16, bool) {
	return valueAt(lk.Values, lk.FirstGlyph, g)
}

func (lk AATLoopkupExt0) Class(g GlyphID) (uint32, bool) {
	if int(g) >= len(lk.Values) {
		return 0, false
	}
	return lk.Values[g], true
}

func (lk AATLoopkupExt2) Class(g GlyphID) (uint32, bool) {
	i, ok := Search(len(lk.Records), g, func(i int) (first, last GlyphID) {
		return lk.Records[i].FirstGlyph, lk.Records[i].LastGlyph
	})
	if !ok {
		return 0, false
	}
	return lk.Records[i].Value, true
}

func (lk AATLoopkupExt4) Class(g GlyphID) (uint32, bool) {
	i, ok := Search(len(lk.Records), g, func(i int) (first, last GlyphID) {
		return lk.Records[i].FirstGlyph, lk.Records[i].LastGlyph
	})
	if !ok {
		return 0, false
	}
	return valueAt(lk.Records[i].Values, lk.Records[i].FirstGlyph, g)
}

func (lk AATLoopkupExt6) Class(g GlyphID) (uint32, bool) {
	i, ok := Search(len(lk.Records), g, func(i int) (first, last GlyphID) {
		return lk.Records[i].Glyph, lk.Records[i].Glyph
	})
	if !ok {
		return 0, false
	}
	return lk.Records[i].Value, true
}

func (lk AATLoopkupExt8) Class(g GlyphID) (uint32, bool) {
	v, ok := AATLoopkup8(lk).Class(g)
	return uint32(v), ok
}

func (lk AATLoopkupExt10) Class(g GlyphID) (uint32, bool) {
	return valueAt(lk.Values, lk.FirstGlyph, g)
}

type AatLookupMixed interface {
	// Returns 0 if not supported
	ClassUint32(GlyphID) uint32

	// Coverage returns the glyphs covered by this lookup as
	// a list of inclusive ranges
	Coverage() [][2]GlyphID
}

func (lk AATLoopkup0) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return uint32(v)
}

func (lk AATLoopkup2) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return uint32(v)
}

func (lk AATLoopkup4) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return uint32(v)
}

func (lk AATLoopkup6) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return uint32(v)
}

func (lk AATLoopkup8) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return uint32(v)
}

func (lk AATLoopkup10) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return uint32(v)
}

func (lk AATLoopkupExt0) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return v
}

func (lk AATLoopkupExt2) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return v
}

func (lk AATLoopkupExt4) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return v
}

func (lk AATLoopkupExt6) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return v
}

func (lk AATLoopkupExt8) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return v
}

func (lk AATLoopkupExt10) ClassUint32(g GlyphID) uint32 {
	v, _ := lk.Class(g)
	return v
}

// GetFeature performs a binary seach into the names, using `Feature` as key,
// returning `nil` if not found.
func (ft Feat) GetFeature(feature uint16) *FeatureName {
	for i, j := 0, len(ft.Names); i < j; {
		h := i + (j-i)/2
		entry := ft.Names[h].Feature
		if feature < entry {
			j = h
		} else if entry < feature {
			i = h + 1
		} else {
			return &ft.Names[h]
		}
	}
	return nil
}

// IsExclusive returns true if the feature settings are mutually exclusive.
func (feature *FeatureName) IsExclusive() bool {
	const Exclusive = 0x8000
	return feature.FeatureFlags&Exclusive != 0
}
