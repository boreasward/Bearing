package security

import (
	"strings"
	"testing"
	"time"

	usnyse "github.com/boreasward/Bearing/backend/internal/domain/calendar"
)

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func utc(y int, m time.Month, d, h, min, s int) time.Time {
	return time.Date(y, m, d, h, min, s, 0, time.UTC)
}

// Fixtures are built in the test so no case depends on the shipped JSON or the clock.
func usFixture() Calendar {
	return Calendar{
		Market: "US", Exchange: "NYSE", Location: "America/New_York", Close: "16:00",
		ValidFrom: day(2024, 1, 1), ValidTo: day(2027, 12, 31), VerifiedAt: day(2026, 12, 14),
		Sources: []string{"https://www.nyse.com/trade/hours-calendars"},
		Holidays: []Holiday{
			{day(2024, 7, 4), "Independence Day"},
			{day(2024, 11, 28), "Thanksgiving Day"},
			{day(2024, 12, 25), "Christmas Day"},
		},
		EarlyCloses: []EarlyClose{{day(2024, 11, 29), "13:00", "Day after Thanksgiving"}},
	}
}

func hkFixture() Calendar {
	return Calendar{
		Market: "HK", Exchange: "HKEX", Location: "Asia/Hong_Kong", Close: "16:10",
		ValidFrom: day(2024, 1, 1), ValidTo: day(2027, 12, 31), VerifiedAt: day(2026, 12, 14),
		Sources: []string{"https://www.hkex.com.hk"},
		Holidays: []Holiday{
			{day(2025, 1, 29), "Lunar New Year's Day"},
			{day(2025, 1, 30), "The second day of Lunar New Year"},
			{day(2025, 1, 31), "The third day of Lunar New Year"},
		},
		EarlyCloses: []EarlyClose{{day(2025, 1, 28), "12:10", "Eve of Lunar New Year"}},
	}
}

