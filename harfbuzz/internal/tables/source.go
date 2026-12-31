package tables

import "errors"

var errTooManyItems = errors.New("the table has too many items")

// Source is the data of a table and a limit for the number of its items.
//
// The parts of a table can have the same data. Thus a small file can have a table
// with billions of items. The limit prevents this. Tables of correct fonts do not
// come near it. A source without the field items has no limit.
type Source struct {
	data  []byte
	items *int
}

// NewSource returns the source for the table that has the content data.
func NewSource(data []byte) Source {
	items := 1<<16 + 16*len(data)
	return Source{data, &items}
}

// from returns the data from an offset to the end. It is empty if the offset is
// after the end, or if the table has too many items.
//
// offset is the offset.
func (s Source) from(offset int) Source {
	if !s.spend(1) {
		return Source{nil, s.items}
	}
	return Source{s.data[min(uint(offset), uint(len(s.data))):], s.items}
}

// spend counts items. The result is false if the table has too many items.
//
// count is the number of items.
func (s Source) spend(count int) bool {
	if s.items == nil {
		return true
	}
	*s.items -= count
	return *s.items >= 0
}

// remainder returns the data from a known offset to the end, for a parser that goes
// through the data.
//
// offset is the offset, which must be in the data.
func (s Source) remainder(offset int) Source { return Source{s.data[offset:], s.items} }
