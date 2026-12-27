// Use of this source code is governed by the BSD license in the LICENSE file.

package openexr

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// These tests do not use the C library. The hashes are from this module when its results were equal to those of the C library.

// checkHash compares the hash of some bytes with the correct value.
//
// Parameters:
//   - want: the start of the hash, as hexadecimal digits.
func checkHash(t *testing.T, name string, data []byte, want string) {
	t.Helper()
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:8]); got != want {
		t.Errorf("%s: the hash is %s, want %s", name, got, want)
	}
}

// TestGoldenFiles reads files from the C library.
func TestGoldenFiles(t *testing.T) {
	for name, want := range map[string]string{} {
		data, err := os.ReadFile(filepath.Join("testdata", name+".exr"))
		if err != nil {
			t.Fatal(err)
		}
		got, ok := describe(data)
		if !ok {
			t.Errorf("%s: the module cannot read the file", name)
			continue
		}
		checkHash(t, name, got, want)
	}
}

// TestGoldenEncode writes pictures and reads them. It also makes sure that the methods without loss do not change the samples.
func TestGoldenEncode(t *testing.T) {
	want := map[Compression]string{
		None:  "3405ebb746c49ff7",
		RLE:   "950e0146420115d7",
		ZIPS:  "6ff6833ca2686d8b",
		ZIP:   "3c19e783307fa4fa",
		PIZ:   "668de5982f7a5676",
		PXR24: "e7f87a629626b923",
		B44:   "caf2a2ed53bcedc9",
		B44A:  "4bb6c5600cadbb3f",
		DWAA:  "e05c26146ac1568b",
		DWAB:  "e906d91e1fac0e25",
	}
	for _, c := range methods {
		t.Run(c.String(), func(t *testing.T) {
			t.Parallel()
			all := sha256.New()
			eachPicture(func(name string, p *picture) {
				if c == DWAA || c == DWAB {
					p.makeFinite()
				}
				file := p.encode(t, c, nil)
				got, ok := describe(file)
				if !ok {
					t.Fatalf("%s: the module cannot read the file", name)
				}
				if c <= PIZ {
					none, _ := describe(p.encode(t, None, nil))
					f, _ := Open(file, nil)
					g, _ := Open(p.encode(t, None, nil), nil)
					if !bytes.Equal(bytes.Join(split(f, got), nil), bytes.Join(split(g, none), nil)) {
						t.Errorf("%s: the samples are different", name)
					}
				}
				all.Write(got)
			})
			checkHash(t, c.String(), all.Sum(nil), want[c])
		})
	}
}

// TestGoroutines makes sure that the file does not change with the number of goroutines.
func TestGoroutines(t *testing.T) {
	p := newPicture(Box{0, 0, 99, 299}, smooth, layouts[0].channels...)
	for _, c := range methods {
		if !bytes.Equal(p.encode(t, c, &EncodeOptions{Goroutines: 1}), p.encode(t, c, &EncodeOptions{Goroutines: 7})) {
			t.Errorf("%v: the files are different", c)
		}
	}
}

// TestHalf converts all numbers of the type [Half], and numbers in the middle between two of them.
func TestHalf(t *testing.T) {
	for i := range 1 << 16 {
		h := Half(i)
		f := h.Float32()
		if got := HalfOf(f); got != h && h.isFinite() {
			t.Fatalf("%#x becomes %g and then %#x", i, f, got)
		}
		next := Half(i + 1)
		if !h.isFinite() || !next.isFinite() || i == 0x7fff || i == 0xffff {
			continue
		}
		// The result has an even number if both neighbors have the same distance.
		if got := HalfOf((f + next.Float32()) / 2); got != (h+1)&^1 {
			t.Fatalf("the middle after %#x becomes %#x", i, got)
		}
	}
	for f, want := range map[float32]Half{65520: 0x7c00, 65519: 0x7bff, 1e-9: 0, -1e-9: 0x8000, float32(math.Inf(-1)): 0xfc00} {
		if got := HalfOf(f); got != want {
			t.Errorf("%g becomes %#x, want %#x", f, got, want)
		}
	}
}

