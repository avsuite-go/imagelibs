// SPDX-License-Identifier: BSD-3-Clause
// Copyright (c) DreamWorks Animation LLC and Contributors of the OpenEXR Project.
//
// Ported from OpenEXR 3.5.5: src/lib/OpenEXRCore/internal_dwa.c, src/lib/OpenEXRCore/internal_dwa_compressor.h, src/lib/OpenEXRCore/internal_dwa_classifier.h, src/lib/OpenEXRCore/internal_dwa_channeldata.h

package openexr

import (
	"encoding/binary"
	"strings"
)

// defaultDWALevel is the quality of the methods [DWAA] and [DWAB] in the C library.
const defaultDWALevel = 45

// dwaScheme is the method for one channel.
type dwaScheme uint8

const (
	dwaOther   dwaScheme = iota // Deflate, without loss.
	dwaLossy                    // Cosine transform.
	dwaRuns                     // Runs of equal bytes, then Deflate.
	dwaSchemes                  // The number of methods.
)

// The positions of the numbers at the start of a chunk. Each number has 64 bits.
const (
	dwaVersion = iota
	dwaOtherSize
	dwaOtherPacked
	dwaACPacked
	dwaDCPacked
	dwaRunsPacked
	dwaRunsSize // The size of the runs before Deflate.
	dwaRunsRaw  // The size of the samples of the runs.
	dwaACCount
	dwaDCCount
	dwaACMethod
	dwaNumbers
)

// The methods for the coefficients.
const (
	dwaHuffman = iota
	dwaDeflate
)

// dwaRule selects the method for the channels with a specified end of the name.
type dwaRule struct {
	suffix    string
	scheme    dwaScheme
	kind      PixelType
	color     int  // The position of the channel in a group of red, green and blue, or -1.
	anyLetter bool // Capital letters and small letters are equal.
}

// matches tells if the rule is for a channel.
//
// Parameters:
//   - suffix: the part of the name after the last point.
//   - kind: the type of the samples.
func (r *dwaRule) matches(suffix string, kind PixelType) bool {
	return r.kind == kind && (r.suffix == suffix || r.anyLetter && strings.EqualFold(r.suffix, suffix))
}

// newDWARules makes a rule for each name and each type.
//
// Parameters:
//   - anyLetter: capital letters and small letters are equal.
//   - colors: the names of red, green and blue.
func newDWARules(anyLetter bool, colors [3][]string) []dwaRule {
	var rules []dwaRule
	add := func(suffix string, scheme dwaScheme, color int, kinds ...PixelType) {
		for _, kind := range kinds {
			rules = append(rules, dwaRule{suffix, scheme, kind, color, anyLetter})
		}
	}
	for i, names := range colors {
		for _, name := range names {
			add(name, dwaLossy, i, HalfT, Float)
		}
	}
	for _, name := range []string{"Y", "BY", "RY"} {
		add(name, dwaLossy, -1, HalfT, Float)
	}
	add("A", dwaRuns, -1, Uint, HalfT, Float)
	return rules
}

var (
	dwaRules = newDWARules(false, [3][]string{{"R"}, {"G"}, {"B"}})
	// dwaLegacyRules is for old files, which do not have the rules.
	dwaLegacyRules = newDWARules(true, [3][]string{{"r", "red"}, {"g", "grn", "green"}, {"b", "blu", "blue"}})
)

// channelSuffix returns the start and the end of a name. The end is the part after the last point.
func channelSuffix(name string) (prefix, suffix string) {
	i := strings.LastIndexByte(name, '.') + 1
	return name[:i], name[i:]
}

// dwaChannel is the state of one channel.
type dwaChannel struct {
	*channelLayout
	scheme dwaScheme
	rows   []int // The position of each row in the interleaved samples.
	done   bool
}

// size returns the number of bytes of the samples.
func (c *dwaChannel) size() int { return c.stride * c.height }

// dwaCodec is the methods [DWAA] and [DWAB]. It has loss. The coefficients of the cosine transform have two parts: the average of
// each block, called DC, and the other coefficients, called AC.
type dwaCodec struct {
	deflater
	level    float32
	channels []dwaChannel
	groups   [][3]int // The channels that are red, green and blue of the same picture.

	ac, dc       []uint16
	scratch, raw []byte
	planes       [dwaSchemes][]byte
	result       []byte
	encoder      *huffmanEncoder
	decoder      *huffmanDecoder
}

