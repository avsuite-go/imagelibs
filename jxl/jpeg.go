package jxl

import (
	"errors"
	"fmt"
	"math"

	"github.com/avsuite-go/imagelibs/jxl/internal/brotli"
	"github.com/avsuite-go/imagelibs/jxl/internal/enc"
	"github.com/avsuite-go/imagelibs/jxl/internal/jpeg"
	"github.com/avsuite-go/imagelibs/jxl/internal/jxl"
)

// ErrNoJPEG tells that a JPEG XL file does not contain a JPEG file.
var ErrNoJPEG = errors.New("jxl: the file does not contain a JPEG file")

// EncodeJPEG compresses a JPEG file without loss. The result is usually 20 % smaller, and RestoreJPEG gives the same
// bytes back. Decoders can also show the result as a picture.
//
// Parameters:
//   - data: the JPEG file.
//   - effort: the effort as in EncodeOptions.
//
// It returns ErrUnsupported for the few JPEG files that JPEG XL cannot store without loss, such as those with four
// color channels, with arithmetic coding, or with a quantization table that no channel uses. Use Encode for these.
func EncodeJPEG(data []byte, effort int) (out []byte, err error) {
	if effort < 0 || effort > 10 {
		return nil, optionError("effort %d", effort)
	}
	if effort == 0 {
		effort = 7
	}
	defer recoverInvalid(&err)
	defer func() {
		switch {
		case errors.Is(err, jpeg.ErrUnsupported):
			err = fmt.Errorf("%w: %w", ErrUnsupported, err)
		case err != nil && !errors.Is(err, ErrInvalid):
			err = fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}()
	image, err := jpeg.Parse(data)
	if err != nil {
		return nil, err
	}
	codestream, err := enc.EncodeJPEGEffort(image, losslessEffort[effort])
	if err != nil {
		return nil, err
	}
	header, exif, xmp, err := enc.EncodeJBRD(image)
	if err != nil {
		return nil, err
	}
	return enc.WrapContainer(codestream, header, exif, xmp), nil
}

// RestoreJPEG returns the JPEG file that EncodeJPEG or libjxl compressed.
//
// Parameters:
//   - data: the JPEG XL file.
//
// It returns ErrNoJPEG if the file was not made from a JPEG file.
func RestoreJPEG(data []byte) (out []byte, err error) {
	defer recoverInvalid(&err)
	d, err := jxl.NewDecoder(data)
	if err != nil {
		return nil, err
	}
	meta, err := readMetadata(d.Container.Boxes)
	if err != nil {
		return nil, err
	}
	if meta.jpeg == nil {
		return nil, ErrNoJPEG
	}
	decompress := func(b []byte) ([]byte, error) { return brotli.Decode(b, maxJPEGHeader) }
	img, err := jpeg.ParseJBRD(meta.jpeg, decompress, d.ICC, meta.exif, meta.xmp)
	if err != nil {
		return nil, err
	}
	coefficients := jxl.JPEGCoeffs{CoeffsOnly: true}
	d.CaptureJPEG(&coefficients)
	if _, err := d.NextFrame(); err != nil && err != jxl.ErrCoeffsCaptured {
		return nil, err
	}
	if !coefficients.OK || coefficients.DC[0] == nil {
		return nil, fmt.Errorf("%w: the frame is not from a JPEG file", ErrInvalid)
	}
	img.W, img.H = int(d.Header.Size.Width), int(d.Header.Size.Height)
	if err := restoreCoefficients(img, &coefficients); err != nil {
		return nil, err
	}
	return img.Write()
}

// restoreCoefficients calculates the quantization tables and the coefficients of a JPEG file.
//
// Parameters:
//   - img: the image from the JPEG header data. The function sets its tables and coefficients.
//   - cp: the coefficients of the JPEG XL frame.
func restoreCoefficients(img *jpeg.Image, cp *jxl.JPEGCoeffs) error {
	if math.Abs(float64(cp.RawDen)-1.0/(8*255)) > 1e-8 {
		return fmt.Errorf("%w: quantisation table is not a JPEG table", ErrInvalid)
	}
	q := cp.RawQ
	for _, v := range q {
		if v <= 0 || v >= 65536 {
			return fmt.Errorf("%w: invalid JPEG quantisation table", ErrInvalid)
		}
	}
	gray := len(img.Comps) == 1
	jc := [3]int{1, 0, 2}
	switch {
	case gray:
		jc = [3]int{-1, 0, -1}
	case !cp.YCbCr:
		jc = [3]int{0, 1, 2}
	}
	is444 := cp.HS == [3]int{} && cp.VS == [3]int{}
	// fixed point ratio of luma to chroma quantisers, natural order
	var sq [3][64]int32
	for c := 0; c < 3; c++ {
		for n := 0; n < 64; n++ {
			i := (n%8)*8 + n/8
			sq[c][n] = (1 << 11) * q[64+i] / q[64*c+i]
		}
	}
	used := 0
	for c := 0; c < 3; c++ {
		if jc[c] < 0 {
			continue
		}
		comp := &img.Comps[jc[c]]
		rh, rv := 0, 0
		switch cp.UpCode[c] {
		case 1:
			rh, rv = 1, 1
		case 2:
			rh = 1
		case 3:
			rv = 1
		}
		comp.H, comp.V = 1<<rh, 1<<rv
		comp.BW, comp.BH = cp.BW>>cp.HS[c], cp.BH>>cp.VS[c]
		comp.Coef = make([]int16, comp.BW*comp.BH*64)
		var dcoff int32
		if !cp.YCbCr {
			dcoff = 1024 / q[64*c]
		}
		for by := 0; by < comp.BH; by++ {
			for bx := 0; bx < comp.BW; bx++ {
				b := by*comp.BW + bx
				ac := cp.AC[c][b*64 : b*64+64]
				dst := comp.Coef[b*64 : b*64+64]
				tile := (by/8)*cp.TW + bx/8
				cfl := is444 && !gray && c != 1 && (cp.YtoX[tile] != 0 || cp.YtoB[tile] != 0)
				var scale int32
				if c == 0 {
					scale = int32(cp.YtoX[tile]) * (1 << 11) / 84
				} else if c == 2 {
					scale = int32(cp.YtoB[tile]) * (1 << 11) / 84
				}
				ys := cp.AC[1][b*64 : b*64+64]
				for n := 0; n < 64; n++ {
					v := ac[n]
					if cfl {
						cs := (scale*sq[c][n] + 1<<10) >> 11
						v += (ys[n]*cs + 1<<10) >> 11
					}
					if n == 0 {
						v = min(max(cp.DC[c][b]-dcoff, -2047), 2047)
					}
					if v < -2048 || v > 2047 {
						return fmt.Errorf("%w: JPEG coefficient out of range", ErrInvalid)
					}
					dst[n] = int16(v)
				}
			}
		}
		qc := c
		if gray {
			qc = 1
		}
		if comp.QuantIdx >= len(img.Quants) {
			return fmt.Errorf("%w: bad quantisation table index", ErrInvalid)
		}
		qt := &img.Quants[comp.QuantIdx]
		used |= 1 << comp.QuantIdx
		for x := 0; x < 8; x++ {
			for y := 0; y < 8; y++ {
				qt.Values[x*8+y] = uint16(q[qc*64+y*8+x])
			}
		}
	}
	for i := range img.Quants {
		if used&(1<<i) != 0 {
			continue
		}
		if i == 0 {
			return fmt.Errorf("%w: first quantisation table unused", ErrInvalid)
		}
		img.Quants[i].Values = img.Quants[i-1].Values
	}
	return nil
}
