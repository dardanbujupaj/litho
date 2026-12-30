package office

import (
	"fmt"
	"strings"
	"time"
)

// CommentCost is what a comment a converter of text documents read holds
// beside its text, in bytes: the comment, what the converter keeps of it
// and its places in the tables they are found by.
const CommentCost = 512

// MaxOpenComments is how many comment ranges open at once wrap the content
// they cover: content under several ranges is nested once per range. A range
// opening past it is marked at its start, as a comment on a point, so every
// comment is kept. Anti-DoS guard, not spec-mandated.
//
// # Corpus evidence
//
//   - All corpora: the most comment ranges a document opens at once is 38, in a
//     sample of every kind of comment.
const MaxOpenComments = 128

// OpenCommentsMessage is the warning of ranges past [MaxOpenComments].
var OpenCommentsMessage = fmt.Sprintf("more than %d comment ranges overlap; the rest are marked at their start", MaxOpenComments)

// CommentDate reads the date of a comment, an xsd:dateTime (XML Schema
// Part 2, 3.2.7), the type every Office format writes it in: with its
// offset from UTC when it states one, zoned, else as its clock reads,
// fractions of a second allowed; a date alone reads as its midnight. A
// date that does not parse is none.
func CommentDate(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t, true
	}
	for _, layout := range []string{"2006-01-02T15:04:05.999999999", "2006-01-02"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, false
		}
	}
	return time.Time{}, false
}
