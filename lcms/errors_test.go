package lcms

import (
	"errors"
	"fmt"
	"testing"
)

// TestErrorInterfaceCompatibility proves errors returned by exported APIs are
// plain Go errors usable with errors.Is / errors.As / %w wrapping.
func TestErrorInterfaceCompatibility(t *testing.T) {
	_, err := WhitePointFromTemp(-1) // out of range -> cmsERROR_RANGE
	if err == nil {
		t.Fatal("WhitePointFromTemp(-1) should fail")
	}

	// errors.As recovers the concrete *Error.
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("errors.As failed to extract *Error from %T", err)
	}
	if e.Code != ErrRange {
		t.Errorf("Code = %d, want ErrRange (%d)", e.Code, ErrRange)
	}

	// errors.Is matches a code-only sentinel.
	if !errors.Is(err, &Error{Code: ErrRange}) {
		t.Error("errors.Is with code sentinel should match")
	}
	if errors.Is(err, &Error{Code: ErrFile}) {
		t.Error("errors.Is should not match a different code")
	}

	// Survives fmt.Errorf %w wrapping.
	wrapped := fmt.Errorf("opening display profile: %w", err)
	if !errors.As(wrapped, &e) || e.Code != ErrRange {
		t.Error("errors.As should see through %w wrapping")
	}
}
