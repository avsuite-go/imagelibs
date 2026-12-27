//src: jdapimin.c jdapistd.c jdinput.c jdmaster.c

package jpeg

import "io"

// Dither selects how a picture with a color palette shows the colors that are not in the palette.
type Dither uint8

// The dither methods.
const (
	DitherFloydSteinberg Dither = iota // spread the error to the adjacent pixels, the default
	DitherOrdered                      // use a fixed pattern
	DitherNone                         // use the nearest color
)

// PaletteOptions asks the decoder for a picture with a color palette.
type PaletteOptions struct {
	Colors  int    // largest number of colors, 0 selects 256
	Dither  Dither // dither method
	OnePass bool   // use a fixed palette, which is faster but gives a lower quality
}

// DecodeOptions controls the output of the decoder. The zero value selects the defaults of libjpeg-turbo.
type DecodeOptions struct {
	// SourceColorSpace replaces the color space that the decoder found in the file, if it is not ColorUnknown.
	SourceColorSpace ColorSpace
	// ColorSpace is the color space of the output. ColorUnknown selects RGB for YCbCr data and CMYK for YCCK data. For
	// other data, it selects no conversion.
	ColorSpace ColorSpace
	// ScaleNum and ScaleDenom give the scale of the output. The decoder uses the nearest scale N/8 that is not less,
	// with N from 1 to 16. Zero values select the full size.
	ScaleNum, ScaleDenom int
	// DCT is the algorithm of the inverse transform.
	DCT DCTMethod
	// PlainUpsampling repeats the samples of components with a low resolution, without interpolation.
	PlainUpsampling bool
	// NoBlockSmoothing disables the filter that hides the blocks of an incomplete progressive picture.
	NoBlockSmoothing bool
	// Palette asks for a color palette, if it is not nil.
	Palette *PaletteOptions
	// MaxScans is the largest permitted number of scans, or 0 for no limit. A small file with many scans can use a
	// large quantity of processor time.
	MaxScans int
}

// OutputFormat describes the rows that the decoder gives.
type OutputFormat struct {
	Width, Height int
	Components    int        // number of samples for each pixel
	Precision     int        // number of bits of a sample
	ColorSpace    ColorSpace // color space of the samples, or of the palette
	// Palette is nil, or holds one list of values for each color component. The rows then contain color numbers.
	Palette [][]uint16
}

// component holds the data of one component while the decoder operates.
type component struct {
	Component
	index            int
	dcTable, acTable int
	idctSize         int         // width and height of the output of one block, 1 to 16
	blocksW, blocksH int         // size of the component in blocks (lossless: in samples)
	width, height    int         // size of the component in samples after the inverse transform
	quant            *QuantTable // copy of the table at the first scan of the component
	needed           bool        // the output depends on this component

	// Layout of the component in the current scan.
	mcuW, mcuH               int // size of the part of an MCU in blocks
	lastColWidth, lastHeight int // number of real blocks in the last MCU of a row and in the last MCU row

	coefs    []block // all coefficients of a picture with more than one scan
	coefW    int     // number of blocks in a row of coefs
	coefBits *[2][blockSize]int
}

// Decoder reads one JPEG picture. Call ReadHeader, Start, ReadRows and Finish in this sequence.
type Decoder struct {
	// OnWarning gets a text for each problem that does not stop the decoder. It can be nil.
	OnWarning func(text string)

	reader     headerReader
	state      decoderState
	opts       DecodeOptions
	maxH, maxV int
	minIDCT    int // smallest output size of a block
	imcuRows   int // number of rows of interleaved MCUs
	multiScan  bool
	atEnd      bool           // the EOI marker was read
	entropy    entropyDecoder // not used for lossless pictures
	starter    scanStarter
	lastGood   int // last iMCU row without missing data
	output     OutputFormat
	rows8      rowSource[uint8]  // source of the rows for 8 or fewer bits
	rows16     rowSource[uint16] // source of the rows for more than 8 bits
	nextRow    int
	err        error
}

// decoderState is the progress of a Decoder.
type decoderState uint8

const (
	stateNew decoderState = iota
	stateHeader
	stateRows
	stateFinished
)

// rowSource gives the finished rows of a picture. The type parameter is the sample type.
type rowSource[S sample] interface {
	// prepare does the work that is necessary before the first row.
	prepare() error
	// row writes one row. The rows must be in sequence.
	row(dst []S, y int) error
}

