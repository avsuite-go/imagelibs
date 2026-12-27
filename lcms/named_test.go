package lcms

import (
	"fmt"
	"testing"
)

// TestCheckMLU ports the first half of testbed CheckMLU: build an MLU with four
// localizations and read each back as ASCII.
func TestCheckMLU(t *testing.T) {
	mlu := NewMLU(0)
	mlu.SetWideString("en", "US", "Hello, world")
	mlu.SetWideString("es", "ES", "Hola, mundo")
	mlu.SetWideString("fr", "FR", "Bonjour, le monde")
	mlu.SetWideString("ca", "CA", "Hola, mon")

	cases := []struct{ lang, cntry, want string }{
		{"en", "US", "Hello, world"},
		{"es", "ES", "Hola, mundo"},
		{"fr", "FR", "Bonjour, le monde"},
		{"ca", "CA", "Hola, mon"},
	}
	for _, c := range cases {
		if got := mlu.GetASCII(c.lang, c.cntry); got != c.want {
			t.Errorf("GetASCII(%q,%q) = %q, want %q", c.lang, c.cntry, got, c.want)
		}
	}
}

// TestCheckMLUManyAndDup ports the bulk/dup portion of CheckMLU: thousands of
// languages survive a duplication.
func TestCheckMLUManyAndDup(t *testing.T) {
	mlu := NewMLU(0)
	for i := 0; i < 4096; i++ {
		lang := string([]byte{byte(i % 255), byte(i / 255)})
		if !mlu.SetASCII(lang, lang, fmt.Sprintf("String #%d", i)) {
			t.Fatalf("SetASCII failed at %d", i)
		}
	}

	dup := mlu.Dup()
	for i := 0; i < 4096; i++ {
		lang := string([]byte{byte(i % 255), byte(i / 255)})
		want := fmt.Sprintf("String #%d", i)
		if got := dup.GetASCII(lang, lang); got != want {
			t.Fatalf("dup GetASCII #%d = %q, want %q", i, got, want)
		}
	}
}

// TestCheckMLUProfileRoundTrip ports the profile-IO portion of CheckMLU: a
// large MLU written as a v4 ProfileDescription survives save + reload.
func TestCheckMLUProfileRoundTrip(t *testing.T) {
	registerTestTagDescriptors()

	mlu := NewMLU(0)
	for i := 0; i < 4096; i++ {
		lang := string([]byte{byte(i % 255), byte(i / 255)})
		mlu.SetASCII(lang, lang, fmt.Sprintf("String #%d", i))
	}

	p := CreateProfilePlaceholder()
	p.SetProfileVersion(4.3)
	if err := p.WriteTag(SigProfileDescriptionTag, mlu); err != nil {
		t.Fatalf("WriteTag: %v", err)
	}
	buf, err := p.SaveProfileToMem()
	if err != nil {
		t.Fatalf("SaveProfileToMem: %v", err)
	}

	q, err := OpenProfileFromMem(buf)
	if err != nil {
		t.Fatalf("OpenProfileFromMem: %v", err)
	}
	v, err := q.ReadTag(SigProfileDescriptionTag)
	if err != nil {
		t.Fatalf("ReadTag: %v", err)
	}
	mlu3, ok := v.(*MLU)
	if !ok {
		t.Fatalf("ReadTag returned %T, want *MLU", v)
	}
	for i := 0; i < 4096; i++ {
		lang := string([]byte{byte(i % 255), byte(i / 255)})
		want := fmt.Sprintf("String #%d", i)
		if got := mlu3.GetASCII(lang, lang); got != want {
			t.Fatalf("reloaded #%d = %q, want %q", i, got, want)
		}
	}
}

// TestCheckMLU_UTF8 ports testbed CheckMLU_UTF8.
func TestCheckMLU_UTF8(t *testing.T) {
	mlu := NewMLU(0)
	mlu.SetWide("en", "US", []rune{0x3b2, 0x14b})
	if got := mlu.GetUTF8("en", "US"); got != "\xce\xb2\xc5\x8b" {
		t.Errorf("GetUTF8 = %q, want %q", got, "\xce\xb2\xc5\x8b")
	}
}

