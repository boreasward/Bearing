package brief

import "strings"

// DiscordLines is the Discord summary of the final brief (discord_lines): today's operations, the one sentence, the
// holdings' operations, each new signal, the new and the ended plans, and where the brief file is.
func DiscordLines(v View, briefPath string) []string {
	lines := []string{}
	for _, action := range v.TodayActions {
		lines = append(lines, action.Ticker+"："+action.Text)
	}
	if v.Summary != nil && *v.Summary != "" {
		lines = append(lines, *v.Summary)
	}
	for _, holding := range v.Holdings {
		if holding.NextAction != nil && holding.NextAction.Text != "" {
			lines = append(lines, holding.Ticker+"："+holding.NextAction.Text)
		}
	}
	for _, signal := range v.Signals {
		outcome := ""
		if signal.OutcomeText != nil && *signal.OutcomeText != "" {
			outcome = " → " + *signal.OutcomeText
		}
		lines = append(lines, "新信号 "+signal.Ticker+"："+strings.Join(signal.KindTexts, "、")+outcome)
	}
	if v.Changes != nil {
		if len(v.Changes.NewPlans) > 0 {
			lines = append(lines, "新计划："+strings.Join(v.Changes.NewPlans, "；"))
		}
		if len(v.Changes.EndedPlans) > 0 {
			lines = append(lines, "结束的计划："+strings.Join(v.Changes.EndedPlans, "；"))
		}
	}
	return append(lines, "简报文件："+briefPath)
}
