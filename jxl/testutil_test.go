package jxl

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"math/rand/v2"
	"testing"
)

// picture is an image or animation in the form that the tests use: floating point samples with all channels of a pixel
// together.
type picture struct {
	width, height int
	format        PixelFormat
	bits          int
	animation     *Animation
	icc           []byte
	durations     []uint32
	frames        [][]float32
}

// pixels returns one frame as the bytes of the format of the picture.
func (p *picture) pixels(frame int) []byte {
	size, samples := p.format.Type.Size(), p.frames[frame]
	out := make([]byte, size*len(samples))
	limit := float32(int64(1)<<min(p.bits, 16) - 1)
	for i, v := range samples {
		switch p.format.Type {
		case Uint8:
			out[i] = uint8(quantize(v, limit))
		case Uint16:
			binary.LittleEndian.PutUint16(out[2*i:], uint16(quantize(v, limit)))
		default:
			sampleWriters[p.format.Type](out[i*size:], size, []float32{v})
		}
	}
	return out
}

// synthetic makes a picture with smooth areas, noise, sharp edges and small shapes that occur many times.
//
// Parameters:
//   - width, height: the dimensions.
//   - format: the format of the pixels.
//   - bits: the number of bits per sample. The samples are exact multiples of 1 / (2^bits - 1) for integer formats.
//   - frames: the number of frames. A square moves from one frame to the next.
func synthetic(width, height int, format PixelFormat, bits, frames int) *picture {
	p := &picture{width: width, height: height, format: format, bits: bits}
	if frames > 1 {
		p.animation = &Animation{1000, 1, 3}
	}
	random := rand.New(rand.NewPCG(1, 2))
	noise := make([]float32, width*height)
	for i := range noise {
		noise[i] = random.Float32() - 0.5
	}
	for f := range frames {
		samples := make([]float32, 0, width*height*format.Channels)
		for y := range height {
			for x := range width {
				u, v := float64(x)/float64(width), float64(y)/float64(height)
				color := [4]float32{
					float32(0.5 + 0.4*math.Sin(5*u+3*v)), float32(0.2 + 0.6*u*v), float32(0.5 + 0.3*math.Cos(7*v-u)),
					float32(math.Min(1, 1.5*u)),
				}
				n := float32(0)
				if v > 0.5 {
					n = 0.15 * noise[y*width+x]
				}
				glyph := u < 0.4 && v < 0.4 && (x%9 < 2 || y%11 < 2 && x%9 < 7)
				inSquare := x >= 10+7*f && x < 40+7*f && y >= height/2 && y < height/2+20
				for c := range 3 {
					color[c] = min(max(color[c]+n, 0), 1)
					if glyph {
						color[c] = 0.05
					}
					if inSquare {
						color[c] = float32(c) / 2
					}
				}
				if format.gray() {
					color[1] = color[3]
				}
				samples = append(samples, color[:format.Channels]...)
			}
		}
		if format.Type <= Uint16 {
			limit := float32(int(1)<<bits - 1)
			for i, s := range samples {
				samples[i] = float32(quantize(s, limit)) * float32(1/float64(limit))
			}
		}
		p.frames = append(p.frames, samples)
		p.durations = append(p.durations, uint32(40+10*f))
	}
	return p
}

// options returns the encoder options for the picture.
func (p *picture) options(distance float32, effort int) EncodeOptions {
	return EncodeOptions{Width: p.width, Height: p.height, Format: p.format, BitsPerSample: p.bits, Distance: distance,
		Effort: effort, Animation: p.animation, Color: ColorSpace{ICC: p.icc}}
}

// encode compresses the picture with this package.
func (p *picture) encode(t testing.TB, options EncodeOptions) []byte {
	t.Helper()
	var out bytes.Buffer
	encoder, err := NewEncoder(&out, options)
	if err != nil {
		t.Fatal(err)
	}
	for f := range p.frames {
		img := Image{Pixels: p.pixels(f), Stride: p.width * p.format.PixelSize()}
		if p.animation != nil {
			img.Duration = p.durations[f]
		}
		if err := encoder.WriteFrame(img); err != nil {
			t.Fatal(err)
		}
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// decodePicture decodes all frames of a file with this package.
func decodePicture(data []byte, options DecodeOptions) (*picture, error) {
	decoder, err := NewDecoder(data, options)
	if err != nil {
		return nil, err
	}
	info := decoder.Info()
	format := PixelFormat{Channels: 3, Type: Float32}
	if info.Gray {
		format.Channels = 1
	}
	if info.Alpha {
		format.Channels++
	}
	p := &picture{width: info.Width, height: info.Height, format: format, bits: info.BitsPerSample,
		animation: info.Animation, icc: info.Color.ICC}
	for {
		frame, err := decoder.Next()
		if err == io.EOF {
			return p, nil
		}
		if err != nil {
			return nil, err
		}
		stride := info.Width * format.PixelSize()
		pixels := make([]byte, stride*info.Height)
		if err := frame.Read(pixels, stride, format); err != nil {
			return nil, err
		}
		samples := make([]float32, len(pixels)/4)
		for i := range samples {
			samples[i] = math.Float32frombits(binary.LittleEndian.Uint32(pixels[4*i:]))
		}
		p.frames = append(p.frames, samples)
		p.durations = append(p.durations, frame.Duration)
	}
}

// difference returns the largest and the root mean square difference of two pictures. It stops the test if their
// dimensions, channels, or durations are different.
func difference(t testing.TB, a, b *picture) (largest, rms float64) {
	t.Helper()
	if a.width != b.width || a.height != b.height || a.format.Channels != b.format.Channels || len(a.frames) != len(b.frames) {
		t.Fatalf("%dx%d with %d channels and %d frames, but expected %dx%d with %d channels and %d frames",
			a.width, a.height, a.format.Channels, len(a.frames), b.width, b.height, b.format.Channels, len(b.frames))
	}
	count := 0
	for f := range a.frames {
		if a.animation != nil && a.durations[f] != b.durations[f] {
			t.Fatalf("frame %d: duration %d, expected %d", f, a.durations[f], b.durations[f])
		}
		for i, v := range a.frames[f] {
			if w := b.frames[f][i]; v != w && !(v != v && w != w) {
				d := math.Abs(float64(v) - float64(w))
				if math.IsNaN(d) {
					d = math.Inf(1)
				}
				largest = max(largest, d)
				rms += d * d
			}
		}
		count += len(a.frames[f])
	}
	return largest, math.Sqrt(rms / float64(count))
}