// classify selects the method of each channel and finds the groups of colors.
func (c *dwaCodec) classify(l *layout, rules []dwaRule) {
	c.channels = c.channels[:0]
	c.groups = c.groups[:0]
	var prefixes []string
	colors := map[string]*[3]int{}
	for i := range l.channels {
		ch := dwaChannel{channelLayout: &l.channels[i]}
		prefix, suffix := channelSuffix(ch.Name)
		group := colors[prefix]
		if group == nil {
			group = &[3]int{-1, -1, -1}
			colors[prefix] = group
			prefixes = append(prefixes, prefix)
		}
		for j := range rules {
			if r := &rules[j]; r.matches(suffix, ch.Type) {
				ch.scheme = r.scheme
				if r.color >= 0 {
					group[r.color] = i
				}
			}
		}
		c.channels = append(c.channels, ch)
	}
	for _, prefix := range prefixes {
		g := *colors[prefix]
		if g[0] < 0 || g[1] < 0 || g[2] < 0 {
			continue
		}
		r, g1, b := &l.channels[g[0]], &l.channels[g[1]], &l.channels[g[2]]
		if r.XSampling == g1.XSampling && r.XSampling == b.XSampling && r.YSampling == g1.YSampling && r.YSampling == b.YSampling {
			c.groups = append(c.groups, g)
		}
	}
	for ch, r := range l.rows() {
		state := &c.channels[ch.index]
		state.rows = append(state.rows, r.start)
	}
}

// lossy calls a function for each group of colors and for each other channel with a cosine transform.
//
// Parameters:
//   - f: the function. It gets the channels and the table that changes the samples, or nil.
//   - table: the table for channels that are not linear.
func (c *dwaCodec) lossy(table *[1 << 16]Half, f func(channels []*dwaChannel, table *[1 << 16]Half) error) error {
	for _, g := range c.groups {
		channels := []*dwaChannel{&c.channels[g[0]], &c.channels[g[1]], &c.channels[g[2]]}
		for _, ch := range channels {
			if ch.scheme != dwaLossy || ch.done {
				return ErrCorrupt
			}
			ch.done = true
		}
		if err := f(channels, table); err != nil {
			return err
		}
	}
	for i := range c.channels {
		ch := &c.channels[i]
		if ch.scheme != dwaLossy || ch.done || ch.size() == 0 {
			continue
		}
		t := table
		if ch.Linear {
			t = nil
		}
		if err := f([]*dwaChannel{ch}, t); err != nil {
			return err
		}
	}
	return nil
}

// compress makes the parts of the chunk and joins them.
func (c *dwaCodec) compress(l *layout, src []byte) []byte {
	c.classify(l, dwaRules)
	c.ac, c.dc = c.ac[:0], c.dc[:0]
	e := newDWAEncoder(c, src)
	// The function returns an error only for the rules of a damaged file.
	c.lossy(&dwaTables().toGamma, e.encode)
	for i := range c.planes {
		c.planes[i] = c.planes[i][:0]
	}
	for i := range c.channels {
		ch := &c.channels[i]
		plane := &c.planes[ch.scheme]
		switch ch.scheme {
		case dwaOther:
			for _, start := range ch.rows {
				*plane = append(*plane, src[start:start+ch.stride]...)
			}
		case dwaRuns:
			// The first bytes of all samples come first, then the second bytes, and so on.
			n := ch.Type.Size()
			for b := range n {
				for _, start := range ch.rows {
					for x := range ch.width {
						*plane = append(*plane, src[start+x*n+b])
					}
				}
			}
		}
	}

	var numbers [dwaNumbers]uint64
	numbers[dwaVersion], numbers[dwaACMethod] = 2, dwaHuffman
	numbers[dwaOtherSize], numbers[dwaRunsRaw] = uint64(len(c.planes[dwaOther])), uint64(len(c.planes[dwaRuns]))
	numbers[dwaACCount], numbers[dwaDCCount] = uint64(len(c.ac)), uint64(len(c.dc))

	c.out.Reset()
	c.out.Write(make([]byte, 8*dwaNumbers))
	c.writeRules()
	// part tells the size of the bytes that the function adds.
	part := func(number int, write func()) {
		start := c.out.Len()
		write()
		numbers[number] = uint64(c.out.Len() - start)
	}
	if other := c.planes[dwaOther]; len(other) > 0 {
		part(dwaOtherPacked, func() { c.deflate(other) })
	}
	if len(c.ac) > 0 {
		if c.encoder == nil {
			c.encoder = new(huffmanEncoder)
		}
		c.raw = c.encoder.append(c.raw[:0], c.ac)
		part(dwaACPacked, func() { c.out.Write(c.raw) })
	}
	if len(c.dc) > 0 {
		c.raw = c.raw[:0]
		for _, v := range c.dc {
			c.raw = binary.LittleEndian.AppendUint16(c.raw, v)
		}
		predict(resize(&c.scratch, len(c.raw)), c.raw)
		part(dwaDCPacked, func() { c.deflate(c.scratch) })
	}
	if runs := c.planes[dwaRuns]; len(runs) > 0 {
		c.raw = appendRuns(c.raw[:0], runs)
		numbers[dwaRunsSize] = uint64(len(c.raw))
		part(dwaRunsPacked, func() { c.deflate(c.raw) })
	}
	c.result = c.out.Bytes()
	for i, n := range &numbers {
		binary.LittleEndian.PutUint64(c.result[8*i:], n)
	}
	return c.result
}

