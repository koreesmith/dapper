// Package lifecycle holds the date rules for end dates: when an account or a group membership ends.
//
// An end date is a calendar day, the last day the account or membership is in force. Days are counted in UTC, the same
// way Linux counts the days in shadowExpire, where an account is expired from the day the value names. So an account
// that ends on the 15th is stored as the 16th, and is suspended by the first check on or after the 16th (UTC).
package lifecycle

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Layout is how a date is written: 2027-01-31.
const Layout = "2006-01-02"

// MaxYears is how far ahead an end date may be, so a typo such as 20277 can't be saved.
const MaxYears = 50

// ReminderDays is how many days before the end date the reminder is sent.
const ReminderDays = 7

// Date reads a date written 2027-01-31. The result is midnight UTC.
func Date(s string) (time.Time, error) {
	t, err := time.ParseInLocation(Layout, strings.TrimSpace(s), time.UTC)
	if err != nil {
		return time.Time{}, errors.New("Write the date as year-month-day, such as 2027-01-31.")
	}
	return t, nil
}

// Today is the current day in UTC, at midnight.
func Today(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Check says whether an end date can be saved: a real date, not before today, not absurdly far away.
func Check(end, now time.Time) error {
	today := Today(now)
	if end.Before(today) {
		return errors.New("That date has already passed. Choose today or a later day.")
	}
	if end.After(today.AddDate(MaxYears, 0, 0)) {
		return errors.New("That date is too far away to be right. Check the year.")
	}
	return nil
}

// ToShadow is the value of shadowExpire for an account whose last day is end: the number of days since 1 January 1970
// to the day after it.
func ToShadow(end time.Time) string {
	return strconv.FormatInt(Today(end).AddDate(0, 0, 1).Unix()/86400, 10)
}

// FromShadow reads shadowExpire. Zero, negative and unreadable values mean the account has no end date.
func FromShadow(v string) (time.Time, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n <= 0 || n > 2_000_000 {
		return time.Time{}, false
	}
	return time.Unix(n*86400, 0).UTC().AddDate(0, 0, -1), true
}

// Ended reports whether the last day has passed.
func Ended(end, now time.Time) bool { return Today(now).After(Today(end)) }

// DaysLeft is how many days remain after today (0 on the last day, negative once it has passed).
func DaysLeft(end, now time.Time) int {
	return int(Today(end).Sub(Today(now)).Hours() / 24)
}

// Due reports whether the reminder should go out now: within ReminderDays of the end date and not yet past it.
func Due(end, now time.Time) bool {
	d := DaysLeft(end, now)
	return d >= 0 && d <= ReminderDays
}

// A membership end date is kept on the group as the value "2027-01-31 ann": the date, a space, and the member's uid.
// The uid rather than the entry's name, so moving or suspending a person doesn't lose it.

var uidRE = regexp.MustCompile(`^[^\s\x00-\x1f]{1,128}$`)

// MemberValue writes one membership end date.
func MemberValue(end time.Time, uid string) string { return end.UTC().Format(Layout) + " " + uid }

// ParseMember reads a stored value; ok is false for anything that isn't one.
func ParseMember(v string) (end time.Time, uid string, ok bool) {
	d, u, found := strings.Cut(strings.TrimSpace(v), " ")
	if !found || !uidRE.MatchString(u) {
		return time.Time{}, "", false
	}
	t, err := Date(d)
	if err != nil {
		return time.Time{}, "", false
	}
	return t, u, true
}
