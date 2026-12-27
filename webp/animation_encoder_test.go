package webp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/imagelibs/webp/internal/oracletest"
)

// timedImage is a picture of an animation.
type timedImage struct {
	*image.NRGBA
	timestamp int
}

// syntheticAnimation makes pictures with moving shapes on a background. Some pictures are equal or almost equal.
//
// Parameters:
//   - r: the source of the random numbers.
//   - width, height: the size.
//   - count: the number of pictures.
func syntheticAnimation(r *rand.Rand, width, height, count int) []timedImage {
	hasGaps, isComplex := r.IntN(2) == 0, r.IntN(2) == 0
	shapes := make([][6]int, 1+r.IntN(3)) // The position, the speed, the size and the color.
	for i := range shapes {
		shapes[i] = [6]int{r.IntN(width), r.IntN(height), r.IntN(7) - 3, r.IntN(7) - 3, 1 + r.IntN(width), r.IntN(1 << 24)}
	}
	all, timestamp := make([]timedImage, count), r.IntN(3)*50
	for n := range all {
		p := image.NewNRGBA(image.Rect(0, 0, width, height))
		noise := 1 + r.IntN(2)*r.IntN(4)
		for y := range height {
			for x := range width {
				color := uint32(0x204060ff)
				if isComplex {
					color = uint32(x*255/width)<<24 | uint32(y*255/height)<<16 | uint32((x+y)&0xff)<<8 | 0xff
				}
				if hasGaps && (x/9+y/7)%3 == 0 {
					color &= 0xffffff00
				}
				for _, s := range shapes {
					if dx, dy := x-s[0], y-s[1]; dx*dx+dy*dy < s[4]*s[4]/9 {
						color = uint32(s[5])<<8 | 0xff - uint32(s[5]&1)*0x50
					}
				}
				binary.BigEndian.PutUint32(p.Pix[p.PixOffset(x, y):], color+uint32(r.IntN(noise))<<8)
			}
		}
		all[n] = timedImage{p, timestamp}
		if r.IntN(4) > 0 {
			for i := range shapes {
				shapes[i][0] += shapes[i][2]
				shapes[i][1] += shapes[i][3]
			}
		}
		timestamp += r.IntN(200)
		if r.IntN(12) == 0 {
			timestamp += maxDuration - 200 // Two such durations need an additional frame.
		}
	}
	return all
}

// composeAnimation makes an animation.
//
// Parameters:
//   - images: the pictures.
//   - animation: the options of the animation.
//   - options: the options for each picture.
//   - end: the end of the last picture, or -1.
func composeAnimation(images []timedImage, animation *AnimationOptions, options []*EncodeOptions, end int) ([]byte, error) {
	size := images[0].Rect
	e, err := NewAnimationEncoder(size.Dx(), size.Dy(), animation)
	if err != nil {
		return nil, err
	}
	for i, p := range images {
		if err := e.Add(p.Pix, p.Stride, p.timestamp, options[i]); err != nil {
			return nil, err
		}
	}
	if end >= 0 {
		if err := e.SetEnd(end); err != nil {
			return nil, err
		}
	}
	return e.Assemble()
}

// TestComposeAgainstC compares animations with the files of libwebp. All bytes must be equal.
func TestComposeAgainstC(t *testing.T) {
	flag := map[bool]int{true: 1}
	for seed := range 24 {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(uint64(seed), 7))
			var requests [][]byte
			var files [][]byte
			for range 8 {
				images := syntheticAnimation(r, 1+r.IntN(70), 1+r.IntN(60), 1+r.IntN(14))
				a := &AnimationOptions{
					Animation:    Animation{Background: r.Uint32(), LoopCount: r.IntN(5)},
					MinimizeSize: r.IntN(4) == 0, AllowMixed: r.IntN(3) == 0,
				}
				if r.IntN(2) == 0 {
					a.MinKeyDistance, a.MaxKeyDistance = r.IntN(8), r.IntN(10)
				}
				end := -1
				if r.IntN(2) == 0 {
					end = images[len(images)-1].timestamp + r.IntN(100)
				}
				var request []byte
				for _, v := range []int{
					images[0].Rect.Dx(), images[0].Rect.Dy(), int(a.Background), a.LoopCount, flag[a.MinimizeSize],
					flag[a.AllowMixed], a.MinKeyDistance, a.MaxKeyDistance, flag[end >= 0], end,
				} {
					request = binary.NativeEndian.AppendUint32(request, uint32(v))
				}
				choices := lossyOptions(r, 4)
				options := make([]*EncodeOptions, len(images))
				isLossless := r.IntN(2) == 0
				for i, p := range images {
					o := *choices[r.IntN(len(choices))]
					o.Lossless = isLossless
					options[i] = &o
					request = binary.NativeEndian.AppendUint32(request, uint32(p.timestamp))
					request = append(request, encodeRequest(p.Rect.Dx(), p.Rect.Dy(), false, p.Pix, &o)...)
				}
				file, err := composeAnimation(images, a, options, end)
				if err != nil {
					t.Error(err)
				}
				files, requests = append(files, file), append(requests, request)
			}
			for i, want := range oracletest.Run(t, "compose", requests) {
				if !bytes.Equal(files[i], want) {
					t.Errorf("animation %d: the file has %d bytes and is different from the file of libwebp with %d bytes", i,
						len(files[i]), len(want))
				}
			}
		})
	}
}

