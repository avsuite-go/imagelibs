// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import "fmt"

// errorf makes an error with the name of the package.
//
// Parameters:
//   - format, args: the message, as for fmt.Errorf.
func errorf(format string, args ...any) error {
	return fmt.Errorf("openjpeg: "+format, args...)
}