// writeRules writes the rules that select the method of at least one channel.
func (c *dwaCodec) writeRules() {
	rules := []byte{0, 0}
	for i := range dwaRules {
		r := &dwaRules[i]
		for j := range c.channels {
			if _, suffix := channelSuffix(c.channels[j].Name); r.matches(suffix, c.channels[j].Type) {
				rules = append(append(rules, r.suffix...), 0, byte(r.color+1)<<4|byte(r.scheme)<<2, byte(r.kind))
				break
			}
		}
	}
	binary.LittleEndian.PutUint16(rules, uint16(len(rules)))
	c.out.Write(rules)
}

// readRules reads the rules of a file. It returns the rules and the data after them.
func readRules(src []byte) ([]dwaRule, []byte, error) {
	if len(src) <= 2 {
		return nil, nil, ErrCorrupt
	}
	size := int(binary.LittleEndian.Uint16(src))
	if size < 2 || size > len(src) {
		return nil, nil, ErrCorrupt
	}
	data, rest := src[2:size], src[size:]
	var rules []dwaRule
	for len(data) > 0 {
		end := strings.IndexByte(string(data[:min(len(data), 129)]), 0)
		if len(data) <= 3 || end < 0 || end > len(data)-3 {
			return nil, nil, ErrCorrupt
		}
		value := data[end+1]
		r := dwaRule{
			suffix:    string(data[:end]),
			scheme:    dwaScheme(value >> 2 & 3),
			kind:      PixelType(data[end+2]),
			color:     int(value>>4) - 1,
			anyLetter: value&1 != 0,
		}
		if r.color >= 3 || r.scheme >= dwaSchemes || r.kind > Float {
			return nil, nil, ErrCorrupt
		}
		rules = append(rules, r)
		data = data[end+3:]
	}
	return rules, rest, nil
}

// decompress reads the parts of the chunk and calculates the samples.
func (c *dwaCodec) decompress(l *layout, dst, src []byte) error {
	if len(src) < 8*dwaNumbers {
		return ErrCorrupt
	}
	var numbers [dwaNumbers]int
	for i := range &numbers {
		n := binary.LittleEndian.Uint64(src[8*i:])
		if n > 1<<40 {
			return ErrCorrupt
		}
		numbers[i] = int(n)
	}
	src = src[8*dwaNumbers:]
	rules := dwaLegacyRules
	if numbers[dwaVersion] > 2 {
		return ErrCorrupt
	} else if numbers[dwaVersion] == 2 {
		var err error
		if rules, src, err = readRules(src); err != nil {
			return err
		}
	}
	// part returns the bytes of a part.
	part := func(number int) []byte {
		n := min(numbers[number], len(src))
		p := src[:n]
		src = src[n:]
		return p
	}
	if numbers[dwaOtherPacked]+numbers[dwaACPacked]+numbers[dwaDCPacked]+numbers[dwaRunsPacked] > len(src) {
		return ErrCorrupt
	}
	other, ac, dc, runs := part(dwaOtherPacked), part(dwaACPacked), part(dwaDCPacked), part(dwaRunsPacked)

	c.classify(l, rules)
	if err := c.checkSizes(l, &numbers, len(dst)); err != nil {
		return err
	}
	if len(other) > 0 {
		if err := c.inflateAll(resize(&c.planes[dwaOther], numbers[dwaOtherSize]), other); err != nil {
			return err
		}
	}
	if err := c.readCoefficients(&numbers, ac, dc); err != nil {
		return err
	}
	if size := numbers[dwaRunsRaw]; size > 0 {
		if err := c.inflateAll(resize(&c.raw, numbers[dwaRunsSize]), runs); err != nil {
			return err
		}
		if expandRuns(resize(&c.planes[dwaRuns], size), c.raw) != size {
			return ErrCorrupt
		}
	}

	clear(dst)
	d := dwaDecoder{dst: dst, ac: c.ac, dc: c.dc}
	if err := c.lossy(&dwaTables().toLinear, d.decode); err != nil {
		return err
	}
	var used [dwaSchemes]int
	for i := range c.channels {
		ch := &c.channels[i]
		if ch.scheme == dwaLossy {
			continue
		}
		plane := c.planes[ch.scheme][used[ch.scheme]:][:ch.size()]
		used[ch.scheme] += len(plane)
		if ch.scheme == dwaOther {
			for _, start := range ch.rows {
				plane = plane[copy(dst[start:start+ch.stride], plane):]
			}
			continue
		}
		n := ch.Type.Size()
		for b := range n {
			for _, start := range ch.rows {
				for x, v := range plane[:ch.width] {
					dst[start+x*n+b] = v
				}
				plane = plane[ch.width:]
			}
		}
	}
	return nil
}

