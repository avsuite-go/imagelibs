// Origin: gojxl v0.2.1, internal/jxl/stubs.go

package jxl

import "fmt"

func unsupported(what string) error { return fmt.Errorf("%w: %s", ErrUnsupported, what) }
