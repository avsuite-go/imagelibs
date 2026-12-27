package webp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// DemuxState tells which part of a file a Demuxer has read.
type DemuxState uint8

// These are the values of DemuxState.
const (
	DemuxParsingHeader DemuxState = iota // The header is not complete.
	DemuxParsedHeader                    // The header is complete, but the file is not.
	DemuxDone                            // The file is complete.
)

// Frame is one frame of an animation, or the image of a file without animation.
type Frame struct {
	X, Y          int // The position on the canvas.
	Width, Height int
	Duration      int // The duration in milliseconds.
	Dispose       Dispose
	Blend         Blend
	HasAlpha      bool
	Complete      bool   // False if the end of the image is missing.
	Data          []byte // The compressed image, with its alpha chunk. It is a part of the data of the Demuxer.

	image, alpha section
}

// section is a part of the file, with the chunk header.
type section struct{ start, size int }

// chunk is a chunk of a file.
type chunk struct {
	tag  tag
	data []byte
}

// Demuxer finds the frames and the metadata in a file. It does not decode the images.
//
// Origin: src/demux/demux.c.
type Demuxer struct {
	State            DemuxState
	Flags            Flags
	Width, Height    int    // The size of the canvas.
	LoopCount        int    // The number of times to show the animation. Zero is no limit.
	Background       uint32 // The background color, with the bytes B, G, R, A from low to high.
	Frames           []Frame
	chunks           []chunk
	data             []byte
	pos, end         int // The position and the end of the data.
	riffEnd          int // The end of the file, which can be after the end of the data.
	isExtended       bool
	hasAnimationInfo bool
}

// parser is the function that reads the first chunk and all that follows it.
type parser struct {
	parse func(*Demuxer) error
	valid func(*Demuxer) bool
}

// parsers has the parser for each possible first chunk.
var parsers = map[tag]parser{
	tagVP8:  {(*Demuxer).parseSingleImage, (*Demuxer).isValidSimple},
	tagVP8L: {(*Demuxer).parseSingleImage, (*Demuxer).isValidSimple},
	tagVP8X: {(*Demuxer).parseExtended, (*Demuxer).isValidExtended},
}

// NewDemuxer reads the structure of a complete file. The data can also be a compressed image without the RIFF header.
//
// Parameters:
//   - data: the file. The Demuxer and its frames keep parts of it, so do not change it.
func NewDemuxer(data []byte) (*Demuxer, error) {
	d, err := NewPartialDemuxer(data)
	if err != nil {
		return nil, err
	}
	if len(data) < d.riffEnd {
		return nil, ErrNotEnoughData
	}
	return d, nil
}

// NewPartialDemuxer is like NewDemuxer, but the end of the file can be missing. The field State tells which part is
// available. The error is ErrNotEnoughData if the RIFF header is not complete.
//
// Parameters:
//   - data: the file, or its first bytes.
func NewPartialDemuxer(data []byte) (*Demuxer, error) {
	d := &Demuxer{Width: -1, Height: -1, LoopCount: 1, Background: 0xffffffff, data: data, end: len(data)}
	switch err := d.readRIFF(); {
	case err == ErrNotEnoughData:
		return nil, err
	case err != nil:
		return newRawDemuxer(data)
	}
	isPartial := d.end < d.riffEnd
	p, found := parsers[tagAt(d.data[d.pos:])]
	if !found {
		return nil, fmt.Errorf("%w: the first chunk is not known", ErrInvalidData)
	}
	err := p.parse(d)
	switch {
	case err == nil:
		d.State = DemuxDone
	case err != ErrNotEnoughData:
		return nil, err
	case !isPartial:
		return nil, fmt.Errorf("%w: a chunk is larger than the file", ErrInvalidData)
	}
	if !p.valid(d) {
		return nil, fmt.Errorf("%w: the chunks do not agree", ErrInvalidData)
	}
	for i := range d.Frames {
		d.Frames[i].Data = d.payload(&d.Frames[i])
	}
	return d, nil
}

// newRawDemuxer makes a Demuxer for a compressed image without the RIFF header.
//
// Parameters:
//   - data: the image.
func newRawDemuxer(data []byte) (*Demuxer, error) {
	f, err := GetFeatures(data)
	if err != nil {
		return nil, err
	}
	d := &Demuxer{
		State: DemuxDone, Width: f.Width, Height: f.Height, LoopCount: 1, Background: 0xffffffff, data: data,
		Frames: []Frame{{Width: f.Width, Height: f.Height, HasAlpha: f.HasAlpha, Complete: true, Data: data}},
	}
	if f.HasAlpha {
		d.Flags = FlagAlpha
	}
	return d, nil
}

