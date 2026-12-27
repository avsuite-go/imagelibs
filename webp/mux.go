package webp

import (
	"encoding/binary"
	"fmt"
	"slices"
)

// Mux holds the images and the metadata of a file, and writes the file.
//
// Origin: src/mux/muxedit.c, src/mux/muxinternal.c and src/mux/muxread.c.
type Mux struct {
	images        []muxImage
	chunks        []chunk // All chunks that are not part of an image.
	width, height int     // The size of the canvas, or 0 if it follows from the images.
}

// muxImage is an image of a file, or a frame of an animation.
type muxImage struct {
	header        []byte // The contents of the chunk ANMF before the image, or nil.
	alpha         []byte // The contents of the chunk ALPH, or nil.
	image         []byte
	lossless      bool
	unknown       []chunk
	width, height int
	hasAlpha      bool
}

// Animation has the properties of a complete animation.
type Animation struct {
	Background uint32 // The background color, with the bytes B, G, R, A from low to high.
	LoopCount  int    // The number of times to show the animation. Zero is no limit.
}

// imageTags has the tags of the chunks that belong to an image.
var imageTags = []tag{tagANMF, tagALPH, tagVP8, tagVP8L}

// ReadMux reads a file, so that you can change its metadata or its frames.
//
// Parameters:
//   - data: the file. The Mux keeps parts of it, so do not change it.
func ReadMux(data []byte) (*Mux, error) {
	if len(data) < riffHeaderSize+chunkHeaderSize {
		return nil, ErrNotEnoughData
	}
	riffSize := binary.LittleEndian.Uint32(data[tagSize:])
	if tagAt(data) != tagRIFF || tagAt(data[chunkHeaderSize:]) != tagWEBP || riffSize > maxChunkPayload {
		return nil, fmt.Errorf("%w: wrong RIFF header", ErrInvalidData)
	}
	if first := tagAt(data[riffHeaderSize:]); first != tagVP8 && first != tagVP8L && first != tagVP8X {
		return nil, fmt.Errorf("%w: the first chunk is not known", ErrInvalidData)
	}
	fileSize := uint64(chunkHeaderSize) + uint64(padded(riffSize))
	if fileSize < riffHeaderSize {
		return nil, fmt.Errorf("%w: wrong RIFF header", ErrInvalidData)
	}
	if fileSize > uint64(len(data)) {
		return nil, ErrNotEnoughData
	}
	m := &Mux{}
	var image muxImage // The image that is not complete yet.
	for data := data[riffHeaderSize:fileSize]; len(data) > 0; {
		c, size, err := readChunk(data)
		if err != nil {
			return nil, err
		}
		data = data[size:]
		if c.tag == tagANMF && image.alpha == nil {
			image, err = parseMuxFrame(c.data)
			if err != nil {
				return nil, err
			}
		} else if err := m.addParsedChunk(c, &image); err != nil {
			return nil, err
		}
		if image.image != nil {
			m.images = append(m.images, image)
			image = muxImage{}
		}
	}
	if image.alpha != nil {
		return nil, fmt.Errorf("%w: an alpha chunk without an image", ErrInvalidData)
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return m, nil
}

// addParsedChunk stores a chunk that is not a frame.
//
// Parameters:
//   - c: the chunk.
//   - image: the image that is not complete yet.
func (m *Mux) addParsedChunk(c chunk, image *muxImage) error {
	if slices.Contains(imageTags, c.tag) {
		return image.add(c)
	}
	if image.alpha != nil {
		return fmt.Errorf("%w: an alpha chunk without an image", ErrInvalidData)
	}
	if c.tag == tagVP8X {
		if len(c.data) < vp8xChunkSize {
			return fmt.Errorf("%w: wrong size of the chunk VP8X", ErrInvalidData)
		}
		m.width, m.height = getLE24(c.data[4:])+1, getLE24(c.data[7:])+1
	}
	m.chunks = append(m.chunks, c)
	return nil
}

// readChunk reads the first chunk of the data. The second result is the size of the chunk in the file.
//
// Parameters:
//   - data: the rest of the file.
func readChunk(data []byte) (chunk, int, error) {
	if len(data) < chunkHeaderSize {
		return chunk{}, 0, ErrNotEnoughData
	}
	size := binary.LittleEndian.Uint32(data[tagSize:])
	if size > maxChunkPayload {
		return chunk{}, 0, fmt.Errorf("%w: wrong size of a chunk", ErrInvalidData)
	}
	diskSize := chunkHeaderSize + uint64(padded(size))
	if diskSize > uint64(len(data)) {
		return chunk{}, 0, fmt.Errorf("%w: a chunk is larger than the file", ErrInvalidData)
	}
	return chunk{tagAt(data), data[chunkHeaderSize:][:size:size]}, int(diskSize), nil
}

// parseMuxFrame reads the contents of a chunk ANMF.
//
// Parameters:
//   - data: the contents.
func parseMuxFrame(data []byte) (muxImage, error) {
	if len(data) < frameHeaderSize {
		return muxImage{}, fmt.Errorf("%w: a frame is too short", ErrInvalidData)
	}
	image := muxImage{header: data[:frameHeaderSize:frameHeaderSize]}
	for data = data[frameHeaderSize:]; len(data) > 0; {
		c, size, err := readChunk(data)
		if err != nil {
			return muxImage{}, err
		}
		if err := image.add(c); err != nil {
			return muxImage{}, err
		}
		data = data[size:]
	}
	if image.image == nil {
		return muxImage{}, fmt.Errorf("%w: a frame without an image", ErrInvalidData)
	}
	return image, nil
}

// add stores a chunk in the image. Chunks that the format does not define must be after the image.
//
// Parameters:
//   - c: the chunk.
func (i *muxImage) add(c chunk) error {
	switch {
	case c.tag == tagALPH && i.alpha == nil:
		i.alpha = c.data
		return nil
	case (c.tag == tagVP8 || c.tag == tagVP8L) && i.image == nil:
		return i.setImage(c.data, c.tag == tagVP8L)
	case i.image != nil && isUnknown(c.tag):
		i.unknown = append(i.unknown, c)
		return nil
	}
	return fmt.Errorf("%w: a chunk is not permitted in an image", ErrInvalidData)
}

// setImage stores the compressed image and reads its size.
//
// Parameters:
//   - data: the image without its chunk header.
//   - lossless: true if the format is VP8L.
func (i *muxImage) setImage(data []byte, lossless bool) error {
	info := getVP8Info
	if lossless {
		info = getVP8LInfo
		i.alpha = nil // A lossless image has its own alpha values.
	}
	properties, ok := info(data, uint32(len(data)))
	if !ok {
		return fmt.Errorf("%w: wrong header of the image", ErrInvalidData)
	}
	i.image, i.lossless = data, lossless
	i.width, i.height = properties.width, properties.height
	i.hasAlpha = properties.hasAlpha || i.alpha != nil
	return nil
}

// isUnknown tells if the format does not define a tag.
//
// Parameters:
//   - t: the tag.
func isUnknown(t tag) bool {
	return !slices.Contains(imageTags, t) && !slices.Contains([]tag{tagVP8X, tagANIM, tagICCP, tagEXIF, tagXMP}, t)
}

// find returns the first chunk with a tag, or nil.
//
// Parameters:
//   - t: the tag.
func (m *Mux) find(t tag) []byte {
	if i := slices.IndexFunc(m.chunks, func(c chunk) bool { return c.tag == t }); i >= 0 {
		return m.chunks[i].data
	}
	return nil
}

// count returns the number of chunks with a tag.
//
// Parameters:
//   - t: the tag.
func (m *Mux) count(t tag) (n int) {
	for _, c := range m.chunks {
		if c.tag == t {
			n++
		}
	}
	return n
}

// remove deletes all chunks with a tag, and tells if there was one.
//
// Parameters:
//   - t: the tag.
func (m *Mux) remove(t tag) bool {
	n := len(m.chunks)
	m.chunks = slices.DeleteFunc(m.chunks, func(c chunk) bool { return c.tag == t })
	return len(m.chunks) < n
}

// set replaces all chunks with a tag.
//
// Parameters:
//   - t: the tag.
//   - data: the contents.
func (m *Mux) set(t tag, data []byte) {
	m.remove(t)
	m.chunks = append(m.chunks, chunk{t, data})
}

// metadataTag changes the name of a chunk to a tag. It refuses the chunks of an image.
//
// Parameters:
//   - name: the four characters of the tag.
func metadataTag(name string) (tag, error) {
	if len(name) != tagSize || slices.Contains(imageTags, tag([]byte(name))) {
		return tag{}, fmt.Errorf("%w: the chunk name %q", ErrInvalidArgument, name)
	}
	return tag([]byte(name)), nil
}

// SetChunk stores a chunk, such as "EXIF", "ICCP" or "XMP ". It replaces the chunks with the same name.
//
// Parameters:
//   - name: the four characters of the tag.
//   - data: the contents. The Mux keeps the slice.
func (m *Mux) SetChunk(name string, data []byte) error {
	t, err := metadataTag(name)
	if err != nil {
		return err
	}
	if uint64(len(data)) > maxChunkPayload {
		return fmt.Errorf("%w: the chunk is too large", ErrInvalidArgument)
	}
	m.set(t, data)
	return nil
}

// Chunk returns the contents of a chunk. The error is ErrNotFound if there is none.
//
// Parameters:
//   - name: the four characters of the tag.
func (m *Mux) Chunk(name string) ([]byte, error) {
	t, err := metadataTag(name)
	if err != nil {
		return nil, err
	}
	if m.count(t) == 0 {
		return nil, ErrNotFound
	}
	return m.find(t), nil
}

// DeleteChunk removes all chunks with a name. The error is ErrNotFound if there is none.
//
// Parameters:
//   - name: the four characters of the tag.
func (m *Mux) DeleteChunk(name string) error {
	t, err := metadataTag(name)
	if err != nil {
		return err
	}
	if !m.remove(t) {
		return ErrNotFound
	}
	return nil
}

// newMuxImage makes an image from a file or from a compressed image without a header.
//
// Parameters:
//   - data: the file or the image.
func newMuxImage(data []byte) (muxImage, error) {
	if uint64(len(data)) > maxChunkPayload {
		return muxImage{}, fmt.Errorf("%w: the image is too large", ErrInvalidArgument)
	}
	var image muxImage
	if len(data) < tagSize || tagAt(data) != tagRIFF {
		err := image.setImage(data, isVP8L(data))
		return image, err
	}
	m, err := ReadMux(data)
	if err != nil {
		return image, err
	}
	first := m.images[0]
	image.alpha = first.alpha
	err = image.setImage(first.image, first.lossless)
	return image, err
}

// SetImage replaces all images with one image.
//
// Parameters:
//   - data: a complete file, of which only the image is used, or a compressed image without a header.
func (m *Mux) SetImage(data []byte) error {
	image, err := newMuxImage(data)
	if err != nil {
		return err
	}
	m.images = []muxImage{image}
	return nil
}

// AddFrame appends a frame to the animation.
//
// Parameters:
//   - f: the frame. The function uses X, Y, Duration, Dispose, Blend and Data. X and Y are rounded down to even
//     numbers. Data is a complete file, of which only the image is used, or a compressed image without a header.
func (m *Mux) AddFrame(f Frame) error {
	if len(m.images) > 0 && m.images[0].header == nil {
		return fmt.Errorf("%w: the file has an image without animation", ErrInvalidArgument)
	}
	if f.X < 0 || f.X >= maxPositionOffset || f.Y < 0 || f.Y >= maxPositionOffset ||
		f.Duration < 0 || f.Duration >= maxDuration || f.Dispose > DisposeBackground {
		return fmt.Errorf("%w: a property of the frame is out of range", ErrInvalidArgument)
	}
	image, err := newMuxImage(f.Data)
	if err != nil {
		return err
	}
	image.header = make([]byte, frameHeaderSize)
	putLE24(image.header, f.X/2)
	putLE24(image.header[3:], f.Y/2)
	putLE24(image.header[6:], image.width-1)
	putLE24(image.header[9:], image.height-1)
	putLE24(image.header[12:], f.Duration)
	image.header[15] = byte(f.Dispose)
	if f.Blend == BlendNone {
		image.header[15] |= 2
	}
	m.images = append(m.images, image)
	return nil
}

// NumFrames returns the number of frames, or 1 for a file with an image without animation.
func (m *Mux) NumFrames() int { return len(m.images) }

// Frame returns a frame. Its data are a complete file with only that image.
//
// Parameters:
//   - n: the number of the frame. The first frame has the number 0.
func (m *Mux) Frame(n int) (Frame, error) {
	if n < 0 || n >= len(m.images) {
		return Frame{}, ErrNotFound
	}
	image := &m.images[n]
	f := Frame{Duration: 1}
	if image.header != nil {
		f = parseFrameHeader(image.header)
	}
	f.Width, f.Height, f.HasAlpha, f.Complete = image.width, image.height, image.hasAlpha, true
	f.Data = image.file()
	return f, nil
}

// DeleteFrame removes a frame.
//
// Parameters:
//   - n: the number of the frame. The first frame has the number 0.
func (m *Mux) DeleteFrame(n int) error {
	if n < 0 || n >= len(m.images) {
		return ErrNotFound
	}
	m.images = slices.Delete(m.images, n, n+1)
	return nil
}

// SetAnimation stores the properties of the animation.
//
// Parameters:
//   - a: the properties.
func (m *Mux) SetAnimation(a Animation) error {
	if a.LoopCount < 0 || a.LoopCount >= maxLoopCount {
		return fmt.Errorf("%w: the loop count %d", ErrInvalidArgument, a.LoopCount)
	}
	data := binary.LittleEndian.AppendUint32(nil, a.Background)
	m.set(tagANIM, binary.LittleEndian.AppendUint16(data, uint16(a.LoopCount)))
	return nil
}

// Animation returns the properties of the animation. The error is ErrNotFound if there are none.
func (m *Mux) Animation() (Animation, error) {
	data := m.find(tagANIM)
	switch {
	case data == nil:
		return Animation{}, ErrNotFound
	case len(data) < animChunkSize:
		return Animation{}, ErrInvalidData
	}
	return Animation{binary.LittleEndian.Uint32(data), int(binary.LittleEndian.Uint16(data[4:]))}, nil
}

// SetCanvasSize sets the size of the canvas. Without it, the canvas is as large as the images.
//
// Parameters:
//   - width, height: the size, or 0 for both to use the size of the images.
func (m *Mux) SetCanvasSize(width, height int) error {
	if width < 0 || height < 0 || width > maxCanvasSize || height > maxCanvasSize ||
		uint64(width)*uint64(height) >= maxImageArea || (width == 0) != (height == 0) {
		return fmt.Errorf("%w: the canvas size %dx%d", ErrInvalidArgument, width, height)
	}
	m.remove(tagVP8X)
	m.width, m.height = width, height
	return nil
}

// CanvasSize returns the size of the canvas.
func (m *Mux) CanvasSize() (width, height int, err error) {
	width, height, _, err = m.properties()
	return width, height, err
}

// Flags returns the features of the file.
func (m *Mux) Flags() (Flags, error) {
	_, _, flags, err := m.properties()
	return flags, err
}

// properties returns the size of the canvas and the features, from the chunk VP8X or from the image.
func (m *Mux) properties() (width, height int, flags Flags, err error) {
	if vp8x := m.find(tagVP8X); vp8x != nil {
		if len(vp8x) < vp8xChunkSize {
			return 0, 0, 0, ErrInvalidData
		}
		flags = Flags(binary.LittleEndian.Uint32(vp8x))
		width, height = getLE24(vp8x[4:])+1, getLE24(vp8x[7:])+1
	} else {
		width, height = m.width, m.height
		if width == 0 && height == 0 && len(m.images) == 1 && m.images[0].header == nil {
			width, height = m.images[0].width, m.images[0].height
		}
		if len(m.images) > 0 && m.images[0].hasAlpha {
			flags = FlagAlpha
		}
	}
	if uint64(width)*uint64(height) >= maxImageArea {
		return 0, 0, 0, fmt.Errorf("%w: the canvas is too large", ErrInvalidData)
	}
	return width, height, flags, nil
}

// validate makes sure that the chunks agree with the features in the header.
func (m *Mux) validate() error {
	if len(m.images) == 0 {
		return fmt.Errorf("%w: no image", ErrInvalidData)
	}
	_, _, flags, err := m.properties()
	if err != nil {
		return err
	}
	for t, flag := range metadataFlags {
		if n := m.count(t); n > 1 || (n == 1) != (flags&flag != 0) {
			return fmt.Errorf("%w: the chunk %s does not agree with the header", ErrInvalidData, t[:])
		}
	}
	frames, hasALPH := 0, false
	for i := range m.images {
		if m.images[i].header != nil {
			frames++
		}
		hasALPH = hasALPH || m.images[i].alpha != nil
	}
	animations, headers := m.count(tagANIM), m.count(tagVP8X)
	isAnimation := flags&FlagAnimation != 0
	first := &m.images[0]
	switch {
	case animations > 1 || headers > 1:
		return fmt.Errorf("%w: two chunks ANIM or VP8X", ErrInvalidData)
	case isAnimation && (animations == 0 || frames == 0):
		return fmt.Errorf("%w: an animation without frames", ErrInvalidData)
	case !isAnimation && (animations > 0 || frames > 0 || len(m.images) > 1):
		return fmt.Errorf("%w: frames without an animation", ErrInvalidData)
	case !isAnimation && m.width > 0 && (first.width != m.width || first.height != m.height):
		return fmt.Errorf("%w: the image has a different size than the canvas", ErrInvalidData)
	case headers == 0 && len(m.images) != 1:
		return fmt.Errorf("%w: more than one image without a header", ErrInvalidData)
	case m.hasAlpha() && headers > 0 && flags&FlagAlpha == 0, headers == 0 && hasALPH:
		return fmt.Errorf("%w: the header does not show the alpha values", ErrInvalidData)
	}
	return nil
}

// hasAlpha tells if an image has alpha values.
func (m *Mux) hasAlpha() bool {
	return slices.ContainsFunc(m.images, func(i muxImage) bool { return i.hasAlpha })
}

// simplify changes an animation with one frame that fills the canvas to an image without animation.
func (m *Mux) simplify() {
	if len(m.images) == 1 {
		image := &m.images[0]
		if m.width == 0 && m.height == 0 || image.width == m.width && image.height == m.height {
			image.header = nil
		}
	}
	if len(m.images) == 0 || m.images[0].header == nil {
		m.remove(tagANIM)
	}
}

// imageArea returns the size of the smallest canvas for all images.
func (m *Mux) imageArea() (width, height int) {
	if len(m.images) == 1 {
		return m.images[0].width, m.images[0].height
	}
	for i := range m.images {
		image := &m.images[i]
		f := parseFrameHeader(image.header)
		width, height = max(width, f.X+image.width), max(height, f.Y+image.height)
	}
	return width, height
}

// updateHeader makes the chunk VP8X. A simple file has none.
func (m *Mux) updateHeader() error {
	if len(m.images) == 0 {
		return fmt.Errorf("%w: no image", ErrInvalidArgument)
	}
	m.remove(tagVP8X)
	var flags Flags
	for t, flag := range metadataFlags {
		if len(m.find(t)) > 0 {
			flags |= flag
		}
	}
	if m.images[0].header != nil {
		flags |= FlagAnimation
	}
	if slices.ContainsFunc(m.images, func(i muxImage) bool { return i.alpha != nil }) {
		flags |= FlagAlpha
	}
	width, height := m.imageArea()
	if width > maxCanvasSize || height > maxCanvasSize {
		return fmt.Errorf("%w: the canvas is too large", ErrInvalidArgument)
	}
	if m.width != 0 || m.height != 0 {
		if width > m.width || height > m.height {
			return fmt.Errorf("%w: an image is outside the canvas", ErrInvalidArgument)
		}
		width, height = m.width, m.height
	}
	if flags == 0 && !slices.ContainsFunc(m.chunks, func(c chunk) bool { return isUnknown(c.tag) }) {
		return nil
	}
	if m.hasAlpha() {
		// A lossless image without a chunk VP8X must not come here, because it shows its alpha values itself.
		flags |= FlagAlpha
	}
	m.set(tagVP8X, vp8xContents(width, height, flags))
	return nil
}

// vp8xContents returns the contents of the chunk VP8X.
//
// Parameters:
//   - width, height: the size of the canvas.
//   - flags: the features.
func vp8xContents(width, height int, flags Flags) []byte {
	data := make([]byte, vp8xChunkSize)
	binary.LittleEndian.PutUint32(data, uint32(flags))
	putLE24(data[4:], width-1)
	putLE24(data[7:], height-1)
	return data
}

// Assemble returns the file. It calculates the header again.
func (m *Mux) Assemble() ([]byte, error) {
	m.simplify()
	if err := m.updateHeader(); err != nil {
		return nil, err
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	file := startFile()
	for _, t := range []tag{tagVP8X, tagICCP, tagANIM} {
		file = m.appendChunks(file, t)
	}
	for i := range m.images {
		file = m.images[i].append(file)
	}
	for _, t := range []tag{tagEXIF, tagXMP} {
		file = m.appendChunks(file, t)
	}
	for _, c := range m.chunks {
		if isUnknown(c.tag) {
			file = appendChunk(file, c.tag, c.data)
		}
	}
	return finishFile(file)
}

// appendChunks appends all chunks with a tag to a file.
//
// Parameters:
//   - file: the file.
//   - t: the tag.
func (m *Mux) appendChunks(file []byte, t tag) []byte {
	for _, c := range m.chunks {
		if c.tag == t {
			file = appendChunk(file, t, c.data)
		}
	}
	return file
}

// append appends the chunks of an image to a file.
//
// Parameters:
//   - file: the file.
func (i *muxImage) append(file []byte) []byte {
	start := len(file)
	if i.header != nil {
		file = appendChunk(file, tagANMF, i.header)
	}
	if i.alpha != nil {
		file = appendChunk(file, tagALPH, i.alpha)
	}
	file = appendChunk(file, i.tag(), i.image)
	for _, c := range i.unknown {
		file = appendChunk(file, c.tag, c.data)
	}
	if i.header != nil {
		// The chunk ANMF contains the other chunks.
		putChunkHeader(file[start:], tagANMF, len(file)-start-chunkHeaderSize)
	}
	return file
}

// tag returns the tag of the chunk with the image.
func (i *muxImage) tag() tag {
	if i.lossless {
		return tagVP8L
	}
	return tagVP8
}

// file returns a complete file with only this image.
func (i *muxImage) file() []byte {
	file := startFile()
	if i.alpha != nil {
		file = appendChunk(file, tagVP8X, vp8xContents(i.width, i.height, FlagAlpha))
		file = appendChunk(file, tagALPH, i.alpha)
	}
	file = appendChunk(file, i.tag(), i.image)
	putChunkHeader(file, tagRIFF, len(file)-chunkHeaderSize)
	return file
}

// startFile returns the RIFF header of a new file. finishFile sets its size.
func startFile() []byte {
	file := make([]byte, riffHeaderSize)
	copy(file[chunkHeaderSize:], tagWEBP[:])
	return file
}

// finishFile sets the size in the RIFF header.
//
// Parameters:
//   - file: the file.
func finishFile(file []byte) ([]byte, error) {
	size := len(file) - chunkHeaderSize
	if uint64(size) > maxChunkPayload {
		return nil, fmt.Errorf("%w: the file is too large", ErrInvalidArgument)
	}
	putChunkHeader(file, tagRIFF, size)
	return file, nil
}
