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

// npointsIT8 mirrors the testbed NPOINTS_IT8.
const npointsIT8 = 10

// TestCGATS ports testcms2.c CheckCGATS: build a sheet, save/reload via file,
// and verify property/data round-trips with the exact expected values.
func TestCGATS(t *testing.T) {
	it8 := IT8Alloc(nil)
	if it8 == nil {
		t.Fatal("IT8Alloc returned nil")
	}

	it8.SetSheetType("LCMS/TESTING")
	it8.SetPropertyStr("ORIGINATOR", "1 2 3 4")
	it8.SetPropertyUncooked("DESCRIPTOR", "1234")
	it8.SetPropertyStr("MANUFACTURER", "3")
	it8.SetPropertyDbl("CREATED", 4)
	it8.SetPropertyDbl("SERIAL", 5)
	it8.SetPropertyHex("MATERIAL", 0x123)

	it8.SetPropertyDbl("NUMBER_OF_SETS", npointsIT8)
	it8.SetPropertyDbl("NUMBER_OF_FIELDS", 4)

	it8.SetDataFormat(0, "SAMPLE_ID")
	it8.SetDataFormat(1, "RGB_R")
	it8.SetDataFormat(2, "RGB_G")
	it8.SetDataFormat(3, "RGB_B")

	for i := 0; i < npointsIT8; i++ {
		patch := fmt.Sprintf("P%d", i)
		it8.SetDataRowCol(i, 0, patch)
		it8.SetDataRowColDbl(i, 1, float64(i))
		it8.SetDataRowColDbl(i, 2, float64(i))
		it8.SetDataRowColDbl(i, 3, float64(i))
	}

	dir := t.TempDir()
	fn := filepath.Join(dir, "TEST.IT8")
	if err := it8.SaveToFile(fn); err != nil {
		t.Fatalf("SaveToFile: %v", err)
	}

	it8, err := IT8LoadFromFile(nil, fn)
	if err != nil {
		t.Fatalf("LoadFromFile: %v", err)
	}

	// Save again and reload (matches the testbed's second round).
	if err := it8.SaveToFile(fn); err != nil {
		t.Fatalf("SaveToFile II: %v", err)
	}
	it8, err = IT8LoadFromFile(nil, fn)
	if err != nil {
		t.Fatalf("LoadFromFile II: %v", err)
	}

	if got := it8.GetPropertyDbl("DESCRIPTOR"); got != 1234 {
		t.Fatalf("DESCRIPTOR = %v, want 1234", got)
	}
	it8.SetPropertyDbl("DESCRIPTOR", 5678)
	if got := it8.GetPropertyDbl("DESCRIPTOR"); got != 5678 {
		t.Fatalf("DESCRIPTOR after set = %v, want 5678", got)
	}

	if got := it8.GetDataDbl("P3", "RGB_G"); got != 3 {
		t.Fatalf("P3/RGB_G = %v, want 3", got)
	}

	it8.SetPropertyDbl("DBL_PROP", 123e12)
	if got := it8.GetPropertyDbl("DBL_PROP"); got-123e12 > 1 {
		t.Fatalf("DBL_PROP = %v", got)
	}

	it8.SetPropertyDbl("DBL_PROP_NEG", 123e-45)
	if got := it8.GetPropertyDbl("DBL_PROP_NEG"); got-123e-45 > 1e-45 {
		t.Fatalf("DBL_PROP_NEG = %v", got)
	}

	it8.SetPropertyDbl("DBL_NEG_VAL", -123)
	if got := it8.GetPropertyDbl("DBL_NEG_VAL"); got != -123 {
		t.Fatalf("DBL_NEG_VAL = %v, want -123", got)
	}
}

// TestCGATSJunk ports CheckCGATS2: a junk buffer must not crash. C accepts it
// as an (empty) sheet because IsMyBlock passes; either accept or reject is fine
// as long as there is no panic.
func TestCGATSJunk(t *testing.T) {
	junk := []byte{0x0, 0xd, 0xd, 0xa, 0x20, 0xd, 0x20, 0x20, 0x20, 0x3a, 0x31, 0x3d, 0x3d, 0x3d, 0x3d}
	if it8, err := IT8LoadFromMem(nil, junk); err == nil && it8 == nil {
		t.Fatal("nil handle with nil error")
	}
}

// TestCGATSOverflow ports CheckCGATS_Overflow: an exponent overflow must not
// crash.
func TestCGATSOverflow(t *testing.T) {
	junk := []byte("@\nA 1.e2147483648\n")
	_, _ = IT8LoadFromMem(nil, junk) // must simply not panic
}

