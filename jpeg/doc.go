// Package jpeg decodes and encodes JPEG pictures. It is a port of libjpeg-turbo to pure Go and gives the same
// pixels and the same files as the C library.
//
// Use Decoder to read a picture and Encoder to write one. Pixels are in plain slices of bytes or of 16-bit words,
// with a stride. The file DETAILS.md gives the technical information.
package jpeg
