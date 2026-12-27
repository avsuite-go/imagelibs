// SPDX-License-Identifier: BSD-3-Clause

// Package openexr reads and writes OpenEXR pictures, which have a very large range of brightness. It is a port of the C library
// OpenEXR and does not use cgo.
//
// The function [Open] reads the headers of a file in memory. A [File] has one or more parts, and a [Part] has chunks. A [Chunk] is some
// rows or a tile. The method [Part.ReadChunk] reads one chunk, thus the caller controls the memory and the number of goroutines.
//
// The function [Encode] writes a file with any channels, and [EncodeRGBA] writes colors with the type [Half].
package openexr
