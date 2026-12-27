// Package webp reads and writes WebP pictures and animations. It needs no cgo.
//
// The package is a port of libwebp 1.6.0. The decoder for pixels comes from github.com/kolesa-team/go-webp, which gives
// the same pixels as libwebp.
package webp

import "errors"

// These are the errors of the package. An error can have more text, so use errors.Is to compare it.
var (
	// ErrNotEnoughData tells that the file is not complete.
	ErrNotEnoughData = errors.New("webp: not enough data")
	// ErrInvalidData tells that the file is damaged, or is not a WebP file.
	ErrInvalidData = errors.New("webp: invalid data")
	// ErrInvalidArgument tells that a parameter has a value that is not permitted.
	ErrInvalidArgument = errors.New("webp: invalid argument")
	// ErrNotFound tells that the file does not contain the requested part.
	ErrNotFound = errors.New("webp: not found")
)
