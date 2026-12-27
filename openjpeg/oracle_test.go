// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// oracle is a process of the program reference/oracle.c, which uses the C library.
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
	cmd := exec.Command(filepath.Join(dir, "openjpeg", "bin", "oracle"))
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
//   - command: encode or decode.
//   - settings: refer to oracle.c.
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

// encode compresses a picture with the C library.
//
// Parameters:
//   - img: the picture.
//   - settings: more settings.
func (o *oracle) encode(img *Image, settings string) ([]byte, bool) {
	o.t.Helper()
	b := img.Bounds
	s := fmt.Sprintf("x0=%d y0=%d x1=%d y1=%d color=%d comps=", b.Min.X, b.Min.Y, b.Max.X, b.Max.Y, img.ColorSpace)
	var data []byte
	for _, c := range img.Components {
		signed := 0
		if c.Signed {
			signed = 1
		}
		s += fmt.Sprintf("%d:%d:%d:%d:%d,", c.DX, c.DY, c.Precision, signed, c.Kind)
		for y := range c.Height {
			for _, v := range c.Row(y) {
				data = binary.LittleEndian.AppendUint32(data, uint32(v))
			}
		}
	}
	if n := len(img.ICCProfile); n > 0 {
		data = append(data, img.ICCProfile...)
		s += fmt.Sprintf(" icc=%d", n)
	}
	return o.request("encode", s+" "+settings, data)
}

// decode decompresses a picture with the C library.
//
// Parameters:
//   - data: the file.
//   - settings: refer to oracle.c.
func (o *oracle) decode(data []byte, settings string) (*Image, bool) {
	o.t.Helper()
	result, ok := o.request("decode", settings, data)
	if !ok {
		return nil, false
	}
	next := func() int {
		v := int32(binary.LittleEndian.Uint32(result))
		result = result[4:]
		return int(v)
	}
	img := &Image{Bounds: image.Rect(next(), next(), next(), next()), ColorSpace: ColorSpace(next())}
	profile := next()
	img.Components = make([]Component, next())
	for i := range img.Components {
		img.Components[i] = Component{Width: next(), Height: next(), DX: next(), DY: next(),
			Precision: next(), Signed: next() != 0, Kind: ChannelKind(next())}
	}
	if profile > 0 {
		img.ICCProfile, result = result[:profile], result[profile:]
	}
	for i := range img.Components {
		c := &img.Components[i]
		c.allocate()
		for j := range c.Samples {
			c.Samples[j] = int32(next())
		}
	}
	return img, true
}

// compareImages reports the differences between two pictures.
//
// Parameters:
//   - t: the test.
//   - got, want: the pictures.
func compareImages(t testing.TB, got, want *Image) {
	t.Helper()
	if got.Bounds != want.Bounds || len(got.Components) != len(want.Components) {
		t.Fatalf("got %v with %d components, want %v with %d", got.Bounds, len(got.Components),
			want.Bounds, len(want.Components))
	}
	if !slices.Equal(got.ICCProfile, want.ICCProfile) {
		t.Errorf("the ICC profile is different")
	}
	for i := range got.Components {
		g, w := got.Components[i], want.Components[i]
		a, b := g, w
		a.Samples, b.Samples, a.Stride, b.Stride = nil, nil, 0, 0
		if fmt.Sprint(a) != fmt.Sprint(b) {
			t.Fatalf("component %d: got %+v, want %+v", i, a, b)
		}
		count, largest, where := 0, 0, image.Point{}
		for y := range g.Height {
			for x, v := range g.Row(y) {
				if d := max(v, w.Row(y)[x]) - min(v, w.Row(y)[x]); d != 0 {
					if count == 0 {
						where = image.Pt(x, y)
					}
					count++
					largest = max(largest, int(d))
				}
			}
		}
		if count > 0 {
			t.Fatalf("component %d: %d of %d samples are different, the largest difference is %d, the first position is %v",
				i, count, len(g.Samples), largest, where)
		}
	}
}

// newPicture makes a picture with smooth areas, edges and noise.
//
// Parameters:
//   - r: the random numbers.
//   - bounds: the size.
//   - comps: the components. The function sets the sizes and the samples.
func newPicture(r *rand.Rand, bounds image.Rectangle, comps ...Component) *Image {
	img := &Image{Bounds: bounds, ColorSpace: ColorSRGB}
	noise := r.Float64() * r.Float64() * r.Float64()
	fx, fy, edge := r.Float64()/8, r.Float64()/8, 8+r.IntN(60)
	for i, c := range comps {
		c.DX, c.DY = max(c.DX, 1), max(c.DY, 1)
		area := componentRect(rect{bounds.Min.X, bounds.Min.Y, bounds.Max.X, bounds.Max.Y}, c.DX, c.DY, 0)
		c.Width, c.Height = area.width(), area.height()
		c.allocate()
		info := componentInfo{precision: c.Precision, signed: c.Signed}
		lo, hi := info.sampleRange()
		for y := range c.Height {
			for x := range c.Row(y) {
				v := .5 + .3*math.Sin(float64(x*c.DX)*fx+float64(i))*math.Cos(float64(y*c.DY)*fy)
				if (x*c.DX/edge+y*c.DY/edge)%3 == 0 {
					v = 1 - v
				}
				v += noise * (r.Float64() - .5)
				c.Row(y)[x] = int32(clampFloat(float64(lo)+v*(float64(hi)-float64(lo)), float64(lo), float64(hi)))
			}
		}
		img.Components = append(img.Components, c)
	}
	return img
}
