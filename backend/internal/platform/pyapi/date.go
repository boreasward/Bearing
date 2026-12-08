package pyapi

import (
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// A `date` parameter as pydantic reads it from a URL: YYYY-MM-DD, a datetime at midnight, or a number of seconds (of
// milliseconds above 2e10) since the epoch that falls on midnight.

var (
	timestampText = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?$`)
	timeText      = regexp.MustCompile(`^([0-9]{2}):([0-9]{2})(:([0-9]{2})(\.([0-9]+))?)?([zZ]|[+-][0-9]{2}:?[0-9]{2})?$`)
)

func dateParsing(reason string) *FieldError {
	return &FieldError{Type: "date_from_datetime_parsing", Msg: "Input should be a valid date or datetime, " + reason,
		Ctx: map[string]string{"error": reason}}
}

func dateInexact() *FieldError {
	return &FieldError{Type: "date_from_datetime_inexact",
		Msg: "Datetimes provided to dates should have zero time - e.g. be exact dates"}
}

// ParseDate is the value of a date parameter, or why it has none (without Loc and Input).
func ParseDate(text string) (basis.Date, *FieldError) {
	if timestampText.MatchString(text) {
		return fromTimestamp(text)
	}
	if len(text) < 10 {
		return basis.Date{}, dateParsing("input is too short")
	}
	digits := func(part string) (int, bool) {
		value := 0
		for _, c := range []byte(part) {
			if c < '0' || c > '9' {
				return 0, false
			}
			value = value*10 + int(c-'0')
		}
		return value, true
	}
	year, ok := digits(text[:4])
	if !ok {
		return basis.Date{}, dateParsing("invalid character in year")
	}
	const separator = "invalid date separator, expected `-`"
	if text[4] != '-' {
		return basis.Date{}, dateParsing(separator)
	}
	month, ok := digits(text[5:7])
	if !ok {
		return basis.Date{}, dateParsing("invalid character in month")
	}
	if text[7] != '-' {
		return basis.Date{}, dateParsing(separator)
	}
	day, ok := digits(text[8:10])
	if !ok {
		return basis.Date{}, dateParsing("invalid character in day")
	}
	if month < 1 || month > 12 {
		return basis.Date{}, dateParsing("month value is outside expected range of 1-12")
	}
	moment := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if day < 1 || moment.Day() != day {
		return basis.Date{}, dateParsing("day value is outside expected range")
	}
	if year == 0 {
		reason := "year 0 is out of range"
		return basis.Date{}, &FieldError{Type: "date_parsing", Msg: "Input should be a valid date in the format YYYY-MM-DD, " + reason,
			Ctx: map[string]string{"error": reason}}
	}
	if len(text) == 10 {
		return basis.DateOf(moment), nil
	}
	if !strings.ContainsRune("Tt _", rune(text[10])) {
		return basis.Date{}, dateParsing("invalid datetime separator, expected `T`, `t`, `_` or space")
	}
	rest := text[11:]
	if len(rest) < 5 {
		return basis.Date{}, dateParsing("input is too short")
	}
	parts := timeText.FindStringSubmatch(rest)
	if parts == nil {
		return basis.Date{}, dateParsing("unexpected extra characters at the end of the input")
	}
	hour, _ := digits(parts[1])
	minute, _ := digits(parts[2])
	second, _ := digits(parts[4])
	if hour > 23 {
		return basis.Date{}, dateParsing("hour value is outside expected range of 0-23")
	}
	if minute > 59 {
		return basis.Date{}, dateParsing("minute value is outside expected range of 0-59")
	}
	if second > 59 {
		return basis.Date{}, dateParsing("second value is outside expected range of 0-59")
	}
	if hour != 0 || minute != 0 || second != 0 || strings.Trim(parts[6], "0") != "" {
		return basis.Date{}, dateInexact()
	}
	return basis.DateOf(moment), nil
}

func fromTimestamp(text string) (basis.Date, *FieldError) {
	value, ok := new(big.Rat).SetString(strings.TrimPrefix(text, "+"))
	if !ok {
		return basis.Date{}, dateParsing("input is too short")
	}
	if new(big.Rat).Abs(value).Cmp(big.NewRat(20_000_000_000, 1)) > 0 {
		value.Quo(value, big.NewRat(1000, 1))
	}
	days := new(big.Rat).Quo(value, big.NewRat(86400, 1))
	// pydantic's range of years 1–9999
	if !days.IsInt() || days.Num().CmpAbs(big.NewInt(2_932_896)) > 0 || strings.Contains(text, ".") {
		return basis.Date{}, dateInexact()
	}
	return basis.DateOf(time.Unix(days.Num().Int64()*86400, 0).UTC()), nil
}

// PathDate reads a `date` path parameter.
func (p *Params) PathDate(name string) basis.Date {
	text := p.c.Param(name)
	value, refused := ParseDate(text)
	if refused != nil {
		refused.Loc, refused.Input = []any{"path", name}, text
		p.errs = append(p.errs, *refused)
	}
	return value
}
