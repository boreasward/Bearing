package security

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"
)

var zoneCache sync.Map // zone name -> *time.Location

func loadLocation(name string) (*time.Location, bool) {
	if cached, found := zoneCache.Load(name); found {
		return cached.(*time.Location), true
	}
	zone, err := time.LoadLocation(name)
	if err != nil || name == "" {
		return nil, false
	}
	zoneCache.Store(name, zone)
	return zone, true
}

// dayOf is the calendar date of t (in t's own zone) written as 00:00 UTC, the form of every trade date.
func dayOf(t time.Time) time.Time {
	year, month, d := t.Date()
	return time.Date(year, month, d, 0, 0, 0, 0, time.UTC)
}

// Holiday is a weekday on which the exchange is closed.
type Holiday struct {
	Date time.Time
	Name string
}

// EarlyClose is a session that ends before the regular close; Close is the local "HH:MM".
type EarlyClose struct {
	Date  time.Time
	Close string
	Name  string
}

// Calendar is the session calendar of one market: weekdays are sessions unless listed as holidays, and end
// at Close (local time of Location) unless listed as early closes. Call Check before use.
// VerifiedThrough limits session decisions when the file also contains provisional dates.
type Calendar struct {
	Market          string
	Exchange        string
	Location        string // IANA zone of the exchange
	Close           string // regular close, local "HH:MM"
	ValidFrom       time.Time
	ValidTo         time.Time
	VerifiedThrough time.Time
	VerifiedAt      time.Time
	Sources         []string
	Holidays        []Holiday
	EarlyCloses     []EarlyClose
}

var clockPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)

func parseClock(s string) (hour, minute int, ok bool) {
	m := clockPattern.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, false
	}
	hour, _ = strconv.Atoi(m[1])
	minute, _ = strconv.Atoi(m[2])
	return hour, minute, true
}

// Check reports why a calendar is not fit to decide sessions: a malformed header, entries that are outside the
// verified range, on weekends, duplicated, or an early close that is not earlier than the regular one.
func (c Calendar) Check() error {
	zone, known := locations[c.Market]
	switch {
	case !known:
		return fmt.Errorf("calendar: unknown market %q", c.Market)
	case c.Location != zone:
		return fmt.Errorf("calendar %s: location %q, want %s", c.Market, c.Location, zone)
	case c.Exchange == "":
		return fmt.Errorf("calendar %s: no exchange", c.Market)
	case c.ValidFrom.IsZero() || c.ValidTo.IsZero() || c.ValidFrom.After(c.ValidTo):
		return fmt.Errorf("calendar %s: valid range %v..%v", c.Market, c.ValidFrom, c.ValidTo)
	case !c.VerifiedThrough.IsZero() && (c.VerifiedThrough.Before(c.ValidFrom) || c.VerifiedThrough.After(c.ValidTo)):
		return fmt.Errorf("calendar %s: verified_through outside valid range", c.Market)
	case c.VerifiedAt.IsZero():
		return fmt.Errorf("calendar %s: no verified_at", c.Market)
	case len(c.Sources) == 0:
		return fmt.Errorf("calendar %s: no sources", c.Market)
	}
	for _, source := range c.Sources {
		if source == "" {
			return fmt.Errorf("calendar %s: empty source", c.Market)
		}
	}
	closeHour, closeMinute, ok := parseClock(c.Close)
	if !ok {
		return fmt.Errorf("calendar %s: close %q is not HH:MM", c.Market, c.Close)
	}
	regular := closeHour*60 + closeMinute

	holidays := map[time.Time]bool{}
	checkDate := func(kind string, date time.Time) error {
		switch {
		case !date.Equal(dayOf(date)) || date.IsZero():
			return fmt.Errorf("calendar %s: %s date %v is not a UTC midnight date", c.Market, kind, date)
		case date.Before(c.ValidFrom) || date.After(c.ValidTo):
			return fmt.Errorf("calendar %s: %s %s is outside the valid range", c.Market, kind, date.Format(time.DateOnly))
		case date.Weekday() == time.Saturday || date.Weekday() == time.Sunday:
			return fmt.Errorf("calendar %s: %s %s is on a weekend", c.Market, kind, date.Format(time.DateOnly))
		}
		return nil
	}
	for _, h := range c.Holidays {
		if err := checkDate("holiday", h.Date); err != nil {
			return err
		}
		if h.Name == "" || holidays[h.Date] {
			return fmt.Errorf("calendar %s: holiday %s has no name or is repeated", c.Market, h.Date.Format(time.DateOnly))
		}
		holidays[h.Date] = true
	}
	early := map[time.Time]bool{}
	for _, e := range c.EarlyCloses {
		if err := checkDate("early close", e.Date); err != nil {
			return err
		}
		hour, minute, ok := parseClock(e.Close)
		switch {
		case !ok || hour*60+minute >= regular:
			return fmt.Errorf("calendar %s: early close %s at %q is not before %s", c.Market, e.Date.Format(time.DateOnly), e.Close, c.Close)
		case holidays[e.Date]:
			return fmt.Errorf("calendar %s: early close %s is also a holiday", c.Market, e.Date.Format(time.DateOnly))
		case early[e.Date] || e.Name == "":
			return fmt.Errorf("calendar %s: early close %s has no name or is repeated", c.Market, e.Date.Format(time.DateOnly))
		}
		early[e.Date] = true
	}
	return nil
}

