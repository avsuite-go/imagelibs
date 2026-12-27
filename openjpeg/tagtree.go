// Copyright (c) 2002-2014, Universite catholique de Louvain (UCL), Belgium
// Copyright (c) 2002-2014, Professor Benoit Macq
// Copyright (c) 2001-2003, David Janssens
// Copyright (c) 2002-2003, Yannick Verschueren
// Copyright (c) 2003-2007, Francois-Olivier Devaux
// Copyright (c) 2003-2014, Antonin Descampe
// Copyright (c) 2005, Herve Drolon, FreeImage Team
// Copyright (c) 2008, 2011-2012, Centre National d'Etudes Spatiales (CNES), FR
// Copyright (c) 2012, CS Systemes d'Information, France
// Use of this source code is governed by the BSD license in the LICENSE file.
//
// Ported from OpenJPEG 2.5.4: src/lib/openjp2/tgt.c

package openjpeg

// tagTree is a tag tree: a compact code for a table of numbers. Each node has the
// smallest value of its (at most 4) children. The leaves are the table.
type tagTree struct {
	levels []tagLevel
	nodes  []tagNode
}

// tagLevel gives the position of one level of the tree. The leaves are level 0.
type tagLevel struct {
	start int // Index of the first node.
	w     int // Number of nodes in a row.
}

// tagNode is the state of one node.
type tagNode struct {
	value int32
	low   int32 // The value is not less than this, as far as the decoder knows.
	known bool  // The encoder wrote the value.
}

// tagUnknown is the value of a node before the coder knows more.
const tagUnknown = 999

// newTagTree makes a tree.
//
// Parameters:
//   - w, h: size of the table.
func newTagTree(w, h int) tagTree {
	var t tagTree
	if w*h == 0 {
		return t
	}
	n := 0
	for {
		t.levels = append(t.levels, tagLevel{start: n, w: w})
		n += w * h
		if w*h == 1 {
			break
		}
		w, h = (w+1)/2, (h+1)/2
	}
	t.nodes = make([]tagNode, n)
	t.reset()
	return t
}

// reset sets all nodes to the initial state.
func (t *tagTree) reset() {
	for i := range t.nodes {
		t.nodes[i] = tagNode{value: tagUnknown}
	}
}

// node finds the node of a level that contains a leaf.
//
// Parameters:
//   - level: the level.
//   - leaf: index of the leaf.
func (t *tagTree) node(level, leaf int) *tagNode {
	w := t.levels[0].w
	l := t.levels[level]
	return &t.nodes[l.start+(leaf/w>>uint(level))*l.w+leaf%w>>uint(level)]
}

// set sets the value of a leaf. Values can only decrease after a reset.
//
// Parameters:
//   - leaf: index of the leaf.
//   - value: the value.
func (t *tagTree) set(leaf int, value int32) {
	for level := range t.levels {
		n := t.node(level, leaf)
		if n.value <= value {
			return
		}
		n.value = value
	}
}

// encode writes what the decoder needs to know if the value of a leaf is less than a
// threshold.
//
// Parameters:
//   - w: the output.
//   - leaf: index of the leaf.
//   - threshold: the threshold.
func (t *tagTree) encode(w *bitWriter, leaf int, threshold int32) {
	low := int32(0)
	for level := len(t.levels) - 1; level >= 0; level-- {
		n := t.node(level, leaf)
		low = max(low, n.low)
		for ; low < threshold; low++ {
			if low >= n.value {
				if !n.known {
					w.bit(1)
					n.known = true
				}
				break
			}
			w.bit(0)
		}
		n.low = low
	}
}

// decode reads if the value of a leaf is less than a threshold.
//
// Parameters:
//   - r: the input.
//   - leaf: index of the leaf.
//   - threshold: the threshold.
func (t *tagTree) decode(r *bitReader, leaf int, threshold int32) bool {
	low := int32(0)
	var n *tagNode
	for level := len(t.levels) - 1; level >= 0; level-- {
		n = t.node(level, leaf)
		low = max(low, n.low)
		for low < threshold && low < n.value {
			if r.bit() != 0 {
				n.value = low
			} else {
				low++
			}
		}
		n.low = low
	}
	return n.value < threshold
}
