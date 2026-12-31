// Ported from libass 0.17.5: ass_cache.c.
// Copyright (C) 2006 Evgeniy Stepanov <eugeni.stepanov@gmail.com>
// Copyright (C) 2009-2015 Grigori Goronzy <greg@chown.ath.cx>

package ass

// cache keeps results that are slow to calculate.
type cache[K comparable, V any] struct {
	entries map[K]*entry[V]
	limit   int // The largest sum of the sizes at the start of a frame.
	size    int
	frame   int
}

// entry is a result in a cache.
type entry[V any] struct {
	value V
	size  int
	frame int // The last frame that used the entry.
}

// newCache returns an empty cache.
//
// Parameters:
//   - limit: the largest sum of the sizes at the start of a frame.
func newCache[K comparable, V any](limit int) cache[K, V] {
	return cache[K, V]{entries: map[K]*entry[V]{}, limit: limit}
}

// get returns a result.
//
// Parameters:
//   - key: identifies the result.
//   - make: calculates the result and its size if the cache does not have it.
func (c *cache[K, V]) get(key K, make func() (V, int)) V {
	e := c.entries[key]
	if e == nil {
		e = &entry[V]{}
		e.value, e.size = make()
		c.size += e.size
		c.entries[key] = e
	}
	e.frame = c.frame
	return e.value
}

// startFrame removes results if the cache is too large. Results that the previous
// frame did not use go first.
func (c *cache[K, V]) startFrame() {
	for limit := c.frame; c.size > c.limit; limit++ {
		for key, e := range c.entries {
			if e.frame < limit {
				c.size -= e.size
				delete(c.entries, key)
			}
		}
	}
	c.frame++
}
