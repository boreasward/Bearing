package view

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
)

// ErrUnknownTicker is a stock that is neither watched nor held.
var ErrUnknownTicker = errors.New("unknown_ticker")

type watchRow struct {
	Ticker    string
	Thesis    *string
	Industry  *string
	ChainNote *string
}

// Today is what the day asks of a stock.
type Today struct {
	Kind string  `json:"kind"`
	Text *string `json:"text"`
}

// Level is the nearest key level on one side of the close.
type Level struct {
	Price string          `json:"price"`
	Text  json.RawMessage `json:"text"`
	Pct   *string         `json:"pct"`
}

// Nearest levels above and below.
type Nearest struct {
	Above *Level `json:"above"`
	Below *Level `json:"below"`
}

// Item is one row of the watchlist page.
type Item struct {
	Ticker    string          `json:"ticker"`
	Industry  *string         `json:"industry"`
	ChainNote *string         `json:"chain_note"`
	Thesis    *string         `json:"thesis"`
	Role      string          `json:"role"`
	Status    json.RawMessage `json:"status"`
	Trend     json.RawMessage `json:"trend"`
	TrendText json.RawMessage `json:"trend_text"`
	Today     Today           `json:"today"`
	Nearest   Nearest         `json:"nearest"`
	PlanID    *int64          `json:"plan_id"`

	gap *decimal.Decimal
}

// Overview is the body of GET /api/watchlist.
type Overview struct {
	Session basis.Date `json:"session"`
	Cap     int        `json:"cap"`
	Items   []Item     `json:"items"`
}

// checkupBody is the part of a stored check-up the rows are built from.
type checkupBody struct {
	Ticker    string          `json:"ticker"`
	Role      string          `json:"role"`
	Status    json.RawMessage `json:"status"`
	Trend     json.RawMessage `json:"trend"`
	TrendText json.RawMessage `json:"trend_text"`
	Close     *string         `json:"close"`
	Levels    map[string][]struct {
		Price string          `json:"price"`
		Text  json.RawMessage `json:"text"`
	} `json:"levels"`
	Signals []struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	} `json:"signals"`
}

// page is what both watchlist endpoints start from (facts.watchlist._context).
type page struct {
	stored  map[string]json.RawMessage
	roles   map[string]string
	watch   map[string]watchRow
	plans   map[string]portfolioclient.PlanRef
	actions map[string]portfolioclient.Action

	// for the stocks without a stored check-up (added after the daily run)
	tx       *gorm.DB
	asOf     facts.AsOf
	industry map[string]*facts.Industry
	spy      []indicators.Bar
}

func read(tx *gorm.DB, env Env, plans portfolioclient.PlanContext) (page, error) {
	p := page{
		stored: map[string]json.RawMessage{}, roles: map[string]string{}, watch: map[string]watchRow{},
		plans: map[string]portfolioclient.PlanRef{}, actions: plans.Actions, tx: tx,
		asOf: facts.AsOf{Session: env.Session.Time(), Cutoff: env.CutoffAt, Config: env.Cfg},
	}
	var checkups []struct {
		Ticker string
		Body   json.RawMessage
	}
	err := tx.Raw("SELECT ticker, body FROM v3_checkups WHERE run_id = (SELECT run_id FROM v3_runs WHERE session = ? "+
		"ORDER BY created_at DESC, id DESC LIMIT 1) ORDER BY ticker", env.Session).Scan(&checkups).Error
	if err != nil {
		return page{}, err
	}
	for _, c := range checkups {
		p.stored[c.Ticker] = c.Body
	}
	var watched []watchRow
	err = tx.Raw("SELECT ticker, thesis, industry, chain_note FROM watchlist_items WHERE status = 'active' ORDER BY ticker").
		Scan(&watched).Error
	if err != nil {
		return page{}, err
	}
	for _, row := range watched {
		ticker := strings.ToUpper(row.Ticker)
		p.watch[ticker], p.roles[ticker] = row, "watch"
	}
	for _, plan := range plans.Plans { // newest first: the oldest of a ticker wins, as in the Python dict
		ticker := strings.ToUpper(plan.Ticker)
		p.plans[ticker] = plan
		if plan.Status == "open" {
			p.roles[ticker] = "holding"
		}
	}
	return p, nil
}

// body is the stock's stored check-up, or one computed now and not stored (facts.watchlist._body).
func (p *page) body(ticker string) (json.RawMessage, checkupBody, error) {
	raw, ok := p.stored[ticker]
	if !ok {
		var err error
		if raw, err = p.compute(ticker); err != nil {
			return nil, checkupBody{}, fmt.Errorf("check-up of %s: %w", ticker, err)
		}
	}
	var body checkupBody
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, checkupBody{}, fmt.Errorf("check-up of %s: %w", ticker, err)
	}
	return raw, body, nil
}

func (p *page) compute(ticker string) (json.RawMessage, error) {
	if p.spy == nil {
		var err error
		if p.spy, err = facts.BenchmarkBars(p.tx, p.asOf); err != nil {
			return nil, err
		}
		if p.industry, err = facts.RunIndustry(p.tx, p.asOf.Session); err != nil {
			return nil, err
		}
	}
	row, err := facts.CheckupFor(p.tx, ticker, p.roles[ticker], p.asOf, p.industry, p.spy)
	if err != nil {
		return nil, err
	}
	return json.Marshal(row)
}

