package brief

// core/texts.py's formatting and Python's format specifiers, and the one-line texts of coverage.py and exposure.py.

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

// NoEquityText is shown for a plan whose shares were not computed.
const NoEquityText = "未提供账户资金，未算股数"

// ControlAllText names the control group that is not split by market or industry.
const ControlAllText = "全部股票"

// RegimeLabelText names the market labels.
var RegimeLabelText = map[string]string{"risk_on": "进攻", "neutral": "中性", "risk_off": "防守", "insufficient": "样本不足"}

// PriceText is price_text of a value: to the cent, half up.
func PriceText(d decimal.Decimal) string { return indicators.PriceText(&d) }

// MoneyText is str(money_value(d)).
func MoneyText(d decimal.Decimal) string { return indicators.QuantizedText(d, 2, indicators.HalfUp) }

// QuantityText is str(quantity_value(d)): the storage zeros dropped.
func QuantityText(d decimal.Decimal) string { return d.String() }

// price is price_text of an optional value, "—" when there is none.
func price(d *decimal.Decimal) string { return indicators.PriceText(d) }

// money is money_value of an optional value, "—" when there is none.
func money(d *decimal.Decimal) string {
	if d == nil {
		return "—"
	}
	return MoneyText(*d)
}

// signedFloat is format(value, "+.Nf").
func signedFloat(value float64, places int) string {
	text := strconv.FormatFloat(value, 'f', places, 64)
	if !strings.HasPrefix(text, "-") {
		text = "+" + text
	}
	return text
}

// signedPercent is format(float, "+.1%").
func signedPercent(value float64) string { return signedFloat(value*100, 1) + "%" }

// decimalPercent is format(Decimal, "+.1%"): exact, half even, and a negative value keeps its sign at zero.
func decimalPercent(value decimal.Decimal) string {
	sign := "+"
	if value.Sign() < 0 {
		sign = "-"
	}
	return sign + value.Abs().Shift(2).RoundBank(1).StringFixed(1) + "%"
}

// ExposureText is exposure_text(): the one line the brief and the page show.
func ExposureText(e Exposure) string {
	text := "仓位占比 —（未提供账户资金）"
	if e.Pct != nil && e.Room != nil {
		hundred := decimal.New(100, 0)
		text = fmt.Sprintf("仓位占比 %s%%（上限 %s%%），剩余额度 $%s",
			e.Pct.D().Mul(hundred).Round(1).StringFixed(1), e.Cap.D().Mul(hundred).String(), indicators.Text(e.Room.D()))
	}
	if e.Incomplete {
		text += "（有持仓缺日线，占比偏低）"
	}
	return text
}

// families in the order the brief lists them; others follow by name.
var familyOrder = []string{"bars", "news", "sec_filings", "earnings", "fred", "universe", "fundamentals", "sector"}

var familyText = map[string]string{"bars": "日线", "news": "资讯", "sec_filings": "SEC 申报", "earnings": "财报日",
	"fred": "宏观", "universe": "筛选范围", "fundamentals": "基本面", "sector": "行业归类"}

const missingShown = 12 // missing targets listed per family line; the excess becomes 等 N 个

// CoverageLines is coverage_lines(): one line per family.
func CoverageLines(cov Coverage) []string {
	var ordered, others []string
	for _, name := range familyOrder {
		if cov.Families[name] != nil {
			ordered = append(ordered, name)
		}
	}
	for name := range cov.Families {
		if !slices.Contains(familyOrder, name) {
			others = append(others, name)
		}
	}
	slices.Sort(others)
	var lines []string
	for _, key := range append(ordered, others...) {
		info := cov.Families[key]
		name, known := familyText[key]
		if !known {
			name = key
		}
		if i := slices.IndexFunc(info.Missing, func(m Missing) bool { return m.Target == "*" }); i >= 0 {
			reason := "None"
			if info.Missing[i].Reason != nil {
				reason = *info.Missing[i].Reason
			}
			lines = append(lines, name+"：整族未取到："+reason)
			continue
		}
		if info.Skipped != nil {
			line := name + "：未拉取"
			if *info.Skipped != "" {
				line += "：" + *info.Skipped
			}
			lines = append(lines, line)
			continue
		}
		line := fmt.Sprintf("%s：%d/%d", name, info.OK, info.Total)
		var targets []string
		for _, m := range info.Missing {
			targets = append(targets, m.Target)
		}
		if len(targets) > 0 {
			line += "，缺 " + strings.Join(targets[:min(len(targets), missingShown)], "、")
			if len(targets) > missingShown {
				line += fmt.Sprintf(" 等 %d 个", len(targets)-missingShown)
			}
		}
		lines = append(lines, line)
	}
	return lines
}
