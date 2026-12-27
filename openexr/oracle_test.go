// Use of this source code is governed by the BSD license in the LICENSE file.

package openexr

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// oracle is a process of the program reference/oracle.cpp, which uses the C library.
type oracle struct {
	t   testing.TB
	in  io.Writer
	out *bufio.Reader
}

// startOracle starts the program. It skips the test if the C library is not available.
//
// Parameters:
//   - t: the test. The program stops at its end.
func startOracle(t testing.TB) *oracle {
	t.Helper()
	dir := os.Getenv("IMAGELIBS_REFERENCE")
	if dir == "" {
		t.Skip("the C library is not available: IMAGELIBS_REFERENCE is empty")
	}
	cmd := exec.Command(filepath.Join(dir, "openexr", "bin", "oracle"))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		cmd.Wait()
	})
	return &oracle{t, in, bufio.NewReaderSize(out, 1<<16)}
}

// request sends one request.
//
// Parameters:
//   - command, settings: refer to oracle.cpp.
//   - data: the input.
//
// The second result is false if the C library reports an error.
func (o *oracle) request(command, settings string, data []byte) ([]byte, bool) {
	o.t.Helper()
	go func() {
		fmt.Fprintf(o.in, "%s %d %s\n", command, len(data), settings)
		o.in.Write(data)
	}()
	var status, size int
	if _, err := fmt.Fscanf(o.out, "%d %d\n", &status, &size); err != nil {
		o.t.Fatalf("no answer for %s %s: %v", command, settings, err)
	}
	result := make([]byte, size)
	if _, err := io.ReadFull(o.out, result); err != nil {
		o.t.Fatal(err)
	}
	return result, status == 1
}

// compare reads a file with both libraries and compares the results.
func (o *oracle) compare(name string, data []byte) {
	o.t.Helper()
	want, wantOK := o.request("read", "", data)
	got, ok := describe(data)
	if ok != wantOK {
		o.t.Errorf("%s: the module reads the file: %v, the C library: %v", name, ok, wantOK)
	}
	if !ok || !wantOK {
		return
	}
	if message := differentSamples(data, data, got, want, 0.005); message != "" {
		o.t.Errorf("%s: %s", name, message)
	}
}

// exactTransform tells if the C library calculates the cosine transform in the same order as the module. It has a different function for
// each processor. The module always uses the order of the function for AVX.
const exactTransform = runtime.GOARCH == "amd64"

// skipTransform tells if a picture with random samples is not useful, because the error of the cosine transform is very large.
func skipTransform(p *picture, c Compression) bool {
	return !exactTransform && p.kind == random && (c == DWAA || c == DWAB)
}

// differentSamples compares two descriptions. It returns the difference as a text, or an empty text.
//
// Parameters:
//   - fileA, fileB, a, b: refer to [normalize].
//   - tolerance: the permitted difference of a sample if the C library uses a different order for the cosine transform.
func differentSamples(fileA, fileB, a, b []byte, tolerance float64) string {
	normalize(fileA, fileB, a, b)
	i := difference(a, b)
	if i < 0 {
		return ""
	}
	message := fmt.Sprintf("the results differ at %d (%d and %d bytes)", i, len(a), len(b))
	f, err := Open(fileA, nil)
	if exactTransform || err != nil || f.Parts[0].Compression != DWAA && f.Parts[0].Compression != DWAB {
		return message
	}
	chunksA, chunksB := split(f, a), split(f, b)
	for _, p := range f.Parts {
		for j := range p.Chunks() {
			var x, y Chunk
			if p.ReadChunk(j, &x) != nil || chunksA[j] == nil || chunksB[j] == nil {
				return message
			}
			y = x
			x.Data, y.Data = chunksA[j], chunksB[j]
			for channel := range x.Channels() {
				for row := range x.Height {
					other := y.Float32s(nil, channel, row)
					for k, v := range x.Float32s(nil, channel, row) {
						if d := math.Abs(float64(v) - float64(other[k])); d > tolerance*max(1, math.Abs(float64(v))) {
							return fmt.Sprintf("%s: %g and %g", message, v, other[k])
						}
					}
				}
			}
		}
		chunksA, chunksB = chunksA[p.Chunks():], chunksB[p.Chunks():]
	}
	return ""
}

// split returns the samples of all chunks in a description. A chunk that is not readable is nil.
//
// Parameters:
//   - f: the file.
//   - description: the result of [describe], or that of the C library.
func split(f *File, description []byte) (chunks [][]byte) {
	next := func() int {
		v := int(int32(binary.LittleEndian.Uint32(description)))
		description = description[4:]
		return v
	}
	for range next() {
		description = description[4*15:] // The storage, the windows and the other numbers.
		for range next() {
			description = description[next()+16:] // The name is before the type and the sampling.
		}
		for range next() {
			var data []byte
			if next() == 1 {
				size := next()
				data, description = description[:size], description[size:]
			}
			chunks = append(chunks, data)
		}
	}
	return chunks
}