// TestBadCGATS ports CheckBadCGATS: a malformed sheet (duplicate
// NUMBER_OF_FIELDS, garbage data) must be rejected.
func TestBadCGATS(t *testing.T) {
	bad := "" +
		" \"\"\n" +
		"NUMBER_OF_FIELDS 4\n" +
		"BEGIN_DATA_FORMAT\n" +
		"I R G G\n" +
		"END_DATA_FORMAT\n" +
		"NUMBER_OF_FIELDS 9\n" +
		"NUMBER_OF_SETS 2\n" +
		"BEGIN_DATA\n" +
		"d\n" +
		"0 0Bd\n" +
		"0Ba	$ $ t ."
	if it8, err := IT8LoadFromMem(nil, []byte(bad)); err == nil || it8 != nil {
		t.Fatalf("bad IT8 accepted: err=%v handle=%v", err, it8)
	}
}

// TestCGATSMulti exercises multi properties (WRITE_PAIR) and enumeration.
func TestCGATSMulti(t *testing.T) {
	it8 := IT8Alloc(nil)
	it8.SetPropertyMulti("WEIGHTING_FUNCTION", "D50", "1.234")
	it8.SetPropertyMulti("WEIGHTING_FUNCTION", "Y", "5.678")
	if v, ok := it8.GetPropertyMulti("WEIGHTING_FUNCTION", "D50"); !ok || v != "1.234" {
		t.Fatalf("multi D50 = %q,%v", v, ok)
	}
	if v, ok := it8.GetPropertyMulti("WEIGHTING_FUNCTION", "Y"); !ok || v != "5.678" {
		t.Fatalf("multi Y = %q,%v", v, ok)
	}
}

// TestCGATSComment checks comment emission on save.
func TestCGATSComment(t *testing.T) {
	it8 := IT8Alloc(nil)
	it8.SetSheetType("CGATS.17")
	if !it8.SetComment("hello world") {
		t.Fatal("SetComment failed")
	}
	it8.SetPropertyDbl("NUMBER_OF_FIELDS", 1)
	it8.SetPropertyDbl("NUMBER_OF_SETS", 1)
	it8.SetDataFormat(0, "SAMPLE_ID")
	it8.SetDataRowCol(0, 0, "P0")
	out, err := it8.SaveToMem()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "# hello world") {
		t.Fatalf("comment not emitted:\n%s", out)
	}
}

// it8Corpus is a set of representative IT8/CGATS sheets used for the
// differential and fuzz seed sets.
var it8Corpus = []struct {
	name string
	data string
}{
	{"rgb", "" +
		"LCMS/TESTING\n" +
		"ORIGINATOR\t\"golittlecms\"\n" +
		"DESCRIPTOR\t\"RGB test sheet\"\n" +
		"CREATED\t\"2026\"\n" +
		"MATERIAL\t0x2A\n" +
		"NUMBER_OF_FIELDS\t4\n" +
		"NUMBER_OF_SETS\t3\n" +
		"BEGIN_DATA_FORMAT\n" +
		"SAMPLE_ID\tRGB_R\tRGB_G\tRGB_B\n" +
		"END_DATA_FORMAT\n" +
		"BEGIN_DATA\n" +
		"A1\t0\t0\t0\n" +
		"A2\t128\t128\t128\n" +
		"A3\t255\t255\t255\n" +
		"END_DATA\n"},
	{"cmyk", "" +
		"CGATS.17\n" +
		"ORIGINATOR\t\"test\"\n" +
		"NUMBER_OF_FIELDS\t5\n" +
		"NUMBER_OF_SETS\t2\n" +
		"BEGIN_DATA_FORMAT\n" +
		"SAMPLE_ID\tCMYK_C\tCMYK_M\tCMYK_Y\tCMYK_K\n" +
		"END_DATA_FORMAT\n" +
		"BEGIN_DATA\n" +
		"1\t10.5\t20.25\t30.125\t0\n" +
		"2\t100\t0\t0\t50\n" +
		"END_DATA\n"},
	{"floats", "" +
		"LAB_SHEET\n" +
		"NUMBER_OF_FIELDS\t4\n" +
		"NUMBER_OF_SETS\t2\n" +
		"BEGIN_DATA_FORMAT\n" +
		"SAMPLE_ID\tLAB_L\tLAB_A\tLAB_B\n" +
		"END_DATA_FORMAT\n" +
		"BEGIN_DATA\n" +
		"p1\t53.5\t-12.3\t45.6\n" +
		"p2\t100\t0\t0\n" +
		"END_DATA\n"},
	{"quoted", "" +
		"CGATS.17\n" +
		"NUMBER_OF_FIELDS\t2\n" +
		"NUMBER_OF_SETS\t2\n" +
		"BEGIN_DATA_FORMAT\n" +
		"SAMPLE_ID\tSTRING\n" +
		"END_DATA_FORMAT\n" +
		"BEGIN_DATA\n" +
		"1\t\"hello world\"\n" +
		"2\t\"a b c\"\n" +
		"END_DATA\n"},
	{"comments", "" +
		"CGATS.17\n" +
		"# a comment line\n" +
		"KEYWORD\t\"CUSTOM_FIELD\"\n" +
		"NUMBER_OF_FIELDS\t2\n" +
		"NUMBER_OF_SETS\t1\n" +
		"BEGIN_DATA_FORMAT\n" +
		"SAMPLE_ID\tRGB_R\n" +
		"END_DATA_FORMAT\n" +
		"BEGIN_DATA\n" +
		"x1\t42\n" +
		"END_DATA\n"},
	{"multitable", "" +
		"CGATS.17\n" +
		"NUMBER_OF_FIELDS\t2\n" +
		"NUMBER_OF_SETS\t1\n" +
		"BEGIN_DATA_FORMAT\n" +
		"SAMPLE_ID\tRGB_R\n" +
		"END_DATA_FORMAT\n" +
		"BEGIN_DATA\n" +
		"t1\t1\n" +
		"END_DATA\n" +
		"CGATS.17\n" +
		"NUMBER_OF_FIELDS\t2\n" +
		"NUMBER_OF_SETS\t1\n" +
		"BEGIN_DATA_FORMAT\n" +
		"SAMPLE_ID\tRGB_G\n" +
		"END_DATA_FORMAT\n" +
		"BEGIN_DATA\n" +
		"u1\t2\n" +
		"END_DATA\n"},
}

