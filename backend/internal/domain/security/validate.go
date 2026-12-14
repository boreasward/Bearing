package security

import (
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

// Reasons a bar is refused; Validate wraps one of them with the details.
var (
	ErrBadDate          = errors.New("invalid trade date")
	ErrFutureDate       = errors.New("trade date is in the future")
	ErrBadPrice         = errors.New("invalid price")
	ErrNegativeVolume   = errors.New("negative volume")
	ErrTurnoverMismatch = errors.New("turnover does not match volume and close")
)

var (
	minTurnoverRatio = decimal.RequireFromString("0.5")
	maxTurnoverRatio = decimal.RequireFromString("2")
)

// Bar is one raw (unadjusted) daily bar. TradeDate is the exchange's local date as 00:00 UTC; Volume is shares for a
// stock; PrevClose and Turnover (traded amount in the quote currency) are absent when the source has none.
type Bar struct {
	TradeDate              time.Time
	Open, High, Low, Close decimal.Decimal
	PrevClose              *decimal.Decimal
	Volume                 int64
	Turnover               *decimal.Decimal
}

// Validate is the gate every bar passes before it is stored: a UTC-midnight trade date not later than the market's
// local date at now, 0 < low <= open, close <= high, a positive prev_close, non-negative volume and turnover, and
// for a stock whose volume and turnover are both positive, turnover / (volume * close) within [0.5, 2] (which
// catches a lot-versus-share mix-up of 100x).
func Validate(id ID, bar Bar, now time.Time) error {
	zone, ok := Location(id.Market)
	if !ok {
		return fmt.Errorf("%w: market %q", ErrInvalidID, id.Market)
	}
	if bar.TradeDate.IsZero() || !bar.TradeDate.Equal(dayOf(bar.TradeDate)) {
		return fmt.Errorf("%w: %v is not a local date at 00:00 UTC", ErrBadDate, bar.TradeDate)
	}
	if today := dayOf(now.In(zone)); bar.TradeDate.After(today) {
		return fmt.Errorf("%w: %s after %s %s", ErrFutureDate, bar.TradeDate.Format(time.DateOnly), id.Market, today.Format(time.DateOnly))
	}
	for i, price := range [...]decimal.Decimal{bar.Open, bar.High, bar.Low, bar.Close} {
		name := [...]string{"open", "high", "low", "close"}[i]
		if !price.IsPositive() {
			return fmt.Errorf("%w: %s %s is not positive", ErrBadPrice, name, price)
		}
	}
	if bar.Low.GreaterThan(bar.Open) || bar.Low.GreaterThan(bar.Close) || bar.High.LessThan(bar.Open) || bar.High.LessThan(bar.Close) ||
		bar.Low.GreaterThan(bar.High) {
		return fmt.Errorf("%w: open %s high %s low %s close %s", ErrBadPrice, bar.Open, bar.High, bar.Low, bar.Close)
	}
	if bar.PrevClose != nil && !bar.PrevClose.IsPositive() {
		return fmt.Errorf("%w: prev_close %s is not positive", ErrBadPrice, bar.PrevClose)
	}
	if bar.Volume < 0 {
		return fmt.Errorf("%w: %d", ErrNegativeVolume, bar.Volume)
	}
	if bar.Turnover != nil && bar.Turnover.IsNegative() {
		return fmt.Errorf("%w: turnover %s is negative", ErrTurnoverMismatch, bar.Turnover)
	}
	// A turnover of 0 next to traded volume is how sources say "unknown", so only a positive one is compared.
	if id.AssetType == AssetStock && bar.Turnover != nil && bar.Turnover.IsPositive() && bar.Volume > 0 {
		ratio := bar.Turnover.Div(decimal.NewFromInt(bar.Volume).Mul(bar.Close))
		if ratio.LessThan(minTurnoverRatio) || ratio.GreaterThan(maxTurnoverRatio) {
			return fmt.Errorf("%w: turnover/(volume*close) = %s", ErrTurnoverMismatch, ratio.StringFixed(4))
		}
	}
	return nil
}
