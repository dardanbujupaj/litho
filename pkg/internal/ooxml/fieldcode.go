package ooxml

import (
	"slices"
	"strings"
)

// HyperlinkTarget returns the target of a HYPERLINK field instruction
// (ECMA-376 Part 1, 17.16.5.25): its URL, "#" and its bookmark for a \l
// switch, "" for another field.
func HyperlinkTarget(instr string) string {
	var buf [4]string // no allocation for up to four arguments
	args := appendFieldArgs(buf[:0], instr)
	if len(args) == 0 || !strings.EqualFold(args[0], "HYPERLINK") {
		return ""
	}
	var url, loc string
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case `\l`:
			if i+1 < len(args) {
				loc = args[i+1]
				i++
			}
		case `\o`, `\t`:
			i++
		default:
			if !strings.HasPrefix(args[i], `\`) && url == "" {
				url = args[i]
			}
		}
	}
	switch {
	case url != "" && loc != "":
		return url + "#" + loc
	case url != "":
		return url
	case loc != "":
		return "#" + loc
	}
	return ""
}

// FieldArgs splits a field instruction into its arguments, a quoted one
// unquoted (ECMA-376 Part 1, 17.16.1).
func FieldArgs(instr string) []string {
	var buf [4]string // most fields fit: one allocation, of their size
	return slices.Clone(appendFieldArgs(buf[:0], instr))
}

// appendFieldArgs appends the arguments of instr to out, as [FieldArgs]
// splits them.
func appendFieldArgs(out []string, instr string) []string {
	for i := 0; i < len(instr); {
		switch instr[i] {
		case ' ', '\t':
			i++
		case '"':
			j := strings.IndexByte(instr[i+1:], '"')
			if j < 0 {
				out = append(out, instr[i+1:])
				return out
			}
			out = append(out, instr[i+1:i+1+j])
			i += j + 2
		default:
			j := strings.IndexAny(instr[i:], " \t")
			if j < 0 {
				out = append(out, instr[i:])
				return out
			}
			out = append(out, instr[i:i+j])
			i += j
		}
	}
	return out
}
