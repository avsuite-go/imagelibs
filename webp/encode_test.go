package webp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/avsuite-go/imagelibs/webp/internal/oracletest"
)

// namedImage is a picture for a test.
type namedImage struct {
	name string
	*image.NRGBA
}

// syntheticImages makes pictures that use the different methods of the encoder. The last one is large.
func syntheticImages() (images []namedImage) {
	r := rand.New(rand.NewPCG(1, 2))
	// add makes a picture from a function that returns the color of a pixel as RGBA.
	add := func(name string, width, height int, pixel func(x, y int) uint32) {
		p := image.NewNRGBA(image.Rect(0, 0, width, height))
		for i := range width * height {
			binary.BigEndian.PutUint32(p.Pix[4*i:], pixel(i%width, i/width))
		}
		images = append(images, namedImage{fmt.Sprintf("%s %dx%d", name, width, height), p})
	}
	gray := func(v int) uint32 { return uint32(v&0xff)*0x01010100 | 0xff }
	wave := func(x, y int, scale float64) uint32 {
		v := func(phase float64) uint32 {
			return uint32(127 + 100*math.Sin(float64(x)/scale+phase)*math.Cos(float64(y)/scale-phase) + float64(r.IntN(6)))
		}
		return v(0)<<24 | v(0.2)<<16 | v(0.5)<<8 | 0xff
	}

	for _, size := range [][2]int{{1, 1}, {2, 1}, {1, 9}, {3, 5}, {7, 40}, {97, 3}} {
		add("noise", size[0], size[1], func(int, int) uint32 { return r.Uint32() })
		add("wave", size[0], size[1], func(x, y int) uint32 { return wave(x, y, 5) })
		add("two colors", size[0], size[1], func(int, int) uint32 { return gray(r.IntN(2) * 200) })
	}
	add("noise", 150, 70, func(int, int) uint32 { return r.Uint32() })
	add("wave", 210, 160, func(x, y int) uint32 { return wave(x, y, 20) })
	add("smooth wave", 130, 170, func(x, y int) uint32 { return wave(x, y, 90) })
	add("one color", 9000, 3, func(int, int) uint32 { return 0x204060ff })
	add("one color", 60, 60, func(int, int) uint32 { return 0 })
	add("gray", 100, 80, func(x, y int) uint32 { return gray(x + y + r.IntN(3)) })
	for _, n := range []int{2, 3, 4, 7, 16, 17, 18, 60, 255, 256, 257} {
		palette := make([]uint32, n)
		for i := range palette {
			palette[i] = r.Uint32() | 0xff
		}
		if n%2 == 0 {
			palette[r.IntN(n)] = 0
		}
		add(fmt.Sprintf("%d colors, noise", n), 90, 70, func(int, int) uint32 { return palette[r.IntN(n)] })
		add(fmt.Sprintf("%d colors, areas", n), 140, 110, func(x, y int) uint32 {
			return palette[(x/9*y/7+x/13)%n]
		})
	}
	// Repeated shapes, as in the picture of a text.
	shapes := make([]uint32, 64)
	for i := range shapes {
		shapes[i] = r.Uint32() & r.Uint32()
	}
	add("text", 240, 130, func(x, y int) uint32 {
		if y%12 > 7 || shapes[(x/8*7+y/12*3)%40+y%12]>>(x%8)&1 == 0 {
			return 0xffffffff
		}
		return 0x101030ff
	})
	add("text and wave", 260, 200, func(x, y int) uint32 {
		if (x/40+y/50)%2 == 0 {
			return wave(x, y, 30)
		}
		return gray(int(shapes[(x/8+y/8*5)%64]>>(x%8+y%8)&1) * 255)
	})
	add("transparent", 170, 120, func(x, y int) uint32 {
		alpha := uint32(max(0, min(255, 3*(x-y)))) // Many transparent pixels have a color.
		return wave(x, y, 15)&^0xff | alpha
	})
	add("large", 420, 330, func(x, y int) uint32 {
		if x*y%5000 < 700 {
			return gray(x / 50 * 20)
		}
		return wave(x, y, float64(20+x/100*10))
	})
	return images
}

// encodeRequest makes a request for the command "encode" of reference/oracle.c.
//
// Parameters:
//   - p: the picture.
//   - o: the options.
func encodeRequest(p *image.NRGBA, o *EncodeOptions) (request []byte) {
	flag := map[bool]int{true: 1}
	for _, v := range []int{
		p.Rect.Dx(), p.Rect.Dy(), flag[o.Lossless], int(o.Quality), o.Method, o.NearLossless, flag[o.Exact],
	} {
		request = binary.NativeEndian.AppendUint32(request, uint32(v))
	}
	return append(request, p.Pix...)
}

