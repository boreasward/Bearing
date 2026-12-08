package shadow

import (
	"fmt"
	"strings"
)

const shownDiffs = 50

// Render writes the report in Markdown.
func Render(session string, preamble []string, categories []Category) string {
	rule := fmt.Sprintf("抹平规则（只这些）：不比 %s 这些列；运行号在任何文本里都写作 <run_id>；数值按大小比（60.1 与 60.10 相同），"+
		"没有容差。", strings.Join(volatile, "、"))
	return render("影子运行 "+session, append(preamble[:len(preamble):len(preamble)], rule), categories)
}

func render(title string, preamble []string, categories []Category) string {
	var out strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&out, format+"\n", args...) }
	line("# %s", title)
	line("")
	for _, text := range preamble {
		line("- %s", text)
	}
	line("- 差异合计：%d", Differences(categories))
	line("")
	line("| 类别 | Python 条数 | Go 条数 | 差异 |")
	line("| --- | --- | --- | --- |")
	for _, c := range categories {
		line("| %s | %d | %d | %d |", c.Name, c.Python, c.Go, len(c.Diffs))
	}
	for _, c := range categories {
		if len(c.Diffs) == 0 {
			continue
		}
		line("")
		line("## %s", c.Name)
		line("")
		for i, diff := range c.Diffs {
			if i == shownDiffs {
				line("- …共 %d 处", len(c.Diffs))
				break
			}
			line("- %s", diff)
		}
	}
	return out.String()
}
