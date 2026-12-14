package security

import (
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestValidate(t *testing.T) {
	us := ID{"US", "stock", "AAPL"}
	hk := ID{"HK", "stock", "00700.HK"}
	hsi := ID{"HK", "index", "HSI"}
	now := utc(2024, 6, 12, 15, 0, 0) // New York 2024-06-12 11:00; Hong Kong 2024-06-12 23:00

	ok := func() Bar {
		b := flat(day(2024, 6, 12), "10", 100)
		b.Open, b.High, b.Low = dec("9.5"), dec("10.5"), dec("9")
		b.PrevClose = decPtr("9.8")
		b.Turnover = decPtr("1000")
		return b
	}
	if err := Validate(us, ok(), now); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		id     ID
		mutate func(*Bar)
		now    time.Time
		want   error
	}{
		{"future day", us, func(b *Bar) { b.TradeDate = day(2024, 6, 13) }, now, ErrFutureDate},
		{"future day by far", us, func(b *Bar) { b.TradeDate = day(2030, 1, 2) }, now, ErrFutureDate},
		{"time of day", us, func(b *Bar) { b.TradeDate = utc(2024, 6, 12, 1, 0, 0) }, now, ErrBadDate},
		{"zero day", us, func(b *Bar) { b.TradeDate = time.Time{} }, now, ErrBadDate},
		{"high below low", us, func(b *Bar) { b.High, b.Low = dec("9"), dec("10") }, now, ErrBadPrice},
		{"open above high", us, func(b *Bar) { b.Open = dec("11") }, now, ErrBadPrice},
		{"close above high", us, func(b *Bar) { b.Close = dec("10.6") }, now, ErrBadPrice},
		{"open below low", us, func(b *Bar) { b.Open = dec("8.9") }, now, ErrBadPrice},
		{"close below low", us, func(b *Bar) { b.Close = dec("8.9") }, now, ErrBadPrice},
		{"zero price", us, func(b *Bar) { b.Low = decimal.Zero }, now, ErrBadPrice},
		{"negative price", us, func(b *Bar) { b.Open = dec("-1") }, now, ErrBadPrice},
		{"zero prev close", us, func(b *Bar) { b.PrevClose = decPtr("0") }, now, ErrBadPrice},
		{"negative volume", us, func(b *Bar) { b.Volume = -1 }, now, ErrNegativeVolume},
		{"negative turnover", us, func(b *Bar) { b.Turnover = decPtr("-1") }, now, ErrTurnoverMismatch},
		// 100 shares at 10 trade 1000; 100 times the turnover is the lots-versus-shares mix-up.
		{"100x turnover", us, func(b *Bar) { b.Turnover = decPtr("100000") }, now, ErrTurnoverMismatch},
		{"100x volume", us, func(b *Bar) { b.Volume = 10000 }, now, ErrTurnoverMismatch},
		{"just under 0.5", us, func(b *Bar) { b.Turnover = decPtr("499.99") }, now, ErrTurnoverMismatch},
		{"just over 2", us, func(b *Bar) { b.Turnover = decPtr("2000.01") }, now, ErrTurnoverMismatch},
	}
	for _, c := range cases {
		b := ok()
		c.mutate(&b)
		if err := Validate(c.id, b, c.now); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}

	accepted := []struct {
		name   string
		id     ID
		mutate func(*Bar)
		now    time.Time
	}{
		{"turnover at 0.5", us, func(b *Bar) { b.Turnover = decPtr("500") }, now},
		{"turnover at 2", us, func(b *Bar) { b.Turnover = decPtr("2000") }, now},
		{"no turnover", us, func(b *Bar) { b.Turnover = nil }, now},
		{"no prev close", us, func(b *Bar) { b.PrevClose = nil }, now},
		{"zero volume with turnover", us, func(b *Bar) { b.Volume = 0; b.Turnover = decPtr("5") }, now},
		{"zero turnover is unknown", us, func(b *Bar) { b.Turnover = decPtr("0") }, now},
		{"flat bar", us, func(b *Bar) { *b = flat(day(2024, 6, 12), "10", 0) }, now},
		// 17:00 UTC is already 2024-06-13 01:00 in Hong Kong, but still the 12th in New York.
		{"hk next day", hk, func(b *Bar) { b.TradeDate = day(2024, 6, 13); b.Turnover = decPtr("1000") }, utc(2024, 6, 12, 17, 0, 0)},
		// An index's volume and turnover have no share semantics, so no ratio is enforced.
		{"index turnover", hsi, func(b *Bar) { b.Turnover = decPtr("100000000") }, now},
	}
	for _, c := range accepted {
		b := ok()
		c.mutate(&b)
		if err := Validate(c.id, b, c.now); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	// The same instant is still the 12th in New York, so the 13th is a future day there.
	b := ok()
	b.TradeDate = day(2024, 6, 13)
	if err := Validate(us, b, utc(2024, 6, 12, 17, 0, 0)); !errors.Is(err, ErrFutureDate) {
		t.Errorf("us next day err = %v", err)
	}
	if err := Validate(ID{"JP", "stock", "7203"}, ok(), now); !errors.Is(err, ErrInvalidID) {
		t.Errorf("unknown market err = %v", err)
	}
}
