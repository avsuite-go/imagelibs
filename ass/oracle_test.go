package ass

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// request is a script with the times that a test compares.
type request struct {
	script    string
	overrides []string // They replace values in the script.
	chunks    []chunk  // The events, if they are not in the script.
	config    Config
	flags     int // 1 for pairs of brackets, 2 for the whole text, and 4 for the line breaks of Unicode.
	times     []int64
}

// chunk is an event in the format of a Matroska file.
type chunk struct {
	text            string
	start, duration int64
}

// render returns the images for all times. It also tells if the tests must ignore the
// request. The C library has no limit for the size of the bitmaps, and is different for
// a font with the size 0.
//
// Parameters:
//   - engine: finds the fonts.
func (r *request) render(engine Engine) (result [][]Image, ignore bool) {
	result = make([][]Image, len(r.times))
	var track *Track
	if len(r.chunks) > 0 {
		track = NewTrack([]byte(r.script), r.overrides)
	} else if track, _ = Parse([]byte(r.script), r.overrides); track == nil {
		return result, false
	}
	for _, c := range r.chunks {
		track.AddEvent(c.text, c.start, c.duration)
	}
	track.PairBrackets, track.WholeText, track.WrapUnicode = r.flags&1 != 0, r.flags&2 != 0, r.flags&4 != 0
	for i := range track.Styles {
		if track.Styles[i].FontSize == 0 {
			return result, true // The C library shows the letters with the wrong size.
		}
	}
	renderer := NewRenderer(track, engine, r.config)
	for i, now := range r.times {
		result[i] = renderer.Render(now)
		ignore = ignore || tooLarge(renderer)
	}
	return result, ignore
}

// send writes the request for the reference program.
func (r *request) send(out *bytes.Buffer) {
	c, simple, overrides := &r.config, 0, strings.Join(r.overrides, "\n")
	if c.Simple {
		simple = 1
	}
	fmt.Fprintln(out, len(r.script), len(overrides), len(r.chunks), c.Width, c.Height, c.StorageWidth, c.StorageHeight, c.PixelAspect,
		simple, r.flags, len(r.times))
	out.WriteString(r.script + overrides)
	for _, c := range r.chunks {
		fmt.Fprintln(out, len(c.text), c.start, c.duration)
		out.WriteString(c.text)
	}
	for _, now := range r.times {
		fmt.Fprintln(out, now)
	}
}

// tooLarge tells if a renderer has large bitmaps, or did not make a bitmap because it
// is too large.
func tooLarge(r *Renderer) bool {
	const limit = 1 << 24
	for key, e := range r.bitmaps.entries {
		if e.value != nil {
			continue
		}
		for _, o := range key.shape.outlines {
			if o, ok := o.Project(key.matrix()); ok && len(o.Points) > 0 {
				b := o.Bounds()
				if float64(b.MaxX-b.MinX)*float64(b.MaxY-b.MinY) > limit*64*64 {
					return true
				}
			}
		}
	}
	return r.bitmaps.size > limit || r.layers.size > limit
}

// encode writes images in the format of the reference program.
func encode(images []Image) []byte {
	var out []byte
	put := func(values ...int) {
		for _, v := range values {
			out = binary.LittleEndian.AppendUint32(out, uint32(v))
		}
	}
	put(len(images))
	for _, i := range images {
		put(i.X, i.Y, i.Width, i.Height, int(i.Color))
		for y := range i.Height {
			out = append(out, i.Pix[y*i.Stride:][:i.Width]...)
		}
	}
	return out
}

// reference returns the program that draws with the C library. The function skips the
// test if there is no such program.
func reference(t *testing.T) string {
	directory := os.Getenv("IMAGELIBS_REFERENCE")
	if directory == "" {
		t.Skip("IMAGELIBS_REFERENCE is empty")
	}
	return filepath.Join(directory, "ass", "bin", "oracle")
}

