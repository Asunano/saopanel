package cron

import (
	"strings"
	"testing"
	"time"
)

func at(s string) time.Time {
	layout := "2006-01-02 15:04"
	if len(s) == 19 {
		layout = "2006-01-02 15:04:05"
	}
	t, err := time.ParseInLocation(layout, s, time.UTC)
	if err != nil {
		panic(err)
	}
	return t
}

// TestParseAcceptsTheUsualShapes: the expressions people actually type.
func TestParseAcceptsTheUsualShapes(t *testing.T) {
	good := []string{
		"* * * * *",
		"*/5 * * * *",
		"0 3 * * *",
		"30 2 * * 1-5",
		"0 0 1 * *",
		"0 0 1 JAN *",
		"15,45 * * * *",
		"0 0 * * 7",
		"0 22 * * mon-fri",
		"5/15 * * * *",
	}
	for _, expr := range good {
		if _, err := Parse(expr); err != nil {
			t.Fatalf("%q: %v", expr, err)
		}
	}
}

// TestParseRejectsZeroStepInTheMinuteField: "*/0" cannot mean "every 0 minutes".
//
// The message names the field, because "invalid expression" sends the user back
// to the docs while "field 1 (minute): step must be at least 1" does not.
func TestParseRejectsZeroStep(t *testing.T) {
	_, err := Parse("*/0 * * * *")
	if err == nil {
		t.Fatal("*/0 was accepted")
	}
	var inv *ErrInvalid
	if !asInvalid(err, &inv) {
		t.Fatalf("error is not an ErrInvalid: %v", err)
	}
	if inv.Field != 1 || inv.What != "minute" {
		t.Fatalf("error names field %d (%s), want 1 (minute)", inv.Field, inv.What)
	}
	if !strings.Contains(err.Error(), "step must be at least 1") {
		t.Fatalf("message = %q", err.Error())
	}
	// The same rule applies to every field, not just the first.
	if _, err := Parse("0 * 1 * */0"); err == nil {
		t.Fatal("*/0 in day-of-week was accepted")
	}
}

// TestParseRejectsOutOfRangeAndShape: numbers outside the field, backwards
// ranges, and the wrong number of fields.
func TestParseRejectsOutOfRangeAndShape(t *testing.T) {
	bad := map[string]string{
		"60 * * * *":     "minute 60",
		"* 24 * * *":     "hour 24",
		"0 0 32 * *":     "day 32",
		"0 0 * 13 *":     "month 13",
		"0 0 * * 8":      "dow 8",
		"5-1 * * * *":    "backwards",
		"* * * *":        "4 fields",
		"* * * * * *":    "6 fields",
		"a * * * *":      "not a number",
		"*/x * * * *":    "not a number",
		"0 0 * * sunday": "not a name",
	}
	for expr, why := range bad {
		if _, err := Parse(expr); err == nil {
			t.Fatalf("%q (%s) was accepted", expr, why)
		}
	}
}

// TestNextEveryMinute: the acceptance case - a one-minute task must have a next
// run one minute out, not two and not none.
func TestNextEveryMinute(t *testing.T) {
	s, err := Parse("* * * * *")
	if err != nil {
		t.Fatal(err)
	}
	now := at("2026-11-20 10:00:30")
	next, ok := s.Next(now)
	if !ok {
		t.Fatal("no next run")
	}
	if want := at("2026-11-20 10:01"); !next.Equal(want) {
		t.Fatalf("next = %s, want %s", next, want)
	}
	if !s.EveryMinute() {
		t.Fatal("EveryMinute said no")
	}
}