// TestErrors makes sure that incorrect parameters and unsupported files give the correct error.
func TestErrors(t *testing.T) {
	p := newPicture(Box{0, 0, 15, 15}, smooth, layouts[0].channels...)
	fill := func(*Chunk) error { return nil }
	with := func(change func(h *Header)) *Header {
		h := NewHeader(16, 16, p.channels...)
		change(h)
		return h
	}
	for name, test := range map[string]struct {
		header *Header
		want   error
	}{
		"two equal names": {with(func(h *Header) { h.Channels[1].Name = "R" }), ErrInvalid},
		"no channels":     {with(func(h *Header) { h.Channels = nil }), ErrInvalid},
		"no pixels":       {with(func(h *Header) { h.DataWindow.MaxX = -1 }), ErrInvalid},
		"sampling":        {with(func(h *Header) { h.Channels[1].XSampling = 3 }), ErrInvalid},
		"method":          {with(func(h *Header) { h.Compression = ZSTD }), ErrUnsupported},
	} {
		if err := Encode(&bytes.Buffer{}, test.header, nil, fill); err != test.want {
			t.Errorf("%s: the error is %v, want %v", name, err, test.want)
		}
	}
	if err := EncodeRGBA(&bytes.Buffer{}, make([]RGBA, 9), 3, WriteYC, None, nil); err != ErrInvalid {
		t.Errorf("odd size: the error is %v", err)
	}

	data := p.encode(t, None, nil)
	if _, err := Open(data, &Options{MaxWidth: 15}); err != ErrLimit {
		t.Errorf("limit: the error is %v", err)
	}
	if _, err := Open(data[:100], nil); err != ErrCorrupt {
		t.Errorf("short file: the error is %v", err)
	}
	// Change the method in the file to one that the module does not have.
	i := bytes.Index(data, []byte("compression\x00compression\x00"))
	data[i+28] = byte(ZSTD)
	f, err := Open(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Parts[0].ReadChunk(0, &Chunk{}); err != ErrUnsupported {
		t.Errorf("method: the error is %v", err)
	}
}

// FuzzRead makes sure that no file stops the program.
func FuzzRead(f *testing.F) {
	for _, c := range methods {
		p := newPicture(Box{0, 0, 23, 17}, smooth, layouts[int(c)%2].channels...)
		f.Add(p.encode(f, c, nil))
	}
	files, err := filepath.Glob("testdata/*.exr")
	if err != nil {
		f.Fatal(err)
	}
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := Open(data, &Options{MaxWidth: 2000, MaxHeight: 2000})
		if err != nil {
			return
		}
		var c Chunk
		for _, p := range file.Parts {
			for i := range min(p.Chunks(), 100) {
				if p.ReadChunk(i, &c) != nil {
					continue
				}
				for channel := range c.Channels() {
					for y := range c.Height {
						c.Float32s(nil, channel, y)
					}
				}
			}
		}
	})
}

// FuzzEncode writes pictures with unusual samples. The reader must accept the files.
func FuzzEncode(f *testing.F) {
	f.Add([]byte{0, 0, 128, 63, 1, 2, 3, 4}, uint8(5), uint8(4), uint8(8), uint8(1))
	f.Fuzz(func(t *testing.T, samples []byte, width, height, method, layout uint8) {
		if len(samples) == 0 {
			return
		}
		l := layouts[int(layout)%len(layouts)]
		w, h := 2*(int(width)%40+1), 2*(int(height)%40+1)
		header := NewHeader(w, h, l.channels...)
		header.Compression = methods[int(method)%len(methods)]
		var b bytes.Buffer
		err := Encode(&b, header, nil, func(c *Chunk) error {
			for i := range c.Data {
				c.Data[i] = samples[i%len(samples)]
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		file, err := Open(b.Bytes(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var c Chunk
		for i := range file.Parts[0].Chunks() {
			if err := file.Parts[0].ReadChunk(i, &c); err != nil {
				t.Fatalf("chunk %d: %v", i, err)
			}
			if header.Compression > PIZ {
				continue
			}
			for j, v := range c.Data {
				if v != samples[j%len(samples)] {
					t.Fatalf("chunk %d: byte %d is different", i, j)
				}
			}
		}
	})
}

// BenchmarkRead and the functions after it measure a picture with 1024×1024 pixels and four channels of the type [Half].
func BenchmarkRead(b *testing.B) {
	benchmark(b, func(b *testing.B, p *picture, file []byte, _ Compression) {
		var c Chunk
		for b.Loop() {
			f, err := Open(file, nil)
			if err != nil {
				b.Fatal(err)
			}
			for i := range f.Parts[0].Chunks() {
				if err := f.Parts[0].ReadChunk(i, &c); err != nil {
					b.Fatal(err)
				}
			}
		}
	})
}

// BenchmarkWrite measures the writer with one goroutine.
func BenchmarkWrite(b *testing.B) {
	benchmark(b, func(b *testing.B, p *picture, _ []byte, c Compression) {
		for b.Loop() {
			p.encode(b, c, &EncodeOptions{Goroutines: 1})
		}
	})
}

// BenchmarkReference measures the C library. The program measures the time, thus it does not contain the transfer of the data.
func BenchmarkReference(b *testing.B) {
	o := startOracle(b)
	benchmark(b, func(b *testing.B, p *picture, _ []byte, c Compression) {
		var read, write uint64
		n := uint64(0)
		for b.Loop() {
			times := p.request(o, "time", c, defaultDWALevel, tiling{parts: 1})
			write += binary.LittleEndian.Uint64(times)
			read += binary.LittleEndian.Uint64(times[8:])
			n++
		}
		b.ReportMetric(0, "ns/op")
		b.ReportMetric(float64(read/n)/1e6, "read-ms")
		b.ReportMetric(float64(write/n)/1e6, "write-ms")
	})
}

// benchmark calls a function for each method.
func benchmark(b *testing.B, f func(b *testing.B, p *picture, file []byte, c Compression)) {
	p := newPicture(Box{0, 0, 1023, 1023}, smooth, append(layouts[0].channels[:3:3], Channel{Name: "A", Type: HalfT})...)
	for _, c := range methods {
		b.Run(c.String(), func(b *testing.B) {
			b.SetBytes(1024 * 1024 * 8)
			f(b, p, p.encode(b, c, nil), c)
		})
	}
}
