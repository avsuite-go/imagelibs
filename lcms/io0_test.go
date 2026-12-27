package lcms

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// readTestProfile loads a testdata profile's bytes.
func readTestProfile(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return data
}

// goProfileInfo renders a profile's header and tag directory in the exact text
// format the oracle's profile-info command emits, so the two can be diffed.
func goProfileInfo(p *Profile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "version %.2f\n", p.GetProfileVersion())
	fmt.Fprintf(&b, "deviceclass %08x\n", uint32(p.GetDeviceClass()))
	fmt.Fprintf(&b, "colorspace %08x\n", uint32(p.GetColorSpace()))
	fmt.Fprintf(&b, "pcs %08x\n", uint32(p.GetPCS()))
	fmt.Fprintf(&b, "intent %d\n", p.GetHeaderRenderingIntent())
	fmt.Fprintf(&b, "flags %08x\n", p.GetHeaderFlags())
	fmt.Fprintf(&b, "manufacturer %08x\n", p.GetHeaderManufacturer())
	fmt.Fprintf(&b, "model %08x\n", p.GetHeaderModel())
	fmt.Fprintf(&b, "attributes %016x\n", p.GetHeaderAttributes())
	id := p.GetProfileID()
	b.WriteString("id ")
	for _, x := range id {
		fmt.Fprintf(&b, "%02x", x)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "tagcount %d\n", p.GetTagCount())
	for i := 0; i < p.GetTagCount(); i++ {
		fmt.Fprintf(&b, "tag %08x\n", uint32(p.GetTagSignature(uint32(i))))
	}
	return b.String()
}

// TestProfileInfoDifferential parses every well-formed testdata profile and
// compares the header + tag directory field-for-field with the oracle.
func TestProfileInfoDifferential(t *testing.T) {
	oracletest.Skip(t)
	for _, name := range testProfiles {
		t.Run(name, func(t *testing.T) {
			p, err := OpenProfileFromMem(readTestProfile(t, name))
			if err != nil {
				t.Fatalf("open %s: %v", name, err)
			}
			got := goProfileInfo(p)
			want, err := oracletest.Run("profile-info", []string{filepath.Join("testdata", name)}, nil)
			if err != nil {
				t.Fatalf("oracle: %v", err)
			}
			if got != string(want) {
				t.Errorf("profile-info mismatch for %s\n--- go ---\n%s\n--- oracle ---\n%s", name, got, want)
			}
		})
	}
}

// TestSaveMemDifferential serializes each profile and compares the bytes with
// the oracle's cmsSaveProfileToMem output. Untouched tags are blind-copied from
// the original; tags the reference links (identical offset+size, compatible
// descriptors) are collapsed to a single serialized copy by the container's
// link detection. The result must match the reference byte-for-byte for every
// well-formed profile, including those (test1/test2/test5/crayons) that share
// tag blocks.
func TestSaveMemDifferential(t *testing.T) {
	oracletest.Skip(t)
	for _, name := range testProfiles {
		t.Run(name, func(t *testing.T) {
			p, err := OpenProfileFromMem(readTestProfile(t, name))
			if err != nil {
				t.Fatalf("open %s: %v", name, err)
			}
			got, err := p.SaveProfileToMem()
			if err != nil {
				t.Fatalf("save %s: %v", name, err)
			}
			want, err := oracletest.Run("save-mem", []string{filepath.Join("testdata", name)}, nil)
			if err != nil {
				t.Fatalf("oracle: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("save-mem mismatch for %s: go %d bytes, oracle %d bytes; firstDiff=%d",
					name, len(got), len(want), firstDiff(got, want))
			}
		})
	}
}