// losslessOptions returns the options for the comparison with C. All options together need much time, so each picture
// uses a different part of them.
//
// Parameters:
//   - n: the number of the picture.
//   - isLarge: true for a large picture.
func losslessOptions(n int, isLarge bool) (all []*EncodeOptions) {
	qualities := [...]float32{0, 25, 40, 60, 75, 80, 100}
	nearLossless := [...]int{0, 30, 50, 70, 90}
	for method := range 7 {
		o := EncodeOptions{
			Lossless: true, Method: method, Quality: qualities[(n+method)%len(qualities)], NearLossless: 100, Exact: n%2 == 0,
			Threads: true,
		}
		changed := o
		changed.Quality = qualities[(n+method+3)%len(qualities)]
		changed.NearLossless = nearLossless[(n+method)%len(nearLossless)]
		changed.Exact = false
		all = append(all, &o, &changed)
	}
	if isLarge {
		// The slowest options do not need a large picture.
		return slices.DeleteFunc(all, func(o *EncodeOptions) bool { return o.Quality == 100 && o.Method > 4 })
	}
	return append(all, &EncodeOptions{Lossless: true, Method: 6, Quality: 100, NearLossless: 60 + n%2*40})
}

// TestLosslessAgainstC compares compressed files with the files of libwebp. All bytes must be equal.
func TestLosslessAgainstC(t *testing.T) {
	for n, p := range syntheticImages() {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			options := losslessOptions(n, p.Rect.Dx() > 400 && p.Rect.Dy() > 300)
			requests := make([][]byte, len(options))
			for i, o := range options {
				requests[i] = encodeRequest(p.NRGBA, o)
			}
			for i, want := range oracletest.Run(t, "encode", requests) {
				got, err := EncodeRGBA(p.Pix, p.Rect.Dx(), p.Rect.Dy(), p.Stride, options[i])
				check(t, err)
				if !bytes.Equal(got, want) {
					t.Errorf("%+v: the file has %d bytes and is different from the file of libwebp with %d bytes",
						*options[i], len(got), len(want))
				}
			}
		})
	}
}

// TestLosslessRoundTrip makes sure that the decoder gives the same pixels.
func TestLosslessRoundTrip(t *testing.T) {
	for _, p := range syntheticImages() {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			width, height := p.Rect.Dx(), p.Rect.Dy()
			// Add space between the rows, to test the stride.
			stride := p.Stride + 5
			source := make([]byte, stride*height)
			for y := range height {
				copy(source[y*stride:], p.Pix[y*p.Stride:][:p.Stride])
			}
			for level := range 10 {
				o := NewEncodeOptions()
				o.Exact = true
				check(t, o.SetLosslessLevel(level))
				if p.Rect.Dx() > 400 && p.Rect.Dy() > 300 && level > 7 {
					continue // This is slow, and TestLosslessAgainstC contains similar cases.
				}
				file, err := EncodeRGBA(source, width, height, stride, o)
				check(t, err)
				pixels := make([]byte, len(p.Pix))
				check(t, DecodeRGBA(file, pixels, p.Stride, nil))
				if !bytes.Equal(pixels, p.Pix) {
					t.Errorf("level %d: the pixels are not the same", level)
				}
			}
		})
	}
}

// TestEncodeErrors makes sure that EncodeRGBA refuses incorrect arguments.
func TestEncodeErrors(t *testing.T) {
	valid := EncodeOptions{Lossless: true, Quality: 50, Method: 4, NearLossless: 100}
	with := func(change func(o *EncodeOptions)) *EncodeOptions {
		o := valid
		change(&o)
		return &o
	}
	for i, c := range []struct {
		size, width, height, stride int
		o                           *EncodeOptions
	}{
		{16, 0, 1, 16, &valid},
		{16, 1, 0, 16, &valid},
		{1 << 17, maxDimension + 1, 1, 1 << 17, &valid},
		{15, 2, 2, 8, &valid},
		{16, 2, 2, 7, &valid},
		{16, 2, 2, 8, with(func(o *EncodeOptions) { o.Quality = float32(math.NaN()) })},
		{16, 2, 2, 8, with(func(o *EncodeOptions) { o.Quality = 101 })},
		{16, 2, 2, 8, with(func(o *EncodeOptions) { o.Method = 7 })},
		{16, 2, 2, 8, with(func(o *EncodeOptions) { o.NearLossless = -1 })},
	} {
		if _, err := EncodeRGBA(make([]byte, c.size), c.width, c.height, c.stride, c.o); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("case %d: the error is %v", i, err)
		}
	}
	if err := NewEncodeOptions().SetLosslessLevel(10); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("the error for the level is %v", err)
	}
}

// BenchmarkEncodeLossless measures the speed for some levels.
func BenchmarkEncodeLossless(b *testing.B) {
	images := syntheticImages()
	p := images[len(images)-1]
	for _, level := range []int{0, 2, 6, 8} {
		b.Run(fmt.Sprintf("level %d", level), func(b *testing.B) {
			o := NewEncodeOptions()
			if err := o.SetLosslessLevel(level); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(p.Pix)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := EncodeRGBA(p.Pix, p.Rect.Dx(), p.Rect.Dy(), p.Stride, o); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