func (p page) today(ticker string, body checkupBody) Today {
	var buys []string
	weakening := false
	for _, signal := range body.Signals {
		if buyRank(signal.Kind) >= 0 {
			buys = append(buys, signal.Text)
		}
		weakening = weakening || signal.Kind == "weakening"
	}
	if len(buys) > 0 {
		text := strings.Join(buys, "、")
		return Today{"signal", &text}
	}
	if action, ok := p.actions[ticker]; ok && instructionKinds[action.Kind] {
		text := action.Text
		if action.Kind == "sell_next_open" && action.Reason != nil && *action.Reason != "" {
			text += "：" + *action.Reason
		}
		return Today{"instruction", &text}
	}
	if weakening {
		text := signals.Text["weakening"]
		return Today{"warning", &text}
	}
	return Today{Kind: "none"}
}

// nearest is the first level of one side with its distance from the close.
func nearest(body checkupBody, close decimal.Decimal, side string) (*Level, *decimal.Decimal, error) {
	found := body.Levels[side]
	if len(found) == 0 {
		return nil, nil, nil
	}
	price, err := basis.Parse(found[0].Price)
	if err != nil {
		return nil, nil, err
	}
	pct, err := basis.QuoQuantize(basis.Sub(price, close), close, -4, basis.HalfUp)
	if err != nil {
		return nil, nil, err
	}
	text := pct.String()
	gap := pct.Decimal().Abs()
	return &Level{Price: found[0].Price, Text: found[0].Text, Pct: &text}, &gap, nil
}

func (p page) item(ticker string, body checkupBody) (Item, error) {
	item := Item{
		Ticker: body.Ticker, Role: body.Role, Status: body.Status, Trend: body.Trend, TrendText: body.TrendText,
		Today: p.today(ticker, body),
	}
	if watch, ok := p.watch[ticker]; ok {
		item.Industry, item.ChainNote, item.Thesis = watch.Industry, watch.ChainNote, watch.Thesis
	}
	plan, planned := p.plans[ticker]
	if planned {
		item.PlanID = &plan.ID
	}
	if item.Thesis == nil || *item.Thesis == "" { // thesis = watch.thesis or plan.thesis
		item.Thesis = nil
		if planned {
			item.Thesis = &plan.Thesis
		}
	}
	if body.Close == nil || *body.Close == "" {
		return item, nil
	}
	close, err := basis.Parse(*body.Close)
	if err != nil {
		return Item{}, fmt.Errorf("check-up of %s: %w", ticker, err)
	}
	if close.IsZero() {
		return item, nil
	}
	var above, below *decimal.Decimal
	if item.Nearest.Above, above, err = nearest(body, close, "above"); err != nil {
		return Item{}, err
	}
	if item.Nearest.Below, below, err = nearest(body, close, "below"); err != nil {
		return Item{}, err
	}
	for _, gap := range []*decimal.Decimal{above, below} {
		if gap != nil && (item.gap == nil || gap.Cmp(*item.gap) < 0) {
			item.gap = gap
		}
	}
	return item, nil
}

// less is the page order: signals and instructions first, then holdings, then by distance to the nearest key level.
func less(a, b Item) bool {
	acts := func(i Item) bool { return i.Today.Kind == "signal" || i.Today.Kind == "instruction" }
	switch {
	case acts(a) != acts(b):
		return acts(a)
	case (a.Role == "holding") != (b.Role == "holding"):
		return a.Role == "holding"
	case (a.gap == nil) != (b.gap == nil):
		return b.gap == nil
	case a.gap != nil && a.gap.Cmp(*b.gap) != 0:
		return a.gap.Cmp(*b.gap) < 0
	}
	return a.Ticker < b.Ticker
}

// ReadOverview is facts.watchlist.overview.
func ReadOverview(tx *gorm.DB, env Env, plans portfolioclient.PlanContext) (Overview, error) {
	p, err := read(tx, env, plans)
	if err != nil {
		return Overview{}, err
	}
	var tickers []string
	for ticker := range p.roles {
		tickers = append(tickers, ticker)
	}
	slices.Sort(tickers)
	out := Overview{Session: env.Session, Cap: env.Cfg.V3.WatchCap, Items: []Item{}}
	for _, ticker := range tickers {
		_, body, err := p.body(ticker)
		if err != nil {
			return Overview{}, err
		}
		item, err := p.item(ticker, body)
		if err != nil {
			return Overview{}, err
		}
		out.Items = append(out.Items, item)
	}
	sort.SliceStable(out.Items, func(i, j int) bool { return less(out.Items[i], out.Items[j]) })
	return out, nil
}

// Detail is one stock's page. Plan holds the card of the active plan, which the caller fetches by PlanID.
type Detail struct {
	Item    Item            `json:"item"`
	Checkup json.RawMessage `json:"checkup"`
	Plan    json.RawMessage `json:"plan"`
	Stats   []KindStats     `json:"stats"`
}

// ReadDetail is facts.watchlist.detail for an upper-case ticker.
func ReadDetail(tx *gorm.DB, env Env, plans portfolioclient.PlanContext, ticker string) (Detail, error) {
	p, err := read(tx, env, plans)
	if err != nil {
		return Detail{}, err
	}
	if _, ok := p.roles[ticker]; !ok {
		return Detail{}, ErrUnknownTicker
	}
	raw, body, err := p.body(ticker)
	if err != nil {
		return Detail{}, err
	}
	item, err := p.item(ticker, body)
	if err != nil {
		return Detail{}, err
	}
	stats, err := SignalStats(tx, env.Cfg.V3.SignalHorizons, env.Cfg.V3.SignalMinSample)
	if err != nil {
		return Detail{}, err
	}
	out := Detail{Item: item, Checkup: raw, Stats: []KindStats{}}
	for _, row := range stats.Kinds {
		for _, signal := range body.Signals {
			if signal.Kind == row.Kind {
				out.Stats = append(out.Stats, row)
				break
			}
		}
	}
	return out, nil
}