// TestNextHandlesTheDayAndMonthFields: the classic combinations.
func TestNextHandlesTheDayAndMonthFields(t *testing.T) {
	cases := []struct{ expr, from, want string }{
		{"0 3 * * *", "2026-11-20 10:00", "2026-11-21 03:00"},
		{"30 2 * * 1-5", "2026-11-20 10:00", "2026-11-23 02:30"}, // Friday 20th → Monday 23rd
		{"0 0 1 * *", "2026-11-20 10:00", "2026-12-01 00:00"},
		{"*/5 * * * *", "2026-11-20 10:03", "2026-11-20 10:05"},
		{"0 0 * * 0", "2026-11-20 10:00", "2026-11-22 00:00"},
		{"0 0 29 2 *", "2026-11-20 10:00", "2028-02-29 00:00"},
	}
	for _, c := range cases {
		s, err := Parse(c.expr)
		if err != nil {
			t.Fatalf("%q: %v", c.expr, err)
		}
		next, ok := s.Next(at(c.from))
		if !ok {
			t.Fatalf("%q: no next run", c.expr)
		}
		if want := at(c.want); !next.Equal(want) {
			t.Fatalf("%q from %s: next = %s, want %s", c.expr, c.from, next, want)
		}
	}
}

// TestBothDayFieldsRestrictedMeansEither: Vixie cron's rule, which surprises
// people who assume AND.
func TestBothDayFieldsRestrictedMeansEither(t *testing.T) {
	s, err := Parse("0 0 1 * 1") // the 1st, or any Monday
	if err != nil {
		t.Fatal(err)
	}
	if !s.Matches(at("2026-12-01 00:00")) { // a Tuesday the 1st
		t.Fatal("the first of the month did not match")
	}
	if !s.Matches(at("2026-11-23 00:00")) { // a Monday the 23rd
		t.Fatal("a Monday did not match")
	}
	if s.Matches(at("2026-11-24 00:00")) { // a Tuesday the 24th
		t.Fatal("a Tuesday that is not the 1st matched")
	}
}

// TestMatchesIsMinuteExact: Matches is what the scheduler's tick uses.
func TestMatchesIsMinuteExact(t *testing.T) {
	s, err := Parse("0 12 * * *")
	if err != nil {
		t.Fatal(err)
	}
	if !s.Matches(at("2026-11-20 12:00")) {
		t.Fatal("noon did not match")
	}
	if s.Matches(at("2026-11-20 12:01")) {
		t.Fatal("12:01 matched")
	}
}

func asInvalid(err error, out **ErrInvalid) bool {
	for err != nil {
		if e, ok := err.(*ErrInvalid); ok {
			*out = e
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// TestMacrosExpand: the shorthand forms the spec lists, plus @every, which has no
// five-field spelling at all.
func TestMacrosExpand(t *testing.T) {
	cases := map[string]string{
		"@hourly":  "0 * * * *",
		"@daily":   "0 0 * * *",
		"@weekly":  "0 0 * * 0",
		"@monthly": "0 0 1 * *",
		"@yearly":  "0 0 1 1 *",
	}
	for macro, want := range cases {
		got, err := Parse(macro)
		if err != nil {
			t.Fatalf("%s: %v", macro, err)
		}
		ref, err := Parse(want)
		if err != nil {
			t.Fatal(err)
		}
		if got.Minute != ref.Minute || got.Hour != ref.Hour || got.DOM != ref.DOM ||
			got.Month != ref.Month || got.DOW != ref.DOW {
			t.Fatalf("%s expanded differently from %q", macro, want)
		}
		if got.Expr != macro {
			t.Fatalf("%s: Expr = %q, want the macro as typed", macro, got.Expr)
		}
	}

	boot, err := Parse("@reboot")
	if err != nil || !boot.Reboot {
		t.Fatalf("@reboot: %v reboot=%v", err, boot.Reboot)
	}
	if _, ok := boot.Next(at("2026-11-20 10:00")); ok {
		t.Fatal("@reboot produced a clock time")
	}

	every, err := Parse("@every 90s")
	if err != nil {
		t.Fatalf("@every: %v", err)
	}
	if every.Interval != 90*time.Second {
		t.Fatalf("interval = %v", every.Interval)
	}
	next, ok := every.Next(at("2026-11-20 10:00:20"))
	if !ok || !next.After(at("2026-11-20 10:00:20")) {
		t.Fatalf("next = %v ok=%v", next, ok)
	}
	for _, bad := range []string{"@every 10s", "@every nonsense", "@nope", "@every"} {
		if _, err := Parse(bad); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
}
