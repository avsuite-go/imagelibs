package ass

import (
	"hash/crc32"
	"math/rand/v2"
	"testing"
	"testing/quick"
)

// TestGolden compares checksums of the pictures with recorded values. The tests with
// the C library compare the same scripts, thus this test does not need it.
func TestGolden(t *testing.T) {
	for _, test := range []struct {
		name     string
		requests []request
		want     uint32
	}{
		{"drawings", drawingRequests(60), 0x206DF389},
		{"text", textRequests(60), 0xA4850337},
		{"damaged", damagedRequests(60), 0xCFDC6CE9},
	} {
		t.Run(test.name, func(t *testing.T) {
			sum := crc32.NewIEEE()
			for i := range test.requests {
				if result, ignore := test.requests[i].render(newBoxes()); !ignore {
					for _, images := range result {
						sum.Write(encode(images))
					}
				}
			}
			if got := sum.Sum32(); got != test.want {
				t.Errorf("got %#x, want %#x", got, test.want)
			}
		})
	}
}

// TestTrack examines the fields that have no effect on the pictures.
func TestTrack(t *testing.T) {
	script := "[Script Info]\nYCbCr Matrix: tv.709\n[V4+ Styles]\nStyle: Main,Box\n" +
		"[Fonts]\nfontname: a.ttf\n+1ES\n+1E\n[Events]\nDialogue: 1,0:00:01.50,0:01:00.00,Main,Speaker,1,2,3,,a, b\n"
	track, err := Parse([]byte("\uFEFF"+script), []string{"Main.FontSize=9"})
	if err != nil {
		t.Fatal(err)
	}
	if track.Matrix != MatrixBT709TV {
		t.Errorf("matrix %d", track.Matrix)
	}
	if s := &track.Styles[1]; s.Name != "Main" || s.FontName != "Box" || s.FontSize != 9 {
		t.Errorf("style %+v", s)
	}
	if f := track.Fonts; len(f) != 1 || f[0].Name != "a.ttf" || len(f[0].Data) != 5 {
		t.Errorf("fonts %+v", f)
	}
	want := Event{Start: 1500, Duration: 58500, Layer: 1, Style: 1, Name: "Speaker", MarginL: 1, MarginR: 2, MarginV: 3, Text: "a, b"}
	if len(track.Events) != 1 || track.Events[0] != want {
		t.Errorf("events %+v", track.Events)
	}
	if _, err := Parse([]byte("a text"), nil); err != ErrFormat {
		t.Errorf("error %v, want %v", err, ErrFormat)
	}
}

// TestLegacyArabic examines some characters.
func TestLegacyArabic(t *testing.T) {
	for _, test := range []struct {
		char    rune
		charset uint8
		want    rune
		ok      bool
	}{
		{'a', 178, 'a', true}, {' ', 178, 0xF120, true}, {0x621, 178, 0xF1AD, true}, {0x621, 179, 0xF2D5, true}, {0x621, 0, 0x621, false},
	} {
		if got, ok := LegacyArabic(test.char, test.charset); got != test.want || ok != test.ok {
			t.Errorf("%#x, %d: %#x %t, want %#x %t", test.char, test.charset, got, ok, test.want, test.ok)
		}
	}
}

// TestSplit makes sure that the parts of a rectangle and the hole do not overlap, and
// that they cover the rectangle.
func TestSplit(t *testing.T) {
	size := func(a area) int {
		if a.isEmpty() {
			return 0
		}
		return (a.right - a.left) * (a.bottom - a.top)
	}
	check := func(x0, y0, w0, h0, x1, y1, w1, h1 uint8) bool {
		a := area{int(x0), int(y0), int(x0) + int(w0), int(y0) + int(h0)}
		hole := area{int(x1), int(y1), int(x1) + int(w1), int(y1) + int(h1)}
		total := size(a.intersect(hole))
		for _, part := range a.split(hole) {
			if part.isEmpty() {
				continue
			}
			if part.overlaps(hole) || part.intersect(a) != part {
				return false
			}
			total += size(part)
		}
		return size(a) == 0 || total == size(a)
	}
	if err := quick.Check(check, nil); err != nil {
		t.Error(err)
	}
}

// FuzzRender draws damaged scripts. The program must not stop.
func FuzzRender(f *testing.F) {
	r := &random{Rand: rand.New(rand.NewPCG(9, 9)), letters: letters}
	for range 20 {
		q := r.request("Box", "@Box")
		f.Add(q.script, int64(1000))
	}
	f.Fuzz(func(_ *testing.T, script string, now int64) {
		track, err := Parse([]byte(script), nil)
		if err != nil || len(track.Events) > 20 {
			return
		}
		NewRenderer(track, newBoxes(), Config{Width: 160, Height: 120}).Render(now)
	})
}

// BenchmarkRender measures the time for one frame with a size of 1920x1080.
func BenchmarkRender(b *testing.B) {
	const start = "[Script Info]\nScriptType: v4.00+\nPlayResX: 1920\nPlayResY: 1080\n[V4+ Styles]\n" +
		"Style: Default,Box,60,&H00FFFFFF,&H000000FF,&H00000000,&H80000000,0,0,0,0,100,100,0,0,1,3,2,2,20,20,30,1\n" +
		"[Events]\nDialogue: 0,0:00:00.00,1:00:00.00,Default,,0,0,0,,"
	for _, test := range []struct{ name, text string }{
		{"static", `This is a usual line of text.\NIt has two lines.`},
		{"moving", `{\move(0,100.3,1800,900.7,0,3600000)}This is a line of text that moves.`},
		{"blur", `{\blur4\t(0,3600000,\frz360\fscx300)}This is a line of text that turns.`},
		{"drawing", `{\p1\bord4\t(0,3600000,\frz360)}m 0 0 b 100 0 200 100 200 200 b 200 300 100 400 0 400 l -200 200`},
	} {
		b.Run(test.name, func(b *testing.B) {
			track, err := Parse([]byte(start+test.text+"\n"), nil)
			if err != nil {
				b.Fatal(err)
			}
			renderer := NewRenderer(track, newBoxes(), Config{Width: 1920, Height: 1080})
			now := int64(0)
			b.ReportAllocs()
			for b.Loop() {
				renderer.Render(now)
				now = (now + 40) % 3600000
			}
		})
	}
}
