package surface

import (
	"runtime"
	"testing"
	"weak"
)

// TestPoolLetsGoOfWhatItGaveAway checks that the pool holds no reference to a
// buffer it handed out or dropped, which would keep a page's raster alive
// after the last caller is done with it.
func TestPoolLetsGoOfWhatItGaveAway(t *testing.T) {
	collected := func(w weak.Pointer[float32]) bool {
		for range 10 {
			runtime.GC()
			if w.Value() == nil {
				return true
			}
		}
		return false
	}
	// fill releases n buffers of distinct sizes, from 1024 values up, and
	// returns a weak pointer to each.
	fill := func(p *Pool, n int) []weak.Pointer[float32] {
		out := make([]weak.Pointer[float32], n)
		for i := range out {
			b := make([]float32, 1024+i)
			out[i] = weak.Make(&b[0])
			p.Release(b)
		}
		return out
	}

	t.Run("handed out", func(t *testing.T) {
		var p Pool
		held := fill(&p, maxPooledBuffers)
		// The last buffer moves down when the first leaves, then leaves too.
		p.get(1024)
		p.get(1024 + maxPooledBuffers - 1)
		if !collected(held[maxPooledBuffers-1]) {
			t.Error("the pool keeps a buffer it handed out")
		}
		runtime.KeepAlive(&p)
	})
	t.Run("dropped past the bound", func(t *testing.T) {
		var p Pool
		const n = 2*maxPooledBuffers + 2
		held := fill(&p, n)
		for i, w := range held[:n-maxPooledBuffers] {
			if !collected(w) {
				t.Errorf("the pool keeps buffer %d, past its bound", i)
			}
		}
		runtime.KeepAlive(&p)
	})
}
