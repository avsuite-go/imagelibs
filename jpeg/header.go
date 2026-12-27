// Ported to Go from libjpeg-turbo 3.2.2: src/jdmarker.c, src/jdinput.c, src/jdapimin.c
//
// Copyright (C) 1991-1998, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2012, 2015, 2022, 2024, 2026, D. R. Commander.
// Copyright (C) 1991-1997, Thomas G. Lane.
// Copyright (C) 2010, 2016, 2018, 2022, 2024, D. R. Commander.
// Copyright (C) 2015, Google, Inc.
// Copyright (C) 1994-1998, Thomas G. Lane.
// Copyright (C) 2016, 2022, 2024-2026, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// Header describes a picture. Decoder.ReadHeader returns it.
type Header struct {
	Width, Height int
	Precision     int // number of bits of a sample, 2 to 16
	Components    []Component
	ColorSpace    ColorSpace // color space of the data in the file
	Progressive   bool
	Lossless      bool
	Arithmetic    bool // arithmetic coding, not Huffman coding

	HasJFIF        bool
	Density        Density // from the JFIF marker, or 0, 1, 1
	HasAdobe       bool
	AdobeTransform uint8 // color transform code of the Adobe marker

	RestartInterval int                    // number of MCUs between restart markers, or 0
	QuantTables     [numTables]*QuantTable // tables before the first scan, nil if missing
	Markers         []Marker               // application markers and comments before the first scan
}

// headerReader parses the segments of a file.
type headerReader struct {
	source
	header  Header
	comps   []component
	sawSOI  bool
	sawSOF  bool
	arithL  [numArithTables]uint8 // lower bounds of the DC conditioning
	arithU  [numArithTables]uint8 // upper bounds of the DC conditioning
	arithK  [numArithTables]uint8 // thresholds of the AC conditioning
	dcTabs  [numTables]*HuffmanTable
	acTabs  [numTables]*HuffmanTable
	scan    scan
	numScan int // number of scan headers so far
}

// readMarkers reads segments until the start of a scan or the end of the picture.
//
// It returns true at the start of a scan and false at the end of the picture.
func (r *headerReader) readMarkers() (bool, error) {
	for {
		if r.unreadMarker == 0 {
			if !r.sawSOI {
				if c, c2 := r.readByte(), r.readByte(); c != 0xFF || c2 != markerSOI {
					return false, formatErrorf("not a JPEG file: starts with 0x%02x 0x%02x", c, c2)
				}
				r.unreadMarker = markerSOI
			} else {
				r.findMarker()
			}
		}
		marker := r.unreadMarker
		var err error
		switch {
		case marker == markerSOI:
			err = r.readSOI()
		case marker >= markerSOF0 && marker <= markerSOF3, marker >= markerSOF9 && marker <= markerSOF11:
			err = r.readSOF(marker)
		case marker == markerSOS:
			err = r.readSOS()
			r.unreadMarker = 0
			return true, err
		case marker == markerEOI:
			r.unreadMarker = 0
			return false, nil
		case marker == markerDAC:
			err = r.readDAC()
		case marker == markerDHT:
			err = r.readDHT()
		case marker == markerDQT:
			err = r.readDQT()
		case marker == markerDRI:
			err = r.readDRI()
		case marker >= markerAPP0 && marker <= markerAPP15, marker == markerCOM:
			r.readApplication(uint8(marker))
		case marker == markerDNL:
			r.skip(max(r.readUint16()-2, 0))
		case marker >= markerRST0 && marker <= markerRST7, marker == markerTEM:
			// These markers have no parameters.
		case marker > markerSOF3 && marker < markerRST0:
			err = formatErrorf("unsupported type of JPEG process: SOF type 0x%02x", marker)
		default:
			err = formatErrorf("unsupported marker type 0x%02x", marker)
		}
		if err != nil {
			return false, err
		}
		r.unreadMarker = 0
	}
}

