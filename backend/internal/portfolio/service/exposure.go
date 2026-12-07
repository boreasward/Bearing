package service

import (
	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// Exposure is the share of equity in open positions against the total cap (facts.exposure.exposure).
type Exposure struct {
	Pct        *basis.Dec // four places; nil without a positive equity
	Cap        decimal.Decimal
	Room       *basis.Dec // to the cent
	Incomplete bool       // a position has no close: the market value is understated
}

// ComputeExposure is the arithmetic.
func ComputeExposure(equity *decimal.Decimal, marketValue, cap decimal.Decimal, missingClose bool) Exposure {
	out := Exposure{Cap: cap, Incomplete: missingClose}
	if equity == nil || equity.Sign() <= 0 {
		return out
	}
	pct := basis.Quantize(basis.MustQuo(marketValue, *equity), -4, basis.HalfUp)
	room := basis.Sub(basis.Mul(*equity, cap), marketValue)
	if room.Sign() < 0 {
		room = basis.Zero()
	}
	rounded := basis.Quantize(room, -2, basis.HalfUp)
	out.Pct, out.Room = &pct, &rounded
	return out
}

// ExposurePayload is deps.exposure_payload: texts in positional notation.
type ExposurePayload struct {
	Pct        *string `json:"pct"`
	Cap        string  `json:"cap"`
	Room       *string `json:"room"`
	Incomplete bool    `json:"incomplete"`
}

// Payload renders the exposure for the pages.
func (e Exposure) Payload() ExposurePayload {
	text := func(d *basis.Dec) *string {
		if d == nil {
			return nil
		}
		s := d.String()
		return &s
	}
	return ExposurePayload{Pct: text(e.Pct), Cap: basis.Fixed(e.Cap), Room: text(e.Room), Incomplete: e.Incomplete}
}

// exposureOf is exposure_row computed from a view already read.
func exposureOf(env Env, view AccountView, book Book) Exposure {
	var equity *decimal.Decimal
	if view.SizingSnapshot != nil {
		value := view.SizingSnapshot.Equity.Decimal()
		equity = &value
	}
	missing := false
	for _, p := range view.Ledger.Positions {
		missing = missing || p.MarketValue == nil
	}
	cap := basis.MustParse(basis.PyFloatRepr(env.Cfg.Workbench.TotalCap))
	return ComputeExposure(equity, book.View.MarketValue, cap, missing)
}

// AccountPage is GET /api/account: the account view plus the exposure.
type AccountPage struct {
	AccountView
	Exposure ExposurePayload `json:"exposure"`
}

// ReadAccountPage reads both over one transaction.
func ReadAccountPage(tx *gorm.DB, env Env) (AccountPage, error) {
	book, err := ReadBook(tx, env)
	if err != nil {
		return AccountPage{}, err
	}
	view, err := accountView(tx, env, book)
	if err != nil {
		return AccountPage{}, err
	}
	return AccountPage{AccountView: view, Exposure: exposureOf(env, view, book).Payload()}, nil
}
