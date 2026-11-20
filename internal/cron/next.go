package cron

import "time"

// Next returns the first run strictly after t, computed in t's location.
//
// Minute granularity, like the expression: the answer is always t truncated to
// the minute plus at least one minute. Searching is bounded at five years, which
// covers "29 February" — the only expression whose gap is measured in years.
func (s Schedule) Next(t time.Time) (time.Time, bool) {
	if s.Interval > 0 {
		return t.Truncate(time.Minute).Add(s.Interval), true
	}
	if s.Reboot || s.Minute == 0 {
		return time.Time{}, false
	}
	cur := t.Truncate(time.Minute).Add(time.Minute)
	limit := cur.AddDate(5, 0, 0)
	for cur.Before(limit) {
		if s.matchesDay(cur) {
			if next, ok := s.nextTimeOfDay(cur); ok {
				return next, true
			}
		}
		// Jump to the next day rather than walking 1440 minutes: a monthly task
		// would otherwise cost a full day of iterations every time.
		cur = time.Date(cur.Year(), cur.Month(), cur.Day(), 0, 0, 0, 0, cur.Location()).AddDate(0, 0, 1)
	}
	return time.Time{}, false
}

// nextTimeOfDay finds the first matching hour/minute at or after cur, on the same
// day, if there is one.
func (s Schedule) nextTimeOfDay(cur time.Time) (time.Time, bool) {
	for h := cur.Hour(); h < 24; h++ {
		if s.Hour&(1<<uint(h)) == 0 {
			continue
		}
		startMin := 0
		if h == cur.Hour() {
			startMin = cur.Minute()
		}
		for m := startMin; m < 60; m++ {
			if s.Minute&(1<<uint(m)) != 0 {
				return time.Date(cur.Year(), cur.Month(), cur.Day(), h, m, 0, 0, cur.Location()), true
			}
		}
	}
	return time.Time{}, false
}

// matchesDay applies the month, day-of-month and day-of-week fields.
func (s Schedule) matchesDay(t time.Time) bool {
	if s.Month&(1<<uint(int(t.Month()))) == 0 {
		return false
	}
	domOK := s.DOM&(1<<uint(t.Day())) != 0
	dowOK := s.DOW&(1<<uint(int(t.Weekday()))) != 0
	switch {
	case s.domStar && s.dowStar:
		return true
	case s.domStar:
		return dowOK
	case s.dowStar:
		return domOK
	default:
		// Both restricted: either one matching is enough, per Vixie cron.
		return domOK || dowOK
	}
}

// Matches reports whether the expression fires at exactly t (to the minute).
func (s Schedule) Matches(t time.Time) bool {
	if s.Minute&(1<<uint(t.Minute())) == 0 || s.Hour&(1<<uint(t.Hour())) == 0 {
		return false
	}
	return s.matchesDay(t)
}

// EveryMinute is the expression of a task that runs once a minute; the scheduler
// uses it to describe "no schedule" without a second representation.
func (s Schedule) EveryMinute() bool {
	return s.Minute == fullMask(0, 59) && s.Hour == fullMask(0, 23) &&
		s.domStar && s.dowStar && s.Month == fullMask(1, 12)
}

func fullMask(lo, hi int) uint64 {
	var m uint64
	for v := lo; v <= hi; v++ {
		m |= 1 << uint(v)
	}
	return m
}
