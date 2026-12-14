package security

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"time"

	"github.com/shopspring/decimal"
)

// Adjustment modes.
const (
	ModeRaw       = "raw"        // as traded
	ModeSplitOnly = "split_only" // only splits and bonus shares, volume scaled the other way
	ModeQFQ       = "qfq"        // forward adjusted: ex-rights/ex-dividend reference prices, history scaled down
	ModeHFQ       = "hfq"        // backward adjusted: divide by all supplied active factors with e <= d
)

// Reasons an adjustment is refused.
var (
	ErrUnknownMode   = errors.New("unknown adjustment mode")
	ErrUnsortedBars  = errors.New("bars are not in strictly ascending date order")
	ErrInvalidAction = errors.New("invalid corporate action")
	ErrIncomplete    = errors.New("incomplete data for adjustment")
	ErrOverflow      = errors.New("adjusted value out of range")
)

const (
	factorPlaces = 16 // precision of the factors and quotients; prices are rounded to 6 places last
	pricePlaces  = 6
)

// Action is the corporate action effective on one ex-date: SplitFactor shares after per share before (1 for none;
// 10-for-1 is 10, 1-for-10 is 0.1, "10 送 8 转 12" is 3), the pre-tax cash dividend per share in DividendCurrency,
// and a rights issue of RightsRatio new shares per share at RightsPrice. Active is false for a retracted event.
type Action struct {
	ExDate           time.Time
	SplitFactor      decimal.Decimal
	CashDividend     decimal.Decimal
	DividendCurrency string
	RightsRatio      decimal.Decimal
	RightsPrice      *decimal.Decimal
	Active           bool
}

var one = decimal.NewFromInt(1)

func validateAction(a Action) error {
	switch {
	case !a.SplitFactor.IsPositive():
		return fmt.Errorf("%w: %s split factor %s is not positive", ErrInvalidAction, a.ExDate.Format(time.DateOnly), a.SplitFactor)
	case a.CashDividend.IsNegative():
		return fmt.Errorf("%w: %s cash dividend %s is negative", ErrInvalidAction, a.ExDate.Format(time.DateOnly), a.CashDividend)
	case a.RightsRatio.IsNegative():
		return fmt.Errorf("%w: %s rights ratio %s is negative", ErrInvalidAction, a.ExDate.Format(time.DateOnly), a.RightsRatio)
	case a.RightsPrice != nil && a.RightsPrice.IsNegative():
		return fmt.Errorf("%w: %s rights price %s is negative", ErrInvalidAction, a.ExDate.Format(time.DateOnly), a.RightsPrice)
	}
	return nil
}

// activeActions drops the retracted events first, then validates, orders by ex-date and refuses two live events on
// one ex-date (the repository hands over the latest active revision of each).
func activeActions(actions []Action) ([]Action, error) {
	var live []Action
	for _, a := range actions {
		if !a.Active {
			continue
		}
		if err := validateAction(a); err != nil {
			return nil, err
		}
		live = append(live, a)
	}
	sort.SliceStable(live, func(i, j int) bool { return live[i].ExDate.Before(live[j].ExDate) })
	for i := 1; i < len(live); i++ {
		if live[i].ExDate.Equal(live[i-1].ExDate) {
			return nil, fmt.Errorf("%w: two active actions on %s", ErrInvalidAction, live[i].ExDate.Format(time.DateOnly))
		}
	}
	return live, nil
}

