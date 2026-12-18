// Package age holds shared calendar-age arithmetic used by milestone, checkup
// and guidance. It is pure Go: no database, no clock, no network.
package age

import "time"

// AddMonths adds calendar months using Go's AddDate rule. Month overflow is
// normalised by Go, so 2028-02-29 + 12 months is 2029-03-01.
func AddMonths(date time.Time, months int) time.Time {
	return date.AddDate(0, months, 0)
}

// LocalDate returns the calendar date of t in loc as midnight local time.
func LocalDate(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// CompletedMonths is the number of whole calendar months between two local
// dates, using the AddMonths boundary rule (as of the anniversary date the new
// month is complete; the day before it is still the previous month). A date
// before birth returns -1.
func CompletedMonths(birthDate, asOfDate time.Time) int {
	if asOfDate.Before(birthDate) {
		return -1
	}
	n := 0
	for !AddMonths(birthDate, n+1).After(asOfDate) {
		n++
		if n > 300 {
			break
		}
	}
	return n
}
