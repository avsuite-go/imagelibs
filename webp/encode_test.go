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
//   - width, height: the size.
//   - isYUV: the data has planes. If not, it has RGBA pixels.
//   - data: the pixels, without space between the rows.
//   - o: the options.
func encodeRequest(width, height int, isYUV bool, data []byte, o *EncodeOptions) (request []byte) {
	flag := map[bool]int{true: 1}
	preprocessing := flag[o.SmoothSegments] | flag[o.Dithering]<<1
	for _, v := range []int{
		width, height, flag[isYUV], flag[o.Lossless], o.Method, o.NearLossless, flag[o.Exact], o.TargetSize, o.Passes,
		o.MinQuality, o.MaxQuality, o.Segments, o.SpatialNoiseShaping, preprocessing, o.FilterStrength, o.FilterSharpness,
		1 - flag[o.SimpleFilter], flag[o.AutoFilter], flag[o.SharpYUV], 1 - flag[o.AlphaUncompressed],
		int(o.AlphaFiltering), o.AlphaQuality, o.Partitions, o.PartitionLimit, flag[o.EmulateJPEGSize], flag[o.LowMemory],
		int(math.Float32bits(o.Quality)), int(math.Float32bits(o.TargetPSNR)),
	} {
		request = binary.NativeEndian.AppendUint32(request, uint32(v))
	}
	return append(request, data...)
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
		o := *NewEncodeOptions()
		o.Lossless, o.Method, o.Quality = true, method, qualities[(n+method)%len(qualities)]
		o.Exact, o.Threads = n%2 == 0, true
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
	best := NewEncodeOptions()
	best.Lossless, best.Method, best.Quality, best.NearLossless = true, 6, 100, 60+n%2*40
	return append(all, best)
}

