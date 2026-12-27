package jpeg

// Limits of the format and of libjpeg-turbo.
const (
	maxDimension       = 65500 // largest width and height
	maxComponents      = 10    // largest number of components in a picture
	maxCompsInScan     = 4     // largest number of components in a scan
	maxSampFactor      = 4     // largest sampling factor
	maxBlocksInMCU     = 10    // largest number of blocks in an MCU of the decoder
	numTables          = 4     // number of slots for quantization and Huffman tables
	numArithTables     = 16    // number of slots for arithmetic conditioning
	dctSize            = 8     // width and height of a block
	centerSample8      = 128   // middle sample value for 8 bits
	maxSupportedBits   = 16    // largest sample precision, lossless pictures only
	defaultArithDCHigh = 1     // default upper bound for the DC conditioning
	defaultArithACK    = 5     // default threshold for the AC conditioning
)

// The markers of a JPEG file.
const (
	markerSOF0  = 0xC0
	markerSOF1  = 0xC1
	markerSOF2  = 0xC2
	markerSOF3  = 0xC3
	markerDHT   = 0xC4
	markerSOF9  = 0xC9
	markerSOF10 = 0xCA
	markerSOF11 = 0xCB
	markerDAC   = 0xCC
	markerRST0  = 0xD0
	markerRST7  = 0xD7
	markerSOI   = 0xD8
	markerEOI   = 0xD9
	markerSOS   = 0xDA
	markerDQT   = 0xDB
	markerDNL   = 0xDC
	markerDRI   = 0xDD
	markerAPP0  = 0xE0
	markerAPP14 = 0xEE
	markerAPP15 = 0xEF
	markerCOM   = 0xFE
	markerTEM   = 0x01
)

// ColorSpace is the meaning of the components of a pixel.
type ColorSpace uint8

// The color spaces.
const (
	ColorUnknown ColorSpace = iota // no known meaning, the library does not convert the components
	ColorGray                      // one component
	ColorRGB                       // red, green, blue
	ColorYCbCr                     // luminance and two color differences
	ColorCMYK                      // cyan, magenta, yellow, black
	ColorYCCK                      // YCbCr of the inverse of CMY, and black
)

// String returns the name of the color space.
func (c ColorSpace) String() string {
	names := [...]string{"unknown", "Gray", "RGB", "YCbCr", "CMYK", "YCCK"}
	if int(c) < len(names) {
		return names[c]
	}
	return names[0]
}

// components returns the number of components of a color space, or 0 if it is not known.
func (c ColorSpace) components() int {
	return [...]int{0, 1, 3, 3, 4, 4}[c]
}

// DCTMethod selects the algorithm of the discrete cosine transform.
type DCTMethod uint8

// The transform algorithms.
const (
	DCTSlow  DCTMethod = iota // accurate integer algorithm, the default
	DCTFast                   // integer algorithm with less accuracy
	DCTFloat                  // floating-point algorithm
)

// QuantTable holds the 64 divisors of a quantization table in natural (row) order.
type QuantTable [blockSize]uint16

// Component describes one component of a picture.
type Component struct {
	ID         uint8 // identifier in the file
	H, V       int   // horizontal and vertical sampling factors
	QuantTable int   // number of the quantization table
}

// Density is the pixel density or the pixel aspect ratio in a JFIF marker.
type Density struct {
	Unit uint8  // 0 is an aspect ratio, 1 is pixels per inch, 2 is pixels per centimetre
	X, Y uint16 // horizontal and vertical density
}

// Marker is an application marker or a comment.
type Marker struct {
	Code uint8  // 0xE0 to 0xEF for APP0 to APP15, 0xFE for a comment
	Data []byte // contents without the length field
}

// sample is the type of one sample: uint8 for a precision of 8 bits or less, uint16 for more bits.
type sample interface{ uint8 | uint16 }

// ceilDiv divides and rounds up.
//
// Parameters: a is the dividend and is not negative; b is the divisor.
func ceilDiv(a, b int) int { return (a + b - 1) / b }

// roundUp returns the smallest multiple of b that is not less than a.
//
// Parameters: a is not negative; b is the unit.
func roundUp(a, b int) int { return ceilDiv(a, b) * b }