// ExRightsFactor is f_e = (C − D + P·R) / (C·(S + R)) for one ex-date, C being the unadjusted close of the day
// before it. Without a dividend or rights the factor is 1/S and C is not needed. A dividend in a currency other
// than the security's (or with none stated), or one that would leave a non-positive reference price, is dropped
// together with the rights terms, leaving the share-capital term 1/(S+R) and a warning: the factor is never zero
// or negative. A rights issue without a price, or a dividend/rights factor without a previous close, is
// ErrIncomplete.
func ExRightsFactor(prevClose *decimal.Decimal, a Action, currency string) (decimal.Decimal, []string, error) {
	if err := validateAction(a); err != nil {
		return decimal.Zero, nil, err
	}
	hasCash, hasRights := a.CashDividend.IsPositive(), a.RightsRatio.IsPositive()
	if hasRights && a.RightsPrice == nil {
		return decimal.Zero, nil, fmt.Errorf("%w: 配股缺少配股价", ErrIncomplete)
	}
	shares := a.SplitFactor.Add(a.RightsRatio)
	shareOnly := one.DivRound(shares, factorPlaces)
	if !hasCash && !hasRights {
		return shareOnly, nil, nil
	}
	if hasCash && a.DividendCurrency != currency {
		reason := fmt.Sprintf("现金分红币种 %s 与标的币种 %s 不一致", a.DividendCurrency, currency)
		if a.DividendCurrency == "" {
			reason = fmt.Sprintf("现金分红未标注币种（标的币种 %s）", currency)
		}
		return shareOnly, []string{reason + "，已忽略分红与配股价项，仅按股本变动复权"}, nil
	}
	if prevClose == nil || !prevClose.IsPositive() {
		return decimal.Zero, nil, fmt.Errorf("%w: 缺少除权日前一交易日的未复权收盘价（前收）", ErrIncomplete)
	}
	numerator := *prevClose
	if hasCash {
		numerator = numerator.Sub(a.CashDividend)
	}
	if hasRights {
		numerator = numerator.Add(a.RightsPrice.Mul(a.RightsRatio))
	}
	if !numerator.IsPositive() {
		return shareOnly, []string{fmt.Sprintf("除权参考价分子非正（前收 %s，分红 %s），已忽略分红与配股价项，仅按股本变动复权", prevClose, a.CashDividend)}, nil
	}
	return numerator.DivRound(prevClose.Mul(shares), factorPlaces), nil, nil
}

func cloneBars(bars []Bar) []Bar {
	out := make([]Bar, len(bars))
	for i, b := range bars {
		out[i] = b
		if b.PrevClose != nil {
			p := *b.PrevClose
			out[i].PrevClose = &p
		}
		if b.Turnover != nil {
			v := *b.Turnover
			out[i].Turnover = &v
		}
	}
	return out
}

func checkAscending(bars []Bar) error {
	for i := 1; i < len(bars); i++ {
		if !bars[i].TradeDate.After(bars[i-1].TradeDate) {
			return fmt.Errorf("%w: %s after %s", ErrUnsortedBars, bars[i].TradeDate.Format(time.DateOnly), bars[i-1].TradeDate.Format(time.DateOnly))
		}
	}
	return nil
}

// scalePrice is price × mul ÷ div; a price that is not scaled keeps its digits, a scaled one is rounded to 6 places
// last and must stay positive.
func scalePrice(price, mul, div decimal.Decimal) (decimal.Decimal, error) {
	if mul.Equal(one) && div.Equal(one) {
		return price, nil
	}
	scaled := price.Mul(mul).DivRound(div, factorPlaces).Round(pricePlaces)
	if !scaled.IsPositive() {
		return decimal.Zero, fmt.Errorf("%w: price %s scales to %s", ErrOverflow, price, scaled)
	}
	return scaled, nil
}

func scaleBarPrices(b *Bar, mul, div decimal.Decimal) error {
	for _, price := range []*decimal.Decimal{&b.Open, &b.High, &b.Low, &b.Close} {
		scaled, err := scalePrice(*price, mul, div)
		if err != nil {
			return err
		}
		*price = scaled
	}
	if b.PrevClose != nil {
		scaled, err := scalePrice(*b.PrevClose, mul, div)
		if err != nil {
			return err
		}
		b.PrevClose = &scaled
	}
	return nil
}

// toInt64 rounds half away from zero and refuses what an int64 cannot hold.
func toInt64(v decimal.Decimal) (int64, error) {
	whole := v.Round(0).BigInt()
	if !whole.IsInt64() {
		return 0, fmt.Errorf("%w: volume %s", ErrOverflow, v.StringFixed(0))
	}
	return whole.Int64(), nil
}

