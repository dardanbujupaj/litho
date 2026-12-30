package sheet

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/models"
)

// maxDatePart caps the size of the year, the month and the day of a date, and
// maxDateMonths the months EDATE and EOMONTH move by: past them the result is an
// error. Anti-DoS guard, not spec-mandated: it keeps the date arithmetic within
// an int, and no date a document means lies 10,000 years away.
const (
	maxDatePart   = 1_000_000
	maxDateMonths = 10_000 * 12
)

// dateFunctionOf returns the function of dates fn names, one without compute
// for another name. DAY, MONTH, YEAR and WEEKDAY are [fparser.dateFunction]'s.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 prints the results of DATE and TIME in
//     a General cell as a date and a time, and those of EDATE, EOMONTH and
//     WORKDAY as numbers.
func dateFunctionOf(fn string) function {
	switch fn {
	case "DATE":
		return function{3, 3, func(a *arguments) fval {
			y, m, d := a.whole(0, 0), a.whole(1, 0), a.whole(2, 0)
			switch excel := a.e.doc.ExcelRules; {
			case y < 0:
				return a.fail(errNum)
			case excel && y < 1900:
				y += 1900
			case !excel && y < 30:
				y += 2000
			case !excel && y < 100:
				y += 1900
			}
			v := a.day(y, m, d)
			v.format = numfmt.Code(a.locale(), numfmt.CodeDateDDMMYYYY)
			return v
		}}
	case "TIME":
		return function{3, 3, func(a *arguments) fval {
			s := float64(a.whole(0, 0)*3600) + float64(a.whole(1, 0)*60) + a.whole(2, 0)
			if s < 0 {
				return a.fail(errNum)
			}
			v := numberValue(math.Mod(s, 86400) / 86400)
			v.format = numfmt.Code(a.locale(), numfmt.CodeTimeHHMMSSAMPM)
			return v
		}}
	case "EDATE", "EOMONTH":
		return function{2, 2, func(a *arguments) fval {
			y, m, d := a.date(0)
			months := a.whole(1, 0)
			if math.Abs(months) > maxDateMonths {
				return a.fail(errNum)
			}
			m += time.Month(int(months)) // fits int: checked above
			if last := monthDays(y, m); fn == "EOMONTH" || d > last {
				d = last
			}
			return a.day(float64(y), float64(m), float64(d))
		}}
	case "DAYS":
		return function{2, 2, func(a *arguments) fval { return numberValue(math.Floor(a.number(0, 0)) - math.Floor(a.number(1, 0))) }}
	case "DAYS360":
		return function{2, 3, func(a *arguments) fval { return numberValue(a.days360(a.truth(2, false))) }}
	case "YEARFRAC":
		return function{2, 3, (*arguments).yearFraction}
	case "DATEDIF":
		return function{3, 3, (*arguments).dateDifference}
	case "WEEKNUM", "ISOWEEKNUM":
		return function{1, 2, func(a *arguments) fval {
			if fn == "ISOWEEKNUM" && len(a.list) > 1 {
				a.refused = true
			}
			return a.week(fn == "ISOWEEKNUM")
		}}
	}
	return function{}
}

// locale returns the locale whose formats dates and times take.
func (a *arguments) locale() models.Locale { return a.e.formatLocale() }

// monthDays returns the number of days of the month m of the year y, which may
// be past December or before January.
func monthDays(y int, m time.Month) int { return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day() }

// date returns the date of the serial number the argument i gives, an error
// for one past those the application knows.
func (a *arguments) date(i int) (int, time.Month, int) {
	x, excel := a.number(i, 0), a.e.doc.ExcelRules
	if !excel && x < 0 || excel && (x < 0 || x >= maxSerialDay+1) {
		a.fail(errNum)
		return 1900, time.January, 1
	}
	y, m, d, _, ok := numfmt.CalendarDay(x, excel)
	if !ok {
		a.fail(errNum)
		return 1900, time.January, 1
	}
	return y, m, d
}