func TestLocalClose(t *testing.T) {
	us, hk := usFixture(), hkFixture()
	cases := []struct {
		name string
		cal  Calendar
		end  time.Time
		now  time.Time
		want time.Time
		ok   bool
	}{
		// New York summer time: the 16:00 close is 20:00 UTC.
		{"summer one second before close", us, day(2024, 7, 2), utc(2024, 7, 2, 19, 59, 59), day(2024, 7, 1), true},
		{"summer 19:59", us, day(2024, 7, 2), utc(2024, 7, 2, 19, 59, 0), day(2024, 7, 1), true},
		{"summer at close", us, day(2024, 7, 2), utc(2024, 7, 2, 20, 0, 0), day(2024, 7, 2), true},
		// Winter time: 21:00 UTC.
		{"winter 20:59", us, day(2024, 12, 18), utc(2024, 12, 18, 20, 59, 0), day(2024, 12, 17), true},
		{"winter 21:00", us, day(2024, 12, 18), utc(2024, 12, 18, 21, 0, 0), day(2024, 12, 18), true},
		// Early close at 13:00 EST = 18:00 UTC, and the Thanksgiving holiday is skipped going back.
		{"early close before", us, day(2024, 11, 29), utc(2024, 11, 29, 17, 59, 59), day(2024, 11, 27), true},
		{"early close at", us, day(2024, 11, 29), utc(2024, 11, 29, 18, 0, 0), day(2024, 11, 29), true},
		// A weekend end falls back to Friday.
		{"weekend end", us, day(2024, 12, 15), utc(2024, 12, 16, 15, 0, 0), day(2024, 12, 13), true},
		// Hong Kong closes with the closing auction, which ends at random between 16:08 and 16:10 (12:08-12:10 on a
		// half day): the calendar's close is 16:10 (12:10), so 12:00 HKT = 04:00 UTC is still before the half-day
		// close, and the official close exists from 04:10 UTC.
		{"hk half day at the auction start", hk, day(2025, 1, 28), utc(2025, 1, 28, 4, 0, 0), day(2025, 1, 27), true},
		{"hk half day before", hk, day(2025, 1, 28), utc(2025, 1, 28, 4, 9, 59), day(2025, 1, 27), true},
		{"hk half day at", hk, day(2025, 1, 28), utc(2025, 1, 28, 4, 10, 0), day(2025, 1, 28), true},
		// Regular day: 16:00 HKT = 08:00 UTC starts the auction, 16:10 HKT = 08:10 UTC is the close.
		{"hk regular at the auction start", hk, day(2025, 2, 3), utc(2025, 2, 3, 8, 0, 0), day(2025, 1, 28), true},
		{"hk regular before", hk, day(2025, 2, 3), utc(2025, 2, 3, 8, 9, 59), day(2025, 1, 28), true},
		{"hk regular at", hk, day(2025, 2, 3), utc(2025, 2, 3, 8, 10, 0), day(2025, 2, 3), true},
		// A long holiday falls back to the last session, which is the half day.
		{"hk long holiday", hk, day(2025, 1, 31), utc(2025, 2, 3, 12, 0, 0), day(2025, 1, 28), true},
		// end later than the exchange's own today is capped to today.
		{"end after today", hk, day(2025, 2, 5), utc(2025, 2, 3, 12, 0, 0), day(2025, 2, 3), true},
		// 17:00 UTC is already the next morning in Hong Kong, before that day's close.
		{"hk local date ahead of utc", hk, day(2025, 2, 5), utc(2025, 2, 3, 17, 0, 0), day(2025, 2, 3), true},
		// Unknown: zero calendar, end beyond the verified range, end before it, now beyond it.
		{"zero calendar", Calendar{}, day(2025, 1, 2), utc(2025, 1, 3, 0, 0, 0), time.Time{}, false},
		{"after valid_to", us, day(2028, 1, 4), utc(2028, 1, 5, 0, 0, 0), time.Time{}, false},
		{"before valid_from", us, day(2023, 6, 1), utc(2025, 1, 5, 0, 0, 0), time.Time{}, false},
	}
	for _, c := range cases {
		got, ok := LastClosed(c.cal, c.end, c.now)
		if ok != c.ok || !got.Equal(c.want) {
			t.Errorf("%s: LastClosed = %v, %v; want %v, %v", c.name, got, ok, c.want, c.ok)
		}
	}

	bad := usFixture()
	bad.Location = "Nowhere/Land"
	if _, ok := LastClosed(bad, day(2024, 7, 2), utc(2024, 7, 3, 0, 0, 0)); ok {
		t.Error("an unloadable zone must be unknown")
	}
}