func volumeTimes(volume int64, factor decimal.Decimal) (int64, error) {
	if factor.Equal(one) {
		return volume, nil
	}
	return toInt64(decimal.NewFromBigInt(big.NewInt(volume), 0).Mul(factor))
}

// A caller can supply an exchange-verified raw PrevClose on the ex-date,
// including across closures and confirmed suspensions. But the stored value is a per-day optional column that can go
// stale when the prior session's close is revised: when the immediately preceding weekday bar is in the series, its
// raw close from the same input wins, and PrevClose only fills a prior session the series does not contain.
func previousClose(bars []Bar, at int, ex time.Time) *decimal.Decimal {
	if at == len(bars) || !bars[at].TradeDate.Equal(ex) {
		return nil
	}
	if at == 0 {
		return bars[at].PrevClose
	}
	previous := ex.AddDate(0, 0, -1)
	for previous.Weekday() == time.Saturday || previous.Weekday() == time.Sunday {
		previous = previous.AddDate(0, 0, -1)
	}
	if bars[at-1].TradeDate.Equal(previous) {
		return &bars[at-1].Close
	}
	return bars[at].PrevClose
}

// Adjust derives a price series from raw bars (strictly ascending dates) and the corporate actions of the security,
// in the currency it trades in. raw returns a copy. split_only divides prices by the product of the later splits and
// multiplies volume by it. qfq multiplies prices before each ex-date by that day's f_e (only factors of later ex-dates
// touch a bar); hfq divides by every supplied active factor with e <= d. Both keep volume.
// Cash and rights require a verified raw previous close (see previousClose). A
// qfq or split_only action on or before the first bar touches no bar and is ignored, and an hfq action after the last
// bar likewise. A qfq cash or rights action after the last bar has no previous close in the series and is
// ErrIncomplete (a pure split after it still applies 1/S). Rounding to 6 price places and to whole shares comes last.
// The warnings tell what was simplified, one per action.
func Adjust(bars []Bar, actions []Action, mode, currency string) ([]Bar, []string, error) {
	return adjust(bars, actions, mode, currency, previousClose)
}

// AdjustWithCalendar can also resolve the previous observed close across
// holidays and independently verified full-session suspensions. It never
// invents a bar or persists a previous-close field across a suspension.
func AdjustWithCalendar(bars []Bar, actions []Action, mode, currency string, calendar Calendar, suspended []time.Time) ([]Bar, []string, error) {
	excused := make(map[time.Time]bool, len(suspended))
	for _, d := range suspended {
		excused[dayOf(d)] = true
	}
	resolve := func(rows []Bar, at int, ex time.Time) *decimal.Decimal {
		trading, known := calendar.IsTradingDay(ex)
		if !known || !trading {
			return nil
		}
		// The immediately preceding session decides: in the series its raw close wins over a possibly stale PrevClose.
		if at < len(rows) && at > 0 {
			prev := rows[at-1]
			for d := ex.AddDate(0, 0, -1); !d.Before(prev.TradeDate); d = d.AddDate(0, 0, -1) {
				trading, known := calendar.IsTradingDay(d)
				if !known {
					break
				}
				if trading && !excused[d] {
					if d.Equal(prev.TradeDate) {
						return &prev.Close
					}
					break
				}
			}
		}
		if at < len(rows) && rows[at].TradeDate.Equal(ex) && rows[at].PrevClose != nil {
			return rows[at].PrevClose
		}
		return nil
	}
	return adjust(bars, actions, mode, currency, resolve)
}

