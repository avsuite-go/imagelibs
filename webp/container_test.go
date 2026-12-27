package webp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"image"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/kolesa-team/go-webp/v2/encoder"
	gowebp "github.com/kolesa-team/go-webp/v2/webp"

	"github.com/avsuite-go/imagelibs/webp/internal/oracletest"
)

// testImage makes a picture with gradients and noise.
//
// Parameters:
//   - width, height: the size.
//   - alpha: true to add transparent and partly transparent pixels.
//   - seed: changes the contents.
func testImage(width, height int, alpha bool, seed uint64) *image.NRGBA {
	r := rand.New(rand.NewPCG(seed, 1))
	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < len(picture.Pix); i += 4 {
		x, y := i/4%width, i/4/width
		p := picture.Pix[i:]
		p[0], p[1], p[2], p[3] = byte(4*x+int(seed)*40), byte(4*y), byte(r.IntN(32)+x+y), 0xff
		if alpha {
			p[3] = byte([]int{0, 0xff, 8 * x, 255 - 4*y}[(x/8+y/8)%4])
		}
	}
	return picture
}

// encodeTestImage makes a file with a test picture.
//
// Parameters:
//   - t: the current test.
//   - lossless: the format.
//   - width, height, alpha, seed: see testImage.
func encodeTestImage(t testing.TB, lossless bool, width, height int, alpha bool, seed uint64) []byte {
	t.Helper()
	options, err := encoder.NewLossyEncoderOptions(encoder.PresetDefault, 60)
	if lossless {
		options, err = encoder.NewLosslessEncoderOptions(encoder.PresetDefault, 1)
	}
	if err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if err := gowebp.Encode(&file, testImage(width, height, alpha, seed), options); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

// testFiles makes files with all types of images, with metadata and with animations.
//
// Parameters:
//   - t: the current test.
func testFiles(t testing.TB) [][]byte {
	t.Helper()
	const width, height = 40, 30
	var files [][]byte
	assemble := func(m *Mux) {
		t.Helper()
		file, err := m.Assemble()
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	for i := range 4 {
		file := encodeTestImage(t, i&1 != 0, width, height, i&2 != 0, uint64(i))
		files = append(files, file, file[riffHeaderSize:])
		m := &Mux{}
		check(t, m.SetImage(file))
		check(t, m.SetChunk("ICCP", []byte("profile")))
		check(t, m.SetChunk("XMP ", []byte("<xmp/>")))
		check(t, m.SetChunk("EXIF", []byte{1, 2, 3}))
		if i&1 != 0 {
			check(t, m.SetChunk("ABCD", []byte("other")))
		}
		assemble(m)
	}
	r := rand.New(rand.NewPCG(1, 1))
	for range 12 {
		m := &Mux{}
		check(t, m.SetAnimation(Animation{Background: r.Uint32(), LoopCount: r.IntN(5)}))
		check(t, m.SetCanvasSize(width, height))
		for range 1 + r.IntN(7) {
			f := Frame{Duration: r.IntN(200), Dispose: Dispose(r.IntN(2)), Blend: Blend(r.IntN(2))}
			w, h := width, height
			if r.IntN(3) > 0 {
				w, h = 1+r.IntN(width), 1+r.IntN(height)
				f.X, f.Y = r.IntN(width-w+1), r.IntN(height-h+1)
			}
			f.Data = encodeTestImage(t, r.IntN(2) == 0, w, h, r.IntN(4) > 0, r.Uint64N(6))
			check(t, m.AddFrame(f))
		}
		assemble(m)
	}
	return files
}

// check stops the test after an error.
//
// Parameters:
//   - t: the current test.
//   - err: the error, or nil.
func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// damagedFiles makes changed and incomplete copies of files.
//
// Parameters:
//   - files: the correct files.
//   - count: the number of copies.
func damagedFiles(files [][]byte, count int) [][]byte {
	r := rand.New(rand.NewPCG(2, 2))
	result := make([][]byte, count)
	for i := range result {
		file := bytes.Clone(files[r.IntN(len(files))])
		if r.IntN(2) == 0 {
			file = file[:1+r.IntN(len(file))]
		}
		for range r.IntN(4) {
			// Most changes are at the start, where the headers are.
			at := r.IntN(min(len(file), 1<<(3+r.IntN(10))))
			switch r.IntN(3) {
			case 0:
				file[at] = byte(r.Uint32())
			case 1:
				file[at] ^= 1 << r.IntN(8)
			default:
				if chunks := findChunks(file); len(chunks) > 0 {
					file[chunks[r.IntN(len(chunks))]+r.IntN(8)] ^= 1 << r.IntN(8)
				}
			}
		}
		result[i] = file
	}
	return result
}

// findChunks returns the positions of the known tags in a file.
//
// Parameters:
//   - file: the file.
func findChunks(file []byte) (positions []int) {
	for i := 0; i+chunkHeaderSize <= len(file); i++ {
		if t := tagAt(file[i:]); !isUnknown(t) || t == tagRIFF {
			positions = append(positions, i)
		}
	}
	return positions
}

// describe writes the structure of a file in the format of reference/oracle.c.
//
// Parameters:
//   - file: the file.
func describe(file []byte) string {
	d, err := NewPartialDemuxer(file)
	if err != nil {
		// The C library does not report an unknown first chunk as an error in the state.
		if err == ErrNotEnoughData || strings.Contains(err.Error(), "first chunk") {
			return "state 0\n"
		}
		return "state -1\n"
	}
	sum := func(data []byte) uint32 {
		h := fnv.New32a()
		h.Write(data)
		return h.Sum32()
	}
	number := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	text := fmt.Sprintf("state %d\nflags %x size %dx%d loop %d background %x frames %d\n",
		d.State, uint32(d.Flags), d.Width, d.Height, d.LoopCount, d.Background, len(d.Frames))
	for _, f := range d.Frames {
		if len(f.Data) == 0 {
			continue // The frame has no data yet.
		}
		text += fmt.Sprintf("frame %d,%d %dx%d duration %d dispose %d blend %d alpha %d complete %d data %d %08x\n", f.X, f.Y,
			f.Width, f.Height, f.Duration, f.Dispose, f.Blend, number(f.HasAlpha), number(f.Complete), len(f.Data), sum(f.Data))
	}
	for _, name := range []string{"ICCP", "EXIF", "XMP ", "ABCD"} {
		for _, c := range d.Chunks(name) {
			text += fmt.Sprintf("chunk %s %d %08x\n", name, len(c), sum(c))
		}
	}
	return text
}

// remux reads a file and writes it again. The result is nil after an error.
//
// Parameters:
//   - file: the file.
func remux(file []byte) []byte {
	m, err := ReadMux(file)
	if err != nil {
		return nil
	}
	result, err := m.Assemble()
	if err != nil {
		return nil
	}
	return result
}

// animate decodes all frames in the format of reference/oracle.c.
//
// Parameters:
//   - file: the file.
func animate(file []byte) (result []byte) {
	d, err := NewAnimationDecoder(file, false)
	if err != nil {
		return nil
	}
	for {
		canvas, timestamp, err := d.Next()
		if err != nil {
			return result
		}
		result = binary.NativeEndian.AppendUint32(result, uint32(timestamp))
		result = append(result, canvas...)
	}
}

// TestAgainstC compares the results for correct and damaged files with those of the C library.
func TestAgainstC(t *testing.T) {
	files := testFiles(t)
	tests := []struct {
		command string
		run     func([]byte) []byte
		damaged int // The number of damaged files.
	}{
		{"demux", func(file []byte) []byte { return []byte(describe(file)) }, 40_000},
		{"mux", remux, 40_000},
		{"animate", animate, 5_000},
	}
	for _, test := range tests {
		t.Run(test.command, func(t *testing.T) {
			requests := append(files[:len(files):len(files)], damagedFiles(files, test.damaged)...)
			// A damaged header can ask for much memory.
			requests = slices.DeleteFunc(requests, func(file []byte) bool {
				d, err := NewPartialDemuxer(file)
				return err == nil && test.command == "animate" && d.Width*d.Height > 1<<16
			})
			failures := 0
			for i, want := range oracletest.Run(t, test.command, requests) {
				if got := test.run(requests[i]); !bytes.Equal(got, want) && failures < 5 {
					failures++
					t.Errorf("file %d (%d bytes): got %.600q, want %.600q", i, len(requests[i]), got, want)
				}
			}
		})
	}
}
