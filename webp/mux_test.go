package webp

import (
	"bytes"
	"errors"
	"testing"
)

// TestMuxEdit changes the frames and the metadata of a file, and reads the result.
func TestMuxEdit(t *testing.T) {
	m := &Mux{}
	check(t, m.SetAnimation(Animation{Background: 0x11223344, LoopCount: 3}))
	for i := range 3 {
		check(t, m.AddFrame(Frame{X: 2*i + 1, Duration: 10 * (i + 1), Data: encodeTestImage(t, true, 8, 8, true, uint64(i))}))
	}
	check(t, m.SetChunk("EXIF", []byte("a")))
	check(t, m.SetChunk("EXIF", []byte("abc")))
	check(t, m.SetChunk("XMP ", []byte("x")))
	check(t, m.DeleteChunk("XMP "))
	check(t, m.DeleteFrame(1))
	file, err := m.Assemble()
	check(t, err)

	m, err = ReadMux(file)
	check(t, err)
	if a, err := m.Animation(); err != nil || a != (Animation{0x11223344, 3}) {
		t.Errorf("the animation is %v, %v", a, err)
	}
	if data, err := m.Chunk("EXIF"); err != nil || string(data) != "abc" {
		t.Errorf("the chunk EXIF is %q, %v", data, err)
	}
	if _, err := m.Chunk("XMP "); !errors.Is(err, ErrNotFound) {
		t.Errorf("the deleted chunk gives the error %v", err)
	}
	if width, height, err := m.CanvasSize(); err != nil || width != 12 || height != 8 {
		t.Errorf("the canvas is %dx%d, %v", width, height, err)
	}
	if m.NumFrames() != 2 {
		t.Fatalf("the file has %d frames", m.NumFrames())
	}
	f, err := m.Frame(1)
	check(t, err)
	if f.X != 4 || f.Duration != 30 || !bytes.Equal(f.Data, encodeTestImage(t, true, 8, 8, true, 2)) {
		t.Errorf("the second frame is wrong: %+v", f)
	}
}

// TestMuxErrors makes sure that wrong arguments give an error.
func TestMuxErrors(t *testing.T) {
	image := encodeTestImage(t, false, 8, 8, false, 1)
	frame := func(f Frame) func(*Mux) error {
		return func(m *Mux) error { return m.AddFrame(f) }
	}
	tests := map[string]func(*Mux) error{
		"image chunk":       func(m *Mux) error { return m.SetChunk("VP8 ", nil) },
		"short name":        func(m *Mux) error { return m.SetChunk("XMP", nil) },
		"missing chunk":     func(m *Mux) error { return m.DeleteChunk("EXIF") },
		"missing frame":     func(m *Mux) error { return m.DeleteFrame(0) },
		"loop count":        func(m *Mux) error { return m.SetAnimation(Animation{LoopCount: maxLoopCount}) },
		"canvas":            func(m *Mux) error { return m.SetCanvasSize(0, 5) },
		"damaged image":     func(m *Mux) error { return m.SetImage([]byte("not an image")) },
		"position":          frame(Frame{X: -2, Data: image}),
		"duration":          frame(Frame{Duration: maxDuration, Data: image}),
		"no image":          func(m *Mux) error { _, err := m.Assemble(); return err },
		"frame after image": func(m *Mux) error { check(t, m.SetImage(image)); return m.AddFrame(Frame{Data: image}) },
		"image out of range": func(m *Mux) error {
			check(t, m.SetImage(image))
			check(t, m.SetCanvasSize(4, 4))
			_, err := m.Assemble()
			return err
		},
	}
	for name, run := range tests {
		if err := run(&Mux{}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
