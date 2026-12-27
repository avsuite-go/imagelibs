package lcms

import (
	"crypto/md5"
	"encoding/hex"
	"testing"
)

// TestMD5RFC1321 checks the accumulator against the seven RFC 1321 test suite
// vectors. The digest bytes are exactly what the reference stores in
// cmsProfileID.ID8, so this also fixes the byte order.
func TestMD5RFC1321(t *testing.T) {
	cases := []struct {
		in  string
		hex string
	}{
		{"", "d41d8cd98f00b204e9800998ecf8427e"},
		{"a", "0cc175b9c0f1b6a831c399e269772661"},
		{"abc", "900150983cd24fb0d6963f7d28e17f72"},
		{"message digest", "f96b697d7cb7938d525a2f31aaf161d0"},
		{"abcdefghijklmnopqrstuvwxyz", "c3fcd3d76192e4007dfb496cca67e13b"},
		{"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789",
			"d174ab98d277d9f5a5611c2c9f419d9f"},
		{"12345678901234567890123456789012345678901234567890123456789012345678901234567890",
			"57edf4a22be3c955ac49da2e2107b67a"},
	}
	for _, c := range cases {
		ctx := md5Alloc()
		ctx.add([]byte(c.in))
		id := ctx.finish()
		if got := hex.EncodeToString(id[:]); got != c.hex {
			t.Errorf("MD5(%q) = %s, want %s", c.in, got, c.hex)
		}
	}
}

// TestMD5DigestLayout confirms the profile-ID byte order matches the standard
// crypto/md5 digest exactly (which is the ICC ProfileID.ID8 layout the reference
// writes on little-endian, and produces via byteReverse on big-endian).
func TestMD5DigestLayout(t *testing.T) {
	data := []byte("The quick brown fox jumps over the lazy dog")
	ctx := md5Alloc()
	ctx.add(data)
	id := ctx.finish()

	want := md5.Sum(data)
	if id != profileID(want) {
		t.Errorf("finish() = %x, want %x", id[:], want[:])
	}
}

// TestMD5Chunked verifies that adding the message in several pieces yields the
// same digest as a single add (mirroring cmsMD5add's buffering across calls).
func TestMD5Chunked(t *testing.T) {
	full := make([]byte, 1000)
	for i := range full {
		full[i] = byte(i * 7)
	}

	one := md5Alloc()
	one.add(full)
	want := one.finish()

	many := md5Alloc()
	for _, sz := range []int{1, 63, 64, 65, 200, 0, 607} {
		many.add(full[:sz])
		full = full[sz:]
	}
	if got := many.finish(); got != want {
		t.Errorf("chunked digest %x != single %x", got[:], want[:])
	}
}
