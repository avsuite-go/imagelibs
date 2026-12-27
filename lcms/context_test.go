package lcms

import (
	"sync"
	"testing"
)

// TestAllocContext ports CheckAllocContext (testplugin.c): contexts can be
// created, duplicated and deleted in any order, including with a memory-handler
// plug-in installed. Under Go the memory-handler plug-in is an accepted no-op,
// so registering one must not fail.
func TestAllocContext(t *testing.T) {
	memPlugin := &PluginBase{Magic: pluginMagicNumber, ExpectedVersion: 2060, Type: pluginMemHandlerSig}

	c1, err := NewContext(nil, nil)
	if err != nil {
		t.Fatalf("NewContext: %v", err)
	}
	c1.Delete()

	c2, err := NewContext(memPlugin, nil)
	if err != nil {
		t.Fatalf("NewContext(memPlugin): %v", err)
	}
	c2.Delete()

	c1, _ = NewContext(nil, nil)
	c2, _ = NewContext(memPlugin, nil)

	if err := c1.RegisterPlugins(memPlugin); err != nil {
		t.Fatalf("RegisterPlugins(memPlugin): %v", err)
	}

	c3, err := c1.Dup(nil)
	if err != nil {
		t.Fatalf("Dup c1: %v", err)
	}
	c4, err := c2.Dup(nil)
	if err != nil {
		t.Fatalf("Dup c2: %v", err)
	}

	c1.Delete()
	c2.Delete()
	c3.Delete()
	c4.Delete()
}

// TestSimpleContext ports CheckSimpleContext (testplugin.c): user data is
// propagated across duplication levels and can be overridden at a given level.
func TestSimpleContext(t *testing.T) {
	a := 1
	b := 32

	// User data should be propagated through two levels of duplication.
	c1, _ := NewContext(nil, &a)
	c2, _ := c1.Dup(nil)
	c3, _ := c2.Dup(nil)

	if got, ok := c3.UserData().(*int); !ok || *got != 1 {
		t.Fatalf("propagated user data = %v, want *int(1)", c3.UserData())
	}
	c1.Delete()
	c2.Delete()
	c3.Delete()

	// Overriding user data at the deepest level must take effect there only.
	c1, _ = NewContext(nil, &a)
	c2, _ = c1.Dup(nil)
	c3, _ = c2.Dup(&b)

	if got, ok := c3.UserData().(*int); !ok || *got != 32 {
		t.Fatalf("overridden user data = %v, want *int(32)", c3.UserData())
	}
	if got, ok := c1.UserData().(*int); !ok || *got != 1 {
		t.Fatalf("parent user data mutated to %v, want *int(1)", c1.UserData())
	}
	c1.Delete()
	c2.Delete()
	c3.Delete()
}

// TestAlarmColorsContext ports CheckAlarmColorsContext (testplugin.c): alarm
// codes set on a context propagate to its duplicates.
func TestAlarmColorsContext(t *testing.T) {
	codes := [maxChannels]uint16{
		0x0000, 0x1111, 0x2222, 0x3333, 0x4444, 0x5555, 0x6666, 0x7777,
		0x8888, 0x9999, 0xaaaa, 0xbbbb, 0xcccc, 0xdddd, 0xeeee, 0xffff,
	}

	c1, _ := NewContext(nil, nil)
	c1.SetAlarmCodes(codes)
	c2, _ := c1.Dup(nil)
	c3, _ := c2.Dup(nil)

	if got := c3.GetAlarmCodes(); got != codes {
		t.Fatalf("dup alarm codes = %v, want %v", got, codes)
	}
}

// TestAdaptationStateContext ports CheckAdaptationStateContext (testplugin.c):
// adaptation state set on a context propagates to its duplicates, and the
// default (global) context is left untouched.
func TestAdaptationStateContext(t *testing.T) {
	old1 := SetAdaptationState(-1) // query default without changing it

	c1, _ := NewContext(nil, nil)
	c1.SetAdaptationState(0.7)
	c2, _ := c1.Dup(nil)
	c3, _ := c2.Dup(nil)

	if got := c3.SetAdaptationState(-1); got != 0.7 {
		t.Fatalf("dup adaptation state = %v, want 0.7", got)
	}

	old2 := SetAdaptationState(-1)
	if old1 != old2 {
		t.Fatalf("default adaptation state changed: %v -> %v", old1, old2)
	}
}

// TestDefaultAdaptationAndAlarmDefaults checks the seeded defaults match the C
// constants DEFAULT_OBSERVER_ADAPTATION_STATE and DEFAULT_ALARM_CODES_VALUE.
func TestDefaultAdaptationAndAlarmDefaults(t *testing.T) {
	c, _ := NewContext(nil, nil)

	if got := c.SetAdaptationState(-1); got != 1.0 {
		t.Fatalf("default adaptation state = %v, want 1.0", got)
	}

	want := [maxChannels]uint16{0x7F00, 0x7F00, 0x7F00}
	if got := c.GetAlarmCodes(); got != want {
		t.Fatalf("default alarm codes = %v, want %v", got, want)
	}
}

