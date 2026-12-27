package lcms

import "testing"

// C23/C56: a high (>=0x80) byte set via SetASCII sign-extends like C's signed
// char and round-trips back through GetASCII to the same byte.
func TestMLUSetASCIIHighByteRoundTrip(t *testing.T) {
	m := NewMLU(0)
	if !m.SetASCII("en", "US", "a\xe9") {
		t.Fatal("SetASCII failed")
	}
	if got := m.GetASCII("en", "US"); got != "a\xe9" {
		t.Fatalf("GetASCII = %q, want %q", got, "a\xe9")
	}
}

// C55: SetASCII/SetUTF8 stop at the first embedded NUL, like C's strlen.
func TestMLUSetASCIIStopsAtNUL(t *testing.T) {
	m := NewMLU(0)
	if !m.SetASCII("en", "US", "ab\x00cd") {
		t.Fatal("SetASCII failed")
	}
	if got := m.GetASCII("en", "US"); got != "ab" {
		t.Fatalf("GetASCII = %q, want %q", got, "ab")
	}
}

// C22: lookups on an empty MLU report failure, not a zeroed success.
func TestMLUEmptyLookupFails(t *testing.T) {
	m := NewMLU(2)
	if _, _, ok := m.GetTranslation("en", "US"); ok {
		t.Fatal("GetTranslation on empty MLU reported success")
	}
	if n := m.mluGetASCII(strTo16("en"), strTo16("US"), nil); n != 0 {
		t.Fatalf("mluGetASCII size on empty MLU = %d, want 0", n)
	}
}
