package lcms

import (
	"errors"
	"testing"
)

// newPlugin builds a well-formed plug-in header of the given family for tests.
func newPlugin(typ uint32) *PluginBase {
	return &PluginBase{Magic: pluginMagicNumber, ExpectedVersion: 2060, Type: typ}
}

// TestRegisterPluginDispatch verifies each known family signature is accepted
// and routed to its own registry, and that the memory-handler family is
// accepted as a no-op (no registry entry).
func TestRegisterPluginDispatch(t *testing.T) {
	cases := []struct {
		name string
		typ  uint32
		reg  func(c *Context) *pluginList
	}{
		{"interp", pluginInterpolationSig, func(c *Context) *pluginList { return &c.interp }},
		{"curves", pluginParametricCurveSig, func(c *Context) *pluginList { return &c.parametricCurves }},
		{"formatters", pluginFormattersSig, func(c *Context) *pluginList { return &c.formatters }},
		{"tagtype", pluginTagTypeSig, func(c *Context) *pluginList { return &c.tagType }},
		{"mpe", pluginMultiProcessElementSig, func(c *Context) *pluginList { return &c.mpeType }},
		{"tag", pluginTagSig, func(c *Context) *pluginList { return &c.tag }},
		{"intents", pluginRenderingIntentSig, func(c *Context) *pluginList { return &c.intents }},
		{"optimization", pluginOptimizationSig, func(c *Context) *pluginList { return &c.optimization }},
		{"transform", pluginTransformSig, func(c *Context) *pluginList { return &c.transform }},
		{"mutex", pluginMutexSig, func(c *Context) *pluginList { return &c.mutex }},
		{"parallel", pluginParalellizationSig, func(c *Context) *pluginList { return &c.parallelization }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := NewContext(nil, nil)
			p := newPlugin(tc.typ)
			if err := c.RegisterPlugins(p); err != nil {
				t.Fatalf("RegisterPlugins(%s): %v", tc.name, err)
			}
			reg := tc.reg(c)
			if len(reg.entries) != 1 || reg.entries[0] != Plugin(p) {
				t.Fatalf("%s registry = %v, want [%p]", tc.name, reg.entries, p)
			}
		})
	}

	// Memory-handler plug-in is accepted but stored nowhere.
	c, _ := NewContext(nil, nil)
	if err := c.RegisterPlugins(newPlugin(pluginMemHandlerSig)); err != nil {
		t.Fatalf("RegisterPlugins(memHandler): %v", err)
	}
}

// TestRegisterPluginChainOrder verifies a Next chain installs every plug-in,
// and that repeated registration in the same family is newest-first (matching
// the C list insertion pt->Next = head; head = pt).
func TestRegisterPluginChainOrder(t *testing.T) {
	c, _ := NewContext(nil, nil)

	first := newPlugin(pluginTagSig)
	second := newPlugin(pluginTagSig)
	third := newPlugin(pluginTagTypeSig)
	// One RegisterPlugins call installs the whole bundle: first -> second -> third.
	first.Next = second
	second.Next = third

	if err := c.RegisterPlugins(first); err != nil {
		t.Fatalf("RegisterPlugins(chain): %v", err)
	}

	// tag family saw first then second; newest-first means second is at head.
	if len(c.tag.entries) != 2 || c.tag.entries[0] != Plugin(second) || c.tag.entries[1] != Plugin(first) {
		t.Fatalf("tag registry order = %v, want [second, first]", c.tag.entries)
	}
	// tagType family saw only third.
	if len(c.tagType.entries) != 1 || c.tagType.entries[0] != Plugin(third) {
		t.Fatalf("tagType registry = %v, want [third]", c.tagType.entries)
	}
}

// TestRegisterPluginBadMagic verifies a wrong magic number is rejected with an
// unknown-extension error, matching cmsPluginTHR.
func TestRegisterPluginBadMagic(t *testing.T) {
	c, _ := NewContext(nil, nil)
	p := newPlugin(pluginTagSig)
	p.Magic = 0xDEADBEEF

	err := c.RegisterPlugins(p)
	if !errors.Is(err, &Error{Code: ErrUnknownExtension}) {
		t.Fatalf("bad magic error = %v, want ErrUnknownExtension", err)
	}
	if len(c.tag.entries) != 0 {
		t.Fatalf("registry mutated on rejection: %v", c.tag.entries)
	}
}

// TestRegisterPluginBadVersion verifies a plug-in requiring a newer library
// version is rejected.
func TestRegisterPluginBadVersion(t *testing.T) {
	c, _ := NewContext(nil, nil)
	p := newPlugin(pluginTagSig)
	p.ExpectedVersion = Version + 1

	err := c.RegisterPlugins(p)
	if !errors.Is(err, &Error{Code: ErrUnknownExtension}) {
		t.Fatalf("bad version error = %v, want ErrUnknownExtension", err)
	}
}