// errBadLength is the error for a segment with an incorrect length field.
const errBadLength = FormatError("incorrect length of a marker segment")

// readSOI sets the state to the defaults at the start of a picture.
func (r *headerReader) readSOI() error {
	if r.sawSOI {
		return FormatError("two SOI markers")
	}
	for i := range r.arithK {
		r.arithL[i], r.arithU[i], r.arithK[i] = 0, defaultArithDCHigh, defaultArithACK
	}
	r.header.Density = Density{X: 1, Y: 1}
	r.sawSOI = true
	return nil
}

// readSOF reads a frame header.
//
// Parameters: marker is the type of the frame header.
func (r *headerReader) readSOF(marker int) error {
	if r.sawSOF {
		return FormatError("two SOF markers")
	}
	h := &r.header
	h.Progressive = marker == markerSOF2 || marker == markerSOF10
	h.Lossless = marker == markerSOF3 || marker == markerSOF11
	h.Arithmetic = marker >= markerSOF9
	length := r.readUint16()
	h.Precision = int(r.readByte())
	h.Height = r.readUint16()
	h.Width = r.readUint16()
	n := int(r.readByte())
	if h.Height == 0 || h.Width == 0 || n == 0 {
		return FormatError("empty picture (DNL not supported)")
	}
	if length-8 != n*3 {
		return errBadLength
	}
	r.comps = make([]component, n)
	h.Components = make([]Component, n)
	for i := range r.comps {
		c := &r.comps[i]
		c.index = i
		c.ID = r.readByte()
		samp := int(r.readByte())
		c.H, c.V = samp>>4, samp&15
		c.QuantTable = int(r.readByte())
		h.Components[i] = c.Component
	}
	r.sawSOF = true
	return nil
}

// readSOS reads a scan header.
func (r *headerReader) readSOS() error {
	if !r.sawSOF {
		return FormatError("SOS marker before SOF")
	}
	length, n := r.readUint16(), int(r.readByte())
	if length != n*2+6 || n < 1 || n > maxCompsInScan {
		return errBadLength
	}
	s := &r.scan
	s.comps = make([]*component, n)
	var used [maxCompsInScan]bool
	for i := range n {
		id, tables := r.readByte(), int(r.readByte())
		for ci := range r.comps[:min(len(r.comps), maxCompsInScan)] {
			// The C library also uses the position to let components have the same identifier.
			if r.comps[ci].ID == id && !used[ci] {
				s.comps[i] = &r.comps[ci]
				break
			}
		}
		c := s.comps[i]
		if c == nil {
			return formatErrorf("incorrect component ID %d in SOS", id)
		}
		for _, other := range s.comps[:i] {
			if other == c {
				return formatErrorf("incorrect component ID %d in SOS", id)
			}
		}
		used[i] = true
		c.dcTable, c.acTable = tables>>4, tables&15
	}
	s.ss = int(r.readByte())
	s.se = int(r.readByte())
	approx := int(r.readByte())
	s.ah, s.al = approx>>4, approx&15
	r.nextRestart = 0
	r.numScan++
	return nil
}

// readDAC reads the conditioning of the arithmetic coder.
func (r *headerReader) readDAC() error {
	length := r.readUint16() - 2
	for ; length > 0; length -= 2 {
		index, val := int(r.readByte()), r.readByte()
		switch {
		case index >= 2*numArithTables:
			return formatErrorf("incorrect DAC index %d", index)
		case index >= numArithTables:
			r.arithK[index-numArithTables] = val
		default:
			r.arithL[index], r.arithU[index] = val&15, val>>4
			if val&15 > val>>4 {
				return formatErrorf("incorrect DAC value 0x%x", val)
			}
		}
	}
	if length != 0 {
		return errBadLength
	}
	return nil
}

