package ccitt

import "strings"

// A code is one entry of a code table: its bits, most significant first, as
// a string of '0' and '1', and the value it stands for.
type code struct {
	bits  string
	value int
}

// The run-length codes of ITU-T T.4, Tables 2 and 3, in run order: the
// terminating codes for runs 0 to 63, the make-up codes for runs 64 to 1728
// in steps of 64, and the make-up codes both colours share for runs 1792 to
// 2560.
const (
	whiteTerminating = `00110101 000111 0111 1000 1011 1100 1110 1111
10011 10100 00111 01000 001000 000011 110100 110101
101010 101011 0100111 0001100 0001000 0010111 0000011 0000100
0101000 0101011 0010011 0100100 0011000 00000010 00000011 00011010
00011011 00010010 00010011 00010100 00010101 00010110 00010111 00101000
00101001 00101010 00101011 00101100 00101101 00000100 00000101 00001010
00001011 01010010 01010011 01010100 01010101 00100100 00100101 01011000
01011001 01011010 01011011 01001010 01001011 00110010 00110011 00110100`
	whiteMakeup = `11011 10010 010111 0110111 00110110 00110111 01100100 01100101
01101000 01100111 011001100 011001101 011010010 011010011 011010100 011010101
011010110 011010111 011011000 011011001 011011010 011011011 010011000 010011001
010011010 011000 010011011`
	blackTerminating = `0000110111 010 11 10 011 0011 0010 00011
000101 000100 0000100 0000101 0000111 00000100 00000111 000011000
0000010111 0000011000 0000001000 00001100111 00001101000 00001101100 00000110111 00000101000
00000010111 00000011000 000011001010 000011001011 000011001100 000011001101 000001101000 000001101001
000001101010 000001101011 000011010010 000011010011 000011010100 000011010101 000011010110 000011010111
000001101100 000001101101 000011011010 000011011011 000001010100 000001010101 000001010110 000001010111
000001100100 000001100101 000001010010 000001010011 000000100100 000000110111 000000111000 000000100111
000000101000 000001011000 000001011001 000000101011 000000101100 000001011010 000001100110 000001100111`
	blackMakeup = `0000001111 000011001000 000011001001 000001011011 000000110011 000000110100 000000110101 0000001101100
0000001101101 0000001001010 0000001001011 0000001001100 0000001001101 0000001110010 0000001110011 0000001110100
0000001110101 0000001110110 0000001110111 0000001010010 0000001010011 0000001010100 0000001010101 0000001011010
0000001011011 0000001100100 0000001100101`
	sharedMakeup = `00000001000 00000001100 00000001101 000000010010 000000010011 000000010100 000000010101 000000010110
000000010111 000000011100 000000011101 000000011110 000000011111`
)

// runCodes returns the codes of a table listed in run order from first in
// steps of step.
func runCodes(table string, first, step int) []code {
	fields := strings.Fields(table)
	out := make([]code, len(fields))
	for i, bits := range fields {
		out[i] = code{bits, first + i*step}
	}
	return out
}

// Two-dimensional coding modes, ITU-T T.4, Table 4 and T.6, Table 1.
const (
	modePass = iota
	modeHorizontal
	modeV0
	modeVR1
	modeVR2
	modeVR3
	modeVL1
	modeVL2
	modeVL3
	modeExtension
)

// modeCodes are the two-dimensional mode codes. The extension code, seven
// bits here and three more to name the extension, introduces uncompressed
// mode, which this decoder does not implement.
var modeCodes = []code{
	{"0001", modePass},
	{"001", modeHorizontal},
	{"1", modeV0},
	{"011", modeVR1},
	{"000011", modeVR2},
	{"0000011", modeVR3},
	{"010", modeVL1},
	{"000010", modeVL2},
	{"0000010", modeVL3},
	{"0000001", modeExtension},
}

// No code is longer than codeBits, and only one that starts with codeBits -
// shortBits zeros, four of them, is longer than shortBits (T.4, Tables 2 to 4).
const (
	codeBits  = 13
	shortBits = 9
)

// tree is the binary decoding tree of one or more code tables, as a table of
// where a walk down it ends: an entry holds a code's length in its low four
// bits and its value above them, or is 0 where no code is. The lower half is
// found by the first shortBits bits of a code. The upper half holds the codes
// that start with the four zeros, by the shortBits bits after those.
type tree [2 << shortBits]uint16

// slot returns where a tree holds the entry for the next codeBits bits.
func slot(next uint32) uint32 {
	if next < 1<<shortBits {
		return 1<<shortBits + next
	}
	return next >> (codeBits - shortBits)
}

// newTree builds the decoding tree of one or more code tables.
func newTree(tables ...[]code) *tree {
	t := new(tree)
	for _, table := range tables {
		for _, c := range table {
			// The code, then every way the bits after it can go.
			first := uint32(0)
			for i := range codeBits {
				first <<= 1
				if i < len(c.bits) && c.bits[i] == '1' {
					first |= 1
				}
			}
			step := uint32(1)
			if first >= 1<<shortBits {
				step = 1 << (codeBits - shortBits)
			}
			for next := first; next < first+1<<(codeBits-len(c.bits)); next += step {
				t[slot(next)] = uint16(c.value<<4 | len(c.bits)) //nolint:gosec // run lengths and modes are at most 2560, codes 13 bits.
			}
		}
	}
	return t
}

// stray returns how many of the next bits, which are no code, a walk down the
// tree reads: up to the first one that no code continues with.
func (t *tree) stray(next uint32) int {
	for n := 1; ; n++ {
		size := uint32(1) << (codeBits - n)
		first := next &^ (size - 1)
		i := first
		for i < first+size && t[slot(i)] == 0 {
			i++
		}
		if i == first+size {
			return n
		}
	}
}

// The decoding trees, built once.
var (
	whiteTree = newTree(runCodes(whiteTerminating, 0, 1), runCodes(whiteMakeup, 64, 64), runCodes(sharedMakeup, 1792, 64))
	blackTree = newTree(runCodes(blackTerminating, 0, 1), runCodes(blackMakeup, 64, 64), runCodes(sharedMakeup, 1792, 64))
	modeTree  = newTree(modeCodes)
)
