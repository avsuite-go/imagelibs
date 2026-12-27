package webp

import (
	"encoding/binary"
	"fmt"
)

// Format is the type of compression of a picture.
type Format uint8

// These are the values of Format.
const (
	FormatMixed    Format = iota // The file is an animation, or the format is not known.
	FormatLossy                  // The picture uses VP8.
	FormatLossless               // The picture uses VP8L.
)

// Features has the properties of a file that the headers show.
type Features struct {
	Width, Height int
	HasAlpha      bool // The picture can have transparent pixels.
	HasAnimation  bool
	Format        Format
}

// headerReader reads the headers of a file from the start to the compressed image.
//
// Origin: src/dec/webp_dec.c.
type headerReader struct {
	data     []byte // The part that is not read yet.
	riffSize uint32 // The size in the RIFF header, or 0 if there is no such header.
	hasVP8X  bool
	flags    Flags
	width    int
	height   int
	hasALPH  bool
	lossless bool
}

// GetFeatures reads the headers of a file. The data can be the start of a file, or a compressed image without the RIFF
// header.
//
// Parameters:
//   - data: the file, or its first bytes.
//
// The error is ErrNotEnoughData if the data has too few bytes, and ErrInvalidData if it is not a WebP file.
func GetFeatures(data []byte) (Features, error) {
	r := headerReader{data: data}
	if len(data) < riffHeaderSize {
		return Features{}, ErrNotEnoughData
	}
	if err := r.readRIFF(); err != nil {
		return Features{}, err
	}
	if err := r.readVP8X(); err != nil {
		return Features{}, err
	}
	f := Features{
		Width: r.width, Height: r.height,
		HasAlpha: r.flags&FlagAlpha != 0, HasAnimation: r.flags&FlagAnimation != 0,
	}
	if f.HasAnimation {
		return f, nil
	}
	err := r.readImage(&f)
	if err == ErrNotEnoughData && r.hasVP8X {
		// The header of an extended file is sufficient.
		err = nil
	}
	if err != nil {
		return Features{}, err
	}
	f.HasAlpha = f.HasAlpha || r.hasALPH
	return f, nil
}

// readRIFF skips the RIFF header, if there is one.
func (r *headerReader) readRIFF() error {
	if tagAt(r.data) != tagRIFF {
		return nil
	}
	size := binary.LittleEndian.Uint32(r.data[tagSize:])
	if tagAt(r.data[chunkHeaderSize:]) != tagWEBP || size < tagSize+chunkHeaderSize || size > maxChunkPayload {
		return fmt.Errorf("%w: wrong RIFF header", ErrInvalidData)
	}
	r.riffSize = size
	r.data = r.data[riffHeaderSize:]
	return nil
}

// readVP8X reads the header of an extended file, if there is one.
func (r *headerReader) readVP8X() error {
	if len(r.data) < chunkHeaderSize {
		return ErrNotEnoughData
	}
	if tagAt(r.data) != tagVP8X {
		return nil
	}
	if binary.LittleEndian.Uint32(r.data[tagSize:]) != vp8xChunkSize {
		return fmt.Errorf("%w: wrong size of the chunk VP8X", ErrInvalidData)
	}
	if len(r.data) < chunkHeaderSize+vp8xChunkSize {
		return ErrNotEnoughData
	}
	r.flags = Flags(binary.LittleEndian.Uint32(r.data[8:]))
	r.width, r.height = 1+getLE24(r.data[12:]), 1+getLE24(r.data[15:])
	if uint64(r.width)*uint64(r.height) >= maxImageArea {
		return fmt.Errorf("%w: the picture is too large", ErrInvalidData)
	}
	if r.riffSize == 0 {
		return fmt.Errorf("%w: the chunk VP8X is not in a RIFF file", ErrInvalidData)
	}
	r.hasVP8X = true
	r.data = r.data[chunkHeaderSize+vp8xChunkSize:]
	return nil
}

// readImage finds the compressed image and reads its properties.
//
// Parameters:
//   - f: receives the size, the format and the use of alpha.
func (r *headerReader) readImage(f *Features) error {
	if len(r.data) < tagSize {
		return ErrNotEnoughData
	}
	if r.hasVP8X || r.riffSize == 0 && tagAt(r.data) == tagALPH {
		if err := r.skipOptionalChunks(); err != nil {
			return err
		}
	}
	size, err := r.readImageHeader()
	if err != nil {
		return err
	}
	f.Format = FormatLossy
	headerSize, info := vp8FrameHeaderSize, getVP8Info
	if r.lossless {
		f.Format = FormatLossless
		headerSize, info = vp8lFrameHeaderSize, getVP8LInfo
	}
	if len(r.data) < headerSize {
		return ErrNotEnoughData
	}
	image, ok := info(r.data, size)
	if !ok {
		return fmt.Errorf("%w: wrong header of the image", ErrInvalidData)
	}
	if r.hasVP8X && (image.width != r.width || image.height != r.height) {
		return fmt.Errorf("%w: the image has a different size than the canvas", ErrInvalidData)
	}
	f.Width, f.Height = image.width, image.height
	if r.lossless {
		f.HasAlpha = image.hasAlpha
	}
	return nil
}