// day returns the serial number of a date, whose month and day may lie past
// their year and month.
func (a *arguments) day(y, m, d float64) fval {
	if max(math.Abs(y), math.Abs(m), math.Abs(d)) > maxDatePart {
		return a.fail(errNum)
	}
	n := float64((time.Date(int(y), time.Month(int(m)), 1, 0, 0, 0, 0, time.UTC).Unix()-nullDate.Unix())/86400) + d - 1 // fit int: checked above
	if a.e.doc.ExcelRules {
		if y == 1900 && m < 3 {
			// Excel counts February 29, 1900, which was not.
			n--
		}
		if n < 0 || n > maxSerialDay {
			return a.fail(errNum)
		}
	}
	return numberValue(n)
}

// days360 returns the days from the first argument to the second in months of
// 30 days, as the American rule counts them or, for european, the European.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes 60 from 2024-01-31 to
//     2024-03-31 by both rules, 30 from 2024-02-29 to 2024-03-31, 183 from
//     2024-02-28 to 2024-08-31, and 1 for YEARFRAC of 2024-02-29 and
//     2025-02-28.
func (a *arguments) days360(european bool) float64 {
	y1, m1, d1 := a.date(0)
	y2, m2, d2 := a.date(1)
	if european {
		d1, d2 = min(d1, 30), min(d2, 30)
	} else {
		if d1 >= 30 || d1 == monthDays(y1, m1) {
			d1 = 30
		}
		if d2 == 31 && d1 == 30 {
			d2 = 30
		}
	}
	return float64((y2-y1)*360 + (int(m2)-int(m1))*30 + d2 - d1)
}

// yearFraction computes YEARFRAC, but for its basis 1, the days of the years
// themselves.
func (a *arguments) yearFraction() fval {
	from, to := math.Floor(a.number(0, 0)), math.Floor(a.number(1, 0))
	if from > to {
		a.list = append([]fval{a.list[1], a.list[0]}, a.list[2:]...)
		from, to = to, from
	}
	switch a.whole(2, 0) {
	case 0:
		y1, m1, d1 := a.date(0)
		y2, m2, d2 := a.date(1)
		days := a.days360(false)
		if m1 == time.February && m2 == time.February && d1 == monthDays(y1, m1) && d2 == monthDays(y2, m2) {
			days = float64((y2 - y1) * 360)
		}
		return numberValue(days / 360)
	case 1:
		a.refused = true
		return fval{}
	case 2:
		return numberValue((to - from) / 360)
	case 3:
		return numberValue((to - from) / 365)
	case 4:
		return numberValue(a.days360(true) / 360)
	}
	return a.fail(errNum)
}

// dateDifference computes DATEDIF: the whole years, months or days between two
// dates, or the months past the years, and the days past the years or months.
func (a *arguments) dateDifference() fval {
	y1, m1, d1 := a.date(0)
	y2, m2, d2 := a.date(1)
	unit := strings.ToUpper(a.text(2))
	if math.Floor(a.number(0, 0)) > math.Floor(a.number(1, 0)) {
		return a.fail(errNum)
	}
	months := (y2-y1)*12 + int(m2) - int(m1)
	if d2 < d1 {
		months--
	}
	// since is the days from the day d1 of the month m of the year y.
	since := func(y int, m time.Month) fval {
		return numberValue(float64((time.Date(y2, m2, d2, 0, 0, 0, 0, time.UTC).Unix() - time.Date(y, m, d1, 0, 0, 0, 0, time.UTC).Unix()) / 86400))
	}
	switch unit {
	case "Y":
		return numberValue(float64(months / 12))
	case "M":
		return numberValue(float64(months))
	case "D":
		return numberValue(math.Floor(a.number(1, 0)) - math.Floor(a.number(0, 0)))
	case "YM":
		return numberValue(float64(months % 12))
	case "MD":
		if d2 < d1 {
			return since(y2, m2-1)
		}
		return numberValue(float64(d2 - d1))
	case "YD":
		if m2 < m1 || m2 == m1 && d2 < d1 {
			return since(y2-1, m1)
		}
		return since(y2, m1)
	}
	return a.fail(errNum)
}