// checkSizes compares the sizes in a chunk with those of the channels.
//
// Parameters:
//   - size: the number of bytes of all samples.
func (c *dwaCodec) checkSizes(l *layout, numbers *[dwaNumbers]int, size int) error {
	var required [dwaSchemes]int
	lossy, runs := 0, 0
	for i := range c.channels {
		ch := &c.channels[i]
		if len(ch.rows) != ch.height {
			return ErrCorrupt
		}
		required[ch.scheme] += ch.size()
		if ch.scheme == dwaLossy {
			lossy++
		} else if ch.scheme == dwaRuns {
			runs += 2 * l.width * l.height * ch.Type.Size()
		}
	}
	// check examines one part. A part must not be empty if a channel needs it. It must be empty if no channel needs it.
	check := func(required, size, packed, additional int) bool {
		if required > 0 {
			return size >= required && packed > 0
		}
		return size == 0 && packed == 0 && additional == 0
	}
	blocks := ((l.width + 7) / 8) * ((l.height + 7) / 8) * lossy
	if numbers[dwaOtherSize]+numbers[dwaRunsRaw] > size ||
		!check(required[dwaOther], numbers[dwaOtherSize], numbers[dwaOtherPacked], 0) ||
		!check(required[dwaRuns], numbers[dwaRunsRaw], numbers[dwaRunsPacked], numbers[dwaRunsSize]) ||
		numbers[dwaRunsSize] > runs || numbers[dwaACCount] > 63*blocks || numbers[dwaDCCount] > blocks {
		return ErrCorrupt
	}
	return nil
}

// readCoefficients reads the coefficients of the cosine transform.
//
// Parameters:
//   - ac, dc: the compressed coefficients.
func (c *dwaCodec) readCoefficients(numbers *[dwaNumbers]int, ac, dc []byte) error {
	resize(&c.ac, numbers[dwaACCount])
	resize(&c.dc, numbers[dwaDCCount])
	clear(c.ac)
	if len(ac) > 0 {
		switch numbers[dwaACMethod] {
		case dwaHuffman:
			if c.decoder == nil {
				c.decoder = new(huffmanDecoder)
			}
			if err := c.decoder.decode(c.ac, ac); err != nil {
				return err
			}
		case dwaDeflate:
			if err := c.inflateAll(resize(&c.raw, 2*len(c.ac)), ac); err != nil {
				return err
			}
			for i := range c.ac {
				c.ac[i] = binary.LittleEndian.Uint16(c.raw[2*i:])
			}
		default:
			return ErrCorrupt
		}
	}
	if len(dc) == 0 {
		if len(c.dc) != 0 {
			return ErrCorrupt
		}
		return nil
	}
	if err := c.inflateAll(resize(&c.scratch, 2*len(c.dc)), dc); err != nil {
		return err
	}
	if len(c.dc) == 0 {
		return nil
	}
	restore(resize(&c.raw, len(c.scratch)), c.scratch)
	for i := range c.dc {
		c.dc[i] = binary.LittleEndian.Uint16(c.raw[2*i:])
	}
	return nil
}
