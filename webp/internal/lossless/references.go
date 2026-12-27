package lossless

import "slices"

const (
	minimumLength = 4 // A shorter copy needs more bits than the pixels.

	lengthBits    = 12
	maximumLength = 1<<lengthBits - 1
	// The distance has 20 bits, and the format uses 120 values for near pixels.
	maximumWindow = 1<<20 - nearCodes
	nearCodes     = 120

	maxCacheBits = 10
)

// tokenKind is the meaning of a token.
type tokenKind uint8

const (
	literalToken tokenKind = iota
	cacheToken             // The pixel is in the color cache.
	copyToken              // The pixels are the same as earlier pixels.
)

// token is a pixel, or a copy of many pixels.
type token struct {
	kind   tokenKind
	length uint16
	value  uint32 // The color, the index in the cache, or the distance.
}

// nearCodeTable has the codes of near pixels. The index is 16 times the distance in rows, plus 8, minus the distance
// in columns.
var nearCodeTable = [128]uint8{
	96, 73, 55, 39, 23, 13, 5, 1, 255, 255, 255, 255, 255, 255, 255, 255,
	101, 78, 58, 42, 26, 16, 8, 2, 0, 3, 9, 17, 27, 43, 59, 79,
	102, 86, 62, 46, 32, 20, 10, 6, 4, 7, 11, 21, 33, 47, 63, 87,
	105, 90, 70, 52, 37, 28, 18, 14, 12, 15, 19, 29, 38, 53, 71, 91,
	110, 99, 82, 66, 48, 35, 30, 24, 22, 25, 31, 36, 49, 67, 83, 100,
	115, 108, 94, 76, 64, 50, 44, 40, 34, 41, 45, 51, 65, 77, 95, 109,
	118, 113, 103, 92, 80, 68, 60, 56, 54, 57, 61, 69, 81, 93, 104, 114,
	119, 116, 111, 106, 97, 88, 84, 74, 72, 75, 85, 89, 98, 107, 112, 117,
}

// distanceCode returns the value that the file contains for a distance.
//
// Parameters:
//   - width: the width of the picture.
//   - distance: the distance in pixels.
func distanceCode(width, distance int) int {
	y := distance / width
	x := distance - y*width
	if x <= 8 && y < 8 {
		return int(nearCodeTable[y*16+8-x]) + 1
	}
	if x > width-8 && y < 7 {
		return int(nearCodeTable[(y+1)*16+8+width-x]) + 1
	}
	return distance + nearCodes
}

// matchLength returns the number of equal pixels at the start of two parts of a picture.
//
// Parameters:
//   - pixels: the picture.
//   - a, b: the start of the parts.
//   - limit: the maximum result.
func matchLength(pixels []uint32, a, b, limit int) int {
	x, y := pixels[a:a+limit], pixels[b:b+limit]
	for i, v := range x {
		if v != y[i] {
			return i
		}
	}
	return limit
}

// match is the best copy for a pixel: the distance, and the length in the lowest bits.
type match uint32

// newMatch makes a match.
//
// Parameters:
//   - distance: the distance in pixels.
//   - length: the number of pixels.
func newMatch(distance, length int) match { return match(distance<<lengthBits | length) }

func (m match) distance() int { return int(m >> lengthBits) }
func (m match) length() int   { return int(m & maximumLength) }

const hashBits = 18

// matcher finds the best match for each pixel. It keeps memory that more than one picture can use.
type matcher struct {
	matches []match
	latest  []int32 // The last position of each hash.
	chain   []int32 // The previous position with the same hash, or -1.
}

// hashPair returns the hash of two pixels.
//
// Parameters:
//   - a, b: the pixels.
func hashPair(a, b uint32) uint32 { return (b*0xc6a4a793 + a*0x5bd1e996) >> (32 - hashBits) }

