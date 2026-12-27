package lossless

import (
	"math"
	"slices"
)

// method is a set of ways to find copies.
type method uint8

const (
	matchMethod method = 1 << iota // Use the best matches.
	runMethod                      // Copy only from the pixel to the left or above.
	nearMethod                     // Use matches with a small distance.
)

// tokenizer converts pixels to tokens. It keeps memory that more than one picture can use.
type tokenizer struct {
	matcher, nearMatcher matcher
	scratch              []token
}

// tokenList is a result of the tokenizer.
type tokenList struct {
	tokens    []token
	cacheBits int // The logarithm of the size of the color cache, or 0.
	cost      uint64
	method    method
}

// offer keeps new tokens if they are smaller.
//
// Parameters:
//   - tokens: the tokens. The function takes this memory and gives different memory to the caller.
//   - cacheBits: the logarithm of the size of the color cache, or 0.
//   - cost: the estimated size.
//   - m: the method that made the tokens.
func (l *tokenList) offer(tokens *[]token, cacheBits int, cost uint64, m method) {
	if cost < l.cost {
		l.tokens, *tokens = *tokens, l.tokens
		l.cacheBits, l.cost, l.method = cacheBits, cost, m
	}
}

// tokenizeOptions controls tokenize.
type tokenizeOptions struct {
	quality      int
	methods      method
	maximumCache int  // The logarithm of the maximum size of the color cache.
	withoutCache bool // Also make tokens for a file without a color cache.
	isFast       bool // Use only the simple method for matches.
}

// tokenize finds good tokens for a picture. A call of findMatches must be before it.
//
// Parameters:
//   - pixels: the picture.
//   - width: its width.
//   - o: the options.
//
// It returns one list, or two lists if the option withoutCache is set. Their distances are the values for the file.
func (t *tokenizer) tokenize(pixels []uint32, width int, o tokenizeOptions) []*tokenList {
	matches := t.matcher.matches
	if o.isFast {
		tokens := matchTokens(nil, pixels, matches)
		convertDistances(tokens, width)
		return []*tokenList{{tokens: tokens}}
	}

	best := &tokenList{cost: math.MaxUint64}
	lists := []*tokenList{best}
	if o.withoutCache {
		lists = append(lists, &tokenList{cost: math.MaxUint64})
	}
	for _, m := range [...]method{matchMethod, runMethod, nearMethod} {
		if o.methods&m == 0 {
			continue
		}
		switch m {
		case matchMethod:
			t.scratch = matchTokens(t.scratch, pixels, matches)
		case runMethod:
			t.scratch = runTokens(t.scratch, pixels, width)
		case nearMethod:
			t.nearMatcher.findNear(pixels, width, matches)
			t.scratch = matchTokens(t.scratch, pixels, t.nearMatcher.matches)
		}
		for _, l := range lists[1:] {
			tokens := slices.Clone(t.scratch)
			l.offer(&tokens, 0, histogramOf(tokens, 0).estimate(), m)
		}
		cacheBits := bestCacheBits(pixels, t.scratch, o.quality, o.maximumCache)
		if cacheBits > 0 {
			useCache(t.scratch, pixels, cacheBits)
		}
		best.offer(&t.scratch, cacheBits, histogramOf(t.scratch, cacheBits).estimate(), m)
	}

	for _, l := range lists {
		if l.method != runMethod && o.quality >= 25 {
			if l.method == nearMethod {
				matches = t.nearMatcher.matches
			} else {
				matches = t.matcher.matches
			}
			t.scratch = optimizeTokens(t.scratch, pixels, width, l.cacheBits, matches, l.tokens)
			l.offer(&t.scratch, l.cacheBits, histogramOf(t.scratch, l.cacheBits).estimate(), l.method)
		}
		convertDistances(l.tokens, width)
	}
	return lists
}

// findMatches calculates the matches for tokenize.
//
// Parameters:
//   - pixels: the picture.
//   - width: its width.
//   - quality: the effort, from 0 to 100.
//   - isFast: use a simple method.
func (t *tokenizer) findMatches(pixels []uint32, width, quality int, isFast bool) {
	t.matcher.find(pixels, width, quality, isFast)
}

// convertDistances replaces distances with the values for the file.
//
// Parameters:
//   - tokens: the tokens.
//   - width: the width of the picture.
func convertDistances(tokens []token, width int) {
	for i := range tokens {
		if t := &tokens[i]; t.kind == copyToken {
			t.value = uint32(distanceCode(width, int(t.value)))
		}
	}
}

// useCache replaces pixels with indexes in the color cache.
//
// Parameters:
//   - tokens: the tokens, which have no indexes yet.
//   - pixels: the picture.
//   - bits: the logarithm of the size of the cache.
func useCache(tokens []token, pixels []uint32, bits int) {
	cache := newColorCache(bits)
	for i := range tokens {
		t := &tokens[i]
		if t.kind == literalToken {
			*t = singleToken(&cache, t.value)
		} else {
			cache.insertAll(pixels[:t.length])
		}
		pixels = pixels[t.length:]
	}
}