// TestErrorLoggerInvoked verifies the signalError semantics: the per-context
// handler receives the code and message, and the same message is returned as an
// *Error. Setting a nil handler reverts to the no-op default.
func TestErrorLoggerInvoked(t *testing.T) {
	c, _ := NewContext(nil, nil)

	var gotCode ErrorCode
	var gotText string
	var gotCtx *Context
	calls := 0
	c.SetLogErrorHandler(func(ctx *Context, code ErrorCode, text string) {
		calls++
		gotCtx = ctx
		gotCode = code
		gotText = text
	})

	err := c.signalError(ErrCorruptionDetected, "boom %d", 7)
	if err == nil {
		t.Fatal("signalError returned nil")
	}
	if err.Code != ErrCorruptionDetected || err.Msg != "boom 7" {
		t.Fatalf("returned error = %+v, want code=%d msg=%q", err, ErrCorruptionDetected, "boom 7")
	}
	if calls != 1 || gotCode != ErrCorruptionDetected || gotText != "boom 7" || gotCtx != c {
		t.Fatalf("handler saw calls=%d code=%d text=%q ctx=%p, want 1/%d/%q/%p",
			calls, gotCode, gotText, gotCtx, ErrCorruptionDetected, "boom 7", c)
	}

	// Reverting to the default handler must silence the logger but still return.
	c.SetLogErrorHandler(nil)
	err = c.signalError(ErrInternal, "silent")
	if err == nil || err.Msg != "silent" {
		t.Fatalf("returned error = %v, want msg=%q", err, "silent")
	}
	if calls != 1 {
		t.Fatalf("handler invoked %d times after reset, want 1", calls)
	}
}

// TestErrorMessageTruncation verifies messages are capped at maxErrorMessageLen-2
// content bytes, matching C's vsnprintf(buf, MAX_ERROR_MESSAGE_LEN-1, ...) which
// reserves the final byte for the NUL terminator.
func TestErrorMessageTruncation(t *testing.T) {
	c, _ := NewContext(nil, nil)
	long := make([]byte, maxErrorMessageLen*2)
	for i := range long {
		long[i] = 'x'
	}
	err := c.signalError(ErrUndefined, "%s", string(long))
	if len(err.Msg) != maxErrorMessageLen-2 {
		t.Fatalf("truncated len = %d, want %d", len(err.Msg), maxErrorMessageLen-2)
	}
}

// TestPackageLevelEquivalence verifies the package-level functions operate on
// the default context exactly like explicit methods on it.
func TestPackageLevelEquivalence(t *testing.T) {
	// Adaptation state.
	prev := DefaultContext().SetAdaptationState(-1)
	defer DefaultContext().SetAdaptationState(prev) // restore

	if a, b := SetAdaptationState(0.42), DefaultContext().SetAdaptationState(-1); a != prev || b != 0.42 {
		t.Fatalf("package-level adaptation mismatch: set returned %v (want %v), state now %v (want 0.42)", a, prev, b)
	}

	// Alarm codes.
	savedAlarms := DefaultContext().GetAlarmCodes()
	defer DefaultContext().SetAlarmCodes(savedAlarms) // restore

	var codes [maxChannels]uint16
	for i := range codes {
		codes[i] = uint16(i * 0x0101)
	}
	SetAlarmCodes(codes)
	if got := GetAlarmCodes(); got != codes {
		t.Fatalf("package-level GetAlarmCodes = %v, want %v", got, codes)
	}
	if got := DefaultContext().GetAlarmCodes(); got != codes {
		t.Fatalf("default-context alarm codes = %v, want %v", got, codes)
	}
}

// TestConcurrentContextUse exercises concurrent reads and writes of context
// state and registries; run with -race to catch data races.
func TestConcurrentContextUse(t *testing.T) {
	c, _ := NewContext(nil, nil)

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				c.SetAdaptationState(float64(i%10) / 10.0)
				_ = c.SetAdaptationState(-1)
				var codes [maxChannels]uint16
				codes[0] = uint16(g)
				c.SetAlarmCodes(codes)
				_ = c.GetAlarmCodes()
				_ = c.RegisterPlugins(&PluginBase{Magic: pluginMagicNumber, ExpectedVersion: 2060, Type: pluginTagSig})
				_ = c.signalError(ErrUndefined, "g=%d i=%d", g, i)
				_, _ = c.Dup(nil)
			}
		}(g)
	}
	wg.Wait()
}