// link connects the positions that have the same hash.
//
// Parameters:
//   - pixels: the picture, which has more than 2 pixels.
func (m *matcher) link(pixels []uint32) {
	size := len(pixels)
	if m.latest == nil {
		m.latest = make([]int32, 1<<hashBits)
	}
	for i := range m.latest {
		m.latest[i] = -1
	}
	m.chain = slices.Grow(m.chain[:0], size)[:size]
	chain := m.chain
	add := func(position int, hash uint32) {
		chain[position] = m.latest[hash]
		m.latest[hash] = int32(position)
	}

	isSame := pixels[0] == pixels[1]
	for i := 0; i < size-2; {
		isNextSame := pixels[i+1] == pixels[i+2]
		if !isSame || !isNextSame {
			add(i, hashPair(pixels[i], pixels[i+1]))
			i++
			isSame = isNextSame
			continue
		}
		// All pixels of a run have the same pair, so use the color and the rest of the run for the hash. The last
		// pixel of the run has a different neighbor.
		color, length := pixels[i], 1
		for i+length+2 < size && pixels[i+length+2] == color {
			length++
		}
		for ; length > maximumLength; length-- {
			// The search finds this pixel without the chain, because its distance is 1.
			chain[i] = -1
			i++
		}
		for ; length > 0; length-- {
			add(i, hashPair(color, uint32(length)))
			i++
		}
		isSame = false
	}
	chain[size-2] = m.latest[hashPair(pixels[size-2], pixels[size-1])]
}

// windowFor returns the maximum distance of a match.
//
// Parameters:
//   - quality: the effort, from 0 to 100.
//   - width: the width of the picture.
func windowFor(quality, width int) int {
	switch {
	case quality > 75:
		return maximumWindow
	case quality > 50:
		width <<= 8
	case quality > 25:
		width <<= 6
	default:
		width <<= 4
	}
	return min(width, maximumWindow)
}

// find calculates the matches of all pixels.
//
// Parameters:
//   - pixels: the picture.
//   - width: its width.
//   - quality: the effort, from 0 to 100.
//   - isFast: do not try the pixels to the left and above first.
func (m *matcher) find(pixels []uint32, width, quality int, isFast bool) {
	size := len(pixels)
	m.matches = slices.Grow(m.matches[:0], size)[:size]
	m.matches[0], m.matches[size-1] = 0, 0
	if size <= 2 {
		return
	}
	m.link(pixels)

	attempts := 8 + quality*quality/128
	window := windowFor(quality, width)
	for base := size - 2; base > 0; {
		length, distance := m.search(pixels, base, width, max(base-window, 0), attempts, isFast)

		// The pixels to the left often have the same match, which is then longer.
		lastBase := base // The position where the length was less than the maximum.
		for {
			m.matches[base] = newMatch(distance, length)
			base--
			if distance == 0 || base == 0 || base < distance || pixels[base-distance] != pixels[base] {
				break
			}
			// At the maximum length, a nearer match can exist, except if the distance is 1.
			if length == maximumLength && distance != 1 && base+maximumLength < lastBase {
				break
			}
			if length < maximumLength {
				length++
				lastBase = base
			}
		}
	}
}

// search finds the best match for one pixel.
//
// Parameters:
//   - pixels: the picture.
//   - base: the position of the pixel.
//   - width: the width of the picture.
//   - first: the first position that the match can use.
//   - attempts: the maximum number of comparisons.
//   - isFast: do not try the pixels to the left and above first.
func (m *matcher) search(pixels []uint32, base, width, first, attempts int, isFast bool) (length, distance int) {
	limit := min(len(pixels)-1-base, maximumLength)
	sufficient := min(limit, 256)
	position := int(m.chain[base])
	if !isFast {
		if base >= width {
			if n := matchLength(pixels, base-width, base, limit); n > 0 {
				length, distance = n, width
			}
			attempts--
		}
		if pixels[base-1+length] == pixels[base+length] {
			if n := matchLength(pixels, base-1, base, limit); n > length {
				length, distance = n, 1
			}
		}
		attempts--
		if length == maximumLength {
			return length, distance
		}
	}
	next := pixels[base+length]
	for ; position >= first; position = int(m.chain[position]) {
		if attempts--; attempts == 0 {
			break
		}
		if pixels[position+length] != next {
			continue
		}
		if n := matchLength(pixels, position, base, limit); n > length {
			length, distance = n, base-position
			if length >= sufficient {
				break
			}
			next = pixels[base+length]
		}
	}
	return length, distance
}

