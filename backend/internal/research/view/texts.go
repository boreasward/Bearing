package view

// Copies of the words and signal kinds of the Python analysis side.
//
// 合并时待去重→internal/domain/signals（SIGNAL_TEXT、BUY_KINDS、HOLD_KINDS）与 internal/domain/checkup（OUTCOME_TEXT）
var signalText = map[string]string{
	"pullback_end":   "回调结束",
	"range_breakout": "整理突破",
	"oversold_base":  "超跌企稳",
	"trend_break":    "趋势破坏",
	"weakening":      "形态走弱",
}

var (
	buyKinds  = []string{"pullback_end", "range_breakout", "oversold_base"}
	holdKinds = []string{"trend_break", "weakening"}
)

// outcomeText is facts.checkups.OUTCOME_TEXT.
var outcomeText = map[string]string{
	"planned":     "已出计划",
	"vetoed":      "已否决",
	"unknown":     "无法判断",
	"active_plan": "已有计划，不出新计划",
	"earnings":    "财报临近，不出计划",
	"unprocessed": "未处理",
}

// instructionKinds are the next-session actions that sell.
var instructionKinds = map[string]bool{"stop_hit_unresolved": true, "sell_next_open": true, "target_sell": true}

func buyRank(kind string) int {
	for i, k := range buyKinds {
		if k == kind {
			return i
		}
	}
	return -1
}