// TestMLUFallbackSearch checks the exact _cmsMLUgetWide selection semantics:
// exact match wins; else first entry of the requested language; else the first
// entry overall.
func TestMLUFallbackSearch(t *testing.T) {
	mlu := NewMLU(0)
	mlu.SetWideString("en", "US", "us")
	mlu.SetWideString("en", "GB", "gb")
	mlu.SetWideString("de", "DE", "de")

	// Exact match.
	if got := mlu.GetASCII("en", "GB"); got != "gb" {
		t.Errorf("exact en/GB = %q, want gb", got)
	}
	// Language match, unknown country -> first entry of that language (en/US).
	if got := mlu.GetASCII("en", "ZZ"); got != "us" {
		t.Errorf("en/ZZ fallback = %q, want us", got)
	}
	// No language match -> first entry overall (en/US).
	if got := mlu.GetASCII("xx", "YY"); got != "us" {
		t.Errorf("xx/YY fallback = %q, want us", got)
	}

	// GetTranslation reports the actually-used codes.
	l, c, ok := mlu.GetTranslation("en", "ZZ")
	if !ok || l != "en" || c != "US" {
		t.Errorf("GetTranslation(en,ZZ) = %q,%q,%v want en,US,true", l, c, ok)
	}
}

// TestMLUTranslationsCodes checks the entry enumeration API.
func TestMLUTranslationsCodes(t *testing.T) {
	mlu := NewMLU(0)
	mlu.SetWideString("en", "US", "a")
	mlu.SetWideString("fr", "FR", "b")
	if n := mlu.TranslationsCount(); n != 2 {
		t.Fatalf("TranslationsCount = %d, want 2", n)
	}
	l, c, ok := mlu.TranslationsCodes(1)
	if !ok || l != "fr" || c != "FR" {
		t.Errorf("TranslationsCodes(1) = %q,%q,%v want fr,FR,true", l, c, ok)
	}
	if _, _, ok := mlu.TranslationsCodes(2); ok {
		t.Error("TranslationsCodes(2) should fail")
	}
}

// TestMLUOnlyOnePerPair checks the reference rule that only one entry per
// language/country pair is stored.
func TestMLUOnlyOnePerPair(t *testing.T) {
	mlu := NewMLU(0)
	if !mlu.SetWideString("en", "US", "first") {
		t.Fatal("first SetWide failed")
	}
	if mlu.SetWideString("en", "US", "second") {
		t.Fatal("second SetWide for same pair should fail")
	}
	if got := mlu.GetASCII("en", "US"); got != "first" {
		t.Errorf("GetASCII = %q, want first", got)
	}
}

// TestUTF8Codec exercises decodeUTF8/encodeUTF8 round-tripping over BMP and
// astral code points.
func TestUTF8Codec(t *testing.T) {
	cases := []string{"hello", "\xce\xb2\xc5\x8b", "caf\xc3\xa9", "\xf0\x9f\x98\x80"}
	for _, s := range cases {
		runes := decodeUTF8([]byte(s))
		size := encodeUTF8(nil, runes, uint32(len(runes)), 0)
		buf := make([]byte, size+1)
		got := encodeUTF8(buf, runes, uint32(len(runes)), size+1)
		if string(buf[:got]) != s {
			t.Errorf("round trip %q -> %q", s, string(buf[:got]))
		}
	}
}

