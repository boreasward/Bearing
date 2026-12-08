package regime

// labelText is the Chinese name of a market label (render.brief.REGIME_LABEL_TEXT, facts.backtest_view).
var labelText = map[string]string{"risk_on": "进攻", "neutral": "中性", "risk_off": "防守", "insufficient": "样本不足"}

// Text is the label's name, or the label itself.
func Text(label string) string {
	if text, ok := labelText[label]; ok {
		return text
	}
	return label
}