// TestComposeRoundTrip makes sure that the decoder shows the pictures of a lossless animation at the correct time.
func TestComposeRoundTrip(t *testing.T) {
	for seed := range uint64(12) {
		r := rand.New(rand.NewPCG(seed, 9))
		images := syntheticAnimation(r, 61, 47, 9)
		o := NewEncodeOptions()
		o.Lossless, o.Exact, o.Quality, o.Method = true, true, 20, 1
		options := make([]*EncodeOptions, len(images))
		for i := range options {
			options[i] = o
		}
		a := &AnimationOptions{MinimizeSize: seed%3 == 0, MinKeyDistance: 2, MaxKeyDistance: int(seed % 5)}
		end := images[len(images)-1].timestamp + 40
		file, err := composeAnimation(images, a, options, end)
		check(t, err)
		d, err := NewAnimationDecoder(file, false)
		check(t, err)
		start := images[0].timestamp
		shown := 0 // The number of the first picture that the decoder did not show.
		for {
			canvas, timestamp, err := d.Next()
			if err == io.EOF {
				break
			}
			check(t, err)
			for ; shown < len(images) && images[shown].timestamp < start+timestamp; shown++ {
				if !samePixels(canvas, images[shown].Pix) {
					t.Errorf("animation %d: the picture %d is wrong", seed, shown)
				}
			}
		}
		if d.Demuxer().Frames[0].Duration > 0 && shown != len(images) {
			t.Errorf("animation %d: the decoder showed %d of %d pictures", seed, shown, len(images))
		}
	}
}

// TestComposePlanes makes an animation from planes. The result must be the same as from the converted pixels.
func TestComposePlanes(t *testing.T) {
	planes, _ := randomPlanes(syntheticAnimation(rand.New(rand.NewPCG(1, 2)), 21, 15, 1)[0].NRGBA)
	e, err := NewAnimationEncoder(21, 15, nil)
	check(t, err)
	o := NewEncodeOptions()
	o.Lossless, o.Exact = true, true
	check(t, e.AddYUV(planes, 0, o))
	animation, err := e.Assemble()
	check(t, err)
	picture, err := EncodeYUV(planes, o)
	check(t, err)
	want, got := make([]byte, 4*21*15), make([]byte, 4*21*15)
	check(t, DecodeRGBA(picture, want, 4*21, nil))
	check(t, DecodeRGBA(animation, got, 4*21, nil))
	if !samePixels(got, want) {
		t.Error("the pixels are different")
	}
}

// samePixels compares two pictures. The color of a transparent pixel is not important.
//
// Parameters:
//   - a, b: the pixels as RGBA.
func samePixels(a, b []byte) bool {
	for i := 0; i < len(a); i += 4 {
		if (a[i+3] != 0 || b[i+3] != 0) && !bytes.Equal(a[i:i+4], b[i:i+4]) {
			return false
		}
	}
	return true
}

// TestComposeErrors makes sure that the encoder refuses incorrect arguments.
func TestComposeErrors(t *testing.T) {
	expect := func(name string, err error) {
		if !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: the error is %v", name, err)
		}
	}
	_, err := NewAnimationEncoder(0, 5, nil)
	expect("size", err)
	_, err = NewAnimationEncoder(5, 5, &AnimationOptions{Animation: Animation{LoopCount: -1}})
	expect("loop count", err)
	e, err := NewAnimationEncoder(4, 4, nil)
	check(t, err)
	_, err = e.Assemble()
	expect("no pictures", err)
	pixels := make([]byte, 64)
	expect("few pixels", e.Add(pixels[:60], 16, 0, nil))
	expect("options", e.Add(pixels, 16, 0, &EncodeOptions{}))
	check(t, e.Add(pixels, 16, 100, nil))
	expect("early picture", e.Add(pixels, 16, 99, nil))
	expect("early end", e.SetEnd(99))
	expect("planes", e.AddYUV(&Planes{Width: 5, Height: 4}, 100, nil))
	_, err = e.Assemble()
	check(t, err)
}

// BenchmarkCompose measures the speed for an animation with a small change in each picture.
func BenchmarkCompose(b *testing.B) {
	images := syntheticAnimation(rand.New(rand.NewPCG(4, 4)), 320, 240, 10)
	for _, isLossless := range []bool{false, true} {
		b.Run(fmt.Sprintf("lossless %v", isLossless), func(b *testing.B) {
			o := NewEncodeOptions()
			o.Lossless = isLossless
			options := make([]*EncodeOptions, len(images))
			for i := range options {
				options[i] = o
			}
			b.SetBytes(int64(len(images) * len(images[0].Pix)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := composeAnimation(images, nil, options, -1); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
