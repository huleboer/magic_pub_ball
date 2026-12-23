package main

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// span is an opening period in minutes after local midnight. end may exceed
// 24h for places that stay open past midnight.
type span struct{ start, end int }

// schedule answers "which periods start on this date?".
type schedule interface {
	spansOn(day time.Time) []span
}

// openAt reports whether the schedule is open at t (in t's own time zone) and
// when it closes. closes is zero if it doesn't close within a week.
func openAt(s schedule, t time.Time) (open bool, closes time.Time) {
	y, m, d := t.Date()
	at := t
	// Periods run on into each other (e.g. 12:00-24:00 every day), so keep
	// following them until there is a gap.
	for i := 0; i < 9; i++ {
		var next time.Time
		for off := -1; off <= 8; off++ {
			day := time.Date(y, m, d+off, 0, 0, 0, 0, t.Location())
			for _, sp := range s.spansOn(day) {
				from := time.Date(y, m, d+off, 0, sp.start, 0, 0, t.Location())
				to := time.Date(y, m, d+off, 0, sp.end, 0, 0, t.Location())
				if !at.Before(from) && at.Before(to) && to.After(next) {
					next = to
				}
			}
		}
		if next.IsZero() {
			break
		}
		open, at = true, next
	}
	if !open || at.Sub(t) >= 7*24*time.Hour {
		return open, time.Time{}
	}
	return true, at
}

// osmHours is a parsed OpenStreetMap opening_hours value.
// https://wiki.openstreetmap.org/wiki/Key:opening_hours
//
// Only the commonly used part of the syntax is supported. Anything else is a
// parse error, so the pub counts as "hours unknown" instead of being guessed.
type osmHours []osmRule

type osmRule struct {
	days     [7]bool // indexed by time.Weekday
	dates    []dateRange
	spans    []span // empty means closed
	additive bool   // follows a comma: adds to earlier rules instead of replacing
}

// dateRange holds month*100+day bounds, inclusive; it may wrap over new year.
type dateRange struct{ from, to int }

func (r osmRule) matches(day time.Time) bool {
	if !r.days[day.Weekday()] {
		return false
	}
	if len(r.dates) == 0 {
		return true
	}
	md := int(day.Month())*100 + day.Day()
	for _, dr := range r.dates {
		if dr.from <= dr.to && md >= dr.from && md <= dr.to ||
			dr.from > dr.to && (md >= dr.from || md <= dr.to) {
			return true
		}
	}
	return false
}

func (h osmHours) spansOn(day time.Time) []span {
	var out []span
	for _, r := range h {
		if !r.matches(day) {
			continue
		}
		if !r.additive {
			out = nil
		}
		out = append(out[:len(out):len(out)], r.spans...)
	}
	return out
}

var errHours = errors.New("unsupported opening_hours")

const (
	dayRe  = `(?:Mo|Tu|We|Th|Fr|Sa|Su|PH|SH)`
	monRe  = `(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)`
	dateRe = monRe + `(?: \d{1,2})?(?: ?- ?(?:` + monRe + `(?: \d{1,2})?|\d{1,2}))?`
	timeRe = `\d{1,2}:\d{2}(?: ?- ?\d{1,2}:\d{2})?\+?`
)

var (
	datesRx = regexp.MustCompile(`^` + dateRe + `(?: ?, ?` + dateRe + `)*`)
	daysRx  = regexp.MustCompile(`^` + dayRe + `(?: ?- ?` + dayRe + `)?(?: ?, ?` + dayRe + `(?: ?- ?` + dayRe + `)?)*`)
	timesRx = regexp.MustCompile(`^` + timeRe + `(?: ?, ?` + timeRe + `)*`)
	stateRx = regexp.MustCompile(`^(?:off|closed|open)\b`)
	clockRx = regexp.MustCompile(`^(\d{1,2}):(\d{2})(?: ?- ?(\d{1,2}):(\d{2}))?(\+?)$`)
	dateRx  = regexp.MustCompile(`^(` + monRe + `)(?: (\d{1,2}))?(?: ?- ?(` + monRe + `)?(?: ?(\d{1,2}))?)?$`)
	spaceRx = regexp.MustCompile(`\s+`)
)

