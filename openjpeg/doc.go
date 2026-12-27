// Use of this source code is governed by the BSD license in the LICENSE file.

// Package openjpeg reads and writes JPEG 2000 pictures: JP2 files and raw code streams. It is a
// port of the C library OpenJPEG and does not use cgo.
//
// Decode and Encode use complete files in memory. NewDecoder gives access to parts of a picture,
// to smaller sizes and to the description of the compression. A Decoder and the options do not
// change during use, thus many goroutines can use them at the same time.
//
// The samples of an Image are 32-bit integers in one plane for each component. The methods
// ReadBytes and WriteBytes of Component convert them from and to packed or planar bytes.
package openjpeg