// Chunks returns the contents of all chunks with a tag, such as "EXIF" or "ICCP".
//
// Parameters:
//   - name: the four characters of the tag.
func (d *Demuxer) Chunks(name string) [][]byte {
	var list [][]byte
	for _, c := range d.chunks {
		if string(c.tag[:]) == name {
			list = append(list, c.data)
		}
	}
	return list
}

// available returns the number of bytes after the position.
func (d *Demuxer) available() int { return d.end - d.pos }

// exceeds tells if a part is larger than the rest of the file.
//
// Parameters:
//   - size: the size of the part.
func (d *Demuxer) exceeds(size uint32) bool { return int64(size) > int64(d.riffEnd-d.pos) }

// lacks tells if a part is not available completely.
//
// Parameters:
//   - size: the size of the part.
func (d *Demuxer) lacks(size uint32) bool { return int64(size) > int64(d.available()) }

// next returns the next bytes and moves the position.
//
// Parameters:
//   - n: the number of bytes.
func (d *Demuxer) next(n int) []byte {
	d.pos += n
	return d.data[d.pos-n : d.pos]
}

// readChunkHeader reads the tag and the size of a chunk.
func (d *Demuxer) readChunkHeader() (tag, uint32, error) {
	header := d.next(chunkHeaderSize)
	size := binary.LittleEndian.Uint32(header[tagSize:])
	if size > maxChunkPayload || d.exceeds(padded(size)) {
		return tag{}, 0, fmt.Errorf("%w: wrong size of a chunk", ErrInvalidData)
	}
	return tagAt(header), size, nil
}

// readRIFF reads the RIFF header.
func (d *Demuxer) readRIFF() error {
	if d.end < riffHeaderSize+chunkHeaderSize {
		return ErrNotEnoughData
	}
	size := binary.LittleEndian.Uint32(d.data[tagSize:])
	if tagAt(d.data) != tagRIFF || tagAt(d.data[chunkHeaderSize:]) != tagWEBP ||
		size < chunkHeaderSize || size > maxChunkPayload {
		return ErrInvalidData
	}
	d.riffEnd = int(size) + chunkHeaderSize
	d.end = min(d.end, d.riffEnd)
	d.pos = riffHeaderSize
	return nil
}

// storeFrame reads the chunks of one image.
//
// Parameters:
//   - minSize: the number of bytes that must be available.
//   - f: receives the properties of the image.
//
// The error ErrNotEnoughData tells that a part of the image is missing. The frame can have data in that case also.
func (d *Demuxer) storeFrame(minSize uint32, f *Frame) error {
	if d.available() < chunkHeaderSize || d.lacks(minSize) {
		return ErrNotEnoughData
	}
	for {
		start := d.pos
		t, size, err := d.readChunkHeader()
		if err != nil {
			return err
		}
		payload := min(int64(padded(size)), int64(d.available()))
		part := section{start, chunkHeaderSize + int(payload)}
		if d.lacks(padded(size)) {
			err = ErrNotEnoughData
		}
		switch {
		case t == tagALPH && f.alpha.size == 0:
			f.alpha, f.HasAlpha = part, true
		case t == tagVP8L && f.alpha.size > 0:
			return fmt.Errorf("%w: a lossless image with a chunk ALPH", ErrInvalidData)
		case (t == tagVP8 || t == tagVP8L) && f.image.size == 0:
			features, featuresErr := GetFeatures(d.data[start : start+part.size])
			if err != nil && featuresErr == ErrNotEnoughData {
				return ErrNotEnoughData
			} else if featuresErr != nil {
				return errors.Join(ErrInvalidData, featuresErr)
			}
			f.image, f.Complete = part, err == nil
			f.Width, f.Height = features.Width, features.Height
			f.HasAlpha = f.HasAlpha || features.HasAlpha
		default:
			// This chunk is not a part of the image.
			d.pos = start
			return err
		}
		d.pos += int(payload)
		if d.pos != d.riffEnd && d.available() < chunkHeaderSize {
			err = ErrNotEnoughData
		}
		if err != nil || d.pos == d.riffEnd {
			return err
		}
	}
}