// normalize removes the permitted differences of the methods with a cosine transform from two descriptions:
//   - The bits of a sample that is not a number depend on the processor.
//   - A chunk has no compression if that is smaller, and thus no loss. With a different function for Deflate, a chunk near this limit can
//     have a loss in one file only.
//
// Parameters:
//   - fileA, fileB: the files. They can be equal.
//   - a, b: their descriptions.
func normalize(fileA, fileB, a, b []byte) {
	f, _ := Open(fileA, nil)
	g, _ := Open(fileB, nil)
	if f == nil || g == nil {
		return
	}
	chunksA, chunksB := split(f, a), split(g, b)
	for i, p := range f.Parts {
		if p.Storage > Tiled {
			continue
		}
		for j := range p.Chunks() {
			dataA, dataB := chunksA[0], chunksB[0]
			chunksA, chunksB = chunksA[1:], chunksB[1:]
			if dataA == nil || dataB == nil || p.Compression != DWAA && p.Compression != DWAB {
				continue
			}
			q := g.Parts[i]
			p.once.Do(p.readTable)
			q.once.Do(q.readTable)
			var c Chunk
			packedA, _ := p.locate(j, &c)
			packedB, _ := q.locate(j, &c)
			size := c.layout.size
			for _, data := range [][]byte{dataA, dataB} {
				if (len(packedA) == size) != (len(packedB) == size) {
					clear(data)
				}
				c.Data = data
				c.removeNaN()
			}
		}
	}
}

// removeNaN sets all samples that are not a number to the same bits.
func (c *Chunk) removeNaN() {
	for k, ch := range c.layout.channels {
		for y := range c.Height {
			row := c.Row(k, y)
			for x := 0; x < len(row); x += ch.Type.Size() {
				switch {
				case ch.Type == HalfT && getHalf(row[x:])&^halfSign > halfExponent:
					putHalf(row[x:], halfExponent|1)
				case ch.Type == Float && binary.LittleEndian.Uint32(row[x:])&^(1<<31) > 0x7f800000:
					binary.LittleEndian.PutUint32(row[x:], 0x7fc00000)
				}
			}
		}
	}
}

// difference returns the position of the first different byte, or -1.
func difference(a, b []byte) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	if len(a) != len(b) {
		return min(len(a), len(b))
	}
	return -1
}

// tiling has the settings for tiles in the C library.
type tiling struct{ width, height, mode, round, parts int }

// request sends the picture to the C library.
//
// Parameters:
//   - command: the command, "write" or "time".
//   - level: the loss of the methods DWAA and DWAB.
func (p *picture) request(o *oracle, command string, c Compression, level float32, s tiling) []byte {
	o.t.Helper()
	var channels string
	var data []byte
	for i, ch := range p.channels {
		linear := 0
		if ch.Linear {
			linear = 1
		}
		channels += fmt.Sprintf("%s:%d:%d:%d:%d,", ch.Name, ch.Type, linear, ch.XSampling, ch.YSampling)
		data = append(data, p.planes[i]...)
	}
	w := p.window
	settings := fmt.Sprintf("%d %d %d %d %d %g %d %d %d %d %d %s", w.MinX, w.MinY, w.MaxX, w.MaxY, c, level,
		s.width, s.height, s.mode, s.round, s.parts, channels)
	answer, ok := o.request(command, settings, data)
	if !ok {
		o.t.Fatalf("the C library cannot write %s", settings)
	}
	return answer
}

// encodeC writes the picture with the C library. The parameters are those of [picture.request].
func (p *picture) encodeC(o *oracle, c Compression, level float32, s tiling) []byte {
	o.t.Helper()
	return p.request(o, "write", c, level, s)
}

// TestReadScanLines compares the reader for files with scan lines.
func TestReadScanLines(t *testing.T) {
	for _, c := range methods {
		t.Run(c.String(), func(t *testing.T) {
			t.Parallel()
			o := startOracle(t)
			eachPicture(func(name string, p *picture) {
				if skipTransform(p, c) {
					return
				}
				o.compare(name, p.encodeC(o, c, 45, tiling{parts: 1}))
			})
		})
	}
}

// TestReadTiles compares the reader for files with tiles, smaller copies and more than one part.
func TestReadTiles(t *testing.T) {
	for _, c := range methods {
		t.Run(c.String(), func(t *testing.T) {
			t.Parallel()
			o := startOracle(t)
			for _, l := range layouts[:3] {
				p := newPicture(Box{-3, 7, 96, 77}, smooth, append([]Channel(nil), l.channels...)...)
				for _, s := range []tiling{{32, 32, 0, 0, 1}, {31, 17, 1, 0, 1}, {64, 16, 1, 1, 2}, {40, 50, 2, 0, 1}, {33, 20, 2, 1, 3}, {parts: 2}} {
					o.compare(fmt.Sprint(l.name, s), p.encodeC(o, c, 45, s))
				}
			}
		})
	}
}