// TestRegisterPluginUnknownType verifies an unrecognised type signature is
// rejected.
func TestRegisterPluginUnknownType(t *testing.T) {
	c, _ := NewContext(nil, nil)
	p := newPlugin(0x12345678)

	err := c.RegisterPlugins(p)
	if !errors.Is(err, &Error{Code: ErrUnknownExtension}) {
		t.Fatalf("unknown type error = %v, want ErrUnknownExtension", err)
	}
}

// TestRegisterPluginAbortsChain verifies that a bad entry mid-chain aborts the
// whole call: entries before it are installed, entries after it are not (this
// matches cmsPluginTHR returning FALSE at the failing node).
func TestRegisterPluginAbortsChain(t *testing.T) {
	c, _ := NewContext(nil, nil)

	good := newPlugin(pluginTagSig)
	bad := newPlugin(0x0BADF00D)
	after := newPlugin(pluginTagTypeSig)
	good.Next = bad
	bad.Next = after

	if err := c.RegisterPlugins(good); err == nil {
		t.Fatal("RegisterPlugins accepted a chain with a bad node")
	}
	if len(c.tag.entries) != 1 {
		t.Fatalf("good node not installed before failure: %v", c.tag.entries)
	}
	if len(c.tagType.entries) != 0 {
		t.Fatalf("node after failure was installed: %v", c.tagType.entries)
	}
}

// TestDupContextRegistryIsolation verifies a duplicated context shares no
// registry storage with its parent: registering into the dup, or into the
// parent after duplication, does not affect the other.
func TestDupContextRegistryIsolation(t *testing.T) {
	parent, _ := NewContext(nil, nil)
	if err := parent.RegisterPlugins(newPlugin(pluginTagSig)); err != nil {
		t.Fatalf("parent register: %v", err)
	}

	dup, _ := parent.Dup(nil)
	if len(dup.tag.entries) != 1 {
		t.Fatalf("dup did not inherit registered plug-in: %v", dup.tag.entries)
	}

	// Mutate the dup: parent must be unaffected.
	if err := dup.RegisterPlugins(newPlugin(pluginTagSig)); err != nil {
		t.Fatalf("dup register: %v", err)
	}
	if len(dup.tag.entries) != 2 {
		t.Fatalf("dup tag entries = %d, want 2", len(dup.tag.entries))
	}
	if len(parent.tag.entries) != 1 {
		t.Fatalf("parent tag entries mutated to %d, want 1", len(parent.tag.entries))
	}

	// Mutate the parent: dup must be unaffected.
	if err := parent.RegisterPlugins(newPlugin(pluginTagTypeSig)); err != nil {
		t.Fatalf("parent register 2: %v", err)
	}
	if len(dup.tagType.entries) != 0 {
		t.Fatalf("dup tagType entries mutated to %d, want 0", len(dup.tagType.entries))
	}
}

// TestUnregisterPlugins verifies every family is reverted to its built-in state.
func TestUnregisterPlugins(t *testing.T) {
	c, _ := NewContext(nil, nil)
	for _, typ := range []uint32{
		pluginInterpolationSig, pluginParametricCurveSig, pluginFormattersSig,
		pluginTagTypeSig, pluginMultiProcessElementSig, pluginTagSig,
		pluginRenderingIntentSig, pluginOptimizationSig, pluginTransformSig,
		pluginMutexSig, pluginParalellizationSig,
	} {
		if err := c.RegisterPlugins(newPlugin(typ)); err != nil {
			t.Fatalf("register %X: %v", typ, err)
		}
	}

	c.UnregisterPlugins()

	regs := []*pluginList{
		&c.interp, &c.parametricCurves, &c.formatters, &c.tagType, &c.mpeType,
		&c.tag, &c.intents, &c.optimization, &c.transform, &c.mutex, &c.parallelization,
	}
	for i, r := range regs {
		if len(r.entries) != 0 {
			t.Fatalf("registry %d not cleared: %v", i, r.entries)
		}
	}
}

// TestNewContextRejectsBadPlugin verifies NewContext fails (and yields no
// context) when the supplied plug-in chain is malformed, matching
// cmsCreateContext returning NULL.
func TestNewContextRejectsBadPlugin(t *testing.T) {
	bad := newPlugin(pluginTagSig)
	bad.Magic = 0

	c, err := NewContext(bad, nil)
	if err == nil || c != nil {
		t.Fatalf("NewContext(bad) = (%v, %v), want (nil, error)", c, err)
	}
}
