// Use of this source code is governed by the BSD license in the LICENSE file.

package openjpeg

import (
	"iter"
	"sync"
	"sync/atomic"
)

// parallel divides work between goroutines. The result must not depend on the order of
// the work.
//
// Parameters:
//   - workers: largest number of goroutines.
//   - n: number of work items.
//   - batch: number of items that a goroutine gets at a time.
//   - run: does the work. Each goroutine calls it one time, with an iterator that
//     gives the numbers of its items. Thus run can have a state for each goroutine.
func parallel(workers, n, batch int, run func(items iter.Seq[int])) {
	workers = min(workers, ceilDiv(n, batch))
	if workers <= 1 {
		run(func(yield func(int) bool) {
			for i := range n {
				if !yield(i) {
					return
				}
			}
		})
		return
	}
	var next atomic.Int64
	items := func(yield func(int) bool) {
		for {
			end := int(next.Add(int64(batch)))
			for i := end - batch; i < min(end, n); i++ {
				if !yield(i) {
					return
				}
			}
			if end >= n {
				return
			}
		}
	}
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() { run(items) })
	}
	wg.Wait()
}
