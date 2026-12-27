package lcms

import (
	"testing"
	"time"
)

// C10: the linearization device link must serialize with an empty pseq tag
// (matching the reference, whose profile-sequence MLUs are NULL) and reopen
// cleanly.
func TestLinearizationDeviceLinkEmptySeq(t *testing.T) {
	g, err := BuildGamma(2.2)
	if err != nil {
		t.Fatal(err)
	}
	p, err := CreateLinearizationDeviceLink(SigRgbData, []*ToneCurve{g, g, g})
	if err != nil {
		t.Fatal(err)
	}
	buf, err := p.SaveProfileToMem()
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := OpenProfileFromMem(buf); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	// The reference emits 536 bytes for this device link; the previous port
	// wrote "Little CMS"/model text and produced 624. Guard against the
	// regression returning.
	if len(buf) >= 600 {
		t.Fatalf("device link is %d bytes; expected the empty-pseq size (~536)", len(buf))
	}
}

// C42: following tag links must terminate even on a user-created cycle rather
// than spinning forever while holding the profile mutex.
func TestSearchTagLinkCycleTerminates(t *testing.T) {
	p := &Profile{}
	p.ContextID = DefaultContext()
	p.TagCount = 2
	p.TagNames[0] = SigAToB0Tag
	p.TagNames[1] = SigAToB1Tag
	p.TagLinked[0] = SigAToB1Tag // A -> B
	p.TagLinked[1] = SigAToB0Tag // B -> A  (cycle)

	done := make(chan int, 1)
	go func() { done <- p.searchTag(SigAToB0Tag, true) }()
	select {
	case <-done:
		// Terminated; the point is that it did not spin forever.
	case <-time.After(2 * time.Second):
		t.Fatal("searchTag did not terminate on a link cycle")
	}
}

// C51/C53: WhitePointFromTemp routes its range error through the context logger,
// and a nil context resolves to the default context's logger.
func TestWhitePointFromTempLogs(t *testing.T) {
	var fired bool
	SetLogErrorHandler(func(ctx *Context, code ErrorCode, text string) { fired = true })
	defer SetLogErrorHandler(nil)

	if _, err := WhitePointFromTemp(1000); err == nil {
		t.Fatal("expected range error for invalid temperature")
	}
	if !fired {
		t.Fatal("error logger was not invoked for WhitePointFromTemp")
	}
}