// readDHT reads Huffman tables.
func (r *headerReader) readDHT() error {
	length := r.readUint16() - 2
	for length > 16 {
		index := int(r.readByte())
		table := new(HuffmanTable)
		copy(table.Bits[1:], r.readBytes(16))
		count := 0
		for _, n := range table.Bits {
			count += int(n)
		}
		length -= 17
		if count > 256 || count > length {
			return errBadHuffman
		}
		copy(table.Values[:], r.readBytes(count))
		length -= count
		if index&^0x10 >= numTables {
			return formatErrorf("incorrect DHT index %d", index)
		}
		if index&0x10 != 0 {
			r.acTabs[index&15] = table
		} else {
			r.dcTabs[index] = table
		}
	}
	if length != 0 {
		return errBadLength
	}
	return nil
}

// readDQT reads quantization tables.
func (r *headerReader) readDQT() error {
	length := r.readUint16() - 2
	for length > 0 {
		n := int(r.readByte())
		wide := n>>4 != 0
		n &= 15
		if n >= numTables {
			return formatErrorf("incorrect DQT index %d", n)
		}
		table := new(QuantTable)
		for i := range blockSize {
			if wide {
				table[zigzag[i]] = uint16(r.readUint16())
			} else {
				table[zigzag[i]] = uint16(r.readByte())
			}
		}
		r.header.QuantTables[n] = table
		length -= blockSize + 1
		if wide {
			length -= blockSize
		}
	}
	if length != 0 {
		return errBadLength
	}
	return nil
}

// readDRI reads the restart interval.
func (r *headerReader) readDRI() error {
	if r.readUint16() != 4 {
		return errBadLength
	}
	r.header.RestartInterval = r.readUint16()
	return nil
}

// readApplication reads an application marker or a comment and stores it. It also examines JFIF and Adobe markers.
//
// Parameters: code is the code of the marker.
func (r *headerReader) readApplication(code uint8) {
	data := r.readBytes(max(r.readUint16()-2, 0))
	h := &r.header
	h.Markers = append(h.Markers, Marker{Code: code, Data: data})
	switch {
	case code == markerAPP0 && len(data) >= 14 && string(data[:5]) == "JFIF\x00":
		h.HasJFIF = true
		h.Density = Density{
			Unit: data[7],
			X:    uint16(data[8])<<8 | uint16(data[9]),
			Y:    uint16(data[10])<<8 | uint16(data[11]),
		}
		if data[5] != 1 {
			r.warn("Warning: unknown JFIF revision number %d.%02d", data[5], data[6])
		}
	case code == markerAPP14 && len(data) >= 12 && string(data[:5]) == "Adobe":
		h.HasAdobe = true
		h.AdobeTransform = data[11]
	}
}

// guessColorSpace sets the color space of the file from the markers and the component identifiers.
func (r *headerReader) guessColorSpace() {
	h := &r.header
	h.ColorSpace = ColorUnknown
	switch len(r.comps) {
	case 1:
		h.ColorSpace = ColorGray
	case 3:
		h.ColorSpace = r.guessThreeComponents()
	case 4:
		h.ColorSpace = ColorCMYK
		if h.HasAdobe && h.AdobeTransform != 0 {
			h.ColorSpace = ColorYCCK
			if h.AdobeTransform != 2 {
				r.warn("Unknown Adobe color transform code %d", h.AdobeTransform)
			}
		}
	}
}

// guessThreeComponents returns the color space of a picture with three components.
func (r *headerReader) guessThreeComponents() ColorSpace {
	h := &r.header
	if h.HasJFIF {
		return ColorYCbCr
	}
	if h.HasAdobe {
		switch h.AdobeTransform {
		case 0:
			return ColorRGB
		case 1:
		default:
			r.warn("Unknown Adobe color transform code %d", h.AdobeTransform)
		}
		return ColorYCbCr
	}
	ids := [3]uint8{r.comps[0].ID, r.comps[1].ID, r.comps[2].ID}
	if h.Lossless || ids == [3]uint8{'R', 'G', 'B'} {
		return ColorRGB
	}
	return ColorYCbCr
}
