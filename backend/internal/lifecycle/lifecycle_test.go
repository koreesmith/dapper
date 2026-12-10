package lifecycle

import (
	"testing"
	"time"
)

func day(s string) time.Time { t, _ := Date(s); return t }

func TestShadowRoundTrip(t *testing.T) {
	for _, s := range []string{"1970-01-01", "2026-12-10", "2027-01-31", "2028-02-29", "2099-12-31"} {
		v := ToShadow(day(s))
		back, ok := FromShadow(v)
		if !ok || back.Format(Layout) != s {
			t.Errorf("%s -> %s -> %v %v", s, v, back, ok)
		}
	}
	// the last day itself is still valid: shadowExpire names the first invalid day
	if got := ToShadow(day("1970-01-01")); got != "1" {
		t.Errorf("an account ending on the first day of 1970 is stored as day 1, got %s", got)
	}
}

func TestShadowValuesThatMeanNoEndDate(t *testing.T) {
	for _, v := range []string{"", "0", "-1", "abc", "99999", "99999999999"} {
		if v == "99999" { // 99999 is a real (far future) number of days: about 2243, so it is a date, not "never"
			continue
		}
		if _, ok := FromShadow(v); ok {
			t.Errorf("%q should mean no end date", v)
		}
	}
}

func TestEndedAndDaysLeftUseUTCDays(t *testing.T) {
	end := day("2027-01-15")
	cases := []struct {
		now   string
		ended bool
		left  int
	}{
		{"2027-01-08T10:00:00Z", false, 7}, {"2027-01-15T00:00:00Z", false, 0}, {"2027-01-15T23:59:59Z", false, 0},
		{"2027-01-16T00:00:00Z", true, -1}, {"2027-03-01T12:00:00Z", true, -45},
	}
	for _, c := range cases {
		now, _ := time.Parse(time.RFC3339, c.now)
		if Ended(end, now) != c.ended || DaysLeft(end, now) != c.left {
			t.Errorf("%s: ended=%v left=%d", c.now, Ended(end, now), DaysLeft(end, now))
		}
	}
	// a time zone must not move the day
	ny, _ := time.LoadLocation("America/New_York")
	late := time.Date(2027, 1, 15, 22, 0, 0, 0, ny) // already the 16th in UTC
	if !Ended(end, late) {
		t.Error("days are counted in UTC")
	}
}

func TestDue(t *testing.T) {
	end := day("2027-01-15")
	for now, want := range map[string]bool{"2027-01-07": false, "2027-01-08": true, "2027-01-15": true, "2027-01-16": false} {
		n, _ := time.Parse(Layout, now)
		if Due(end, n) != want {
			t.Errorf("%s: want %v", now, want)
		}
	}
}

func TestCheck(t *testing.T) {
	now, _ := time.Parse(time.RFC3339, "2026-12-10T08:00:00Z")
	if err := Check(day("2026-12-10"), now); err != nil {
		t.Errorf("today is fine: %v", err)
	}
	if Check(day("2026-12-09"), now) == nil || Check(day("2090-01-01"), now) == nil {
		t.Error("the past and the far future must be refused")
	}
	if _, err := Date("31/01/2027"); err == nil {
		t.Error("only year-month-day is accepted")
	}
}

func TestMemberValues(t *testing.T) {
	v := MemberValue(day("2027-01-31"), "ann")
	if v != "2027-01-31 ann" {
		t.Fatal(v)
	}
	end, uid, ok := ParseMember(v)
	if !ok || uid != "ann" || end.Format(Layout) != "2027-01-31" {
		t.Errorf("%v %v %v", end, uid, ok)
	}
	for _, bad := range []string{"", "2027-01-31", "soon ann", "2027-01-31 ", "2027-13-01 ann", "2027-01-31 a b"} {
		if _, _, ok := ParseMember(bad); ok {
			t.Errorf("%q should not parse", bad)
		}
	}
}
