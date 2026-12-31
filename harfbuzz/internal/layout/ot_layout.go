// SPDX-License-Identifier: Unlicense OR BSD-3-Clause

package layout

import (
	"slices"

	"github.com/avsuite-go/imagelibs/harfbuzz/internal/tables"
)

// shared between GSUB and GPOS
type Layout struct {
	Scripts           []Script
	Features          []Feature
	FeatureVariations []tables.FeatureVariationRecord
	LookupCount       int
}

func newLayout(table tables.Layout) Layout {
	fCount := len(table.FeatureList.Features)
	out := Layout{
		Scripts:  make([]Script, len(table.ScriptList.Scripts)),
		Features: make([]Feature, fCount),

		LookupCount: len(table.LookupList.Lookups),
	}
	for i, s := range table.ScriptList.Scripts {
		if langSys := s.DefaultLangSys; langSys != nil {
			sanitizeLangSys(langSys, fCount)
		}
		for i := range s.LangSys {
			sanitizeLangSys(&s.LangSys[i], fCount)
		}
		out.Scripts[i] = Script{
			Script: s,
			Tag:    table.ScriptList.Records[i].Tag,
		}
	}
	for i, f := range table.FeatureList.Features {
		out.Features[i] = Feature{
			Feature: f,
			Tag:     table.FeatureList.Records[i].Tag,
		}
	}
	if table.FeatureVariations != nil {
		out.FeatureVariations = table.FeatureVariations.FeatureVariationRecords
	}
	return out
}

func sanitizeLangSys(langSys *tables.LangSys, featuresCount int) {
	if int(langSys.RequiredFeatureIndex) >= featuresCount {
		// invalid index : replace it by the sentinel value
		langSys.RequiredFeatureIndex = 0xFFFF
	}
}

type Script struct {
	tables.Script
	Tag Tag
}

type Feature struct {
	tables.Feature
	Tag Tag
}

// FindScript looks for [script] and return its index into the Scripts slice,
// or -1 if the tag is not found.
func (la *Layout) FindScript(script Tag) int {
	i, ok := tables.Search(len(la.Scripts), script, func(i int) (first, last Tag) {
		return la.Scripts[i].Tag, la.Scripts[i].Tag
	})
	if !ok {
		return -1
	}
	return i
}

// DefaultVariation returns the index of the first feature variation that applies
// to the default instance of the font, or -1. The coordinates of the default
// instance are all zero.
func (la *Layout) DefaultVariation() int {
	return slices.IndexFunc(la.FeatureVariations, func(r tables.FeatureVariationRecord) bool {
		return !slices.ContainsFunc(r.ConditionSet.Conditions, func(c tables.ConditionFormat1) bool {
			return c.FilterRangeMinValue > 0 || c.FilterRangeMaxValue < 0
		})
	})
}

// FindFeatureIndex fetches the index for a given feature tag in the GSUB or GPOS table.
// Returns false if not found
func (la *Layout) FindFeatureIndex(featureTag Tag) (uint16, bool) {
	for i, feat := range la.Features { // i fits in uint16
		if featureTag == feat.Tag {
			return uint16(i), true
		}
	}
	return 0, false
}

// ---------------------------------- GSUB ----------------------------------

type GSUB struct {
	Layout
	Lookups []GSUBLookup
}

type LookupOptions struct {
	// Lookup qualifiers.
	Flag uint16
	// Index (base 0) into GDEF mark glyph sets structure,
	// meaningfull only if UseMarkFilteringSet is set.
	MarkFilteringSet uint16
}

const UseMarkFilteringSet = 1 << 4

// Props returns a 32-bit integer where the lower 16-bit is `Flag` and
// the higher 16-bit is `MarkFilteringSet` if the lookup uses one.
func (lo LookupOptions) Props() uint32 {
	flag := uint32(lo.Flag)
	if lo.Flag&UseMarkFilteringSet != 0 {
		flag |= uint32(lo.MarkFilteringSet) << 16
	}
	return flag
}

// Lookup has the subtables of a lookup of the table GSUB or GPOS.
type Lookup[T any] struct {
	LookupOptions
	Subtables []T
}

type (
	GSUBLookup = Lookup[tables.GSUBLookup]
	GPOSLookup = Lookup[tables.GPOSLookup]
)

// GPOS is the table with the changes of positions.
type GPOS struct {
	Layout
	Lookups []GPOSLookup
}

// newGSUB makes the table GSUB from its data.
func newGSUB(table tables.Layout) GSUB {
	return GSUB{newLayout(table), newLookups(table, tables.Lookup.AsGSUBLookups)}
}

// newGPOS makes the table GPOS from its data.
func newGPOS(table tables.Layout) GPOS {
	return GPOS{newLayout(table), newLookups(table, tables.Lookup.AsGPOSLookups)}
}

// newLookups makes the lookups of a table.
//
// table is the data. subtables reads the subtables of a lookup.
func newLookups[T any](table tables.Layout, subtables func(tables.Lookup) []T) []Lookup[T] {
	out := make([]Lookup[T], len(table.LookupList.Lookups))
	for i, l := range table.LookupList.Lookups {
		out[i] = Lookup[T]{LookupOptions{l.LookupFlag, l.MarkFilteringSet}, subtables(l)}
	}
	return out
}
