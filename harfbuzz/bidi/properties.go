package bidi

// Class is the bidirectional class of a character.
type Class uint8

// The bidirectional classes.
const (
	L   Class = iota // Left to right
	R                // Right to left
	AL               // Arabic letter
	EN               // European number
	ES               // European separator
	ET               // European terminator
	AN               // Arabic number
	CS               // Common separator
	NSM              // Mark without a width
	BN               // Neutral control character
	B                // Paragraph separator
	S                // Segment separator
	WS               // White space
	ON               // Other neutral character
	LRE              // Left-to-right embedding
	LRO              // Left-to-right override
	RLE              // Right-to-left embedding
	RLO              // Right-to-left override
	PDF              // End of an embedding or override
	LRI              // Left-to-right isolate
	RLI              // Right-to-left isolate
	FSI              // Isolate with the direction of its first strong character
	PDI              // End of an isolate
)

// set is a set of classes.
type set uint32

// The sets of classes in the rules of the algorithm.
const (
	strong     = set(1<<L | 1<<R | 1<<AL)
	removed    = set(1<<LRE | 1<<LRO | 1<<RLE | 1<<RLO | 1<<PDF | 1<<BN)
	initiators = set(1<<LRI | 1<<RLI | 1<<FSI)
	isolates   = initiators | 1<<PDI
	neutral    = set(1<<B|1<<S|1<<WS|1<<ON) | isolates
	separators = set(1<<B | 1<<S)
)

// has tells if the class c is in the set.
func (s set) has(c Class) bool { return s>>c&1 != 0 }

// joining tells how an Arabic letter connects with its neighbours.
type joining uint8

const (
	nonJoining   joining = iota
	rightJoining         // Connects with the letter before it
	dualJoining          // Connects with both letters
	joinCausing          // Has no other shape, but its neighbours connect with it
	transparent          // Is not important for its neighbours
	leftJoining          // Connects with the letter after it
)

// properties returns the class and the joining type of the character r.
func properties(r rune) (Class, joining) {
	if uint32(r) > 0x10FFFF {
		return L, nonJoining
	}
	p := propertyBlocks[int(propertyIndex[r>>8])<<8|int(r&0xFF)]
	return Class(p & 0x1F), joining(p >> 5)
}

// ClassOf returns the bidirectional class of the character r.
func ClassOf(r rune) Class {
	c, _ := properties(r)
	return c
}
