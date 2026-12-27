package webp

import "encoding/binary"

// These constants describe the container format. Origin: src/webp/format_constants.h.
const (
	tagSize         = 4
	chunkHeaderSize = 8  // The tag and the size of a chunk.
	riffHeaderSize  = 12 // "RIFF", the size and "WEBP".
	frameHeaderSize = 16 // The contents of a chunk ANMF before its image.
	animChunkSize   = 6
	vp8xChunkSize   = 10

	maxCanvasSize     = 1 << 24
	maxImageArea      = 1 << 32
	maxLoopCount      = 1 << 16
	maxDuration       = 1 << 24
	maxPositionOffset = 1 << 24
	maxChunkPayload   = 1<<32 - 1 - chunkHeaderSize - 1

	vp8FrameHeaderSize  = 10
	vp8lFrameHeaderSize = 5
	vp8lMagicByte       = 0x2f
)

// tag is the four characters that identify a chunk.
type tag [tagSize]byte

// These are the tags of the chunks that the format defines.
var (
	tagRIFF = tag{'R', 'I', 'F', 'F'}
	tagWEBP = tag{'W', 'E', 'B', 'P'}
	tagVP8X = tag{'V', 'P', '8', 'X'}
	tagICCP = tag{'I', 'C', 'C', 'P'}
	tagANIM = tag{'A', 'N', 'I', 'M'}
	tagANMF = tag{'A', 'N', 'M', 'F'}
	tagALPH = tag{'A', 'L', 'P', 'H'}
	tagVP8  = tag{'V', 'P', '8', ' '}
	tagVP8L = tag{'V', 'P', '8', 'L'}
	tagEXIF = tag{'E', 'X', 'I', 'F'}
	tagXMP  = tag{'X', 'M', 'P', ' '}
)

// Flags has the features that the header of an extended file lists.
type Flags uint32

// These are the bits of Flags.
const (
	FlagAnimation Flags = 1 << (iota + 1)
	FlagXMP
	FlagEXIF
	FlagAlpha
	FlagICCP

	allFlags = FlagAnimation | FlagXMP | FlagEXIF | FlagAlpha | FlagICCP
)

// Blend tells how to put a frame of an animation on the canvas.
type Blend uint8

// These are the values of Blend.
const (
	BlendAlpha Blend = iota // Mix the frame with the canvas, with the alpha values of the frame.
	BlendNone               // Replace the pixels of the canvas.
)

// Dispose tells what to do with the area of a frame before the next frame.
type Dispose uint8

// These are the values of Dispose.
const (
	DisposeNone       Dispose = iota // Keep the pixels.
	DisposeBackground                // Fill the area with the background color.
)

// tagAt returns the tag at the start of the data.
//
// Parameters:
//   - data: at least four bytes.
func tagAt(data []byte) tag { return tag(data[:tagSize]) }

// padded returns the size of the contents of a chunk in the file, which is always even.
//
// Parameters:
//   - size: the size without padding.
func padded(size uint32) uint32 { return size + size&1 }

// getLE24 reads a 24-bit number.
//
// Parameters:
//   - data: at least three bytes.
func getLE24(data []byte) int { return int(data[0]) | int(data[1])<<8 | int(data[2])<<16 }

// putLE24 writes a 24-bit number.
//
// Parameters:
//   - data: at least three bytes.
//   - v: the number.
func putLE24(data []byte, v int) {
	data[0], data[1], data[2] = byte(v), byte(v>>8), byte(v>>16)
}

// putChunkHeader writes the tag and the size of a chunk.
//
// Parameters:
//   - data: the destination, at least chunkHeaderSize bytes.
//   - t: the tag.
//   - size: the size of the contents.
func putChunkHeader(data []byte, t tag, size int) {
	copy(data, t[:])
	binary.LittleEndian.PutUint32(data[tagSize:], uint32(size))
}

// appendChunk appends a chunk with its padding.
//
// Parameters:
//   - dst: the file.
//   - t: the tag.
//   - contents: the contents of the chunk.
func appendChunk(dst []byte, t tag, contents []byte) []byte {
	dst = append(dst, t[:]...)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(contents)))
	dst = append(dst, contents...)
	if len(contents)&1 != 0 {
		dst = append(dst, 0)
	}
	return dst
}
