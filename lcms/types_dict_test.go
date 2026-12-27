package lcms

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/avsuite-go/imagelibs/lcms/internal/oracletest"
)

// dictRoundTrip verifies that a dictionary survives serialization. Because
// cmsDictAddEntry prepends, each read reverses entry order (this is faithful to
// cmstypes.c), so a single write->read->write flips the byte layout for
// multi-entry dicts. Two reads restore the original order, so b1 (write of the
// original) must equal b3 (write after two reads).
func dictRoundTrip(t *testing.T, d *Dict, version uint32) {
	t.Helper()
	h := handlerFor(t, SigDictType)
	b1 := writeVia(t, h, d, version)
	v2, _, err := readVia(t, h, b1, version)
	if err != nil {
		t.Fatalf("read 1: %v", err)
	}
	b2 := writeVia(t, h, v2.(*Dict), version)
	v3, _, err := readVia(t, h, b2, version)
	if err != nil {
		t.Fatalf("read 2: %v", err)
	}
	b3 := writeVia(t, h, v3.(*Dict), version)
	if !bytes.Equal(b1, b3) {
		t.Errorf("dict double round trip mismatch:\n b1=%x\n b3=%x", b1, b3)
	}
}

// TestDictRoundTripSimple builds dictionaries with the various record widths and
// verifies serialization stability.
func TestDictRoundTripSimple(t *testing.T) {
	cases := []struct {
		name  string
		build func() *Dict
	}{
		{"name-value-only", func() *Dict {
			d := DictAlloc()
			d.AddEntry([]rune("k1"), []rune("v1"), nil, nil)
			d.AddEntry([]rune("key-two"), []rune(""), nil, nil)
			return d
		}},
		{"with-display-name", func() *Dict {
			d := DictAlloc()
			dn := NewMLU(0)
			dn.SetASCII("en", "US", "Display One")
			d.AddEntry([]rune("k1"), []rune("v1"), dn, nil)
			d.AddEntry([]rune("k2"), []rune("v2"), nil, nil)
			return d
		}},
		{"with-display-value", func() *Dict {
			d := DictAlloc()
			dn := NewMLU(0)
			dn.SetASCII("en", "US", "N")
			dv := NewMLU(0)
			dv.SetASCII("en", "US", "V")
			d.AddEntry([]rune("k1"), []rune("v1"), dn, dv)
			return d
		}},
		{"unicode", func() *Dict {
			d := DictAlloc()
			d.AddEntry([]rune("café"), []rune("naïve"), nil, nil)
			return d
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dictRoundTrip(t, tc.build(), 0x4000000)
		})
	}
}

// TestDictReadAlltagsByteExact cooks the real 'meta' tag from alltags.icc and
// re-serializes it, comparing byte-for-byte against the reference's own cooked
// serialization (the oracle's rewrite-tags output). Both sides reverse entry
// order identically, so the meta tag block must match exactly.
func TestDictReadAlltagsByteExact(t *testing.T) {
	oracletest.Skip(t)
	registerTestTagDescriptors()

	path := filepath.Join("testdata", "alltags.icc")
	p, err := OpenProfileFromMem(readTestProfile(t, "alltags.icc"))
	if err != nil {
		t.Fatalf("open alltags: %v", err)
	}
	if !p.IsTag(SigMetaTag) {
		t.Skip("alltags.icc has no meta tag")
	}

	// Cook every tag then re-serialize the whole profile.
	n := p.GetTagCount()
	for i := 0; i < n; i++ {
		_, _ = p.ReadTag(p.GetTagSignature(uint32(i)))
	}
	goOut, err := p.SaveProfileToMem()
	if err != nil {
		t.Fatalf("save: %v", err)
	}

	oracleOut, err := oracletest.Run("rewrite-tags", []string{path}, nil)
	if err != nil {
		t.Fatalf("oracle rewrite-tags: %v", err)
	}

	gDir := parseTagDirectory(goOut)
	oDir := parseTagDirectory(oracleOut)
	gblk, ok := gDir[SigMetaTag]
	if !ok {
		t.Fatal("go output has no meta tag")
	}
	oblk, ok := oDir[SigMetaTag]
	if !ok {
		t.Fatal("oracle output has no meta tag")
	}
	if gblk.typeSig != SigDictType {
		t.Fatalf("go meta tag type = %s, want dict", gblk.typeSig)
	}
	if !bytes.Equal(gblk.bytes, oblk.bytes) {
		t.Errorf("dict serialization mismatch: go %d bytes, oracle %d bytes, firstDiff=%d",
			len(gblk.bytes), len(oblk.bytes), firstDiff(gblk.bytes, oblk.bytes))
	}
}

// TestDictReadRejectsBadLength verifies an invalid record length is rejected.
func TestDictReadRejectsBadLength(t *testing.T) {
	h := handlerFor(t, SigDictType)
	// type base (8) + count(1) + length(20 invalid)
	block := make([]byte, 16)
	copy(block, []byte{'d', 'i', 'c', 't'})
	be32(block[8:], 1)   // count
	be32(block[12:], 20) // invalid length
	if _, _, err := readVia(t, h, block, 0); err == nil {
		t.Fatal("expected error for invalid record length")
	}
}

// TestDictReadRejectsHugeCount verifies an implausible count cannot trigger an
// unbounded allocation.
func TestDictReadRejectsHugeCount(t *testing.T) {
	h := handlerFor(t, SigDictType)
	block := make([]byte, 16)
	copy(block, []byte{'d', 'i', 'c', 't'})
	be32(block[8:], 0xffffffff) // absurd count
	be32(block[12:], 16)
	if _, _, err := readVia(t, h, block, 0); err == nil {
		t.Fatal("expected error for implausible count")
	}
}

func be32(b []byte, v uint32) {
	b[0] = byte(v >> 24)
	b[1] = byte(v >> 16)
	b[2] = byte(v >> 8)
	b[3] = byte(v)
}

// FuzzDictRead feeds arbitrary buffers to the dict reader; it must never panic
// and never allocate unboundedly.
func FuzzDictRead(f *testing.F) {
	// Seed: a valid dict block from alltags if present.
	if p, err := OpenProfileFromMem(readTestProfile(f, "alltags.icc")); err == nil && p.IsTag(SigMetaTag) {
		if sz, err := p.ReadRawTag(SigMetaTag, nil); err == nil {
			raw := make([]byte, sz)
			if _, err := p.ReadRawTag(SigMetaTag, raw); err == nil {
				f.Add(raw)
			}
		}
	}
	// Seed: a crafted valid block, built directly (no *testing.T helper).
	{
		d := DictAlloc()
		d.AddEntry([]rune("k"), []rune("v"), nil, nil)
		buf := make([]byte, 4096)
		io, err := defaultContext.OpenIOhandlerFromMem(buf, true)
		if err == nil && writeTypeBase(io, SigDictType) {
			h := builtinTagTypes[SigDictType]
			local := *h
			local.ContextID = defaultContext
			if local.Write(&local, io, d, 1) == nil {
				f.Add(append([]byte(nil), buf[:io.UsedSpace]...))
			}
		}
	}
	// Seed: minimal header-only blocks.
	f.Add([]byte{'d', 'i', 'c', 't', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 16})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < tagBaseSize {
			return
		}
		io, err := defaultContext.OpenIOhandlerFromMem(data, false)
		if err != nil {
			return
		}
		io.Seek(tagBaseSize)
		h := builtinTagTypes[SigDictType]
		local := *h
		local.ContextID = defaultContext
		// Must not panic; error return is fine.
		local.Read(&local, io, uint32(len(data))-tagBaseSize)
	})
}