func adjust(bars []Bar, actions []Action, mode, currency string, resolve func([]Bar, int, time.Time) *decimal.Decimal) ([]Bar, []string, error) {
	switch mode {
	case ModeRaw, ModeSplitOnly, ModeQFQ, ModeHFQ:
	default:
		return nil, nil, fmt.Errorf("%w: %q", ErrUnknownMode, mode)
	}
	if err := checkAscending(bars); err != nil {
		return nil, nil, err
	}
	out := cloneBars(bars)
	if mode == ModeRaw || len(bars) == 0 {
		return out, nil, nil
	}
	live, err := activeActions(actions)
	if err != nil {
		return nil, nil, err
	}

	first, last := bars[0].TradeDate, bars[len(bars)-1].TradeDate
	var warnings []string
	factors := make([]decimal.Decimal, len(live))
	if mode != ModeSplitOnly {
		at := 0
		for i, a := range live {
			if mode == ModeQFQ && !a.ExDate.After(first) || mode == ModeHFQ && a.ExDate.After(last) {
				continue
			}
			// The close before an ex-date beyond the series is not in the series: the last bar may be sessions away, so
			// a cash or rights factor cannot be computed (a pure split needs no previous close).
			if mode == ModeQFQ && a.ExDate.After(last) && (a.CashDividend.IsPositive() || a.RightsRatio.IsPositive()) {
				return nil, nil, fmt.Errorf("除权日 %s: %w: 缺少除权日前一交易日的未复权收盘价（前收，除权日晚于最后一根日线 %s）",
					a.ExDate.Format(time.DateOnly), ErrIncomplete, last.Format(time.DateOnly))
			}
			for at < len(bars) && bars[at].TradeDate.Before(a.ExDate) {
				at++
			}
			prev := resolve(bars, at, a.ExDate)
			f, factorWarnings, err := ExRightsFactor(prev, a, currency)
			if err != nil {
				return nil, nil, fmt.Errorf("除权日 %s: %w", a.ExDate.Format(time.DateOnly), err)
			}
			factors[i] = f
			for _, w := range factorWarnings {
				warnings = append(warnings, fmt.Sprintf("除权日 %s: %s", a.ExDate.Format(time.DateOnly), w))
			}
		}
	}

	// Accumulate exact prefix products for hfq and suffix products for
	// forward modes. Each event enters the product once, before rounding.
	product := one
	left, right := 0, len(live)
	for step := range out {
		i := step
		mul, div := one, one
		if mode == ModeHFQ {
			for left < len(live) && !live[left].ExDate.After(out[i].TradeDate) {
				product = product.Mul(factors[left])
				left++
			}
			div = product
		} else {
			i = len(out) - 1 - step
			for right > 0 && live[right-1].ExDate.After(out[i].TradeDate) {
				right--
				factor := factors[right]
				if mode == ModeSplitOnly {
					factor = live[right].SplitFactor
				}
				product = product.Mul(factor)
			}
			if mode == ModeQFQ {
				mul = product
			} else {
				div = product
			}
		}
		if err := scaleBarPrices(&out[i], mul, div); err != nil {
			return nil, nil, err
		}
		if mode == ModeSplitOnly {
			if out[i].Volume, err = volumeTimes(out[i].Volume, div); err != nil {
				return nil, nil, err
			}
		}
	}
	return out, warnings, nil
}

// RestoreRaw undoes the split scaling a vendor such as Yahoo applies to the whole history it returns: each bar of
// the target span is multiplied back by the product of the splits after its day (prices up, volume down), so the
// stored values are what was traded. actions must be the complete split chain from the span's start to the present,
// also those after span.End; they are used for the restoration only. Bars outside the span are dropped. Only split
// factors count, retracted actions are ignored, and nothing is rounded before the product is complete.
func RestoreRaw(bars []Bar, actions []Action, span Span) ([]Bar, error) {
	live, err := activeActions(actions)
	if err != nil {
		return nil, err
	}
	var out []Bar
	for _, b := range cloneBars(bars) {
		if b.TradeDate.Before(span.Start) || b.TradeDate.After(span.End) {
			continue
		}
		lambda := one
		for _, a := range live {
			if a.ExDate.After(b.TradeDate) {
				lambda = lambda.Mul(a.SplitFactor)
			}
		}
		if err := scaleBarPrices(&b, lambda, one); err != nil {
			return nil, err
		}
		if !lambda.Equal(one) {
			volume := decimal.NewFromBigInt(big.NewInt(b.Volume), 0).DivRound(lambda, 0)
			if b.Volume, err = toInt64(volume); err != nil {
				return nil, err
			}
		}
		out = append(out, b)
	}
	return out, nil
}
