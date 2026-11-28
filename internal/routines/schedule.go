// Package routines owns the local calendar and its execution history.
package routines

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type schedule struct {
	interval                          time.Duration
	minute, hour, day, month, weekday field
}

type field struct {
	bits         uint64
	unrestricted bool
}

func (f field) has(n int) bool { return f.bits&(1<<n) != 0 }

func parseSchedule(s string) (schedule, error) {
	switch s {
	case "@hourly":
		s = "0 * * * *"
	case "@daily":
		s = "0 0 * * *"
	}
	parts := strings.Fields(s)
	if len(parts) == 2 && parts[0] == "@every" {
		d, err := time.ParseDuration(parts[1])
		if err != nil || d < time.Minute || d%time.Minute != 0 {
			return schedule{}, errors.New("Use a whole number of minutes after @every")
		}
		return schedule{interval: d}, nil
	}
	if len(parts) != 5 {
		return schedule{}, errors.New("Enter five cron fields or use @hourly, @daily or @every")
	}
	var spec schedule
	for i, v := range []struct {
		f         *field
		low, high int
		name      string
	}{
		{&spec.minute, 0, 59, "minute"},
		{&spec.hour, 0, 23, "hour"},
		{&spec.day, 1, 31, "day"},
		{&spec.month, 1, 12, "month"},
		{&spec.weekday, 0, 7, "weekday"},
	} {
		f, err := parseField(parts[i], v.low, v.high)
		if err != nil {
			return schedule{}, fmt.Errorf("Invalid %s field: %w", v.name, err)
		}
		*v.f = f
	}
	if spec.weekday.has(7) {
		spec.weekday.bits |= 1
	}
	spec.weekday.unrestricted = spec.weekday.bits&127 == 127
	return spec, nil
}

func number(s string) (int, error) {
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, errors.New("expected a number")
	}
	return strconv.Atoi(s)
}

func parseField(s string, low, high int) (field, error) {
	var f field
	for _, piece := range strings.Split(s, ",") {
		span, by, stepped := strings.Cut(piece, "/")
		step := 1
		if stepped {
			n, err := number(by)
			if err != nil || n < 1 || n > high-low+1 {
				return field{}, errors.New("step is outside the field range")
			}
			step = n
		}
		a, b := low, high
		if span != "*" {
			left, right, ranged := strings.Cut(span, "-")
			var err error
			a, err = number(left)
			if err != nil {
				return field{}, err
			}
			if ranged {
				b, err = number(right)
				if err != nil {
					return field{}, err
				}
			} else if !stepped {
				b = a
			}
		}
		if a < low || b > high || a > b {
			return field{}, fmt.Errorf("expected values from %d to %d", low, high)
		}
		for n := a; n <= b; n += step {
			f.bits |= 1 << n
		}
	}
	mask := (uint64(1)<<(high+1) - 1) &^ (uint64(1)<<low - 1)
	f.unrestricted = f.bits == mask
	return f, nil
}

func (s schedule) matchesDate(t time.Time) bool {
	if !s.month.has(int(t.Month())) {
		return false
	}
	dom, dow := s.day.has(t.Day()), s.weekday.has(int(t.Weekday()))
	if s.day.unrestricted || s.weekday.unrestricted {
		return dom && dow
	}
	return dom || dow
}

// civil picks the first occurrence of a repeated minute and omits a missing one.
func civil(date time.Time, h, m int, zone *time.Location, offsets [3]int) (time.Time, bool) {
	wall := time.Date(date.Year(), date.Month(), date.Day(), h, m, 0, 0, time.UTC)
	var first time.Time
	for i, off := range offsets {
		if i > 0 && off == offsets[i-1] {
			continue
		}
		t := wall.Add(-time.Duration(off) * time.Second).In(zone)
		if t.Day() == date.Day() && t.Month() == date.Month() && t.Hour() == h && t.Minute() == m && (first.IsZero() || t.Before(first)) {
			first = t
		}
	}
	return first, !first.IsZero()
}

// occurrence searches civil dates. A Gregorian cycle includes every weekday
// and leap-year combination. The backwards search includes its bound.
func (s schedule) occurrence(bound time.Time, zone *time.Location, forward bool) time.Time {
	local := bound.In(zone)
	date := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, time.UTC)
	delta := 1
	if !forward {
		delta = -1
	}
	limit := date.AddDate(400*delta, 0, 0)
	for firstDay := true; !date.Equal(limit); date = date.AddDate(0, 0, delta) {
		if s.matchesDate(date) {
			var offsets [3]int
			for i, d := range []int{-1, 0, 1} {
				_, offsets[i] = date.AddDate(0, 0, d).In(zone).Zone()
			}
			hour := 0
			if !forward {
				hour = 23
			}
			if firstDay && offsets[0] == offsets[2] {
				hour = local.Hour()
			}
			for ; hour >= 0 && hour < 24; hour += delta {
				if !s.hour.has(hour) {
					continue
				}
				minute := 0
				if !forward {
					minute = 59
				}
				for ; minute >= 0 && minute < 60; minute += delta {
					if !s.minute.has(minute) {
						continue
					}
					t, ok := civil(date, hour, minute, zone, offsets)
					if ok && ((forward && t.After(bound)) || (!forward && !t.After(bound))) {
						return t
					}
				}
			}
		}
		firstDay = false
	}
	return time.Time{}
}

func (s schedule) next(after, anchor time.Time, zone *time.Location) time.Time {
	if s.interval == 0 {
		return s.occurrence(after, zone, true)
	}
	if after.Before(anchor) {
		return anchor
	}
	return after.Add(s.interval - after.Sub(anchor)%s.interval)
}

func (s schedule) latest(at, anchor time.Time, zone *time.Location) time.Time {
	if s.interval == 0 {
		return s.occurrence(at, zone, false)
	}
	return at.Add(-(at.Sub(anchor) % s.interval))
}