// TestLosslessAgainstC compares compressed files with the files of libwebp. All bytes must be equal.
func TestLosslessAgainstC(t *testing.T) {
	for n, p := range syntheticImages() {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			options := losslessOptions(n, p.Rect.Dx() > 400 && p.Rect.Dy() > 300)
			requests := make([][]byte, len(options))
			for i, o := range options {
				requests[i] = encodeRequest(p.Rect.Dx(), p.Rect.Dy(), false, p.Pix, o)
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

// TestLosslessPlanesAgainstC compares the conversion from planes to pixels. All bytes must be equal.
func TestLosslessPlanesAgainstC(t *testing.T) {
	o := NewEncodeOptions()
	check(t, o.SetLosslessLevel(1))
	o.Exact = true
	images := syntheticImages()
	requests := make([][]byte, len(images))
	planes := make([]*Planes, len(images))
	for i, p := range images {
		var data []byte
		planes[i], data = randomPlanes(p.NRGBA)
		requests[i] = encodeRequest(p.Rect.Dx(), p.Rect.Dy(), true, data, o)
	}
	for i, want := range oracletest.Run(t, "encode", requests) {
		got, err := EncodeYUV(planes[i], o)
		check(t, err)
		if !bytes.Equal(got, want) {
			t.Errorf("%s: the file is different from the file of libwebp", images[i].name)
		}
	}
}

// TestSimplify makes sure that the simple picture gives the same lossy file as the original picture, which TestLossyAgainstC
// compares with libwebp.
func TestSimplify(t *testing.T) {
	o := NewEncodeOptions()
	for _, p := range syntheticImages() {
		planes, _ := randomPlanes(p.NRGBA)
		original := bytes.Clone(planes.Y)
		simple, err := planes.Simplify()
		check(t, err)
		if !bytes.Equal(planes.Y, original) {
			t.Errorf("%s: the function changed the original picture", p.name)
		}
		want, err := EncodeYUV(planes, o)
		check(t, err)
		got, err := EncodeYUV(simple, o)
		check(t, err)
		if !bytes.Equal(got, want) {
			t.Errorf("%s: the simple picture gives a different file", p.name)
		}
	}
	if _, err := (&Planes{Width: 2, Height: 2}).Simplify(); err == nil {
		t.Error("no error for a picture without samples")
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
	valid := *NewEncodeOptions()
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

// lossyOptions returns options for the comparison with C. The first ones test the methods with the usual values, and the
// others have random values.
//
// Parameters:
//   - r: the source of the random numbers.
//   - count: the number of random combinations.
func lossyOptions(r *rand.Rand, count int) (all []*EncodeOptions) {
	for method := range 7 {
		o := NewEncodeOptions()
		o.Method, o.Quality = method, float32(r.IntN(101))
		all = append(all, o)
	}
	for preset := PresetPicture; preset <= PresetText; preset++ {
		o := NewEncodeOptions()
		if err := o.SetPreset(preset); err != nil {
			panic(err)
		}
		all = append(all, o)
	}
	flag := func(n int) bool { return r.IntN(n) == 0 } // It is true in 1 of n cases.
	for range count {
		o := &EncodeOptions{
			Quality: float32(r.IntN(10001)) / 100, Method: r.IntN(7), NearLossless: 100, Exact: flag(2), Threads: flag(2),
			Passes: 1, MaxQuality: 100, Segments: 1 + r.IntN(4), SpatialNoiseShaping: r.IntN(101), SmoothSegments: flag(4),
			FilterStrength: r.IntN(101), FilterSharpness: r.IntN(8), SimpleFilter: flag(3), AutoFilter: flag(4),
			Dithering: flag(3), SharpYUV: flag(4), AlphaUncompressed: flag(4), AlphaFiltering: AlphaFiltering(r.IntN(3)),
			AlphaQuality: 100, Partitions: r.IntN(4), EmulateJPEGSize: flag(4), LowMemory: flag(3),
		}
		if flag(2) {
			o.AlphaQuality = r.IntN(101)
		}
		if flag(3) {
			o.PartitionLimit = r.IntN(101)
		}
		if flag(3) {
			o.FilterStrength = 0
		}
		if flag(3) {
			o.Passes = 1 + r.IntN(10)
			switch r.IntN(3) {
			case 0:
				o.TargetSize = 200 + r.IntN(20000)
			case 1:
				o.TargetPSNR = 25 + float32(r.IntN(200))/10
			}
			o.MinQuality = r.IntN(30)
			o.MaxQuality = 60 + r.IntN(41)
		}
		all = append(all, o)
	}
	return all
}

// randomPlanes makes a picture with planes from a picture with pixels. The colors are not correct, but the areas are
// similar.
//
// Parameters:
//   - p: the picture.
func randomPlanes(p *image.NRGBA) (planes *Planes, data []byte) {
	width, height := p.Rect.Dx(), p.Rect.Dy()
	uvWidth, uvHeight := (width+1)/2, (height+1)/2
	size, uvSize := width*height, uvWidth*uvHeight
	data = make([]byte, 2*size+2*uvSize)
	planes = &Planes{
		Width: width, Height: height, YStride: width, UVStride: uvWidth, AStride: width,
		Y: data[:size], U: data[size:][:uvSize], V: data[size+uvSize:][:uvSize], A: data[size+2*uvSize:],
	}
	for i := range size {
		planes.Y[i], planes.A[i] = p.Pix[4*i+1], p.Pix[4*i+3]
	}
	for i := range uvSize {
		c := p.Pix[p.PixOffset(i%uvWidth*2, i/uvWidth*2):]
		planes.U[i], planes.V[i] = c[2], c[0]
	}
	return planes, data
}

// TestLossyAgainstC compares compressed files with the files of libwebp. All bytes must be equal.
func TestLossyAgainstC(t *testing.T) {
	for n, p := range syntheticImages() {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			width, height := p.Rect.Dx(), p.Rect.Dy()
			planes, data := randomPlanes(p.NRGBA)
			count := 20
			if width*height > 40000 {
				count = 6
			}
			options := lossyOptions(rand.New(rand.NewPCG(uint64(n), 3)), count)
			var requests [][]byte
			for _, o := range options {
				requests = append(requests, encodeRequest(width, height, false, p.Pix, o),
					encodeRequest(width, height, true, data, o))
			}
			for i, want := range oracletest.Run(t, "encode", requests) {
				o := options[i/2]
				var got []byte
				var err error
				if i%2 == 0 {
					got, err = EncodeRGBA(p.Pix, width, height, p.Stride, o)
				} else {
					got, err = EncodeYUV(planes, o)
				}
				check(t, err)
				if !bytes.Equal(got, want) {
					t.Errorf("%+v, planes %v: the file has %d bytes and is different from the file of libwebp with %d bytes",
						*o, i%2 == 1, len(got), len(want))
				}
			}
		})
	}
}

// TestLossyRoundTrip decodes compressed pictures and makes sure that they are similar to the source.
func TestLossyRoundTrip(t *testing.T) {
	images := syntheticImages()
	for _, name := range []string{"smooth wave 130x170", "transparent 170x120"} {
		i := slices.IndexFunc(images, func(p namedImage) bool { return p.name == name })
		planes, _ := randomPlanes(images[i].NRGBA)
		for method := range 7 {
			o := NewEncodeOptions()
			o.Method, o.Quality, o.Exact, o.Threads = method, 90, true, method%2 == 0
			file, err := EncodeYUV(planes, o)
			check(t, err)
			got, err := DecodeYUV(file, nil)
			check(t, err)
			if name == "transparent 170x120" && !bytes.Equal(got.A, planes.A) {
				t.Errorf("%s, method %d: the alpha values are not the same", name, method)
			}
			sum := 0
			for y := range planes.Height {
				for x := range planes.Width {
					d := int(planes.Y[y*planes.YStride+x]) - int(got.Y[y*got.YStride+x])
					sum += d * d
				}
			}
			if limit := 15 * len(planes.Y); sum > limit { // This is a signal-to-noise ratio of 36 dB.
				t.Errorf("%s, method %d: the sum of the errors is %d, and the limit is %d", name, method, sum, limit)
			}
		}
	}
}

// TestTargetSize makes sure that the encoder finds the quality for a size.
func TestTargetSize(t *testing.T) {
	images := syntheticImages()
	p := images[len(images)-1]
	for _, method := range []int{1, 4} {
		o := NewEncodeOptions()
		o.Method, o.Passes, o.TargetSize = method, 10, 12000
		file, err := EncodeRGBA(p.Pix, p.Rect.Dx(), p.Rect.Dy(), p.Stride, o)
		check(t, err)
		if len(file) < 11000 || len(file) > 13000 {
			t.Errorf("method %d: the file has %d bytes", method, len(file))
		}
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

// BenchmarkEncodeLossy measures the speed for all methods.
func BenchmarkEncodeLossy(b *testing.B) {
	images := syntheticImages()
	p := images[len(images)-1]
	for method := range 7 {
		b.Run(fmt.Sprintf("method %d", method), func(b *testing.B) {
			o := NewEncodeOptions()
			o.Method = method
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