// findNear calculates matches that use only the 32 nearest pixels, because their distances need few bits.
//
// Parameters:
//   - pixels: the picture.
//   - width: its width.
//   - best: the matches without this limit.
func (m *matcher) findNear(pixels []uint32, width int, best []match) {
	size := len(pixels)
	m.matches = slices.Grow(m.matches[:0], size)[:size]
	m.matches[0] = 0

	// runs has the number of equal pixels from each position.
	runs := make([]uint16, size)
	runs[size-1] = 1
	for i := size - 2; i >= 0; i-- {
		runs[i] = 1
		if pixels[i] == pixels[i+1] {
			runs[i] = min(runs[i+1]+1, maximumLength)
		}
	}

	all, added := nearDistances(width)
	previous := match(0)
	for i := 1; i < size; i++ {
		if best[i].length() == maximumLength && slices.Contains(all, best[i].distance()) {
			m.matches[i], previous = best[i], best[i]
			continue
		}
		// The match of the previous pixel is also good for this pixel. Then only the new distances are necessary.
		length, distance, candidates := 0, 0, all
		if n := previous.length(); n > 1 && n < maximumLength {
			length, distance, candidates = n-1, previous.distance(), added
		}
		for _, d := range candidates {
			if d > i || pixels[i-d] != pixels[i] {
				continue
			}
			if n := runMatchLength(pixels, runs, i-d, i); n > length {
				length, distance = min(n, maximumLength), d
				if length == maximumLength {
					break
				}
			}
		}
		if length <= minimumLength {
			length, distance = 0, 0
		}
		previous = newMatch(distance, length)
		m.matches[i] = previous
	}
}

// runMatchLength is matchLength with the lengths of the runs. The result can be more than the maximum length.
//
// Parameters:
//   - pixels: the picture.
//   - runs: the number of equal pixels from each position.
//   - a, b: the start of the parts, which have the same first pixel.
func runMatchLength(pixels []uint32, runs []uint16, a, b int) int {
	length := 0
	for {
		runA, runB := int(runs[a]), int(runs[b])
		if runA != runB {
			return length + min(runA, runB)
		}
		length += runA
		a += runA
		b += runA
		if length > maximumLength || b >= len(pixels) || pixels[a] != pixels[b] {
			return length
		}
	}
}

// nearDistances returns the distances that have the 32 smallest codes.
//
// Parameters:
//   - width: the width of the picture.
//
// It returns all distances, and the distances to pixels that the pixel to the left cannot reach.
func nearDistances(width int) (all, added []int) {
	var byCode [32]int
	for y := 0; y <= 6; y++ {
		for x := -6; x <= 6; x++ {
			if distance := y*width + x; distance > 0 {
				if code := distanceCode(width, distance) - 1; code < len(byCode) {
					byCode[code] = distance
				}
			}
		}
	}
	for _, distance := range byCode {
		if distance != 0 {
			all = append(all, distance)
		}
	}
	for _, distance := range all {
		if !slices.Contains(all, distance-1) {
			added = append(added, distance)
		}
	}
	return all, added
}

// runTokens makes tokens that copy only from the pixel to the left or above.
//
// Parameters:
//   - dst: the memory for the tokens.
//   - pixels: the picture.
//   - width: its width.
func runTokens(dst []token, pixels []uint32, width int) []token {
	dst = append(dst[:0], token{literalToken, 1, pixels[0]})
	for i := 1; i < len(pixels); {
		limit := min(len(pixels)-i, maximumLength)
		length, distance := matchLength(pixels, i, i-1, limit), 1
		if i >= width {
			if n := matchLength(pixels, i, i-width, limit); n > length {
				length, distance = n, width
			}
		}
		if length < minimumLength {
			dst = append(dst, token{literalToken, 1, pixels[i]})
			i++
			continue
		}
		dst = append(dst, token{copyToken, uint16(length), uint32(distance)})
		i += length
	}
	return dst
}

// matchTokens makes tokens from the matches.
//
// Parameters:
//   - dst: the memory for the tokens.
//   - pixels: the picture.
//   - matches: the best match for each pixel.
func matchTokens(dst []token, pixels []uint32, matches []match) []token {
	dst = dst[:0]
	size := len(pixels)
	for i := 0; i < size; {
		m, length := matches[i], 1
		if m.length() >= minimumLength {
			// A shorter copy can be better, if the match after it is longer. Find the length where this copy and the
			// next one together get the farthest.
			reach := 0
			for j := i + 1; j <= min(i+m.length(), size-1); j++ {
				end := j + 1
				if n := matches[j].length(); n >= minimumLength {
					end = j + n
				}
				if end > reach {
					length, reach = j-i, end
					if reach >= size {
						break
					}
				}
			}
		}
		if length == 1 {
			dst = append(dst, token{literalToken, 1, pixels[i]})
		} else {
			dst = append(dst, token{copyToken, uint16(length), uint32(m.distance())})
		}
		i += length
	}
	return dst
}