// TestCGATSCorpusLoads verifies each corpus sheet loads and exposes expected
// structure.
func TestCGATSCorpusLoads(t *testing.T) {
	for _, c := range it8Corpus {
		t.Run(c.name, func(t *testing.T) {
			it8, err := IT8LoadFromMem(nil, []byte(c.data))
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if it8.TableCount() < 1 {
				t.Fatal("no tables")
			}
			out, err := it8.SaveToMem()
			if err != nil {
				t.Fatalf("save: %v", err)
			}
			// Reload the saved form: it must be stable (idempotent reload).
			it8b, err := IT8LoadFromMem(nil, out)
			if err != nil {
				t.Fatalf("reload of saved form: %v", err)
			}
			out2, err := it8b.SaveToMem()
			if err != nil {
				t.Fatalf("resave: %v", err)
			}
			if !bytes.Equal(out, out2) {
				t.Fatalf("save not idempotent\n--- first ---\n%s\n--- second ---\n%s", out, out2)
			}
		})
	}
}

// TestCGATSDataAccess checks the sample-id / index lookup semantics.
func TestCGATSDataAccess(t *testing.T) {
	it8, err := IT8LoadFromMem(nil, []byte(it8Corpus[0].data))
	if err != nil {
		t.Fatal(err)
	}
	if got := it8.FindDataFormat("RGB_G"); got != 2 {
		t.Fatalf("FindDataFormat(RGB_G) = %d, want 2", got)
	}
	if got := it8.GetPatchByName("A2"); got != 1 {
		t.Fatalf("GetPatchByName(A2) = %d, want 1", got)
	}
	if name, ok := it8.GetPatchName(2); !ok || name != "A3" {
		t.Fatalf("GetPatchName(2) = %q,%v want A3", name, ok)
	}
	if got := it8.GetDataDbl("A2", "RGB_R"); got != 128 {
		t.Fatalf("A2/RGB_R = %v, want 128", got)
	}
	if v, ok := it8.GetDataRowCol(1, 2); !ok || v != "128" {
		t.Fatalf("row1 col2 = %q,%v", v, ok)
	}
}

// oracleRoundtrip runs the oracle cgats-roundtrip command.
func oracleRoundtrip(t *testing.T, in []byte) []byte {
	t.Helper()
	out, err := oracletest.Run("cgats-roundtrip", nil, in)
	if err != nil {
		t.Fatalf("oracle cgats-roundtrip: %v", err)
	}
	return out
}

