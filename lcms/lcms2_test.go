package lcms

import (
	"encoding/binary"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

func TestVersion(t *testing.T) {
	if Version != 2200 {
		t.Fatalf("Version = %d, want 2200", Version)
	}
	if GetEncodedCMMVersion() != Version {
		t.Fatalf("GetEncodedCMMVersion() = %d, want %d", GetEncodedCMMVersion(), Version)
	}
}

// TestOracleHarness validates the oracle plumbing itself: version agreement
// and a known-good transform (sRGB white/black -> Lab4 16-bit encoding).
func TestOracleHarness(t *testing.T) {
	oracletest.Skip(t)

	out, err := oracletest.Run("version", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out); got != "2200\n" {
		t.Fatalf("oracle version = %q, want %q", got, "2200\n")
	}

	const (
		typeRGB8  = "262169" // TYPE_RGB_8:  PT_RGB<<16  | 3<<3 | 1
		typeLab16 = "655386" // TYPE_Lab_16: PT_Lab<<16  | 3<<3 | 2
	)
	in := []byte{0xff, 0xff, 0xff, 0x00, 0x00, 0x00} // white, black
	out, err = oracletest.Run("xform", []string{"*sRGB", typeRGB8, "*Lab4", typeLab16, "0", "0"}, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 12 {
		t.Fatalf("xform output = %d bytes, want 12", len(out))
	}
	want := []uint16{65535, 32896, 32896, 0, 32896, 32896}
	for i, w := range want {
		if got := binary.LittleEndian.Uint16(out[2*i:]); got != w {
			t.Errorf("Lab word %d = %d, want %d", i, got, w)
		}
	}
}