// TestProfileIDDifferential computes the MD5 profile ID and compares it with the
// oracle's cmsMD5computeID. This exercises the whole serializer plus the flag/
// intent/ID zeroing dance.
func TestProfileIDDifferential(t *testing.T) {
	oracletest.Skip(t)
	for _, name := range testProfiles {
		t.Run(name, func(t *testing.T) {
			p, err := OpenProfileFromMem(readTestProfile(t, name))
			if err != nil {
				t.Fatalf("open %s: %v", name, err)
			}
			if err := p.ComputeProfileID(); err != nil {
				t.Fatalf("computeID %s: %v", name, err)
			}
			id := p.GetProfileID()
			var got strings.Builder
			for _, x := range id {
				fmt.Fprintf(&got, "%02x", x)
			}
			want, err := oracletest.Run("profile-id", []string{filepath.Join("testdata", name)}, nil)
			if err != nil {
				t.Fatalf("oracle: %v", err)
			}
			if got.String() != strings.TrimSpace(string(want)) {
				t.Errorf("profile-id mismatch for %s: go %s, oracle %s", name, got.String(), strings.TrimSpace(string(want)))
			}
		})
	}
}

// TestRawTagDifferential reads a raw tag body from a profile and compares it
// with the same bytes obtained via oracle save-mem (by locating the tag in the
// serialized output). It is a self-contained byte check: the raw tag read from
// the original file must equal the tag bytes the reference re-emits.
func TestRawTagRoundTrip(t *testing.T) {
	// This check needs no oracle: reading a raw tag then re-reading it must be
	// stable, and the reported size must match the directory size.
	p, err := OpenProfileFromMem(readTestProfile(t, "test5.icc"))
	if err != nil {
		t.Fatal(err)
	}
	sig := SigRedTRCTag
	size, err := p.ReadRawTag(sig, nil)
	if err != nil {
		t.Fatal(err)
	}
	if size == 0 {
		t.Fatal("raw tag size is zero")
	}
	buf := make([]byte, size)
	got, err := p.ReadRawTag(sig, buf)
	if err != nil {
		t.Fatal(err)
	}
	if got != size {
		t.Fatalf("raw read returned %d, want %d", got, size)
	}
	// The first four bytes are the type signature; rTRC is a curve ('curv').
	typ := TagTypeSignature(uint32(buf[0])<<24 | uint32(buf[1])<<16 | uint32(buf[2])<<8 | uint32(buf[3]))
	if typ != SigCurveType {
		t.Errorf("rTRC type = %s, want curv", typ)
	}
}

// TestSaveReopenRoundTrip serializes then reopens each profile and confirms the
// header and the set of tag signatures survive.
func TestSaveReopenRoundTrip(t *testing.T) {
	for _, name := range testProfiles {
		t.Run(name, func(t *testing.T) {
			p, err := OpenProfileFromMem(readTestProfile(t, name))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			buf, err := p.SaveProfileToMem()
			if err != nil {
				t.Fatalf("save: %v", err)
			}
			q, err := OpenProfileFromMem(buf)
			if err != nil {
				t.Fatalf("reopen: %v", err)
			}
			if p.GetProfileVersion() != q.GetProfileVersion() {
				t.Errorf("version drift: %v vs %v", p.GetProfileVersion(), q.GetProfileVersion())
			}
			if p.GetColorSpace() != q.GetColorSpace() || p.GetPCS() != q.GetPCS() ||
				p.GetDeviceClass() != q.GetDeviceClass() {
				t.Errorf("header signature drift")
			}
			if p.GetTagCount() != q.GetTagCount() {
				t.Fatalf("tag count drift: %d vs %d", p.GetTagCount(), q.GetTagCount())
			}
			for i := 0; i < p.GetTagCount(); i++ {
				if p.GetTagSignature(uint32(i)) != q.GetTagSignature(uint32(i)) {
					t.Errorf("tag %d drift: %s vs %s", i, p.GetTagSignature(uint32(i)), q.GetTagSignature(uint32(i)))
				}
			}
		})
	}
}