// TestCheckNamedColorList ports testbed CheckNamedColorList (the in-memory and
// round-trip portions).
func TestCheckNamedColorList(t *testing.T) {
	registerTestTagDescriptors()

	nc := AllocNamedColorList(0, 4, "prefix", "suffix")
	if nc == nil {
		t.Fatal("AllocNamedColorList returned nil")
	}
	for i := 0; i < 4096; i++ {
		var pcs [3]uint16
		var colorant [maxChannels]uint16
		pcs[0], pcs[1], pcs[2] = uint16(i), uint16(i), uint16(i)
		colorant[0], colorant[1], colorant[2], colorant[3] = uint16(4096-i), uint16(4096-i), uint16(4096-i), uint16(4096-i)
		if !nc.AppendNamedColor(fmt.Sprintf("#%d", i), &pcs, &colorant) {
			t.Fatalf("AppendNamedColor failed at %d", i)
		}
	}

	for i := uint32(0); i < 4096; i++ {
		name, _, _, pcs, colorant, ok := nc.Info(i)
		if !ok {
			t.Fatalf("Info(%d) failed", i)
		}
		wantName := fmt.Sprintf("#%d", i)
		if name != wantName {
			t.Fatalf("name %q want %q", name, wantName)
		}
		for j := 0; j < 3; j++ {
			if pcs[j] != uint16(i) {
				t.Fatalf("pcs[%d] = %d want %d", j, pcs[j], i)
			}
		}
		for j := 0; j < 4; j++ {
			if colorant[j] != uint16(4096-i) {
				t.Fatalf("colorant[%d] = %d want %d", j, colorant[j], 4096-i)
			}
		}
	}

	// Profile round trip via the NamedColor2 tag.
	p := CreateProfilePlaceholder()
	if err := p.WriteTag(SigNamedColor2Tag, nc); err != nil {
		t.Fatalf("WriteTag: %v", err)
	}
	buf, err := p.SaveProfileToMem()
	if err != nil {
		t.Fatalf("SaveProfileToMem: %v", err)
	}
	q, err := OpenProfileFromMem(buf)
	if err != nil {
		t.Fatalf("OpenProfileFromMem: %v", err)
	}
	v, err := q.ReadTag(SigNamedColor2Tag)
	if err != nil {
		t.Fatalf("ReadTag: %v", err)
	}
	nc2 := v.(*NamedColorList)
	if nc2.Count() != 4096 {
		t.Fatalf("reloaded count = %d, want 4096", nc2.Count())
	}
	if i := nc2.Index("#123"); i != 123 {
		t.Fatalf("Index(#123) = %d, want 123", i)
	}
	if i := nc2.Index("#NOPE"); i != -1 {
		t.Fatalf("Index(#NOPE) = %d, want -1", i)
	}
}

// TestNamedColorIndexCaseInsensitive checks ASCII case folding in Index.
func TestNamedColorIndexCaseInsensitive(t *testing.T) {
	nc := AllocNamedColorList(0, 0, "", "")
	nc.AppendNamedColor("Red", nil, nil)
	nc.AppendNamedColor("Green", nil, nil)
	if i := nc.Index("rED"); i != 0 {
		t.Errorf("Index(rED) = %d, want 0", i)
	}
}

// TestProfileSequenceDup checks deep duplication of a profile sequence.
func TestProfileSequenceDup(t *testing.T) {
	seq := AllocProfileSequenceDescription(2)
	if seq == nil {
		t.Fatal("AllocProfileSequenceDescription(2) returned nil")
	}
	seq.seq[0].DeviceMfg = 0x41414141
	seq.seq[0].Description = NewMLU(0)
	seq.seq[0].Description.SetWideString("en", "US", "profile one")

	dup := seq.Dup()
	if dup.N() != 2 {
		t.Fatalf("dup N = %d, want 2", dup.N())
	}
	if dup.seq[0].DeviceMfg != 0x41414141 {
		t.Errorf("dup deviceMfg = %x", dup.seq[0].DeviceMfg)
	}
	if got := dup.seq[0].Description.GetASCII("en", "US"); got != "profile one" {
		t.Errorf("dup description = %q", got)
	}
	// Mutating the dup must not affect the original. After adding fr/FR to the
	// dup, an exact fr/FR lookup resolves in the dup but only falls back (to
	// en/US) in the original, proving the pools are independent.
	dup.seq[0].Description.SetWideString("fr", "FR", "un")
	if l, c, _ := dup.seq[0].Description.GetTranslation("fr", "FR"); l != "fr" || c != "FR" {
		t.Errorf("dup fr/FR translation = %q,%q want fr,FR", l, c)
	}
	if l, c, _ := seq.seq[0].Description.GetTranslation("fr", "FR"); l == "fr" && c == "FR" {
		t.Error("original description was mutated through the dup")
	}
}

// TestDictReverseOrder checks the linked-list semantics and the documented
// reverse-order behaviour of Dup.
func TestDictReverseOrder(t *testing.T) {
	d := DictAlloc()
	d.AddEntry([]rune("a"), []rune("1"), nil, nil)
	d.AddEntry([]rune("b"), []rune("2"), nil, nil)

	// Head is the most recently added ("b").
	e := d.GetEntryList()
	if string(e.Name) != "b" {
		t.Fatalf("head name = %q, want b", string(e.Name))
	}
	if string(e.NextEntry().Name) != "a" {
		t.Fatalf("second name = %q, want a", string(e.NextEntry().Name))
	}

	// Dup walks head->tail and prepends, reversing order: head becomes "a".
	dup := d.Dup()
	if string(dup.GetEntryList().Name) != "a" {
		t.Fatalf("dup head = %q, want a", string(dup.GetEntryList().Name))
	}
}
