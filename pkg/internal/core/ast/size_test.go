package ast

import (
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unsafe"
)

// kept holds what a measurement built, so the collector leaves it alone.
var kept any

// heapOf returns the bytes the live heap grew by for each of the values build
// returns.
func heapOf(count int, build func() any) int64 {
	var before, after runtime.MemStats
	kept = nil
	runtime.GC()
	runtime.GC() // A second cycle ends the sweep of the first.
	runtime.ReadMemStats(&before)
	values := make([]any, count)
	kept = values
	for i := range values {
		values[i] = build()
	}
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&after)
	kept = nil
	return (int64(after.HeapAlloc)-int64(before.HeapAlloc))/int64(count) - SlotBytes
}

// TestValueBytesAgainstTheHeap asserts that the sizes the memory budgets of
// parsed objects rest on are what the Go runtime allocates, so that a new
// layout of its maps shows here. It is not parallel: it reads the heap of the
// process.
func TestValueBytesAgainstTheHeap(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("the sizes are those of 8-byte pointers")
	}
	names := make([]PdfName, 1<<17)
	for i := range names {
		names[i] = PdfName(strconv.Itoa(i))
	}
	dict := func(n int) any {
		d := PdfDict{}
		for i := range n {
			d[names[i]] = PdfInt(0) // No box: the table alone is measured.
		}
		return d
	}
	check := func(what string, stated, measured int64, low, high float64) {
		t.Helper()
		if ratio := float64(stated) / float64(measured); ratio < low || ratio > high {
			t.Errorf("%s: %d bytes stated, %d allocated: ratio %.2f, want %.2f to %.2f", what, stated, measured, ratio, low, high)
		} else {
			t.Logf("%s: %d bytes stated, %d allocated: ratio %.2f", what, stated, measured, ratio)
		}
	}
	// Past 896 entries the counts lie away from those at which the tables of a
	// map double: the seed of its hash decides how many have.
	for _, n := range []int{1, 8, 9, 14, 15, 28, 100, 500, 896, 1200, 2500, 5000, 10000, 20000, 40000, 80000} {
		check("dictionary of "+strconv.Itoa(n), DictBytes(n), heapOf(max(1, 5000/n), func() any { return dict(n) }), 0.9, 1.1)
	}
	for _, n := range []int{1, 10, 100, 1000, 100000} {
		a := func() any {
			a := make(PdfArray, n)
			for i := range a {
				a[i] = PdfIndirectRef{ObjectNum: i + 1}
			}
			return a
		}
		check("array of "+strconv.Itoa(n)+" references", ValueBytes(a().(PdfArray)), heapOf(max(1, 5000/n), a), 0.9, 1.1)
	}
	for _, n := range []int{16, 45, 100, 1000, 10000} {
		text := strings.Repeat("x", n)
		check("string of "+strconv.Itoa(n), LeafBytes(PdfString(text)), heapOf(5000, func() any { return PdfString(strings.Clone(text)) }), 0.85, 1.1)
	}
	// A real alone takes 8 bytes, and 16 beside the text of its token.
	check("real", LeafBytes(PdfReal(0)), heapOf(5000, func() any { return PdfReal(len(names)) }), 0.9, 2.1)
	runtime.KeepAlive(names)
}
