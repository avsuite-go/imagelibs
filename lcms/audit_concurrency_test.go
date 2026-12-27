package lcms

import (
	"sync"
	"testing"
)

// C8: serializing a profile mutates its IOhandler and tag-offset tables in
// place. Under the fix those mutations are bracketed by the profile mutex, so a
// concurrent SaveProfileToMem and ReadTag no longer race. Run under -race.
func TestConcurrentSaveAndRead(t *testing.T) {
	p, err := OpenProfileFromFile("testdata/test1.icc", "r")
	if err != nil {
		t.Skipf("test profile unavailable: %v", err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if _, err := p.SaveProfileToMem(); err != nil {
					t.Errorf("save: %v", err)
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				// Read a tag that is present in the test profile; the exact tag
				// does not matter, only that it touches the tag-read path.
				_, _ = p.ReadTag(SigProfileDescriptionTag)
				_, _ = p.ReadRawTag(SigRedColorantTag, nil)
			}
		}()
	}
	wg.Wait()
}
