package brief

// The ten-section Markdown of the brief and the error brief (v3.5 spec §5.8), line for line as facts/brief.py.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/regime"
)

var (
	stateText         = map[string]string{"strong": "强", "weak": "弱", "mixed": "混合"}
	tierText          = map[string]string{"favorable": "有利", "neutral": "中性", "unfavorable": "不利", "insufficient": "样本不足"}
	reviewVerdictText = map[string]string{"holds": "成立", "broken": "不成立", "unknown": "无法判断"}
	agentOutcomes     = []string{"planned", "vetoed", "unknown"} // the agent's conclusions do not appear in the draft
	stageText         = map[int]string{0: "未到目标位", 1: "已到第 1 目标位", 2: "已到第 2 目标位", 3: "已到第 3 目标位"}
)

// textOf is table.get(key, key).
func textOf(table map[string]string, key string) string {
	if text, ok := table[key]; ok {
		return text
	}
	return key
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func or(text, fallback string) string {
	if text == "" {
		return fallback
	}
	return text
}

func date(t time.Time) string { return t.Format(time.DateOnly) }

func share(pct *float64, above, eligible int) string {
	if pct == nil {
		return "样本不足"
	}
	return fmt.Sprintf("%s%%（%d/%d）", strconv.FormatFloat(*pct*100, 'f', 0, 64), above, eligible)
}

func etfRows(table []ETFRow) []string {
	if len(table) == 0 {
		return nil
	}
	shown := table
	if len(table) > 6 {
		shown = append(slices.Clone(table[:3]), table[len(table)-3:]...)
	}
	rows := []string{"| ETF | 20 日 | RS20 | RS60 | 状态 |", "| --- | ---: | ---: | ---: | --- |"}
	for _, e := range shown {
		ret20, rs20, rs60 := "—", "—", "—"
		if e.Ret20 != nil {
			ret20 = signedPercent(*e.Ret20)
		}
		if e.RS20 != nil {
			rs20 = signedFloat(*e.RS20, 2)
		}
		if e.RS60 != nil {
			rs60 = signedFloat(*e.RS60, 2)
		}
		rows = append(rows, fmt.Sprintf("| %s | %s | %s | %s | %s |", e.ETF, ret20, rs20, rs60,
			or(stateText[value(e.State)], "—")))
	}
	return rows
}

func marketLines(m Market) []string {
	label, tier := or(m.Label, "未知"), or(m.RegimeTier, "insufficient")
	labelText, tierWord := regime.Text(label), textOf(tierText, tier)
	// the tier of a neutral market is also 中性: the same word is not written twice
	line := "- 区制：" + labelText
	if labelText != tierWord {
		line += "（" + tierWord + "）"
	}
	b := m.Breadth
	lines := []string{
		line,
		fmt.Sprintf("- 广度：站上 50 日线 %s；站上 200 日线 %s", share(b.Pct50, b.Above50, b.Eligible50),
			share(b.Pct200, b.Above200, b.Eligible200)),
		fmt.Sprintf("- 52 周新高 %d 只、新低 %d 只", b.NewHighs, b.NewLows),
	}
	if m.SPYRet20 != nil {
		lines = append(lines, "- SPY 20 日 "+signedPercent(*m.SPYRet20))
	} else {
		lines = append(lines, "- SPY 20 日样本不足")
	}
	return append(lines, etfRows(m.ETFTable)...)
}

func changeLines(v View) []string {
	if v.FirstRun {
		return []string{"首次运行"}
	}
	var lines []string
	if c := v.Changes; c != nil {
		lines = slices.Concat(c.NewPlans, c.EndedPlans, c.HoldingChanges, c.Trends)
	}
	if len(lines) == 0 {
		return []string{"没有变化"}
	}
	return lines
}

func holdingLine(row Holding, final bool) string {
	if row.Error != "" {
		return fmt.Sprintf("- %s：持仓记录无法核算（%s）", row.Ticker, row.Error)
	}
	var parts []string
	add := func(text string) { parts = append(parts, text) }
	if row.NextAction != nil && row.NextAction.Text != "" {
		add(row.NextAction.Text)
	}
	if row.Stop != nil {
		add("止损 " + price(row.Stop))
	}
	if row.Stage != nil {
		text, ok := stageText[*row.Stage]
		if !ok {
			text = fmt.Sprintf("阶段 %d", *row.Stage)
		}
		add(text)
		if t := row.NextTarget; t != nil {
			distance := "—"
			if t.Pct != nil {
				distance = signedPercent(*t.Pct)
			}
			add(fmt.Sprintf("下一目标位 %s（距 %s）", PriceText(t.Price), distance))
		}
	}
	if value(row.TrendText) != "" {
		add("趋势 " + *row.TrendText)
	}
	if value(row.Warning) != "" {
		add("预警：" + *row.Warning)
	}
	switch {
	case row.UnrealizedPnL != nil:
		pnl := "浮动盈亏 " + MoneyText(indicators.FromFloat(*row.UnrealizedPnL))
		if row.PnLPct != nil {
			pnl += "（" + signedPercent(*row.PnLPct) + "）"
		}
		add(pnl)
	case row.PnLPct != nil:
		add("盈亏 " + signedPercent(*row.PnLPct))
	}
	if row.EarningsNote != "" {
		add(row.EarningsNote)
	}
	if r := row.Review; final && r != nil {
		verdict := textOf(reviewVerdictText, r.Verdict)
		reasons := strings.TrimRight(strings.TrimRightFunc(r.Reasons, unicode.IsSpace), "。")
		if reasons != "" {
			verdict += "——" + reasons
		}
		add("复查：" + verdict)
	}
	if len(parts) == 0 && row.Quantity != nil && row.AvgCost != nil {
		add(fmt.Sprintf("%s 股，均价 %s", QuantityText(*row.Quantity), price(row.AvgCost)))
	}
	return "- " + row.Ticker + "：" + strings.Join(parts, "，") + "。"
}

func holdingLines(holdings []Holding, final bool) []string {
	if len(holdings) == 0 {
		return []string{"没有持仓记录。"}
	}
	var lines []string
	for _, row := range holdings {
		lines = append(lines, holdingLine(row, final))
	}
	return lines
}

// ownControlLevel is what the control would be called at the reference's own level: the level text without its signal
// kind; false when the reference does not say.
func ownControlLevel(r Reference) (string, bool) {
	kind, level := value(r.KindText), value(r.LevelText)
	if kind == "" || level == "" {
		return "", false
	}
	if level == kind {
		return ControlAllText, true
	}
	return strings.CutPrefix(level, kind+" × ")
}

// referenceLine is the 「历史参照」 line under a pending plan; "" is no line at all.
func referenceLine(r *Reference) string {
	if r == nil || r.Kind == nil || r.Status == "no_run" {
		return ""
	}
	if r.Status == "stale_params" {
		return "  - 历史参照：" + value(r.Note)
	}
	if r.Status != "ok" {
		return "  - 历史参照：样本不足"
	}
	stats, run := r.Stats, r.Run
	if stats == nil || run == nil || value(r.LevelText) == "" || stats.Signals == nil || stats.WinRate == nil ||
		stats.AvgR == nil || run.Through == nil {
		return ""
	}
	winRate, err := decimal.NewFromString(*stats.WinRate)
	average, err2 := decimal.NewFromString(*stats.AvgR)
	if err != nil || err2 != nil {
		return ""
	}
	signed := *stats.AvgR
	if average.Sign() > 0 {
		signed = "+" + signed
	}
	line := fmt.Sprintf("  - 历史参照（%s，%d 次）：胜率 %s%%，每笔平均 %sR", *r.LevelText, *stats.Signals,
		indicators.QuantizedText(winRate.Shift(2), 0, indicators.HalfUp), signed)
	if c := r.Control; c != nil && c.EdgeR != nil {
		if gap, err := decimal.NewFromString(*c.EdgeR); err == nil {
			own, known := ownControlLevel(*r)
			named := ""
			if known && c.LevelText != nil && *c.LevelText != own { // the control is coarser
				named = "（" + *c.LevelText + "）"
			}
			switch gap.Sign() {
			case 0:
				line += "，与对照持平"
			case 1:
				line += "，比对照" + named + "高 " + indicators.Text(gap.Abs()) + "R"
			default:
				line += "，比对照" + named + "低 " + indicators.Text(gap.Abs()) + "R"
			}
		}
	}
	line += "；回测截至 " + *run.Through
	if r.Optimistic {
		line += "（偏乐观）"
	}
	return line
}

func pendingLines(plans []PendingPlan) []string {
	if len(plans) == 0 {
		return []string{"今天没有待入场计划。"}
	}
	var lines []string
	for _, row := range plans {
		kinds := strings.Join(row.SignalKinds, "、")
		if kinds != "" {
			kinds = "，" + kinds
		}
		var targets []string
		for _, target := range []*decimal.Decimal{row.Target1, row.Target2, row.Target3} {
			if target != nil && !target.IsZero() {
				targets = append(targets, price(target))
			}
		}
		shares := NoEquityText
		if row.Shares != nil {
			shares = fmt.Sprintf("%d 股", *row.Shares)
		}
		line := fmt.Sprintf("- %s（第 %d 天%s）：入场 %s–%s，止损 %s，目标 %s，%s，有效至 %s", row.Ticker, row.Day, kinds,
			price(row.EntryLow), price(row.EntryHigh), price(row.Stop),
			or(strings.Join(targets, "/"), price(row.Target1)), shares, row.ValidUntil)
		if row.ShortAmount != nil && !row.ShortAmount.IsZero() {
			line += "，钱不够，差 " + MoneyText(*row.ShortAmount) + " 美元"
		}
		if row.MissingBar {
			line += "，缺日线，未复查"
		}
		lines = append(lines, line)
		if reference := referenceLine(row.Reference); reference != "" {
			lines = append(lines, reference)
		}
	}
	return lines
}

func signalLines(signals []Signal, final bool) []string {
	if len(signals) == 0 {
		return []string{"今天没有新的买入信号。"}
	}
	var lines []string
	for _, row := range signals {
		line := fmt.Sprintf("- %s：%s，收盘 %s", row.Ticker, strings.Join(row.KindTexts, "、"), PriceText(row.Close))
		if row.Stop != nil {
			line += "，信号止损 " + price(row.Stop)
		}
		outcome := row.Outcome
		if outcome != nil && !final && slices.Contains(agentOutcomes, *outcome) {
			outcome = nil // the draft has no agent conclusion yet
		}
		if outcome == nil {
			line += " → 待二次确认"
		} else {
			line += " → " + or(value(row.OutcomeText), *outcome)
			if reason := value(row.Reason); reason != "" && (row.OutcomeText == nil || reason != *row.OutcomeText) {
				line += "（" + reason + "）"
			}
		}
		lines = append(lines, line)
	}
	return lines
}

func watchSide(label string, side *Side) string {
	if side == nil {
		return ""
	}
	distance := "—"
	if side.Pct != nil {
		distance = decimalPercent(*side.Pct)
	}
	return fmt.Sprintf("%s %s %s（%s）", label, side.Price, side.Text, distance)
}

func watchLines(rows []WatchRow) []string {
	if len(rows) == 0 {
		return []string{"关注名单是空的。"}
	}
	var lines []string
	for _, row := range rows {
		name := row.Ticker
		if industry := value(row.Industry); industry != "" {
			name += "（" + industry + "）"
		}
		first := row.TrendText
		if row.Status == "no_bar" {
			first = "缺日线"
		} else if row.Status != "ok" {
			first = "数据不足"
		}
		parts := []string{first}
		if row.Role == "holding" {
			parts = append(parts, "持仓")
		}
		if len(row.Signals) > 0 {
			parts = append(parts, "信号 "+strings.Join(row.Signals, "、"))
		}
		for _, text := range []string{watchSide("上方", row.Above), watchSide("下方", row.Below)} {
			if text != "" {
				parts = append(parts, text)
			}
		}
		lines = append(lines, "- "+name+"："+strings.Join(parts, "；"))
	}
	return lines
}

func statLines(stats []Stat) []string {
	if len(stats) == 0 {
		return []string{"还没有信号记录。"}
	}
	var lines []string
	for _, row := range stats {
		if !row.Sufficient {
			lines = append(lines, fmt.Sprintf("- %s：样本不足（出现 %d 次）", row.Text, row.Count))
			continue
		}
		var cells []string
		for _, h := range row.Horizons {
			mean := "—"
			if h.Mean != nil {
				mean = decimalPercent(*h.Mean)
			}
			cells = append(cells, fmt.Sprintf("%s 日 %d 次、%d 涨、平均 %s", h.Days, h.N, h.Wins, mean))
		}
		lines = append(lines, fmt.Sprintf("- %s：出现 %d 次；%s", row.Text, row.Count, strings.Join(cells, "；")))
	}
	return lines
}

func accountLines(account *Account) []string {
	if account == nil {
		return []string{"还没有账户记录。"}
	}
	lines := []string{fmt.Sprintf("- 现金 %s，总资产 %s，浮动盈亏 %s，已实现盈亏 %s", money(account.Cash),
		money(account.Equity), money(account.UnrealizedPnL), money(account.RealizedPnL))}
	if account.Exposure != nil {
		lines = append(lines, "- "+ExposureText(*account.Exposure))
	}
	return lines
}

func unresolvedLines(v View) []string {
	lines := CoverageLines(v.Coverage)
	if len(lines) == 0 {
		lines = []string{"本次没有采集，用的是库里已有的数据。"}
	}
	for _, ticker := range v.Unresolved.MissingBars {
		lines = append(lines, "- "+ticker+"：缺日线")
	}
	for _, item := range v.Unresolved.Agenda {
		lines = append(lines, "- 未完成："+item)
	}
	for _, sentence := range v.Unresolved.Signals {
		lines = append(lines, "- "+sentence)
	}
	return lines
}

func asOfText(session, asOf time.Time) string {
	return fmt.Sprintf("数据截至 %s 收盘（采集于北京时间 %s）。规则未经验证，不构成投资建议。", date(session),
		asOf.Format("2006-01-02 15:04"))
}

func footerText(v View, final bool) string {
	text := asOfText(v.Session.T(), v.AsOf)
	if !final {
		return text + "金额单位美元。"
	}
	f := v.Footer
	if value(f.Model) == "" {
		return text + " 未选定模型，二次确认未做。金额单位美元。"
	}
	info := []string{"运行时 " + or(value(f.Runtime), "—"), "提供方 " + or(value(f.Provider), "—"), "模型 " + *f.Model}
	if len(f.Usage) > 0 {
		count := func(key string) json.Number {
			if n, ok := f.Usage[key]; ok {
				return n
			}
			return "0"
		}
		info = append(info, fmt.Sprintf("token 输入 %s、输出 %s", count("input"), count("output")))
	}
	if f.ElapsedSeconds != nil {
		info = append(info, fmt.Sprintf("耗时 %d 秒", *f.ElapsedSeconds))
	}
	return text + " " + strings.Join(info, "；") + "。" + value(f.Note) + "金额单位美元。"
}

// Render is render_brief(): final=false is the draft, without the summary, the review conclusions and the signal
// confirmations, and with 「二次确认未完成」 under the title.
func Render(v View, final bool) string {
	head := []string{"# 简报 · " + date(v.Session.T())}
	if !final {
		head = append(head, "二次确认未完成")
	}
	sections := [][]string{head}
	section := func(title string, lines []string) {
		sections = append(sections, append([]string{"## " + title}, lines...))
	}
	if len(v.TodayActions) > 0 {
		var lines []string
		for _, a := range v.TodayActions {
			lines = append(lines, "- "+a.Ticker+"："+a.Text)
		}
		section("今日操作", lines)
	}
	if final && value(v.Summary) != "" {
		section("一句话", []string{*v.Summary})
	}
	section("和昨天比变了什么", changeLines(v))
	section("市场环境", marketLines(v.Market))
	section("持仓体检", holdingLines(v.Holdings, final))
	section("新信号与待入场计划", append(signalLines(v.Signals, final), pendingLines(v.PendingPlans)...))
	section("关注名单一览", watchLines(v.Watchlist))
	section("信号计分", statLines(v.Stats))
	section("账户", accountLines(v.Account))
	section("今天下不了结论的", unresolvedLines(v))
	sections = append(sections, []string{footerText(v, final)})
	joined := make([]string, len(sections))
	for i, s := range sections {
		joined[i] = strings.Join(s, "\n")
	}
	return strings.Join(joined, "\n\n") + "\n"
}

// RenderError is render_error_brief(): the reason only; with holdings the first line warns that stops could not be
// checked today.
func RenderError(session, asOf time.Time, reason string, hasHoldings bool) string {
	lead := "今天没有简报：" + reason
	if hasHoldings {
		lead = "今天无法检查止损：" + reason
	}
	return "# 简报 · " + date(session) + "\n\n" + lead + "\n\n" + asOfText(session, asOf) + "\n"
}
