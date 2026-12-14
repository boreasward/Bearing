package collect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

const (
	foundationProfiles = "md_securities"
	foundationIndices  = "md_index_bars"
	foundationStocks   = "md_daily_bars"
)

// FoundationInput is the internal foundation collection request.
type FoundationInput struct {
	Families           []string
	Targets            []string
	Markets            []string
	IncludeCoreIndices bool
	VerifyBackup       bool
	Start              string
	End                string
	Session            string
	Now                time.Time
	RunID              string
	Trigger            string
}

// FoundationConfig contains validated exchange calendars and the verified index mappings.
type FoundationConfig struct {
	Calendars map[string]security.Calendar
	Indices   []security.IndexSeed
}

func LoadFoundationConfig(root string) (FoundationConfig, error) {
	cfg := FoundationConfig{Calendars: make(map[string]security.Calendar)}
	for _, market := range []string{security.MarketUS, security.MarketCN, security.MarketHK} {
		data, err := os.ReadFile(filepath.Join(root, "config/calendars", strings.ToLower(market)+".json"))
		if err != nil {
			return cfg, err
		}
		cal, err := security.ParseCalendarJSON(data)
		if err != nil {
			return cfg, err
		}
		if cal.Market != market || len(cal.Sources) == 0 {
			return cfg, fmt.Errorf("unverified exchange calendar for %s", market)
		}
		cfg.Calendars[market] = cal
	}
	data, err := os.ReadFile(filepath.Join(root, "config/universes/core_indices.json"))
	if err != nil {
		return cfg, err
	}
	cfg.Indices, err = security.ParseCoreIndicesJSON(data)
	return cfg, err
}

type foundationPlan struct {
	families map[string]bool
	targets  []security.ID
	span     security.Span
	session  time.Time
}

func (cfg FoundationConfig) plan(input FoundationInput) (foundationPlan, error) {
	plan := foundationPlan{families: make(map[string]bool)}
	invalid := func(reason string) (foundationPlan, error) { return foundationPlan{}, &InvalidError{Reason: reason} }
	if len(input.Families) == 0 {
		return invalid("families 不能为空")
	}
	for _, family := range input.Families {
		switch family {
		case foundationProfiles, foundationIndices, foundationStocks:
			plan.families[family] = true
		default:
			return invalid("未知基础数据族：" + family)
		}
	}
	session, err := time.Parse(time.DateOnly, input.Session)
	if err != nil || input.Now.IsZero() || strings.TrimSpace(input.RunID) == "" || strings.TrimSpace(input.Trigger) == "" {
		return invalid("需要 session（YYYY-MM-DD）、now、run_id 与 trigger")
	}
	switch input.Trigger {
	case "scheduled", "manual_batch", "manual_family", "manual_research", "data_request":
	default:
		return invalid("trigger 与 data_fetch_runs 不兼容")
	}
	plan.session = session
	end := session
	if input.End != "" {
		end, err = time.Parse(time.DateOnly, input.End)
		if err != nil || end.After(session) {
			return invalid("end 必须为不晚于 session 的 YYYY-MM-DD")
		}
	}
	start := end.AddDate(0, 0, -security.InitialDays)
	if input.Start != "" {
		start, err = time.Parse(time.DateOnly, input.Start)
		if err != nil || start.After(end) {
			return invalid("start 必须为不晚于 end 的 YYYY-MM-DD")
		}
	}
	plan.span = security.Span{Start: start, End: end}
	markets := make(map[string]bool)
	for _, market := range input.Markets {
		market = strings.ToUpper(strings.TrimSpace(market))
		if _, ok := security.Location(market); !ok {
			return invalid("不支持的市场：" + market)
		}
		markets[market] = true
	}
	seen := make(map[security.ID]bool)
	add := func(id security.ID) {
		if seen[id] || len(markets) > 0 && !markets[id.Market] {
			return
		}
		if plan.families[foundationProfiles] || plan.families[foundationBarFamily(id)] {
			seen[id] = true
			plan.targets = append(plan.targets, id)
		}
	}
	for _, target := range input.Targets {
		id, err := security.ParseID(target)
		if err != nil {
			return invalid(err.Error())
		}
		if id.AssetType == security.AssetIndex && cfg.index(id) == nil {
			return invalid("缺少已核实的核心指数映射：" + id.String())
		}
		if (len(markets) == 0 || markets[id.Market]) && !plan.families[foundationProfiles] && !plan.families[foundationBarFamily(id)] {
			return invalid("日线数据族与标的类型不匹配：" + id.String())
		}
		add(id)
	}
	if input.IncludeCoreIndices {
		for _, seed := range cfg.Indices {
			add(seed.ID)
		}
	}
	if len(plan.targets) == 0 {
		return invalid("没有符合市场筛选与数据族的标的")
	}
	return plan, nil
}

func (cfg FoundationConfig) index(id security.ID) *security.IndexSeed {
	for i := range cfg.Indices {
		if cfg.Indices[i].ID == id {
			return &cfg.Indices[i]
		}
	}
	return nil
}

func foundationBarFamily(id security.ID) string {
	if id.AssetType == security.AssetIndex {
		return foundationIndices
	}
	return foundationStocks
}

func foundationWindows(profile *model.Profile, requested security.Span, lastClose time.Time, explicitBars bool) []security.Span {
	if lastClose.IsZero() {
		return nil
	}
	if profile.InitialStart == nil || profile.InitialEnd == nil {
		if span, ok := security.InitialSpan(requested, lastClose, profile.ListedDate); ok {
			return []security.Span{span}
		}
		return nil
	}
	var spans []security.Span
	if explicitBars {
		spans = append(spans, requested)
	}
	for _, gap := range profile.InitialGaps {
		spans = append(spans, gap.Span)
	}
	out := spans[:0]
	for _, span := range spans {
		span.End = minDate(span.End, lastClose)
		if !span.End.Before(span.Start) {
			out = append(out, span)
		}
	}
	return security.MergeSpans(out)
}

func minDate(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxDate(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}

func intersects(span, limit security.Span) (security.Span, bool) {
	clipped := security.Span{Start: maxDate(span.Start, limit.Start), End: minDate(span.End, limit.End)}
	return clipped, !clipped.Start.IsZero() && !clipped.End.Before(clipped.Start)
}