// parseAnimationFrame reads the contents of a chunk ANMF.
//
// Parameters:
//   - size: the size of the chunk with its padding.
func (d *Demuxer) parseAnimationFrame(size uint32) error {
	if d.exceeds(frameHeaderSize) || size < frameHeaderSize {
		return fmt.Errorf("%w: a frame is too short", ErrInvalidData)
	}
	if d.available() < frameHeaderSize {
		return ErrNotEnoughData
	}
	f := parseFrameHeader(d.next(frameHeaderSize))
	if uint64(f.Width)*uint64(f.Height) >= maxImageArea {
		return fmt.Errorf("%w: a frame is too large", ErrInvalidData)
	}
	start := d.pos
	err := d.storeFrame(size-frameHeaderSize, &f)
	if err != nil && err != ErrNotEnoughData {
		return err
	}
	if int64(d.pos-start) > int64(size-frameHeaderSize) {
		return fmt.Errorf("%w: an image is larger than its frame", ErrInvalidData)
	}
	hasData := f.image.size > 0 || f.alpha.size > 0
	if hasData && d.Flags&FlagAnimation != 0 {
		d.Frames = append(d.Frames, f)
	}
	return err
}

// parseFrameHeader reads the first bytes of a chunk ANMF.
//
// Parameters:
//   - data: at least frameHeaderSize bytes.
func parseFrameHeader(data []byte) Frame {
	return Frame{
		X: 2 * getLE24(data), Y: 2 * getLE24(data[3:]),
		Width: 1 + getLE24(data[6:]), Height: 1 + getLE24(data[9:]),
		Duration: getLE24(data[12:]), Dispose: Dispose(data[15] & 1), Blend: Blend(data[15] >> 1 & 1),
	}
}

// parseSingleImage reads the image of a file without animation.
func (d *Demuxer) parseSingleImage() error {
	if len(d.Frames) > 0 || d.exceeds(chunkHeaderSize) {
		return fmt.Errorf("%w: more than one image", ErrInvalidData)
	}
	if d.available() < chunkHeaderSize {
		return ErrNotEnoughData
	}
	var f Frame
	err := d.storeFrame(0, &f)
	if err != nil && err != ErrNotEnoughData {
		return err
	}
	// Remove the alpha chunk if the header does not announce it.
	if d.Flags&FlagAlpha == 0 && f.alpha.size > 0 {
		f.alpha, f.HasAlpha = section{}, false
	}
	if !d.isExtended && f.Width > 0 && f.Height > 0 {
		d.State = DemuxParsedHeader
		d.Width, d.Height = f.Width, f.Height
		if f.HasAlpha {
			d.Flags |= FlagAlpha
		}
	}
	d.Frames = append(d.Frames, f)
	return err
}

// parseExtended reads a file that starts with a chunk VP8X.
func (d *Demuxer) parseExtended() error {
	if d.available() < chunkHeaderSize {
		return ErrNotEnoughData
	}
	d.isExtended = true
	_, size, err := d.readChunkHeader()
	if err != nil {
		return err
	}
	if size < vp8xChunkSize {
		return fmt.Errorf("%w: wrong size of the chunk VP8X", ErrInvalidData)
	}
	if d.lacks(padded(size)) {
		return ErrNotEnoughData
	}
	header := d.next(int(padded(size)))
	d.Flags = Flags(header[0])
	d.Width, d.Height = 1+getLE24(header[4:]), 1+getLE24(header[7:])
	if uint64(d.Width)*uint64(d.Height) >= maxImageArea {
		return fmt.Errorf("%w: the canvas is too large", ErrInvalidData)
	}
	d.State = DemuxParsedHeader
	if d.exceeds(chunkHeaderSize) {
		return fmt.Errorf("%w: no image", ErrInvalidData)
	}
	for {
		if d.available() < chunkHeaderSize {
			return ErrNotEnoughData
		}
		if err := d.parseExtendedChunk(); err != nil {
			return err
		}
		if d.pos == d.riffEnd {
			return nil
		}
	}
}

