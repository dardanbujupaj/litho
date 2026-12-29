// Package testlimit bounds the time and the stack a test lets an operation
// take.
//
// A test of the time guards against a cost that grows out of proportion with its
// input, which passes its limit many times over. The limit itself is set for a
// developer's machine: a shared CI runner, or the race detector on one, takes a
// few times longer for the same work.
//
// A test of the stack guards against a walk that recurses as deep as its input
// says: a goroutine stack that runs out ends the process, which no recover
// catches.
package testlimit

import (
	"os"
	"runtime"
	"runtime/metrics"
	"testing"
	"time"
)

// ciFactor is how much longer a CI runner may take.
const ciFactor = 4

// Duration returns the time a test allows an operation that takes at most d on
// a developer's machine: d there, and [ciFactor] times d where the environment
// variable CI is set, as GitHub Actions sets it.
func Duration(d time.Duration) time.Duration {
	if os.Getenv("CI") != "" {
		return ciFactor * d
	}
	return d
}

// Stack fails the test when the stacks grow by more than limit bytes at any
// moment of op. A recursive op grows its stack by some hundred bytes a level at
// the least, so an input tens of thousands of levels deep tells it from one
// whose stack the input does not set. The stacks of every goroutine count: a
// test that calls it does not run in parallel with others.
func Stack(t *testing.T, limit uint64, op func()) {
	t.Helper()
	runtime.GC()
	before := stacks()
	peak := before
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		// A collection shrinks a stack that op has left, so one reading at the
		// end is not enough.
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			peak = max(peak, stacks())
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	}()
	func() {
		defer func() { close(done); <-stopped }()
		op()
	}()
	if peak = max(peak, stacks()); peak > before+limit {
		t.Errorf("the stacks grew by %d MiB, want %d at most", (peak-before)>>20, limit>>20)
	}
}

// stacks returns the bytes the stacks of all goroutines take.
func stacks() uint64 {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/stacks:bytes"}}
	metrics.Read(sample)
	return sample[0].Value.Uint64()
}