func TestCalendarCheck(t *testing.T) {
	if err := usFixture().Check(); err != nil {
		t.Fatal(err)
	}
	mutations := map[string]func(*Calendar){
		"market":            func(c *Calendar) { c.Market = "JP" },
		"zone of market":    func(c *Calendar) { c.Location = "Asia/Tokyo" },
		"close format":      func(c *Calendar) { c.Close = "4pm" },
		"valid range":       func(c *Calendar) { c.ValidFrom, c.ValidTo = c.ValidTo, c.ValidFrom },
		"no sources":        func(c *Calendar) { c.Sources = nil },
		"no verified_at":    func(c *Calendar) { c.VerifiedAt = time.Time{} },
		"weekend holiday":   func(c *Calendar) { c.Holidays = append(c.Holidays, Holiday{day(2024, 12, 14), "Saturday"}) },
		"holiday outside":   func(c *Calendar) { c.Holidays = append(c.Holidays, Holiday{day(2023, 12, 25), "Old"}) },
		"duplicate holiday": func(c *Calendar) { c.Holidays = append(c.Holidays, c.Holidays[0]) },
		"early after close": func(c *Calendar) { c.EarlyCloses[0].Close = "16:30" },
		"early on holiday":  func(c *Calendar) { c.EarlyCloses[0].Date = day(2024, 12, 25) },
	}
	for name, mutate := range mutations {
		c := usFixture()
		c.Holidays = append([]Holiday(nil), c.Holidays...)
		c.EarlyCloses = append([]EarlyClose(nil), c.EarlyCloses...)
		mutate(&c)
		if err := c.Check(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCalendarTradingDay(t *testing.T) {
	us := usFixture()
	cases := []struct {
		d       time.Time
		trading bool
		known   bool
	}{
		{day(2024, 7, 3), true, true},     // early close is still a session
		{day(2024, 7, 4), false, true},    // holiday
		{day(2024, 7, 6), false, true},    // Saturday
		{day(2023, 12, 29), false, false}, // before valid_from
		{day(2028, 1, 4), false, false},   // after valid_to
	}
	for _, c := range cases {
		trading, known := us.IsTradingDay(c.d)
		if trading != c.trading || known != c.known {
			t.Errorf("IsTradingDay(%v) = %v, %v; want %v, %v", c.d, trading, known, c.trading, c.known)
		}
	}
	if closeAt, ok := us.CloseAt(day(2024, 11, 29)); !ok || !closeAt.Equal(utc(2024, 11, 29, 18, 0, 0)) {
		t.Errorf("CloseAt early = %v, %v", closeAt, ok)
	}
	if _, ok := us.CloseAt(day(2024, 7, 4)); ok {
		t.Error("a holiday has no close")
	}
}

func readCalendar(t *testing.T, market string) Calendar {
	t.Helper()
	c, err := ParseCalendarJSON(repoFile(t, "config/calendars/"+strings.ToLower(market)+".json"))
	if err != nil {
		t.Fatal(market, err)
	}
	return c
}

func countSessions(c Calendar, year int) int {
	n := 0
	for d := day(year, 1, 1); d.Year() == year; d = d.AddDate(0, 0, 1) {
		if trading, _ := c.IsTradingDay(d); trading {
			n++
		}
	}
	return n
}

func TestCalendarFiles(t *testing.T) {
	type sample struct {
		d     time.Time
		state string // closed | open | early:HH:MM
	}
	want := map[string][]sample{
		"US": {
			{day(2024, 1, 1), "closed"}, {day(2024, 3, 29), "closed"}, {day(2025, 1, 9), "closed"},
			{day(2025, 4, 18), "closed"}, {day(2026, 4, 3), "closed"}, {day(2026, 7, 3), "closed"},
			{day(2026, 11, 26), "closed"}, {day(2026, 12, 25), "closed"},
			{day(2026, 7, 2), "open"}, {day(2025, 1, 10), "open"}, {day(2026, 12, 31), "open"},
			{day(2027, 7, 2), "open"}, {day(2027, 12, 23), "open"}, {day(2027, 12, 31), "open"},
			{day(2027, 1, 18), "closed"}, {day(2027, 3, 26), "closed"}, {day(2027, 6, 18), "closed"}, {day(2027, 7, 5), "closed"},
			{day(2027, 11, 25), "closed"}, {day(2027, 12, 24), "closed"}, {day(2027, 11, 26), "early:13:00"},
			{day(2024, 6, 10), "open"}, {day(2025, 7, 29), "open"},
			{day(2024, 7, 3), "early:13:00"}, {day(2025, 11, 28), "early:13:00"}, {day(2026, 11, 27), "early:13:00"},
			{day(2026, 12, 24), "early:13:00"},
		},
		"CN": {
			{day(2024, 2, 9), "closed"}, {day(2024, 2, 16), "closed"}, {day(2024, 10, 7), "closed"},
			{day(2025, 1, 28), "closed"}, {day(2025, 2, 4), "closed"}, {day(2025, 10, 8), "closed"},
			{day(2026, 2, 16), "closed"}, {day(2026, 2, 23), "closed"}, {day(2026, 10, 7), "closed"},
			{day(2027, 2, 5), "closed"}, {day(2027, 2, 12), "closed"}, {day(2027, 2, 15), "open"}, {day(2027, 4, 5), "closed"},
			{day(2027, 5, 5), "closed"}, {day(2027, 6, 9), "closed"}, {day(2027, 9, 15), "closed"}, {day(2027, 10, 7), "closed"},
			{day(2027, 10, 8), "open"}, {day(2027, 2, 14), "closed"}, {day(2027, 10, 9), "closed"}, {day(2027, 12, 31), "open"},
			{day(2024, 2, 19), "open"}, {day(2025, 2, 5), "open"}, {day(2025, 10, 9), "open"},
			{day(2026, 2, 24), "open"}, {day(2026, 10, 8), "open"}, {day(2025, 7, 29), "open"},
			{day(2026, 2, 28), "closed"}, // a make-up Saturday: the exchanges stay shut
			{day(2024, 12, 31), "open"},
		},
		"HK": {
			{day(2024, 2, 12), "closed"}, {day(2024, 12, 26), "closed"}, {day(2025, 10, 29), "closed"},
			{day(2025, 4, 21), "closed"}, {day(2026, 4, 6), "closed"}, {day(2026, 4, 7), "closed"},
			{day(2026, 12, 25), "closed"},
			{day(2024, 2, 14), "open"}, {day(2026, 2, 20), "open"}, {day(2025, 7, 29), "open"},
			{day(2024, 2, 9), "early:12:10"}, {day(2024, 12, 31), "early:12:10"}, {day(2025, 1, 28), "early:12:10"},
			{day(2026, 2, 16), "early:12:10"}, {day(2026, 12, 24), "early:12:10"}, {day(2026, 12, 31), "early:12:10"},
			{day(2027, 2, 5), "early:12:10"}, {day(2027, 12, 24), "early:12:10"}, {day(2027, 12, 31), "early:12:10"},
			{day(2027, 2, 8), "closed"}, {day(2027, 2, 9), "closed"}, {day(2027, 3, 29), "closed"}, {day(2027, 5, 13), "closed"},
			{day(2027, 9, 16), "closed"}, {day(2027, 10, 8), "closed"}, {day(2027, 12, 27), "closed"}, {day(2027, 2, 10), "open"},
		},
	}
	zone := map[string]string{"US": "America/New_York", "CN": "Asia/Shanghai", "HK": "Asia/Hong_Kong"}
	for market, samples := range want {
		c := readCalendar(t, market)
		if c.Market != market || c.Location != zone[market] || c.Exchange == "" || len(c.Sources) == 0 {
			t.Errorf("%s header: %+v", market, c)
		}
		if market == "CN" && c.Close != "15:00" || market == "US" && c.Close != "16:00" || market == "HK" && c.Close != "16:10" {
			t.Errorf("%s close = %s", market, c.Close)
		}
		if !c.ValidFrom.Equal(day(2024, 1, 1)) || c.ValidTo.Before(day(2027, 12, 31)) || c.VerifiedAt.IsZero() {
			t.Errorf("%s validity: %v %v %v", market, c.ValidFrom, c.ValidTo, c.VerifiedAt)
		}
		for _, s := range samples {
			sampleCalendar := c
			if market == "CN" && s.d.Year() == 2027 {
				// Preserve checks on the provisional schedule independently of runtime eligibility.
				if _, known := c.IsTradingDay(s.d); known {
					t.Errorf("provisional CN date marked known: %v", s.d)
				}
				sampleCalendar.VerifiedThrough = sampleCalendar.ValidTo
			}
			trading, known := sampleCalendar.IsTradingDay(s.d)
			if !known {
				t.Errorf("%s %s unknown", market, s.d.Format("2006-01-02"))
				continue
			}
			switch {
			case s.state == "closed" && trading, s.state != "closed" && !trading:
				t.Errorf("%s %s: trading = %v, want %s", market, s.d.Format("2006-01-02"), trading, s.state)
			}
			if strings.HasPrefix(s.state, "early:") {
				loc, _ := Location(market)
				closeAt, _ := c.CloseAt(s.d)
				if got := closeAt.In(loc).Format("15:04"); got != strings.TrimPrefix(s.state, "early:") {
					t.Errorf("%s %s close = %s, want %s", market, s.d.Format("2006-01-02"), got, s.state)
				}
			} else if trading {
				loc, _ := Location(market)
				closeAt, _ := sampleCalendar.CloseAt(s.d)
				if got := closeAt.In(loc).Format("15:04"); got != c.Close {
					t.Errorf("%s %s close = %s, want %s", market, s.d.Format("2006-01-02"), got, c.Close)
				}
			}
		}
	}

	// Published session counts of whole years (NYSE 252/250, SSE/SZSE 242/243) guard the lists as a whole.
	us, cn := readCalendar(t, "US"), readCalendar(t, "CN")
	for year, n := range map[int]int{2024: 252, 2025: 250} {
		if got := countSessions(us, year); got != n {
			t.Errorf("US %d sessions = %d, want %d", year, got, n)
		}
	}
	for year, n := range map[int]int{2024: 242, 2025: 243} {
		if got := countSessions(cn, year); got != n {
			t.Errorf("CN %d sessions = %d, want %d", year, got, n)
		}
	}
	if len(cn.EarlyCloses) != 0 {
		t.Errorf("CN has no early closes: %v", cn.EarlyCloses)
	}

	// The shipped US file must agree with the NYSE rules already in domain/calendar on every day of its range.
	for d := us.ValidFrom; !d.After(us.ValidTo); d = d.AddDate(0, 0, 1) {
		trading, _ := us.IsTradingDay(d)
		if trading != usnyse.IsTradingDay(d) {
			t.Errorf("US %s: file says %v, domain/calendar says %v", d.Format("2006-01-02"), trading, usnyse.IsTradingDay(d))
		}
	}
}

func TestParseCalendarJSONRejects(t *testing.T) {
	good := `{"market":"US","exchange":"NYSE","location":"America/New_York","close":"16:00",` +
		`"valid_from":"2024-01-01","valid_to":"2024-12-31","verified_at":"2026-12-14","sources":["https://x"],` +
		`"holidays":[{"date":"2024-07-04","name":"Independence Day"}],` +
		`"early_closes":[{"date":"2024-07-03","close":"13:00","name":"Eve"}]}`
	c, err := ParseCalendarJSON([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if !c.ValidFrom.Equal(day(2024, 1, 1)) || len(c.Holidays) != 1 || c.EarlyCloses[0].Close != "13:00" {
		t.Fatalf("parsed: %+v", c)
	}
	bad := map[string]string{
		"not json":    `{`,
		"bad date":    strings.Replace(good, `"2024-07-04"`, `"2024-7-4"`, 1),
		"unknown key": strings.Replace(good, `"close":"16:00"`, `"close":"16:00","extra":true`, 1),
		"bad zone":    strings.Replace(good, `America/New_York`, `Mars/Base`, 1),
		"empty":       `{}`,
	}
	for name, doc := range bad {
		if _, err := ParseCalendarJSON([]byte(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCNProvisionalDatesAreUnknown(t *testing.T) {
	c := readCalendar(t, "CN")
	for _, d := range []time.Time{day(2027, 2, 5), day(2027, 2, 15), day(2027, 12, 31)} {
		if _, known := c.IsTradingDay(d); known {
			t.Errorf("unverified day %v", d)
		}
		if _, ok := c.CloseAt(d); ok {
			t.Errorf("unverified close %v", d)
		}
		if _, ok := LastClosed(c, d, d.Add(22*time.Hour)); ok {
			t.Errorf("unverified E %v", d)
		}
	}
}