func (c Calendar) zone() (*time.Location, bool) {
	if c.ValidFrom.IsZero() || c.ValidTo.IsZero() {
		return nil, false
	}
	return loadLocation(c.Location)
}

// IsTradingDay reports whether the exchange holds a session on d; known is false outside the verified range (or for
// a calendar that cannot be used), where trading must not be guessed.
func (c Calendar) IsTradingDay(d time.Time) (trading, known bool) {
	if _, usable := c.zone(); !usable {
		return false, false
	}
	d = dayOf(d)
	if d.Before(c.ValidFrom) || d.After(c.ValidTo) || !c.VerifiedThrough.IsZero() && d.After(c.VerifiedThrough) {
		return false, false
	}
	if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
		return false, true
	}
	for _, h := range c.Holidays {
		if h.Date.Equal(d) {
			return false, true
		}
	}
	return true, true
}

// CloseAt is the instant the session of the local date d ends.
func (c Calendar) CloseAt(d time.Time) (time.Time, bool) {
	zone, usable := c.zone()
	if trading, known := c.IsTradingDay(d); !usable || !known || !trading {
		return time.Time{}, false
	}
	d = dayOf(d)
	clock := c.Close
	for _, e := range c.EarlyCloses {
		if e.Date.Equal(d) {
			clock = e.Close
		}
	}
	hour, minute, ok := parseClock(clock)
	if !ok {
		return time.Time{}, false
	}
	return time.Date(d.Year(), d.Month(), d.Day(), hour, minute, 0, 0, zone).UTC(), true
}

// LastClosed is E: the latest session not after end whose close is not after now. end is a local date. It is false
// when the calendar cannot decide: the range it would have to search is not verified, or the zone is unusable.
func LastClosed(c Calendar, end, now time.Time) (time.Time, bool) {
	zone, usable := c.zone()
	if !usable {
		return time.Time{}, false
	}
	candidate := dayOf(end)
	if today := dayOf(now.In(zone)); today.Before(candidate) {
		candidate = today
	}
	if _, known := c.IsTradingDay(candidate); !known {
		return time.Time{}, false
	}
	for ; !candidate.Before(c.ValidFrom); candidate = candidate.AddDate(0, 0, -1) {
		if closeAt, ok := c.CloseAt(candidate); ok && !now.Before(closeAt) {
			return candidate, true
		}
	}
	return time.Time{}, false
}

type calendarFile struct {
	VerifiedThrough string   `json:"verified_through"`
	Market          string   `json:"market"`
	Exchange        string   `json:"exchange"`
	Location        string   `json:"location"`
	Close           string   `json:"close"`
	ValidFrom       string   `json:"valid_from"`
	ValidTo         string   `json:"valid_to"`
	VerifiedAt      string   `json:"verified_at"`
	Sources         []string `json:"sources"`
	Note            string   `json:"note"`
	Holidays        []struct {
		Date string `json:"date"`
		Name string `json:"name"`
	} `json:"holidays"`
	EarlyCloses []struct {
		Date  string `json:"date"`
		Close string `json:"close"`
		Name  string `json:"name"`
	} `json:"early_closes"`
}

// ParseCalendarJSON reads and checks one config/calendars/<market>.json.
func ParseCalendarJSON(data []byte) (Calendar, error) {
	var file calendarFile
	if err := decodeStrict(data, &file); err != nil {
		return Calendar{}, fmt.Errorf("calendar: %w", err)
	}
	var errs []error
	date := func(field, value string) time.Time {
		parsed, err := time.Parse(time.DateOnly, value)
		if err != nil {
			errs = append(errs, fmt.Errorf("calendar %s: %s %q is not YYYY-MM-DD", file.Market, field, value))
		}
		return parsed
	}
	c := Calendar{
		Market: file.Market, Exchange: file.Exchange, Location: file.Location, Close: file.Close,
		ValidFrom: date("valid_from", file.ValidFrom), ValidTo: date("valid_to", file.ValidTo),
		VerifiedAt: date("verified_at", file.VerifiedAt), Sources: file.Sources,
	}
	if file.VerifiedThrough != "" {
		c.VerifiedThrough = date("verified_through", file.VerifiedThrough)
	}
	for _, h := range file.Holidays {
		c.Holidays = append(c.Holidays, Holiday{date("holiday", h.Date), h.Name})
	}
	for _, e := range file.EarlyCloses {
		c.EarlyCloses = append(c.EarlyCloses, EarlyClose{date("early close", e.Date), e.Close, e.Name})
	}
	if len(errs) > 0 {
		return Calendar{}, errors.Join(errs...)
	}
	sort.SliceStable(c.Holidays, func(i, j int) bool { return c.Holidays[i].Date.Before(c.Holidays[j].Date) })
	sort.SliceStable(c.EarlyCloses, func(i, j int) bool { return c.EarlyCloses[i].Date.Before(c.EarlyCloses[j].Date) })
	if err := c.Check(); err != nil {
		return Calendar{}, err
	}
	return c, nil
}