// compare renders requests with this package and with the C library.
func compare(t *testing.T, engine func() Engine, requests []request) {
	t.Helper()
	program := reference(t)
	var input bytes.Buffer
	results := make([][][]Image, 0, len(requests))
	requests = slices.DeleteFunc(requests, func(r request) bool {
		result, ignore := r.render(engine())
		if !ignore {
			results = append(results, result)
		}
		return ignore
	})
	for i := range requests {
		requests[i].send(&input)
	}
	command := exec.Command(program, "testdata")
	command.Stdin, command.Stderr = &input, os.Stderr
	pipe, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	out := bufio.NewReader(pipe)
	failures := 0
	for i := range requests {
		for j, images := range results[i] {
			got, want := encode(images), readImages(out)
			if want == nil {
				t.Fatalf("the reference program stopped (%v) at request %d, time %d: %s\nconfig %+v\n%s", command.Wait(), i,
					requests[i].times[j], describe(got), requests[i].config, requests[i].script)
			}
			if !bytes.Equal(got, want) {
				failures++
				if failures <= 3 {
					t.Errorf("request %d, time %d: %s\nwant %s\nconfig %+v flags %d\n%s", i, requests[i].times[j],
						describe(got), describe(want), requests[i].config, requests[i].flags, requests[i].script)
					for _, c := range requests[i].chunks {
						t.Logf("%q %d %d", c.text, c.start, c.duration)
					}
				}
				rest := requests[i].times[j+1:]
				for range rest {
					readImages(out)
				}
				break
			}
		}
	}
	if failures > 0 {
		t.Errorf("%d of %d requests are different", failures, len(requests))
	}
	_ = command.Wait()
}

// readImages reads the images for one time from the reference program. It returns nil
// if the program stopped.
func readImages(in io.Reader) []byte {
	read := func(size int) []byte {
		data := make([]byte, size)
		if _, err := io.ReadFull(in, data); err != nil {
			return nil
		}
		return data
	}
	result := read(4)
	if result == nil {
		return nil
	}
	for range binary.LittleEndian.Uint32(result) {
		header := read(20)
		result = append(result, header...)
		result = append(result, read(int(binary.LittleEndian.Uint32(header[8:])*binary.LittleEndian.Uint32(header[12:])))...)
	}
	return result
}

// describe returns the positions, the sizes and the colors of images.
func describe(data []byte) string {
	var b strings.Builder
	count := binary.LittleEndian.Uint32(data)
	fmt.Fprintf(&b, "%d images", count)
	data = data[4:]
	for range min(count, 12) {
		v := func(i int) int { return int(int32(binary.LittleEndian.Uint32(data[4*i:]))) }
		size, sum := v(2)*v(3), 0
		for _, p := range data[20:][:size] {
			sum += int(p)
		}
		fmt.Fprintf(&b, " [%d,%d %dx%d %08x sum %d]", v(0), v(1), v(2), v(3), uint32(v(4)), sum)
		data = data[20+size:]
	}
	return b.String()
}

// random makes scripts. Its texts contain only drawings if letters is empty.
type random struct {
	*rand.Rand
	letters []string
}

// pick returns one of the values.
func (r *random) pick(values ...string) string { return values[r.IntN(len(values))] }

// number returns a number with a few digits.
func (r *random) number(limit int) string {
	switch r.IntN(8) {
	case 0:
		return "0"
	case 1:
		return fmt.Sprint(-r.IntN(limit + 1))
	case 2, 3:
		return fmt.Sprintf("%.2f", r.Float64()*float64(limit))
	}
	return fmt.Sprint(r.IntN(limit + 1))
}

// drawing returns a drawing.
func (r *random) drawing() string {
	var b strings.Builder
	point := func() { fmt.Fprintf(&b, " %s %s", r.number(60), r.number(60)) }
	b.WriteString("m")
	point()
	for range 1 + r.IntN(6) {
		command := r.pick("l", "l", "b", "s", "p", "c", "m", "n")
		b.WriteString(" " + command)
		count := map[string]int{"b": 3, "s": 3 + r.IntN(3), "c": 0}[command]
		if command != "b" && command != "s" && command != "c" {
			count = 1 + r.IntN(3)
		}
		if r.IntN(20) == 0 {
			count++
		}
		for range count {
			point()
		}
	}
	return b.String()
}

