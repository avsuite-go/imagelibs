// Ported to Go from libjpeg-turbo 3.2.2: src/jdatasrc.c, src/jdmarker.c
//
// Copyright (C) 1994-1996, Thomas G. Lane.
// Modified 2009-2011 by Guido Vollbeding.
// Copyright (C) 2013, 2016, 2022, D. R. Commander.
// Copyright (C) 1991-1998, Thomas G. Lane.
// Copyright (C) 1999, Ken Murchison.
// Copyright (C) 2012, 2015, 2022, 2024, 2026, D. R. Commander.
// Go port: Copyright (C) 2026, the imagelibs authors. This file is an altered version of the originals.
// For conditions of distribution and use, see the LICENSE file.

package jpeg

// source gives the bytes of the file. After the end of the data it gives end-of-image markers without end, thus a
// damaged file always comes to an end.
type source struct {
	data          []byte
	pos           int  // position of the next byte, can be after the end of data
	unreadMarker  int  // marker that was found but not used, or 0
	nextRestart   int  // number of the next expected restart marker, 0 to 7
	discarded     int  // number of bytes that were skipped to find a marker
	warnedAtEnd   bool // the warning about the end of the data was given
	insufficient  bool // the entropy-coded segment ended too early
	formatWarning func(format string, args ...any)
}

// warn reports a problem that does not stop the decoder.
//
// Parameters: format and args are the same as for fmt.Sprintf.
func (s *source) warn(format string, args ...any) {
	if s.formatWarning != nil {
		s.formatWarning(format, args...)
	}
}

// readByte returns the next byte of the file.
func (s *source) readByte() byte {
	if s.pos < len(s.data) {
		b := s.data[s.pos]
		s.pos++
		return b
	}
	return s.readPastEnd()
}

// readPastEnd returns the next byte of the sequence FF D9 FF D9 that follows the end of the data.
func (s *source) readPastEnd() byte {
	if !s.warnedAtEnd {
		s.warnedAtEnd = true
		s.warn("Premature end of JPEG file")
	}
	b := byte(0xFF)
	if (s.pos-len(s.data))&1 != 0 {
		b = markerEOI
	}
	s.pos++
	return b
}

// readUint16 returns the next two bytes as a big-endian number.
func (s *source) readUint16() int {
	hi := int(s.readByte())
	return hi<<8 | int(s.readByte())
}

// readBytes returns the next n bytes. The result refers to the input data if possible.
//
// Parameters: n is the number of bytes.
func (s *source) readBytes(n int) []byte {
	if s.pos+n <= len(s.data) {
		b := s.data[s.pos : s.pos+n : s.pos+n]
		s.pos += n
		return b
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = s.readByte()
	}
	return b
}

// skip moves the position forward.
//
// Parameters: n is the number of bytes.
func (s *source) skip(n int) {
	s.pos += n
	if s.pos > len(s.data) && !s.warnedAtEnd {
		s.warnedAtEnd = true
		s.warn("Premature end of JPEG file")
	}
}

// findMarker moves to the next marker, stores it in unreadMarker and warns if it skipped other bytes.
func (s *source) findMarker() {
	var c byte
	for {
		for c = s.readByte(); c != 0xFF; c = s.readByte() {
			s.discarded++
		}
		for c == 0xFF { // extra FF bytes are padding
			c = s.readByte()
		}
		if c != 0 {
			break
		}
		s.discarded += 2 // FF 00 is a data byte, not a marker
	}
	if s.discarded != 0 {
		s.warn("Corrupt JPEG data: %d extraneous bytes before marker 0x%02x", s.discarded, c)
		s.discarded = 0
	}
	s.unreadMarker = int(c)
}

// readRestartMarker reads the next restart marker. If a different marker is there, it finds a position where the
// decoder can continue. After that, unreadMarker is 0 if the entropy decoder can read more data.
func (s *source) readRestartMarker() {
	if s.unreadMarker == 0 {
		s.findMarker()
	}
	if s.unreadMarker == markerRST0+s.nextRestart {
		s.unreadMarker = 0
	} else {
		s.resync(s.nextRestart)
	}
	s.nextRestart = (s.nextRestart + 1) & 7
}

// resync handles an incorrect marker at the position of a restart marker.
//
// Parameters: desired is the number of the expected restart marker.
func (s *source) resync(desired int) {
	s.warn("Corrupt JPEG data: found marker 0x%02x instead of RST%d", s.unreadMarker, desired)
	for {
		marker := s.unreadMarker
		if marker >= markerSOF0 {
			if marker < markerRST0 || marker > markerRST7 {
				return // a different segment starts here, use zeros until the next restart
			}
			switch (marker - markerRST0 - desired) & 7 {
			case 1, 2:
				return // one of the next two restarts, some data is missing
			case 6, 7: // an earlier restart, continue the search
			default:
				s.unreadMarker = 0 // use it as if it was the desired marker
				return
			}
		}
		s.findMarker()
	}
}