// scanStarter is a part of the decoder that depends on the parameters of the scan.
type scanStarter interface {
	// startScan prepares the decoder for the current scan.
	startScan() error
}

// entropyDecoder decodes the compressed data of a scan.
type entropyDecoder interface {
	scanStarter
	// decodeMCU adds the coefficients of the next MCU to the blocks.
	decodeMCU(blocks []*block) error
}

// NewDecoder makes a decoder.
//
// Parameters: data is the file. It can continue after the end of the picture.
func NewDecoder(data []byte) *Decoder {
	d := new(Decoder)
	d.reader.data = data
	d.reader.formatWarning = func(format string, args ...any) {
		if d.OnWarning != nil {
			d.OnWarning(formatText(format, args...))
		}
	}
	return d
}

// ReadDecoder reads all data from a stream and makes a decoder.
//
// Parameters: r is the stream.
func ReadDecoder(r io.Reader) (*Decoder, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return NewDecoder(data), nil
}

// ReadHeader reads the file up to the first scan.
//
// A small damaged file can contain a very large picture size. Compare the size with your limits before you call Start,
// because Start gets memory for the picture.
func (d *Decoder) ReadHeader() (*Header, error) {
	if d.state != stateNew {
		return &d.reader.header, d.err
	}
	d.err = d.readHeader()
	if d.err == nil {
		d.state = stateHeader
	}
	return &d.reader.header, d.err
}

// readHeader does the work of ReadHeader.
func (d *Decoder) readHeader() error {
	if len(d.reader.data) == 0 {
		return FormatError("empty input file")
	}
	inScan, err := d.reader.readMarkers()
	if err != nil {
		return err
	}
	if !inScan {
		return FormatError("the data does not contain a picture")
	}
	if err := d.setupFrame(); err != nil {
		return err
	}
	d.reader.guessColorSpace()
	return nil
}

// dataUnit returns the width and height of the smallest unit of compressed data: a block, or a sample if lossless.
func (d *Decoder) dataUnit() int {
	if d.reader.header.Lossless {
		return 1
	}
	return dctSize
}

// setupFrame examines the frame header and calculates the size of each component.
func (d *Decoder) setupFrame() error {
	h := &d.reader.header
	if h.Height > maxDimension || h.Width > maxDimension {
		return formatErrorf("the picture is larger than %d pixels", maxDimension)
	}
	if h.Lossless && (h.Precision < 2 || h.Precision > maxSupportedBits) ||
		!h.Lossless && h.Precision != 8 && h.Precision != 12 {
		return formatErrorf("unsupported sample precision %d", h.Precision)
	}
	if len(h.Components) > maxComponents {
		return formatErrorf("too many components: %d", len(h.Components))
	}
	d.maxH, d.maxV = 1, 1
	for _, c := range h.Components {
		if c.H < 1 || c.H > maxSampFactor || c.V < 1 || c.V > maxSampFactor {
			return FormatError("incorrect sampling factors")
		}
		d.maxH, d.maxV = max(d.maxH, c.H), max(d.maxV, c.V)
	}
	unit := d.dataUnit()
	for i := range d.reader.comps {
		c := &d.reader.comps[i]
		c.blocksW = ceilDiv(h.Width*c.H, d.maxH*unit)
		c.blocksH = ceilDiv(h.Height*c.V, d.maxV*unit)
	}
	d.imcuRows = ceilDiv(h.Height, d.maxV*unit)
	d.multiScan = len(d.reader.scan.comps) < len(h.Components) || h.Progressive
	return nil
}

// setupScan calculates the layout of the MCUs in the current scan.
func (d *Decoder) setupScan() error {
	h, s := &d.reader.header, &d.reader.scan
	s.restart = h.RestartInterval
	s.progress, s.precision = h.Progressive, h.Precision
	if len(s.comps) == 1 {
		c := s.comps[0]
		s.mcusPerRow, s.mcuRows = c.blocksW, c.blocksH
		c.mcuW, c.mcuH, c.lastColWidth = 1, 1, 1
		c.lastHeight = (c.blocksH-1)%c.V + 1
		s.blocks, s.owner[0] = 1, 0
		return nil
	}
	unit := d.dataUnit()
	s.mcusPerRow = ceilDiv(h.Width, d.maxH*unit)
	s.mcuRows = ceilDiv(h.Height, d.maxV*unit)
	s.blocks = 0
	for i, c := range s.comps {
		c.mcuW, c.mcuH = c.H, c.V
		c.lastColWidth = (c.blocksW-1)%c.H + 1
		c.lastHeight = (c.blocksH-1)%c.V + 1
		if s.blocks+c.H*c.V > maxBlocksInMCU {
			return FormatError("too many blocks in an MCU")
		}
		for range c.H * c.V {
			s.owner[s.blocks] = i
			s.blocks++
		}
	}
	return nil
}