// skipOptionalChunks skips the chunks before the image, such as a color profile.
func (r *headerReader) skipOptionalChunks() error {
	total := uint32(tagSize + chunkHeaderSize + vp8xChunkSize)
	for {
		if len(r.data) < chunkHeaderSize {
			return ErrNotEnoughData
		}
		size := binary.LittleEndian.Uint32(r.data[tagSize:])
		if size > maxChunkPayload {
			return fmt.Errorf("%w: wrong size of a chunk", ErrInvalidData)
		}
		diskSize := chunkHeaderSize + padded(size)
		total += diskSize
		if r.riffSize > 0 && total > r.riffSize {
			return fmt.Errorf("%w: a chunk is larger than the file", ErrInvalidData)
		}
		t := tagAt(r.data)
		if t == tagVP8 || t == tagVP8L {
			return nil
		}
		if uint64(len(r.data)) < uint64(diskSize) {
			return ErrNotEnoughData
		}
		r.hasALPH = r.hasALPH || t == tagALPH
		r.data = r.data[diskSize:]
	}
}

// readImageHeader skips the header of the chunk VP8 or VP8L, if there is one. The result is the size of the image.
func (r *headerReader) readImageHeader() (uint32, error) {
	if len(r.data) < chunkHeaderSize {
		return 0, ErrNotEnoughData
	}
	t := tagAt(r.data)
	if t != tagVP8 && t != tagVP8L {
		r.lossless = isVP8L(r.data)
		return uint32(min(uint64(len(r.data)), maxChunkPayload)), nil
	}
	const minimalSize = tagSize + chunkHeaderSize
	size := binary.LittleEndian.Uint32(r.data[tagSize:])
	if r.riffSize >= minimalSize && size > r.riffSize-minimalSize || size > maxChunkPayload {
		return 0, fmt.Errorf("%w: the image is larger than the file", ErrInvalidData)
	}
	r.lossless = t == tagVP8L
	r.data = r.data[chunkHeaderSize:]
	return size, nil
}

// imageInfo has the properties in the header of a compressed image.
type imageInfo struct {
	width, height int
	hasAlpha      bool
}

// getVP8Info reads the header of a lossy image. The second result is false if the header is not correct.
//
// Origin: VP8GetInfo in src/dec/vp8_dec.c.
//
// Parameters:
//   - data: the image, or its first bytes.
//   - size: the size of the complete image.
func getVP8Info(data []byte, size uint32) (imageInfo, bool) {
	if len(data) < vp8FrameHeaderSize || data[3] != 0x9d || data[4] != 0x01 || data[5] != 0x2a {
		return imageInfo{}, false
	}
	bits := uint32(getLE24(data))
	info := imageInfo{
		width:  int(binary.LittleEndian.Uint16(data[6:]) & 0x3fff),
		height: int(binary.LittleEndian.Uint16(data[8:]) & 0x3fff),
	}
	isKeyFrame, profile, isVisible, partitionSize := bits&1 == 0, bits>>1&7, bits>>4&1 != 0, bits>>5
	ok := isKeyFrame && profile <= 3 && isVisible && partitionSize < size && info.width > 0 && info.height > 0
	return info, ok
}

// isVP8L tells if the data starts with the header of a lossless image.
//
// Parameters:
//   - data: the image, or its first bytes.
func isVP8L(data []byte) bool {
	return len(data) >= vp8lFrameHeaderSize && data[0] == vp8lMagicByte && data[4]>>5 == 0
}

// getVP8LInfo reads the header of a lossless image. The second result is false if the header is not correct.
//
// Origin: VP8LGetInfo in src/dec/vp8l_dec.c.
//
// Parameters:
//   - data: the image, or its first bytes.
func getVP8LInfo(data []byte, _ uint32) (imageInfo, bool) {
	if !isVP8L(data) {
		return imageInfo{}, false
	}
	bits := binary.LittleEndian.Uint32(data[1:])
	return imageInfo{
		width:    int(bits&0x3fff) + 1,
		height:   int(bits>>14&0x3fff) + 1,
		hasAlpha: bits>>28&1 != 0,
	}, true
}
