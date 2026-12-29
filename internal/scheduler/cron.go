package scheduler

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule represents a parsed cron expression or @every interval.
type Schedule struct {
	Expr     string
	interval time.Duration

	minutes [60]bool
	hours   [24]bool
	dom     [32]bool // 1..31
	months  [13]bool // 1..12
	dow     [7]bool  // 0..6 (0 = Sunday)
	domWild bool
	dowWild bool
}

// ParseSchedule parses either a 5-field cron expression ("min hour dom month dow")
// or a shorthand macro (@hourly, @daily, @midnight, @weekly, @every <duration>).
func ParseSchedule(raw string) (Schedule, error) {
	expr := strings.TrimSpace(raw)
	if expr == "" {
		return Schedule{}, fmt.Errorf("schedule expression is required")
	}
	s := Schedule{Expr: expr}

	lower := strings.ToLower(expr)
	switch {
	case lower == "@hourly":
		return ParseSchedule("0 * * * *")
	case lower == "@daily" || lower == "@midnight":
		return ParseSchedule("0 0 * * *")
	case lower == "@weekly":
		return ParseSchedule("0 0 * * 0")
	case strings.HasPrefix(lower, "@every "):
		durStr := strings.TrimSpace(expr[len("@every "):])
		d, err := time.ParseDuration(durStr)
		if err != nil {
			return Schedule{}, fmt.Errorf("invalid @every duration %q: %w", durStr, err)
		}
		if d < time.Minute {
			return Schedule{}, fmt.Errorf("@every interval must be at least 1m (got %s)", d)
		}
		s.interval = d
		return s, nil
	}

	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return Schedule{}, fmt.Errorf("cron expression must have 5 fields (min hour dom month dow) or use @every/@hourly/@daily/@weekly: got %q", expr)
	}

	var err error
	if _, err = parseField(fields[0], 0, 59, s.minutes[:]); err != nil {
		return Schedule{}, fmt.Errorf("minute field %q: %w", fields[0], err)
	}
	if _, err = parseField(fields[1], 0, 23, s.hours[:]); err != nil {
		return Schedule{}, fmt.Errorf("hour field %q: %w", fields[1], err)
	}
	if s.domWild, err = parseField(fields[2], 1, 31, s.dom[:]); err != nil {
		return Schedule{}, fmt.Errorf("day-of-month field %q: %w", fields[2], err)
	}
	if _, err = parseField(fields[3], 1, 12, s.months[:]); err != nil {
		return Schedule{}, fmt.Errorf("month field %q: %w", fields[3], err)
	}
	if s.dowWild, err = parseField(fields[4], 0, 6, s.dow[:]); err != nil {
		return Schedule{}, fmt.Errorf("day-of-week field %q: %w", fields[4], err)
	}
	return s, nil
}

func parseField(field string, minVal, maxVal int, out []bool) (bool, error) {
	isWild := field == "*"
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return false, fmt.Errorf("empty list entry")
		}
		step := 1
		rangeExpr := part
		if strings.Contains(part, "/") {
			pieces := strings.SplitN(part, "/", 2)
			rangeExpr = pieces[0]
			n, err := strconv.Atoi(pieces[1])
			if err != nil || n <= 0 {
				return false, fmt.Errorf("invalid step %q", pieces[1])
			}
			step = n
		}

		var start, end int
		switch {
		case rangeExpr == "*":
			start, end = minVal, maxVal
		case strings.Contains(rangeExpr, "-"):
			bounds := strings.SplitN(rangeExpr, "-", 2)
			var err error
			start, err = strconv.Atoi(bounds[0])
			if err != nil {
				return false, fmt.Errorf("invalid range start %q", bounds[0])
			}
			end, err = strconv.Atoi(bounds[1])
			if err != nil {
				return false, fmt.Errorf("invalid range end %q", bounds[1])
			}
		default:
			n, err := strconv.Atoi(rangeExpr)
			if err != nil {
				return false, fmt.Errorf("invalid value %q", rangeExpr)
			}
			start, end = n, n
			if strings.Contains(part, "/") {
				end = maxVal
			}
		}

		if start < minVal || end > maxVal || start > end {
			return false, fmt.Errorf("value out of range [%d..%d]: %q", minVal, maxVal, part)
		}
		for v := start; v <= end; v += step {
			out[v] = true
		}
	}
	return isWild, nil
}

// Next returns the next time strictly after from that matches the schedule.
func (s Schedule) Next(from time.Time) time.Time {
	if s.interval > 0 {
		return from.Add(s.interval)
	}

	t := from.Truncate(time.Minute).Add(time.Minute)
	limit := t.Add(4 * 366 * 24 * time.Hour)

	for t.Before(limit) {
		if !s.months[int(t.Month())] {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !s.dayMatches(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !s.hours[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if !s.minutes[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}

func (s Schedule) dayMatches(t time.Time) bool {
	domMatch := s.dom[t.Day()]
	dowMatch := s.dow[int(t.Weekday())]
	switch {
	case s.domWild && s.dowWild:
		return true
	case s.domWild:
		return dowMatch
	case s.dowWild:
		return domMatch
	default:
		// Standard cron OR semantics when both day-of-month and day-of-week are constrained.
		return domMatch || dowMatch
	}
}