// startScan prepares all parts for the current scan.
func (d *Decoder) startScan() error {
	if err := d.setupScan(); err != nil {
		return err
	}
	if !d.reader.header.Lossless {
		// A later scan can have different tables, thus keep a copy for each component.
		for _, c := range d.reader.scan.comps {
			if c.quant != nil {
				continue
			}
			if c.QuantTable >= numTables || d.reader.header.QuantTables[c.QuantTable] == nil {
				return formatErrorf("quantization table %d was not defined", c.QuantTable)
			}
			table := *d.reader.header.QuantTables[c.QuantTable]
			c.quant = &table
		}
	}
	return d.starter.startScan()
}

// nextScan reads the markers after a scan. It returns false at the end of the picture.
func (d *Decoder) nextScan() (bool, error) {
	if d.atEnd {
		return false, nil
	}
	inScan, err := d.reader.readMarkers()
	if err != nil {
		return false, err
	}
	if !inScan {
		d.atEnd = true
		return false, nil
	}
	if !d.multiScan {
		return false, FormatError("a second scan follows the only scan")
	}
	if d.opts.MaxScans > 0 && d.reader.numScan > d.opts.MaxScans {
		return false, formatErrorf("more than %d scans", d.opts.MaxScans)
	}
	return true, d.startScan()
}

// Start selects the output and prepares the decoder. If the file has more than one scan, Start decodes all of them.
//
// Parameters: opts controls the output.
func (d *Decoder) Start(opts DecodeOptions) (*OutputFormat, error) {
	if d.state == stateNew {
		if _, err := d.ReadHeader(); err != nil {
			return nil, err
		}
	}
	if d.state != stateHeader || d.err != nil {
		if d.err == nil {
			d.err = UsageError("Start is not permitted at this time")
		}
		return nil, d.err
	}
	d.opts = opts
	if d.err = d.start(); d.err != nil {
		return nil, d.err
	}
	d.state = stateRows
	return &d.output, nil
}

// start does the work of Start.
func (d *Decoder) start() error {
	if err := d.setupOutput(); err != nil {
		return err
	}
	h := &d.reader.header
	switch {
	case h.Lossless && h.Arithmetic:
		return FormatError("lossless pictures with arithmetic coding are not supported")
	case h.Lossless: // the lossless decoder sets its own entropy decoder
	case h.Arithmetic:
		d.entropy = newArithDecoder(&d.reader)
	case h.Progressive:
		d.entropy = newProgressiveDecoder(&d.reader)
	default:
		d.entropy = newHuffmanDecoder(&d.reader)
	}
	d.starter = d.entropy
	if h.Precision <= 8 {
		p, err := newPipeline[uint8](d)
		d.rows8 = p
		return d.startRows(p, err)
	}
	p, err := newPipeline[uint16](d)
	d.rows16 = p
	return d.startRows(p, err)
}

// startRows prepares the first scan and the rows.
//
// Parameters: rows is the source of the rows; err is the error of its construction.
func (d *Decoder) startRows(rows interface{ prepare() error }, err error) error {
	if err != nil {
		return err
	}
	if err := d.startScan(); err != nil {
		return err
	}
	return rows.prepare()
}

