package lcms

import "testing"

// TestFormatConstants verifies the generated TYPE_* constants and the exported
// *SH builders agree with the internal encoding and with known reference values.
func TestFormatConstants(t *testing.T) {
	// Exported SH builders must match the internal ones used throughout the port.
	if ColorspaceSH(PTRGB) != colorspaceSH(PTRGB) ||
		ChannelsSH(3) != channelsSH(3) ||
		BytesSH(2) != bytesSH(2) ||
		FloatSH(1) != floatSH(1) {
		t.Fatal("exported *SH builders disagree with internal helpers")
	}

	cases := []struct {
		name string
		got  uint32
		want uint32
	}{
		{"TypeRGB8", TypeRGB8, ColorspaceSH(PTRGB) | ChannelsSH(3) | BytesSH(1)},
		{"TypeRGBA8", TypeRGBA8, ColorspaceSH(PTRGB) | ExtraSH(1) | ChannelsSH(3) | BytesSH(1)},
		{"TypeCMYK16", TypeCMYK16, ColorspaceSH(PTCMYK) | ChannelsSH(4) | BytesSH(2)},
		{"TypeLab16", TypeLab16, ColorspaceSH(PTLab) | ChannelsSH(3) | BytesSH(2)},
		{"TypeRGBFlt", TypeRGBFlt, FloatSH(1) | ColorspaceSH(PTRGB) | ChannelsSH(3) | BytesSH(4)},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
	// Known raw value from the ICC/lcms encoding (used by the oracle protocol).
	if TypeRGB8 != 262169 {
		t.Errorf("TypeRGB8 = %d, want 262169", TypeRGB8)
	}
}
