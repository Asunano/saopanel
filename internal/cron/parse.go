// Package cron parses five-field cron expressions and computes the next run.
//
// It is deliberately the classic five fields (minute hour day-of-month month
// day-of-week), no seconds and no @macros: the tasks this scheduler runs are
// "every N minutes" or "at 03:30", and a sixth field is a portability trap —
// vixie cron would read it as part of the command.
package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule is a parsed expression: one bitmask per field, plus the flags that
// decide how day-of-month and day-of-week combine.
//
// The classic rule, from Vixie cron: when neither day field starts with '*', a
// day matches if *either* matches. When one is unrestricted, only the other
// counts. Getting this wrong makes "0 0 1 * 1" run on the first of the month and
// on Mondays, or on neither.
type Schedule struct {
	Minute uint64
	Hour   uint64
	DOM    uint64
	Month  uint64
	DOW    uint64

	domStar bool
	dowStar bool

	// Expr is what the user typed, kept for display and for rewriting crontab
	// lines without reformatting them.
	Expr string

	// Interval is set by "@every <duration>": a fixed gap between runs, which no
	// five-field expression can express.
	Interval time.Duration
	// Reboot marks "@reboot": run once when the scheduler starts.
	Reboot bool
}

// field describes one of the five positions.
type field struct {
	name  string
	min   int
	max   int
	names map[string]int
}

var (
	minutes = field{name: "minute", min: 0, max: 59}
	hours   = field{name: "hour", min: 0, max: 23}
	doms    = field{name: "day-of-month", min: 1, max: 31}
	months  = field{name: "month", min: 1, max: 12,
		names: map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
			"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}}
	dows = field{name: "day-of-week", min: 0, max: 7,
		names: map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}}
)

// ErrInvalid is the base of every parse error: the API reports it as a bad
// argument rather than an internal failure.
type ErrInvalid struct {
	Field int // 1-based, as the user counts the fields
	What  string
	Why   string
}

func (e *ErrInvalid) Error() string {
	return fmt.Sprintf("cron: field %d (%s): %s", e.Field, e.What, e.Why)
}

// Parse reads a five-field expression or one of the macros.
//
// The macros are vixie's plus @every, which is not: "every 90 seconds" has no
// five-field spelling, and it is the shape a panel's users reach for first.
func Parse(expr string) (Schedule, error) {
	trimmed := strings.TrimSpace(expr)
	if strings.HasPrefix(trimmed, "@") {
		return parseMacro(trimmed)
	}
	fields := strings.Fields(trimmed)
	if len(fields) != 5 {
		return Schedule{}, &ErrInvalid{Field: 0, What: "expression",
			Why: fmt.Sprintf("want 5 fields (minute hour day-of-month month day-of-week), got %d", len(fields))}
	}
	s := Schedule{Expr: strings.TrimSpace(expr)}
	var err error
	if s.Minute, err = parseField(fields[0], minutes, 1); err != nil {
		return Schedule{}, err
	}
	if s.Hour, err = parseField(fields[1], hours, 2); err != nil {
		return Schedule{}, err
	}
	if s.DOM, err = parseField(fields[2], doms, 3); err != nil {
		return Schedule{}, err
	}
	if s.Month, err = parseField(fields[3], months, 4); err != nil {
		return Schedule{}, err
	}
	if s.DOW, err = parseField(fields[4], dows, 5); err != nil {
		return Schedule{}, err
	}
	// Sunday can be written 0 or 7.
	if s.DOW&(1<<7) != 0 {
		s.DOW |= 1
		s.DOW &^= 1 << 7
	}
	s.domStar = strings.HasPrefix(fields[2], "*")
	s.dowStar = strings.HasPrefix(fields[4], "*")
	return s, nil
}

