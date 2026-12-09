package service

// The weekly report as text (facts/brief.py's render_weekly).

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
)

var weeklyExitTexts = map[string]string{
	"initial_stop": "初始止损", "trailing_stop": "移动止损", "thesis_broken": "论点失效", "trend_broken": "趋势破坏",
	"manual": "用户自行卖出", "max_hold": "持有到期", "rotation": "换仓",
}

var beijing = time.FixedZone("CST", 8*3600) // Asia/Shanghai has no daylight saving

// WeeklyReport is the report of the week that ends on weekEnd, from what env's cutoff knows; asOf is the moment the
// footer says the data was collected.
func WeeklyReport(tx *gorm.DB, env Env, weekEnd basis.Date, asOf time.Time) (string, error) {
	summary, err := weeklyView(tx, env, weekEnd.Time())
	if err != nil {
		return "", err
	}
	return RenderWeekly(summary, asOf), nil
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// weeklyExit is WEEKLY_EXIT_TEXT.get(reason or "", reason or "—").
func weeklyExit(reason *string) string {
	if text, ok := weeklyExitTexts[deref(reason)]; ok {
		return text
	}
	return cmp.Or(deref(reason), "—")
}

func hypotheticalSentence(s *retrospect.Simulation) string {
	if s == nil {
		return "如果照做：—"
	}
	if deref(s.Status) == "not_filled" {
		reason := "价格未进入场区间"
		if deref(s.Reason) == "close_below_stop" {
			reason = "收盘跌破止损"
		}
		return "如果照做：未成交，" + reason
	}
	day, price, r := "", "—", "None"
	if s.ExitSession != nil {
		day = s.ExitSession.String()
	}
	if s.ExitPrice != nil {
		price = basis.PriceText(s.ExitPrice.Decimal())
	}
	if s.RMultiple != nil {
		r = s.RMultiple.String()
	}
	if deref(s.Status) == "exited" {
		return fmt.Sprintf("如果照做：%s 以 %s 离场（%s），R %s", day, price, weeklyExit(s.ExitReason), r)
	}
	return fmt.Sprintf("如果照做：进行中（%s 收盘 %s，R %s）", day, price, r)
}

// RenderWeekly is the weekly report: the ended plans, the closed ones, those never bought, the account and the week's
// signals.
func RenderWeekly(w retrospect.Summary, asOf time.Time) string {
	sections := [][]string{{fmt.Sprintf("# 周报 · %s–%s", w.WeekStart, w.WeekEnd)}}
	ended := []string{"## 结束的计划"}
	if w.Ended == 0 {
		ended = append(ended, "本周没有结束的计划。")
	} else {
		ended = append(ended, fmt.Sprintf("本周结束 %d 份：照做 %d 份、有偏差 %d 份。", w.Ended, w.Followed, w.Deviated))
		if len(w.TagCounts) > 0 {
			counts := make([]string, len(w.TagCounts))
			for i, tag := range w.TagCounts {
				counts[i] = fmt.Sprintf("%s ×%d", tag.Text, tag.Count)
			}
			ended = append(ended, "偏差标签："+strings.Join(counts, "、")+"。")
		}
	}
	sections = append(sections, ended)
	if len(w.Closed) > 0 {
		rows := []string{"## 已平仓"}
		for _, row := range w.Closed {
			r := "—"
			if row.RMultiple != nil {
				r = row.RMultiple.String()
			}
			rows = append(rows, fmt.Sprintf("- %s：R %s，%s，标签：%s", row.Ticker, r, weeklyExit(row.ExitReason),
				cmp.Or(strings.Join(row.Tags, "、"), "无")))
		}
		sections = append(sections, append(rows, fmt.Sprintf("R 合计 %s。", w.TotalR)))
	}
	if len(w.NotBought) > 0 {
		rows := []string{"## 没买的计划"}
		for _, row := range w.NotBought {
			rows = append(rows, fmt.Sprintf("- %s：%s，%s。", row.Ticker, cmp.Or(deref(row.EndReason), "—"),
				hypotheticalSentence(row.Hypothetical)))
		}
		sections = append(sections, rows)
	}
	show := func(value *basis.Dec) string {
		if value == nil {
			return "—"
		}
		return basis.MoneyValue(value.Decimal()).String()
	}
	sections = append(sections, []string{"## 账户", fmt.Sprintf("- 周初总资产 %s，周末总资产 %s，本周已实现盈亏 %s。",
		show(w.EquityStart), show(w.EquityEnd), show(&w.RealizedPnl))})
	rows := []string{"## 本周信号"}
	if len(w.Signals.Kinds) == 0 {
		rows = append(rows, "本周没有出现信号。")
	}
	for _, kind := range w.Signals.Kinds {
		planned := ""
		if kind.Planned != 0 {
			planned = fmt.Sprintf("，出计划 %d 次", kind.Planned)
		}
		rows = append(rows, fmt.Sprintf("- %s %d 次%s", kind.Text, kind.Count, planned))
	}
	sections = append(sections, rows, []string{fmt.Sprintf(
		"数据截至 %s 收盘（采集于北京时间 %s）。规则未经验证，不构成投资建议。金额单位美元。",
		w.WeekEnd, asOf.In(beijing).Format("2006-01-02 15:04"))})
	parts := make([]string, len(sections))
	for i, section := range sections {
		parts[i] = strings.Join(section, "\n")
	}
	return strings.Join(parts, "\n\n") + "\n"
}