// week computes WEEKNUM, the week that holds January 1 being the first and
// starting on Sunday or on the day the second argument names, or the week of
// ISO 8601.
//
// # Corpus evidence
//
//   - probe, ods: LibreOffice 26.8.3.1 computes 52 for WEEKNUM(44927;150), as
//     for 21, and 1 for WEEKNUM(44927;1), 1 January 2023 being a Sunday.
func (a *arguments) week(iso bool) fval {
	y, m, d := a.date(0)
	day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	kind := a.whole(1, 1)
	first := 0.0
	switch {
	case iso || kind == 21 || kind == 150 && !a.e.doc.ExcelRules:
		_, n := day.ISOWeek()
		return numberValue(float64(n))
	case kind == 1 || kind == 17:
	case kind == 2:
		first = 1
	case kind >= 11 && kind < 17:
		first = kind - 10
	default:
		return a.fail(errNum)
	}
	if days := time.Date(y, time.December, 31, 0, 0, 0, 0, time.UTC); !a.e.doc.ExcelRules {
		// The week that holds the first day of a year is its first to Calc.
		if left := days.YearDay() - day.YearDay(); left+(int(day.Weekday())-int(first)+7)%7 < 6 { // fits int: at most 6
			return numberValue(1)
		}
	}
	before := (int(time.Date(y, time.January, 1, 0, 0, 0, 0, time.UTC).Weekday()) - int(first) + 7) % 7 // fits int: at most 6
	return numberValue(float64((day.YearDay()-1+before)/7 + 1))
}

// workdays returns the number of days from Monday to Friday among the serial
// numbers from 1, a Sunday, to n.
func workdays(n int) int { return n/7*5 + max(min(n%7, 6)-1, 0) }

// workday returns the serial number of the nth day of [workdays].
func workday(n int) int { return (n-1)/5*7 + (n-1)%5 + 2 }

// workdayFunction computes NETWORKDAYS, the days from Monday to Friday between
// two dates, and WORKDAY, the date a number of them after another, without the
// holidays of the third argument; false for arguments it does not read.
//
// # Corpus evidence
//
//   - probe, xlsx: LibreOffice 26.8.3.1 computes 23 for the days of January
//     2024, -23 backwards, and 45307 for 10 days before 2024-01-31 with a
//     holiday on 2024-01-22.
func (p *fparser) workdayFunction(fn string, args []fval) (fval, bool) {
	if len(args) < 2 || len(args) > 3 {
		return fval{}, false
	}
	a := &arguments{e: p.e, list: args[:2]}
	from, n := a.whole(0, 0), a.whole(1, 0)
	if from < 0 || from > maxSerialDay || math.Abs(n) > maxSerialDay || fn == "NETWORKDAYS" && n < 0 {
		a.fail(errNum)
	}
	var holidays []float64
	if len(args) == 3 {
		l := p.numbers(args[2:], numbersOf{})
		defer p.e.free(&l)
		if p.e.deep != nil {
			return fval{}, false
		}
		if l.failed != nil && a.failed == nil {
			a.failed = l.failed
		}
		holidays = l.nums[:0]
		for _, h := range l.nums {
			if d := math.Floor(h); d > 0 && d <= maxSerialDay && workdays(int(d)) > workdays(int(d)-1) { // fit int: within maxSerialDay
				holidays = append(holidays, d)
			}
		}
		slices.Sort(holidays)
		holidays = slices.Compact(holidays)
		p.e.passed(len(holidays))
	}
	switch {
	case a.refused:
		return fval{}, false
	case a.failed != nil:
		return fval{v: *a.failed}, true
	}
	day, other := int(from), int(n) // fit int: within maxSerialDay
	if fn == "NETWORKDAYS" {
		lo, hi := min(day, other), max(day, other)
		count := workdays(hi) - workdays(max(lo, 1)-1)
		for _, h := range holidays {
			if h >= float64(lo) && h <= float64(hi) {
				count--
			}
		}
		if other < day {
			count = -count
		}
		return numberValue(float64(count)), true
	}
	switch {
	case other > 0:
		rank := workdays(day) + other
		for _, h := range holidays {
			if h > float64(day) && h <= float64(workday(rank)) {
				rank++
			}
		}
		day = workday(rank)
	case other < 0:
		rank := workdays(max(day, 1)-1) + other + 1
		for _, h := range slices.Backward(holidays) {
			if rank > 0 && h < float64(day) && h >= float64(workday(rank)) {
				rank--
			}
		}
		if rank < 1 {
			return errorValue(errNum), true
		}
		day = workday(rank)
	}
	return numberValue(float64(day)), true
}
