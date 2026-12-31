//go:build !race

package mutations

// raceEnabled reports a build with the race detector, which makes the longest
// tests ten times slower: they then take smaller inputs, and the builds without
// it prove what the size is for.
const raceEnabled = false
