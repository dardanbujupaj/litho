//go:build !race

package typeset

// RaceEnabled reports a build with the race detector, which drops some
// pooled objects and makes the heap hold more than a normal build does.
const RaceEnabled = false