func parseOSMHours(s string) (osmHours, error) {
	s = strings.TrimSpace(spaceRx.ReplaceAllString(strings.ReplaceAll(s, "–", "-"), " "))
	var out osmHours
	for _, part := range strings.Split(s, ";") {
		part = strings.TrimSpace(part)
		additive := false
		for part != "" {
			r, rest, holidayOnly, err := parseRule(part)
			if err != nil {
				return nil, err
			}
			r.additive = additive
			if !holidayOnly {
				out = append(out, r)
			}
			if rest == "" {
				break
			}
			if rest[0] != ',' {
				return nil, errHours
			}
			part, additive = strings.TrimSpace(rest[1:]), true
		}
	}
	if len(out) == 0 {
		return nil, errHours
	}
	return out, nil
}

func parseRule(s string) (r osmRule, rest string, holidayOnly bool, err error) {
	take := func(rx *regexp.Regexp) string {
		m := rx.FindString(s)
		s = strings.TrimSpace(s[len(m):])
		return strings.TrimSpace(m)
	}
	r.days = [7]bool{true, true, true, true, true, true, true}

	if strings.HasPrefix(s, "24/7") {
		r.spans = []span{{0, 1440}}
		return r, strings.TrimSpace(s[4:]), false, nil
	}
	selector := false
	if m := take(datesRx); m != "" {
		selector = true
		if r.dates, err = parseDates(m); err != nil {
			return
		}
		s = strings.TrimSpace(strings.TrimPrefix(s, ":"))
	}
	if m := take(daysRx); m != "" {
		selector = true
		if r.days, holidayOnly, err = parseDays(m); err != nil {
			return
		}
		s = strings.TrimSpace(strings.TrimPrefix(s, ":"))
	}
	times := take(timesRx)
	if times != "" {
		if r.spans, err = parseTimes(times); err != nil {
			return
		}
	}
	switch state := take(stateRx); {
	case state == "off" || state == "closed":
		if times != "" {
			return r, "", false, errHours // "closed 14:00-16:00" cuts a hole; unsupported
		}
	case times == "" && (selector || state == "open"):
		r.spans = []span{{0, 1440}}
	case times == "":
		return r, "", false, errHours
	}
	return r, s, holidayOnly, nil
}

func parseDays(s string) (days [7]bool, holidayOnly bool, err error) {
	idx := map[string]int{"Su": 0, "Mo": 1, "Tu": 2, "We": 3, "Th": 4, "Fr": 5, "Sa": 6}
	holidayOnly = true
	for _, p := range strings.Split(strings.ReplaceAll(s, " ", ""), ",") {
		a, b, isRange := strings.Cut(p, "-")
		from, ok := idx[a]
		if !ok { // PH / SH: we have no holiday calendar
			if isRange {
				return days, false, errHours
			}
			continue
		}
		to := from
		if isRange {
			if to, ok = idx[b]; !ok {
				return days, false, errHours
			}
		}
		holidayOnly = false
		for d := from; ; d = (d + 1) % 7 {
			days[d] = true
			if d == to {
				break
			}
		}
	}
	return
}

func parseDates(s string) ([]dateRange, error) {
	month := func(m string) int {
		return strings.Index("JanFebMarAprMayJunJulAugSepOctNovDec", m)/3 + 1
	}
	var out []dateRange
	for _, p := range strings.Split(s, ",") {
		m := dateRx.FindStringSubmatch(strings.TrimSpace(p))
		if m == nil {
			return nil, errHours
		}
		m1, m2 := month(m[1]), month(m[1])
		if m[3] != "" {
			m2 = month(m[3])
		}
		d1, d2 := 1, 31
		if m[2] != "" {
			d1, _ = strconv.Atoi(m[2])
			d2 = d1
			if m[3] != "" && m[4] == "" {
				return nil, errHours // "Dec 24-Jan"
			}
		}
		if m[4] != "" {
			d2, _ = strconv.Atoi(m[4])
		}
		if d1 < 1 || d1 > 31 || d2 < 1 || d2 > 31 {
			return nil, errHours
		}
		out = append(out, dateRange{m1*100 + d1, m2*100 + d2})
	}
	return out, nil
}

func parseTimes(s string) ([]span, error) {
	var out []span
	for _, p := range strings.Split(s, ",") {
		m := clockRx.FindStringSubmatch(strings.TrimSpace(p))
		if m == nil || m[3] == "" && m[5] == "" {
			return nil, errHours
		}
		n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
		start, end := n(1)*60+n(2), 0
		if m[3] != "" {
			end = n(3)*60 + n(4)
			if end <= start {
				end += 1440
			}
		} else {
			// "18:00+" has no stated closing time. Only trust it until
			// midnight, or for two hours if it starts late.
			end = max(1440, start+120)
		}
		if n(2) > 59 || start > 1440 || end > 2880 {
			return nil, errHours
		}
		out = append(out, span{start, end})
	}
	return out, nil
}