// parseExtendedChunk reads one of the chunks after the chunk VP8X.
func (d *Demuxer) parseExtendedChunk() error {
	start := d.pos
	t, size, err := d.readChunkHeader()
	if err != nil {
		return err
	}
	switch t {
	case tagVP8X:
		return fmt.Errorf("%w: two chunks VP8X", ErrInvalidData)
	case tagALPH, tagVP8, tagVP8L:
		if d.hasAnimationInfo || d.Flags&FlagAnimation != 0 {
			return fmt.Errorf("%w: an animation has an image without a frame", ErrInvalidData)
		}
		d.pos = start
		return d.atEnd(d.parseSingleImage())
	case tagANMF:
		if !d.hasAnimationInfo {
			return fmt.Errorf("%w: a frame before the chunk ANIM", ErrInvalidData)
		}
		return d.atEnd(d.parseAnimationFrame(padded(size)))
	case tagANIM:
		if padded(size) < animChunkSize {
			return fmt.Errorf("%w: wrong size of the chunk ANIM", ErrInvalidData)
		}
	}
	if d.lacks(padded(size)) {
		return ErrNotEnoughData
	}
	data := d.next(int(padded(size)))[:size]
	switch t {
	case tagANIM:
		if !d.hasAnimationInfo {
			d.hasAnimationInfo = true
			d.Background = binary.LittleEndian.Uint32(data)
			d.LoopCount = int(binary.LittleEndian.Uint16(data[tagSize:animChunkSize]))
		}
	case tagICCP, tagEXIF, tagXMP:
		// Ignore metadata that the header does not announce.
		if d.Flags&metadataFlags[t] != 0 {
			d.chunks = append(d.chunks, chunk{t, data})
		}
	default:
		d.chunks = append(d.chunks, chunk{t, data})
	}
	return nil
}

// atEnd changes the error of an image at the end of an incomplete file to ErrNotEnoughData. The C library does this
// too, so that the frames before the damaged image stay available.
//
// Parameters:
//   - err: the error, or nil.
func (d *Demuxer) atEnd(err error) error {
	if d.pos != d.riffEnd && d.available() < chunkHeaderSize {
		return ErrNotEnoughData
	}
	return err
}

// metadataFlags has the bit in the header for each type of metadata.
var metadataFlags = map[tag]Flags{tagICCP: FlagICCP, tagEXIF: FlagEXIF, tagXMP: FlagXMP}

// isValidSimple examines a file without a chunk VP8X.
func (d *Demuxer) isValidSimple() bool {
	if d.State == DemuxParsingHeader {
		return true
	}
	return d.Width > 0 && d.Height > 0 && len(d.Frames) > 0 && d.Frames[0].Width > 0 && d.Frames[0].Height > 0
}

// isValidExtended examines a file with a chunk VP8X.
func (d *Demuxer) isValidExtended() bool {
	if d.State == DemuxParsingHeader {
		return true
	}
	if d.State == DemuxDone && len(d.Frames) == 0 || d.Flags&^allFlags != 0 {
		return false
	}
	isAnimation := d.Flags&FlagAnimation != 0
	if !isAnimation && len(d.Frames) > 1 {
		return false
	}
	// Only the last frame can be incomplete, and only in an incomplete file.
	incomplete := slices.IndexFunc(d.Frames, func(f Frame) bool { return !f.Complete })
	if incomplete >= 0 && (d.State == DemuxDone || incomplete != len(d.Frames)-1) {
		return false
	}
	return !slices.ContainsFunc(d.Frames, func(f Frame) bool { return !d.isValidFrame(&f, isAnimation) })
}

// isValidFrame examines the size and the position of a frame, and the order of its chunks.
//
// Parameters:
//   - f: the frame.
//   - isAnimation: false if the frame must fill the canvas.
func (d *Demuxer) isValidFrame(f *Frame, isAnimation bool) bool {
	if f.alpha.size > 0 && f.image.size > 0 && f.alpha.start > f.image.start {
		return false
	}
	if f.Width <= 0 || f.Height <= 0 {
		return !f.Complete
	}
	if isAnimation {
		return f.X+f.Width <= d.Width && f.Y+f.Height <= d.Height
	}
	return f.X == 0 && f.Y == 0 && f.Width == d.Width && f.Height == d.Height
}

// payload returns the compressed image of a frame, from its alpha chunk to the end of the image.
//
// Parameters:
//   - f: the frame.
func (d *Demuxer) payload(f *Frame) []byte {
	start, end := f.image.start, f.image.start+f.image.size
	if f.alpha.size > 0 {
		start = f.alpha.start
		if f.image.size == 0 {
			end = start + f.alpha.size
		}
	}
	return d.data[start:end]
}