// tag returns a tag that changes the style.
func (r *random) tag() string {
	switch r.IntN(34) {
	case 0:
		return `\bord` + r.number(8)
	case 1:
		return `\xbord` + r.number(8)
	case 2:
		return `\ybord` + r.number(8)
	case 3:
		return `\shad` + r.number(8)
	case 4:
		return `\xshad` + r.number(8)
	case 5:
		return `\yshad` + r.number(8)
	case 6:
		return `\blur` + r.number(6)
	case 7:
		return `\be` + r.number(9)
	case 8:
		return `\fscx` + r.number(300)
	case 9:
		return `\fscy` + r.number(300)
	case 10:
		return `\frx` + r.number(360)
	case 11:
		return `\fry` + r.number(360)
	case 12:
		return `\frz` + r.number(360)
	case 13:
		return `\fax` + r.number(2)
	case 14:
		return `\fay` + r.number(2)
	case 15:
		return fmt.Sprintf(`\%dc&H%06X&`, 1+r.IntN(4), r.IntN(1<<24))
	case 16:
		return fmt.Sprintf(`\%da&H%02X&`, 1+r.IntN(4), r.IntN(256))
	case 17:
		return fmt.Sprintf(`\alpha&H%02X&`, r.IntN(256))
	case 18:
		return fmt.Sprintf(`\an%d`, 1+r.IntN(9))
	case 19:
		return fmt.Sprintf(`\pos(%s,%s)`, r.number(384), r.number(288))
	case 20:
		return fmt.Sprintf(`\org(%s,%s)`, r.number(384), r.number(288))
	case 21:
		return fmt.Sprintf(`\move(%s,%s,%s,%s)`, r.number(384), r.number(288), r.number(384), r.number(288))
	case 22:
		return fmt.Sprintf(`\fad(%d,%d)`, r.IntN(2000), r.IntN(2000))
	case 23:
		return fmt.Sprintf(`\%s(%s,%s,%s,%s)`, r.pick("clip", "iclip"), r.number(384), r.number(288), r.number(384), r.number(288))
	case 24:
		return fmt.Sprintf(`\%s(%s)`, r.pick("clip", "iclip", "clip(2,", "iclip(3,"), r.drawing())
	case 25:
		return fmt.Sprintf(`\t(%s)`, r.tag())
	case 26:
		return fmt.Sprintf(`\t(%d,%d,%s%s)`, r.IntN(2000), r.IntN(4000), r.tag(), r.tag())
	case 27:
		return fmt.Sprintf(`\t(%d,%d,%s,%s)`, r.IntN(2000), r.IntN(4000), r.number(3), r.tag())
	case 28:
		return fmt.Sprintf(`\%s%d`, r.pick("k", "kf", "K", "ko", "kt"), r.IntN(200))
	case 29:
		return `\r` + r.pick("", "", "Second", "Missing")
	case 30:
		return `\pbo` + r.number(20)
	case 31:
		return `\q` + r.number(3)
	case 32:
		return fmt.Sprintf(`\fade(%d,%d,%d,%d,%d,%d,%d)`, r.IntN(256), r.IntN(256), r.IntN(256), r.IntN(1000),
			1000+r.IntN(500), 1500+r.IntN(500), 2000+r.IntN(2000))
	}
	return `\` + r.pick("bord", "shad", "blur", "be", "fscx", "fscy", "fsc", "frz", "1c", "3a", "alpha", "an5", "a6", "b1", "i1", "u1",
		"s1", "b0", "b900", "i0", "u0", "s0", "fsp"+r.number(9), "fs"+r.number(60), "fs+"+r.number(6), "fnOther", "fn", "fe1", "a11")
}

// text returns the text of an event.
func (r *random) text() string {
	var b strings.Builder
	for range 1 + r.IntN(4) {
		b.WriteString("{")
		for range r.IntN(5) {
			b.WriteString(r.tag())
		}
		if len(r.letters) == 0 || r.IntN(5) == 0 {
			fmt.Fprintf(&b, `\p%d}%s{\p0}`, 1+r.IntN(3), r.drawing())
			continue
		}
		b.WriteString("}")
		for range 1 + r.IntN(6) {
			b.WriteString(r.pick(r.letters...))
			b.WriteString(r.pick(" ", " ", " ", "", `\N`, `\n`, `\h`, "  "))
		}
	}
	return b.String()
}

// style returns a style.
func (r *random) style(name, family string) string {
	color := func() string { return fmt.Sprintf("&H%02X%06X", r.IntN(3)*0x40, r.IntN(1<<24)) }
	encoding := r.pick("0", "0", "1", "-1")
	return fmt.Sprintf("Style: %s,%s,%s,%s,%s,%s,%s,%d,%d,%d,%d,%s,%s,%s,%s,%s,%s,%s,%d,%d,%d,%d,%s\n", name, family,
		r.pick("20", "33.5", "48", "12"), color(), color(), color(), color(), r.IntN(2), r.IntN(2), r.IntN(4)/3, r.IntN(4)/3,
		r.pick("100", "100", "80", "150"), r.pick("100", "100", "80", "150"), r.pick("0", "0", "2.5"), r.pick("0", "0", "30"),
		r.pick("1", "1", "1", "3", "4"), r.number(4), r.number(4), 1+r.IntN(9), r.IntN(40), r.IntN(40), r.IntN(40), encoding)
}

// pick2 returns one of two numbers. The first one is more frequent.
func (r *random) pick2(usual, other int) int {
	if r.IntN(3) < 2 {
		return usual
	}
	return other
}

// event returns the fields of an event after its times, without the name of the speaker.
func (r *random) event() (style, margins, effect, text string) {
	if r.IntN(6) == 0 {
		effect = r.pick(fmt.Sprintf("Banner;%d;%d", r.IntN(30), r.IntN(2)),
			fmt.Sprintf("%s;%d;%d;%d", r.pick("Scroll up", "Scroll down"), r.IntN(200), r.IntN(280), r.IntN(30)))
	}
	return r.pick("Default", "Second"), fmt.Sprintf("%d,%d,%d", r.pick2(0, 50), r.pick2(0, 50), r.pick2(0, 50)), effect, r.text()
}

// config returns the size of a video.
func (r *random) config() Config {
	config := [...]Config{
		{Width: 384, Height: 288}, {Width: 640, Height: 360, StorageWidth: 640, StorageHeight: 360},
		{Width: 320, Height: 240, StorageWidth: 640, StorageHeight: 360}, {Width: 300, Height: 300, PixelAspect: 1.5},
		{Width: 500, Height: 200, PixelAspect: 0.7},
	}[r.IntN(5)]
	config.Simple = r.IntN(4) == 0
	return config
}

// request returns a script with some events.
//
// Parameters:
//   - families: the names of the fonts.
func (r *random) request(families ...string) request {
	result := request{config: r.config(), flags: r.IntN(8), times: []int64{0, 700, 1500, 1501, 2700, 4000}}
	var b strings.Builder
	b.WriteString("[Script Info]\nScriptType: v4.00+\n")
	if r.IntN(4) > 0 {
		b.WriteString("PlayResX: 384\nPlayResY: 288\n")
	}
	if r.IntN(5) == 0 {
		b.WriteString("LayoutResX: 640\nLayoutResY: 360\n")
	}
	fmt.Fprintf(&b, "WrapStyle: %d\nScaledBorderAndShadow: %s\nKerning: %s\n", r.IntN(4), r.pick("yes", "no"), r.pick("yes", "no"))
	b.WriteString("\n[V4+ Styles]\nFormat: " + styleFormat + "\n")
	b.WriteString(r.style("Default", r.pick(families...)))
	b.WriteString(r.style("Second", r.pick(families...)))
	b.WriteString("\n[Events]\nFormat: " + eventFormat + "\n")
	chunks := r.IntN(5) == 0
	for i := range 1 + r.IntN(4) {
		start, end := r.IntN(2), 2+r.IntN(3)
		style, margins, effect, text := r.event()
		if chunks {
			result.chunks = append(result.chunks, chunk{
				fmt.Sprintf("%d,%d,%s,,%s,%s,%s", r.IntN(4)*i, r.IntN(3), style, margins, effect, text), int64(start) * 1000, int64(end-start)*1000 + 500,
			})
			continue
		}
		fmt.Fprintf(&b, "Dialogue: %d,0:00:0%d.00,0:00:0%d.50,%s,,%s,%s,%s\n", r.IntN(3), start, end, style, margins, effect, text)
	}
	result.script = b.String()
	return result
}

// scriptOptions are lines of a script, and values that replace those of a script.
var scriptOptions = []string{
	"PlayResX: 640", "PlayResY: 300", "PlayResX: 1280", "PlayResY: 1024", "PlayResX: 0", "PlayResY: -5", "Language: sr", "Language:  ja-JP",
	"YCbCr Matrix: TV.709", "YCbCr Matrix: none", "Timer: 100", "Kerning: 1", "WrapStyle: 2", "ScaledBorderAndShadow: 1", "LayoutResX: 100",
	"LayoutResY: 100", "; Script generated by FFmpeg/Lavc", "!: comment", "", "ScriptType: v4.00", "ScriptType: v4.00+", "ScriptType: v4.00++",
	"[Events]", "[V4 Styles]", "[V4+ Styles]", "[Fonts]", "[Script Info]", "[Unknown]", "Format: " + styleFormat, "Format: " + styleFormat4,
	"Format: " + eventFormat, "Format: " + eventFormat4, "Format: Text", "Format: Start, End, Style, Text",
	"Style: Third,,30,&H00FFFFFF,1234567,65535,&HFF,-1,0,3,2,2,10,20,30,128,0",
	"Style: *Default,Arial,30,0,0,0,0,0,0,0,0,100,100,0,0,1,1,1,5,1,1,1,1", "Dialogue: Marked=0,0:00:00.00,0:00:05.00,*Default,,0,0,0,!Effect,a",
	"Dialogue: 0,0:00:00.00,0:00:05.00,Default,,0,0,0,,x", "Dialogue: 0,0:00:01,0:0:5,Third,,1,2,3,,{\\p1}m 0 0 l 9 0 9 9", "Comment: 0,0,0,x",
}

// overrides are values that replace those of a script.
var overrides = []string{
	"FontName=Other", "FontSize=50", "PrimaryColour=&H112233", "SecondaryColour=5", "OutlineColour=&HAABBCCDD", "BackColour=&H80000000",
	"Bold=1", "Italic=1", "Underline=1", "StrikeOut=1", "Spacing=3", "Angle=20", "BorderStyle=3", "BorderStyle=4", "Alignment=5", "MarginL=50",
	"MarginR=50", "MarginV=50", "Encoding=1", "ScaleX=2", "ScaleY=0.5", "Outline=4", "Shadow=4", "Blur=2", "Justify=2", "AlphaLevel=100",
	"Default.FontSize=20", "Second.Alignment=2", "Missing.Bold=1", "PlayResX=300", "PlayResY=200", "Kerning=yes", "WrapStyle=1", "Language=en",
	"ScaledBorderAndShadow=no", "Timer=1", "Layout=3", "YCbCr Matrix=PC.601", "ass.Default.FontSize=30", "Default.Name=New", "x", "=", ".=.",
}

// damage changes some parts of a script.
//
// Parameters:
//   - text: the script.
func (r *random) damage(text string) string {
	pieces := []string{
		"{", "}", "\\", "(", ")", ",", "&", "H", ";", ":", "-", "+", ".", "0", "1", "9", "e", "E5", "e-2", " ", "\t", "\r", "\n", "\x00", "\xFF", "é",
		"\\t(", "\\N", "\\n", "\\h", "\\p1", "\\clip(", "\\fn", "\\r", "1e30", "0x10", "99999999999", "*", "[", "]", "\\pos(", "m ", "\\{", "\\}",
	}
	for range 1 + r.IntN(6) {
		lines := strings.SplitAfter(text, "\n")
		line := r.IntN(len(lines))
		switch at := r.IntN(len(text) + 1); r.IntN(8) {
		case 0:
			lines[line] = ""
			text = strings.Join(lines, "")
		case 1:
			lines[line] += r.pick(scriptOptions...) + r.pick("\n", "\n", "\r\n", "\r")
			text = strings.Join(lines, "")
		case 2, 3:
			text = text[:at] + text[min(at+r.IntN(5), len(text)):]
		default:
			text = text[:at] + r.pick(pieces...) + text[at:]
		}
	}
	return text
}

// damaged returns a script with errors. It can also have values that replace those of
// the script.
//
// Parameters:
//   - families: the names of the fonts.
func (r *random) damaged(families ...string) request {
	q := r.request(families...)
	q.script = r.damage(q.script)
	for i := range q.chunks {
		q.chunks[i].text = r.damage(q.chunks[i].text)
	}
	for r.IntN(3) > 0 && len(q.overrides) < 9 {
		q.overrides = append(q.overrides, r.pick(overrides...))
	}
	return q
}

// letters are the texts for the font box.ttf. The simple test engine does not know
// other scripts or marks.
var letters = []string{"a", "Text", "some-words", "one. two!", "x\u3000y", "50%", "\\{b"}

// makeRequests returns requests that are always the same.
//
// Parameters:
//   - count: the number of requests.
//   - seed: selects the requests.
//   - letters: see [random].
//   - next: makes a request.
func makeRequests(count int, seed uint64, letters []string, next func(r *random) request) []request {
	r := &random{Rand: rand.New(rand.NewPCG(seed, 0)), letters: letters}
	requests := make([]request, count)
	for i := range requests {
		requests[i] = next(r)
	}
	return requests
}

// drawingRequests returns events that have only drawings.
func drawingRequests(count int) []request {
	return makeRequests(count, 1, nil, func(r *random) request { return r.request("Box") })
}

// textRequests returns events with text and with drawings.
func textRequests(count int) []request {
	return makeRequests(count, 2, letters, func(r *random) request { return r.request("Box", "@Box") })
}

// damagedRequests returns scripts with errors.
func damagedRequests(count int) []request {
	return makeRequests(count, 3, letters, func(r *random) request { return r.damaged("Box", "@box", "Box Regular", "") })
}

// TestDrawings compares drawings with the C library.
func TestDrawings(t *testing.T) { compare(t, newBoxes, drawingRequests(300)) }

// TestText compares text with the C library.
func TestText(t *testing.T) { compare(t, newBoxes, textRequests(300)) }

// TestDamagedScripts compares scripts with errors with the C library.
func TestDamagedScripts(t *testing.T) { compare(t, newBoxes, damagedRequests(300)) }
