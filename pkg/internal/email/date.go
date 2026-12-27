package email

import (
	"strings"
	"time"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// months are the months of RFC 5322, 3.3, by their first three letters.
var months = map[string]time.Month{
	"jan": time.January, "feb": time.February, "mar": time.March, "apr": time.April,
	"may": time.May, "jun": time.June, "jul": time.July, "aug": time.August,
	"sep": time.September, "oct": time.October, "nov": time.November, "dec": time.December,
}

// zones are the offsets in hours of the named zones of RFC 5322, 4.3.
var zones = map[string]int{
	"ut": 0, "gmt": 0, "utc": 0, "z": 0,
	"est": -5, "edt": -4, "cst": -6, "cdt": -5, "mst": -7, "mdt": -6, "pst": -8, "pdt": -7,
}

// maxDateBytes caps the date read: a whole one with a comment has under 60.
// Anti-DoS guard, not spec-mandated.
const maxDateBytes = 256

// parseDate reads a Date field (RFC 5322, 3.3 and 4.3), and the variants
// old applications write: the month before the day, the year last, a
// 12-hour clock, a date of ISO 8601. noZone is set when it names no zone
// that is known, or "-0000", which says that it is not (3.3).
//
// It reads no zone from the machine, as the time package does for a zone
// abbreviation: the same date reads the same everywhere.
func parseDate(s string) (t time.Time, noZone, ok bool) {
	s = strings.TrimSpace(dropComments(prefix(s, maxDateBytes)))
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, false, true
	}
	day, year, hour, minute, second, offset := 0, -1, -1, 0, 0, 0
	month := time.Month(0)
	noZone = true
	for _, f := range strings.FieldsFunc(s, func(c rune) bool { return c == ' ' || c == ',' || c == '\t' }) {
		l := strings.ToLower(f)
		if d := strings.Split(f, "-"); len(d) == 3 && month == 0 {
			// 2026-03-03 and 3-Mar-2026.
			m, named := months[prefix(strings.ToLower(d[1]), 3)]
			if !named {
				n, _ := intconv.Atoi(d[1])
				m = time.Month(n)
			}
			a, errA := intconv.Atoi(d[0])
			b, errB := intconv.Atoi(d[2])
			if errA != nil || errB != nil {
				return time.Time{}, false, false
			}
			if len(d[0]) == 4 {
				a, b = b, a
			}
			day, month, year = a, m, b
			continue
		}
		switch n, err := intconv.Atoi(f); {
		case strings.Contains(f, ":") && hour < 0:
			var valid bool
			if hour, minute, second, valid = clock(f); !valid {
				return time.Time{}, false, false
			}
		case f[0] == '+' || f[0] == '-':
			if o, valid := zoneOffset(f); valid {
				offset, noZone = o, f == "-0000"
			}
		case err == nil && day == 0 && n >= 1 && n <= 31:
			day = n
		case err == nil && year < 0:
			year = n
		case err == nil:
			return time.Time{}, false, false
		case l == "pm" && hour >= 1 && hour < 12:
			hour += 12
		case l == "am" && hour == 12:
			hour = 0
		default:
			if m, named := months[prefix(l, 3)]; named && month == 0 {
				month = m
			} else if o, named := zones[l]; named && hour >= 0 {
				offset, noZone = o*3600, false
			}
		}
	}
	// RFC 5322, 4.3: a year of two or three digits.
	switch {
	case year >= 0 && year < 50:
		year += 2000
	case year >= 50 && year < 1000:
		year += 1900
	}
	if day < 1 || day > 31 || month < time.January || month > time.December || year < 1900 || year > 9999 || hour < 0 {
		return time.Time{}, false, false
	}
	zone := time.UTC
	if offset != 0 {
		zone = time.FixedZone("", offset)
	}
	t = time.Date(year, month, day, hour, minute, second, 0, zone)
	return t, noZone, t.Day() == day
}

// clock reads HH:MM or HH:MM:SS, seconds of a fraction or a leap second
// included.
func clock(s string) (hour, minute, second int, ok bool) {
	p := strings.Split(s, ":")
	if len(p) > 3 {
		return 0, 0, 0, false
	}
	var v [3]int
	for i, part := range p {
		part, _, _ = strings.Cut(part, ".")
		n, err := intconv.Atoi(part)
		if err != nil || n < 0 || n > 60 {
			return 0, 0, 0, false
		}
		v[i] = n
	}
	return v[0], v[1], min(v[2], 59), v[0] < 24 && v[1] < 60
}

// zoneOffset reads +HHMM, -HHMM or their forms with a colon, in seconds.
func zoneOffset(s string) (int, bool) {
	d := strings.ReplaceAll(s[1:], ":", "")
	n, err := intconv.Atoi(d)
	if err != nil || len(d) != 4 || n/100 > 14 || n%100 > 59 {
		return 0, false
	}
	n = (n/100*60 + n%100) * 60
	if s[0] == '-' {
		n = -n
	}
	return n, true
}

// prefix returns the first n bytes of s.
func prefix(s string, n int) string { return s[:min(n, len(s))] }

// dropComments returns s without its comments (RFC 5322, 3.2.2).
func dropComments(s string) string {
	for {
		i := strings.IndexByte(s, '(')
		if i < 0 {
			return s
		}
		s = s[:i] + " " + s[i+commentEnd(s[i:]):]
	}
}