// setupOutput calculates the size and the color space of the output.
func (d *Decoder) setupOutput() error {
	h, o := &d.reader.header, &d.opts
	if o.SourceColorSpace > ColorYCCK || o.ColorSpace > ColorYCCK || o.DCT > DCTFloat {
		return UsageError("incorrect decode option")
	}
	if o.SourceColorSpace != ColorUnknown {
		h.ColorSpace = o.SourceColorSpace
	}
	if n := h.ColorSpace.components(); n != 0 && n != len(h.Components) {
		return usageErrorf("the color space %v does not agree with %d components", h.ColorSpace, len(h.Components))
	}
	if o.ColorSpace == ColorUnknown {
		switch h.ColorSpace {
		case ColorYCbCr:
			o.ColorSpace = ColorRGB
		case ColorYCCK:
			o.ColorSpace = ColorCMYK
		default:
			o.ColorSpace = h.ColorSpace
		}
		if h.Lossless {
			o.ColorSpace = h.ColorSpace // lossless pictures have no color conversion
		}
	}
	if o.ScaleNum < 0 || o.ScaleDenom < 0 || (o.ScaleNum == 0) != (o.ScaleDenom == 0) {
		return UsageError("incorrect scale")
	}
	unit := d.dataUnit()
	d.minIDCT = unit
	if !h.Lossless && o.ScaleNum > 0 {
		for d.minIDCT = 1; d.minIDCT < 2*dctSize && o.ScaleNum*dctSize > o.ScaleDenom*d.minIDCT; d.minIDCT++ {
		}
	}
	for i := range d.reader.comps {
		c := &d.reader.comps[i]
		c.needed = true
		c.idctSize = d.minIDCT
		// If possible, let the inverse transform increase the size of a component with a low resolution.
		for !h.Lossless && c.idctSize < dctSize &&
			d.maxH*d.minIDCT%(c.H*c.idctSize*2) == 0 && d.maxV*d.minIDCT%(c.V*c.idctSize*2) == 0 {
			c.idctSize *= 2
		}
		c.width = ceilDiv(h.Width*c.H*c.idctSize, d.maxH*unit)
		c.height = ceilDiv(h.Height*c.V*c.idctSize, d.maxV*unit)
	}
	d.output = OutputFormat{
		Width:      ceilDiv(h.Width*d.minIDCT, unit),
		Height:     ceilDiv(h.Height*d.minIDCT, unit),
		Components: o.ColorSpace.components(),
		Precision:  h.Precision,
		ColorSpace: o.ColorSpace,
	}
	if o.ColorSpace == ColorUnknown {
		d.output.Components = len(h.Components)
	}
	return nil
}

// ReadRows writes the next rows of a picture with 8 or fewer bits for each sample. It returns the number of rows, which
// is less than the parameter rows only at the end of the picture. For a picture with a palette and a higher precision,
// use ReadRows16.
//
// Parameters: dst gets the samples; stride is the distance between the starts of two rows; rows is the number of rows.
func (d *Decoder) ReadRows(dst []byte, stride, rows int) (int, error) {
	if d.rows16 != nil {
		return 0, UsageError("the picture has more than 8 bits for each sample, use ReadRows16")
	}
	return readRows(d, dst, stride, rows, d.rows8)
}

// ReadRows16 writes the next rows of a picture with more than 8 bits for each sample. The other rules are the same as
// for ReadRows.
//
// Parameters: dst gets the samples; stride is the distance between the starts of two rows in samples; rows is the
// number of rows.
func (d *Decoder) ReadRows16(dst []uint16, stride, rows int) (int, error) {
	if d.rows8 != nil {
		return 0, UsageError("the picture has 8 or fewer bits for each sample, use ReadRows")
	}
	return readRows(d, dst, stride, rows, d.rows16)
}

// readRows does the work of ReadRows and ReadRows16.
//
// Parameters: d is the decoder; dst, stride and rows are the same as for ReadRows; source gives the rows.
func readRows[S sample](d *Decoder, dst []S, stride, rows int, source rowSource[S]) (int, error) {
	if d.err != nil {
		return 0, d.err
	}
	if d.state != stateRows {
		return 0, UsageError("call Start before you read rows")
	}
	n := min(rows, d.output.Height-d.nextRow)
	if n <= 0 {
		return 0, nil
	}
	width := d.output.Width * d.output.Components
	if stride < width || len(dst) < (n-1)*stride+width {
		return 0, UsageError("the destination for the rows is too small")
	}
	for i := range n {
		if d.err = source.row(dst[i*stride:][:width:width], d.nextRow); d.err != nil {
			return i, d.err
		}
		d.nextRow++
	}
	return n, nil
}

// Finish reads the file up to the end of the picture. After that, Offset gives the position after the picture.
func (d *Decoder) Finish() error {
	if d.err != nil || d.state == stateFinished {
		return d.err
	}
	if d.state != stateRows || d.nextRow < d.output.Height {
		return UsageError("read all rows before Finish")
	}
	for more := true; more && d.err == nil; {
		more, d.err = d.nextScan()
	}
	if d.err == nil {
		d.state = stateFinished
	}
	return d.err
}

// Offset returns the number of bytes that the decoder used until now. After ReadHeader, this is the start of the
// compressed data of the first scan. After Finish, this is the end of the picture.
func (d *Decoder) Offset() int { return min(d.reader.pos, len(d.reader.data)) }