// TestCGATSSaveDifferential compares Go LoadFromMem->SaveToMem byte-for-byte
// with the C library.
func TestCGATSSaveDifferential(t *testing.T) {
	for _, c := range it8Corpus {
		c := c
		t.Run(c.name, func(t *testing.T) {
			want := oracletest.Want(t, func(t *testing.T) []byte {
				return oracleRoundtrip(t, []byte(c.data))
			})
			it8, err := IT8LoadFromMem(nil, []byte(c.data))
			if err != nil {
				t.Fatalf("Go load: %v", err)
			}
			got, err := it8.SaveToMem()
			if err != nil {
				t.Fatalf("Go save: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("save mismatch for %s\n--- go ---\n%q\n--- oracle ---\n%q", c.name, got, want)
			}
		})
	}
}

// TestCGATSPropertyDifferential spot-checks property values against the oracle
// cgats-get command.
func TestCGATSPropertyDifferential(t *testing.T) {
	oracletest.Skip(t)
	cases := []struct {
		corpus int
		prop   string
	}{
		{0, "NUMBER_OF_FIELDS"},
		{0, "NUMBER_OF_SETS"},
		{0, "ORIGINATOR"},
		{1, "NUMBER_OF_FIELDS"},
	}
	for _, tc := range cases {
		data := []byte(it8Corpus[tc.corpus].data)
		out, err := oracletest.Run("cgats-get", []string{"-", "0", tc.prop}, data)
		if err != nil {
			t.Fatalf("oracle cgats-get %s: %v", tc.prop, err)
		}
		it8, err := IT8LoadFromMem(nil, data)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := it8.GetProperty(tc.prop)
		if strings.TrimRight(string(out), "\n") != got {
			t.Fatalf("prop %s: go=%q oracle=%q", tc.prop, got, strings.TrimRight(string(out), "\n"))
		}
	}
}

// FuzzIT8LoadFromMem is the mandatory fuzz target: LoadFromMem over arbitrary
// bytes must never panic, hang or over-allocate, and any successfully-loaded
// sheet must save without panicking.
func FuzzIT8LoadFromMem(f *testing.F) {
	for _, c := range it8Corpus {
		f.Add([]byte(c.data))
	}
	// Classic attack shapes.
	f.Add([]byte("CGATS.17\nNUMBER_OF_FIELDS 2147483647\nNUMBER_OF_SETS 2147483647\nBEGIN_DATA\n"))
	f.Add([]byte("CGATS.17\nNUMBER_OF_FIELDS 99999\nBEGIN_DATA_FORMAT\n"))
	f.Add([]byte("x\n.INCLUDE \"/etc/passwd\"\n"))
	f.Add([]byte("x\n\"unterminated\n"))
	f.Add([]byte("@\nA 1.e2147483648\n"))
	f.Add([]byte(" \"\"\nNUMBER_OF_FIELDS 4\nBEGIN_DATA_FORMAT\nI R G G\nEND_DATA_FORMAT\n"))
	f.Add([]byte("CGATS.17\nA\t0b101010\nB\t0xdeadbeef\n"))
	f.Add(bytes.Repeat([]byte("A B C D E\n"), 50))

	f.Fuzz(func(t *testing.T, data []byte) {
		it8, err := IT8LoadFromMem(nil, data)
		if err != nil {
			return
		}
		if it8 == nil {
			t.Fatal("nil handle with nil error")
		}
		// A loaded sheet must round-trip through the writer without panic.
		if _, err := it8.SaveToMem(); err != nil {
			return
		}
		// Exercise a few read paths.
		_ = it8.TableCount()
		_ = it8.EnumProperties()
		if it8.TableCount() > 0 {
			_, _ = it8.GetPatchName(0)
		}
	})
}

// BenchmarkIT8Load loads a large synthetic sheet.
func BenchmarkIT8Load(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("CGATS.17\nNUMBER_OF_FIELDS\t4\nNUMBER_OF_SETS\t2000\n")
	sb.WriteString("BEGIN_DATA_FORMAT\nSAMPLE_ID\tRGB_R\tRGB_G\tRGB_B\nEND_DATA_FORMAT\nBEGIN_DATA\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&sb, "P%d\t%d\t%d\t%d\n", i, i%256, (i*3)%256, (i*7)%256)
	}
	sb.WriteString("END_DATA\n")
	data := []byte(sb.String())
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		it8, err := IT8LoadFromMem(nil, data)
		if err != nil {
			b.Fatal(err)
		}
		_ = it8
	}
}

// ensure os import used (temp-file paths in TestCGATS via t.TempDir already).
var _ = os.Remove
