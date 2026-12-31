//go:build !race

package remediation

// raceEnabled reports a build with the race detector, under which a
// validation runs several times slower.
const raceEnabled = false