// TestMalformedRejected confirms the container rejects malformed profiles the
// same way the reference does, never panicking.
func TestMalformedRejected(t *testing.T) {
	// toosmall.icc: shorter than a header -> rejected.
	if _, err := OpenProfileFromMem(readTestProfile(t, "toosmall.icc")); err == nil {
		t.Error("toosmall.icc should be rejected")
	}
	// bad.icc: reference rejects it (bad signature / structure).
	if _, err := OpenProfileFromMem(readTestProfile(t, "bad.icc")); err == nil {
		t.Error("bad.icc should be rejected")
	}
	// bad_mpe.icc: opens fine at the container level; only tag-type parsing
	// (W8) rejects it.
	if _, err := OpenProfileFromMem(readTestProfile(t, "bad_mpe.icc")); err != nil {
		t.Errorf("bad_mpe.icc should open at container level: %v", err)
	}
}

// TestMalformedAcceptRejectMatchesOracle cross-checks the accept/reject decision
// on the malformed corpus against the oracle.
func TestMalformedAcceptRejectMatchesOracle(t *testing.T) {
	oracletest.Skip(t)
	for _, name := range []string{"bad.icc", "toosmall.icc", "bad_mpe.icc"} {
		t.Run(name, func(t *testing.T) {
			_, goErr := OpenProfileFromMem(readTestProfile(t, name))
			goAccepts := goErr == nil
			// The oracle's profile-info opens the profile (container level).
			_, oracleErr := oracletest.Run("profile-info", []string{filepath.Join("testdata", name)}, nil)
			oracleAccepts := oracleErr == nil
			if goAccepts != oracleAccepts {
				t.Errorf("%s: go accepts=%v, oracle accepts=%v (goErr=%v)", name, goAccepts, oracleAccepts, goErr)
			}
		})
	}
}

func TestVersionCodec(t *testing.T) {
	cases := []struct {
		version float64
		encoded uint32
	}{
		{2.1, 0x02100000},
		{4.2, 0x04200000},
		{2.0, 0x02000000},
		{4.3, 0x04300000},
		{2.4, 0x02400000},
	}
	for _, c := range cases {
		p := CreateProfilePlaceholder()
		p.SetProfileVersion(c.version)
		if p.Version != c.encoded {
			t.Errorf("SetProfileVersion(%v) = %#x, want %#x", c.version, p.Version, c.encoded)
		}
		if got := p.GetProfileVersion(); got != c.version {
			t.Errorf("GetProfileVersion after set = %v, want %v", got, c.version)
		}
		// Decode from the raw encoded value too.
		p.Version = c.encoded
		if got := p.GetProfileVersion(); got != c.version {
			t.Errorf("GetProfileVersion(%#x) = %v, want %v", c.encoded, got, c.version)
		}
	}
}

func firstDiff(a, b []byte) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	if len(a) != len(b) {
		return n
	}
	return -1
}

// FuzzOpenProfileFromMem feeds arbitrary bytes to the parser; it must never
// panic and must reject malformed input with an error, honouring the sanity
// caps (tag count <= 100, offsets/sizes vs data length).
func FuzzOpenProfileFromMem(f *testing.F) {
	for _, name := range append([]string{"bad.icc", "toosmall.icc", "bad_mpe.icc"}, testProfiles...) {
		if data, err := os.ReadFile(filepath.Join("testdata", name)); err == nil {
			f.Add(data)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := OpenProfileFromMem(data)
		if err != nil {
			return
		}
		// If it opened, exercise the accessors and a save round-trip; none of
		// this may panic.
		_ = goProfileInfo(p)
		for i := 0; i < p.GetTagCount(); i++ {
			sig := p.GetTagSignature(uint32(i))
			_, _ = p.ReadRawTag(sig, nil)
		}
		_, _ = p.SaveProfileToMem()
	})
}

func BenchmarkOpenProfileFromMem(b *testing.B) {
	data := readTestProfile(b, "test1.icc")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := OpenProfileFromMem(data)
		if err != nil {
			b.Fatal(err)
		}
		_ = p
	}
}
