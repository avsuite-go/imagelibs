package jpeg

import "fmt"

// FormatError tells that the data is not a valid JPEG picture, or that it uses a function that JPEG decoders do not
// support.
type FormatError string

// Error returns the text of the error.
func (e FormatError) Error() string { return "jpeg: " + string(e) }

// UsageError tells that the program gave an option or a parameter that is not permitted.
type UsageError string

// Error returns the text of the error.
func (e UsageError) Error() string { return "jpeg: " + string(e) }

// formatErrorf makes a FormatError.
//
// Parameters: format and args are the same as for fmt.Sprintf.
func formatErrorf(format string, args ...any) error {
	return FormatError(fmt.Sprintf(format, args...))
}

// usageErrorf makes a UsageError.
//
// Parameters: format and args are the same as for fmt.Sprintf.
func usageErrorf(format string, args ...any) error {
	return UsageError(fmt.Sprintf(format, args...))
}

// formatText makes the text of a warning.
//
// Parameters: format and args are the same as for fmt.Sprintf.
func formatText(format string, args ...any) string { return fmt.Sprintf(format, args...) }
