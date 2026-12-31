package tables

import "cmp"

// Search finds the item that has a key, in a list that is in order. The result
// is the index of the item. It is false if no item has the key.
//
// Some fonts have lists that are not in order. For these fonts, this function
// compares the key with the same items as the C library.
//
// n is the number of items. key is the key. bounds returns the first and the last
// key of the item with index i.
func Search[K cmp.Ordered](n int, key K, bounds func(i int) (first, last K)) (int, bool) {
	for low, high := 0, n-1; low <= high; {
		middle := (low + high) / 2
		switch first, last := bounds(middle); {
		case key < first:
			high = middle - 1
		case key > last:
			low = middle + 1
		default:
			return middle, true
		}
	}
	return 0, false
}

// valueAt returns the value of a glyph in a list for consecutive glyphs. The
// result is false if the list does not have the glyph.
//
// values is the list. first is the glyph of its first item. g is the glyph.
func valueAt[T any](values []T, first, g GlyphID) (T, bool) {
	if i := int(g) - int(first); i >= 0 && i < len(values) {
		return values[i], true
	}
	var zero T
	return zero, false
}

// IndexOf returns the index of a glyph in a coverage table. The result is false if
// the table does not have the glyph.
//
// c is the table, which can be nil. g is the glyph.
func IndexOf(c Coverage, g GlyphID) (int, bool) {
	if c == nil {
		return 0, false
	}
	return c.Index(g)
}

// ClassOf returns the class of a glyph. A glyph that is not in the table has the
// class 0.
//
// d is the table, which can be nil. g is the glyph.
func ClassOf(d ClassDef, g GlyphID) uint16 {
	if d == nil {
		return 0
	}
	class, _ := d.Class(g)
	return class
}