// TestWrite compares the writer. The files must be equal if the method does not use Deflate. The Go function for Deflate gives different
// bytes, thus for the other methods the test compares the samples.
func TestWrite(t *testing.T) {
	for _, c := range methods {
		t.Run(c.String(), func(t *testing.T) {
			t.Parallel()
			o := startOracle(t)
			levels := []float32{45}
			if c == DWAA || c == DWAB {
				levels = []float32{45, 1, 500, 20000}
			}
			eachPicture(func(name string, p *picture) {
				if skipTransform(p, c) {
					return
				}
				if len(levels) > 1 {
					p.makeFinite()
				}
				for _, level := range levels {
					got, want := p.encode(t, c, &EncodeOptions{DWALevel: level}), p.encodeC(o, c, level, tiling{parts: 1})
					switch c {
					case None, RLE, PIZ, B44, B44A:
						if i := difference(got, want); i >= 0 {
							t.Errorf("%s: the files differ at %d (%d and %d bytes)", name, i, len(got), len(want))
						}
					default:
						o.compare(name, got)
						a, _ := describe(got)
						b, _ := describe(want)
						if message := differentSamples(got, want, a, b, 0.01+float64(level)/2000); message != "" {
							t.Errorf("%s level %g: %s", name, level, message)
						}
					}
				}
			})
		})
	}
}

// TestRGBA compares the function EncodeRGBA.
func TestRGBA(t *testing.T) {
	o := startOracle(t)
	for _, size := range [][2]int{{2, 2}, {16, 6}, {30, 12}, {64, 14}, {100, 50}, {31, 27}} {
		for kind := range content {
			p := newPicture(Box{0, 0, 4*size[0] - 1, size[1] - 1}, kind, Channel{Name: "Y", Type: HalfT})
			data := p.planes[0]
			pixels := make([]RGBA, size[0]*size[1])
			for i := range pixels {
				pixels[i] = RGBA{getHalf(data[8*i:]), getHalf(data[8*i+2:]), getHalf(data[8*i+4:]), getHalf(data[8*i+6:])}
			}
			for _, channels := range []ColorChannels{WriteRGB, WriteRGBA, WriteYC, WriteYCA, WriteY, WriteYA, WriteR, WriteG, WriteB, WriteA, WriteC} {
				name := fmt.Sprintf("%v/%d/%d", size, kind, channels)
				want, wantOK := o.request("rgba", fmt.Sprint(size[0], size[1], int(PIZ), channels), data)
				var b bytes.Buffer
				err := EncodeRGBA(&b, pixels, size[0], channels, PIZ, nil)
				if (err == nil) != wantOK {
					t.Errorf("%s: %v, the C library: %v", name, err, wantOK)
				} else if i := difference(b.Bytes(), want); i >= 0 {
					t.Errorf("%s: the files differ at %d (%d and %d bytes)", name, i, b.Len(), len(want))
				}
			}
		}
	}
}

// damagedFiles is the number of damaged files for each method and each kind of file.
const damagedFiles = 100

// TestReadDamaged makes sure that both libraries accept the same files, and read the same samples from them.
func TestReadDamaged(t *testing.T) {
	for _, c := range methods {
		t.Run(c.String(), func(t *testing.T) {
			t.Parallel()
			if !exactTransform && c >= PIZ && c != PXR24 {
				t.Skip("the C library uses different functions for each processor, which find different errors")
			}
			o := startOracle(t)
			r := rand.New(rand.NewPCG(uint64(c), 7))
			for i, s := range []tiling{{parts: 1}, {width: 16, height: 16, mode: 1, parts: 1}, {parts: 2}, {width: 32, height: 16, parts: 2}} {
				p := newPicture(Box{0, 0, 47, 71}, i%2, append([]Channel(nil), layouts[i%3].channels...)...)
				data := p.encodeC(o, c, 45, s)
				for j := range damagedFiles {
					bad := damage(r, data)
					if c == PIZ || c == DWAA || c == DWAB {
						// With damaged codes, the C library gives different results on different processors. The module reports an error.
						got, ok := describe(bad)
						want, wantOK := o.request("read", "", bad)
						if ok && wantOK {
							normalize(bad, bad, got, want)
						}
						if ok != wantOK {
							t.Errorf("%v %d: the module reads the file: %v, the C library: %v", s, j, ok, wantOK)
						} else if ok {
							f, _ := Open(bad, nil)
							samples := split(f, want)
							for k, data := range split(f, got) {
								if data != nil && !bytes.Equal(data, samples[k]) {
									t.Errorf("%v %d: chunk %d is different", s, j, k)
								}
							}
						}
						continue
					}
					o.compare(fmt.Sprint(s, j), bad)
					if t.Failed() && os.Getenv("OPENEXR_KEEP") != "" {
						os.WriteFile(filepath.Join(os.Getenv("OPENEXR_KEEP"), fmt.Sprint(c, i, j)), bad, 0o666)
						t.FailNow()
					}
				}
			}
		})
	}
}