// parseMacro expands the shorthand forms.
func parseMacro(expr string) (Schedule, error) {
	lower := strings.ToLower(expr)
	if strings.HasPrefix(lower, "@every") {
		spec := strings.TrimSpace(lower[len("@every"):])
		d, err := time.ParseDuration(spec)
		if err != nil || d < time.Minute {
			return Schedule{}, &ErrInvalid{Field: 0, What: "@every",
				Why: "want a duration of at least 1m, got " + spec}
		}
		s, err := Parse("* * * * *")
		if err != nil {
			return Schedule{}, err
		}
		s.Interval = d
		s.Expr = expr
		return s, nil
	}
	table := map[string]string{
		"@hourly":   "0 * * * *",
		"@daily":    "0 0 * * *",
		"@midnight": "0 0 * * *",
		"@weekly":   "0 0 * * 0",
		"@monthly":  "0 0 1 * *",
		"@yearly":   "0 0 1 1 *",
		"@annually": "0 0 1 1 *",
	}
	if lower == "@reboot" {
		s, err := Parse("* * * * *")
		if err != nil {
			return Schedule{}, err
		}
		s.Reboot = true
		s.Expr = expr
		return s, nil
	}
	fields, ok := table[lower]
	if !ok {
		return Schedule{}, &ErrInvalid{Field: 0, What: "macro",
			Why: "unknown macro " + expr + " (have @reboot, @hourly, @daily, @weekly, @monthly, @yearly, @every <dur>)"}
	}
	s, err := Parse(fields)
	if err != nil {
		return Schedule{}, err
	}
	s.Expr = expr
	return s, nil
}

// parseField turns one field into a bitmask.
func parseField(raw string, f field, pos int) (uint64, error) {
	var mask uint64
	if raw == "" {
		return 0, &ErrInvalid{Field: pos, What: f.name, Why: "empty"}
	}
	for _, part := range strings.Split(raw, ",") {
		bits, err := parsePart(part, f, pos)
		if err != nil {
			return 0, err
		}
		mask |= bits
	}
	if mask == 0 {
		return 0, &ErrInvalid{Field: pos, What: f.name, Why: "matches nothing"}
	}
	return mask, nil
}

// parsePart handles one comma-separated element: "*", "5", "1-10", with an
// optional "/n" step on the last two.
func parsePart(part string, f field, pos int) (uint64, error) {
	step := 1
	body := part
	if i := strings.IndexByte(part, '/'); i >= 0 {
		body = part[:i]
		n, err := strconv.Atoi(part[i+1:])
		if err != nil {
			return 0, &ErrInvalid{Field: pos, What: f.name, Why: "step is not a number: " + part[i+1:]}
		}
		if n < 1 {
			// "*/0" is the one people type: it cannot mean "every 0 minutes".
			return 0, &ErrInvalid{Field: pos, What: f.name, Why: "step must be at least 1, got " + part[i+1:]}
		}
		step = n
	}

	lo, hi := f.min, f.max
	switch {
	case body == "*":
		// full range
	case strings.Contains(body, "-"):
		a, b, ok := strings.Cut(body, "-")
		if !ok {
			return 0, &ErrInvalid{Field: pos, What: f.name, Why: "bad range: " + part}
		}
		var err error
		if lo, err = fieldValue(a, f, pos); err != nil {
			return 0, err
		}
		if hi, err = fieldValue(b, f, pos); err != nil {
			return 0, err
		}
		if lo > hi {
			return 0, &ErrInvalid{Field: pos, What: f.name, Why: "range runs backwards: " + part}
		}
	default:
		v, err := fieldValue(body, f, pos)
		if err != nil {
			return 0, err
		}
		lo, hi = v, v
		if step > 1 {
			// "5/15" means "from 5 to the end of the field, every 15".
			hi = f.max
		}
	}

	var mask uint64
	for v := lo; v <= hi; v += step {
		mask |= 1 << uint(v)
	}
	return mask, nil
}

// fieldValue parses a number or a three-letter name.
func fieldValue(raw string, f field, pos int) (int, error) {
	if raw == "" {
		return 0, &ErrInvalid{Field: pos, What: f.name, Why: "missing value"}
	}
	if f.names != nil {
		if v, ok := f.names[strings.ToLower(raw)]; ok {
			return v, nil
		}
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, &ErrInvalid{Field: pos, What: f.name, Why: "not a number or name: " + raw}
	}
	if f.name == "day-of-week" && v == 7 {
		return v, nil // 7 is Sunday, folded into 0 by Parse
	}
	if v < f.min || v > f.max {
		return 0, &ErrInvalid{Field: pos, What: f.name,
			Why: fmt.Sprintf("%d is outside %d-%d", v, f.min, f.max)}
	}
	return v, nil
}
