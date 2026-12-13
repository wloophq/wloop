package task

import "time"

// ParseDeadline reads an item's deadline: RFC 3339 as is, "YYYY-MM-DD" as 18:00 that day in loc, anything else none.
func ParseDeadline(s string, loc *time.Location) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	if d, err := time.ParseInLocation(time.DateOnly, s, loc); err == nil {
		return d.Add(18 * time.Hour), true
	}
	return time.Time{}, false
}

// ParseDue reads an item's deadline as a task's due: RFC 3339 as is, "YYYY-MM-DD" as that day's midnight in loc,
// as a date property holds a date; anything else none.
func ParseDue(s string, loc *time.Location) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	if d, err := time.ParseInLocation(time.DateOnly, s, loc); err == nil {
		return d, true
	}
	return time.Time{}, false
}

// OverdueFrom is when a task due at due turns overdue: for a date, a midnight in loc, the end of that day, so the
// whole day is its due; else due itself. Zero when due is.
func OverdueFrom(due time.Time, loc *time.Location) time.Time {
	d := due.In(loc)
	if due.IsZero() || d.Hour() != 0 || d.Minute() != 0 || d.Second() != 0 || d.Nanosecond() != 0 {
		return due
	}
	return time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, loc)
}
