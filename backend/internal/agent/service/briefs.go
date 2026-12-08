// Package service holds the rules of the agent service: the brief pages, the runtime settings and the chat turns.
package service

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/model"
	"github.com/boreasward/Bearing/backend/internal/agent/repository"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Section is one known section of a rendered brief.
type Section struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Markdown string `json:"markdown"`
}

// Split is a rendered brief cut into its known sections (facts.brief.split_brief); unknown text stays where it is.
type Split struct {
	Lead     *string   `json:"lead"`
	Sections []Section `json:"sections"`
	Footer   *string   `json:"footer"`
}

var sectionKeys = map[string]string{
	"今日操作": "actions", "一句话": "summary", "和昨天比变了什么": "changes", "市场环境": "market", "持仓体检": "holdings",
	"新信号与待入场计划": "signals", "关注名单一览": "watchlist", "信号计分": "stats", "账户": "account",
	"今天下不了结论的": "unresolved",
}

var paragraphBreak = regexp.MustCompile(`\n(?:[ \t]*\n)+`)

// rstrip is str.rstrip().
func rstrip(text string) string {
	return strings.TrimRightFunc(text, func(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f })
}

// SplitBrief cuts the Markdown of a brief into lead, sections and footer.
func SplitBrief(markdown string) Split {
	text := strings.ReplaceAll(markdown, "\r\n", "\n")
	if strings.HasPrefix(text, "# ") {
		_, text, _ = strings.Cut(text, "\n")
	}
	text = rstrip(text)

	out := Split{Sections: []Section{}}
	if text != "" {
		last, before := 0, len(text)
		if breaks := paragraphBreak.FindAllStringIndex(text, -1); len(breaks) > 0 {
			last, before = breaks[len(breaks)-1][1], breaks[len(breaks)-1][0]
		} else {
			before = 0
		}
		if strings.HasPrefix(text[last:], "数据截至") {
			footer := text[last:]
			out.Footer, text = &footer, text[:before]
		}
	}

	var lead, current []string
	var open *Section
	seen := map[string]bool{}
	closeSection := func() {
		if open != nil {
			open.Markdown = identity.Strip(strings.Join(current, "\n"))
			out.Sections = append(out.Sections, *open)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		title, headed := strings.CutPrefix(rstrip(line), "## ")
		key := sectionKeys[title]
		switch {
		case headed && key != "" && !seen[key]:
			closeSection()
			open, current, seen[key] = &Section{Key: key, Title: title}, nil, true
		case open == nil:
			lead = append(lead, line)
		default:
			current = append(current, line)
		}
	}
	closeSection()

	kept := lead[:0]
	for _, line := range lead {
		if identity.Strip(line) != "二次确认未完成" {
			kept = append(kept, line)
		}
	}
	if joined := identity.Strip(strings.Join(kept, "\n")); joined != "" {
		out.Lead = &joined
	}
	return out
}

// Brief is one brief as the page shows it.
type Brief struct {
	Session        basis.Date      `json:"session"`
	Status         string          `json:"status"`
	Markdown       string          `json:"markdown"`
	Error          *string         `json:"error"`
	Runtime        *string         `json:"runtime"`
	Provider       *string         `json:"provider"`
	Model          *string         `json:"model"`
	Usage          json.RawMessage `json:"usage"`
	ElapsedSeconds *int64          `json:"elapsed_seconds"`
	Unfinished     bool            `json:"unfinished"`
	Split
	Market map[string]json.RawMessage `json:"market"`
}

// BriefSummary is one row of the list of briefs.
type BriefSummary struct {
	Session basis.Date `json:"session"`
	Status  string     `json:"status"`
	Pushed  bool       `json:"pushed"`
}

// Briefs lists the recent briefs, newest session first.
func Briefs(tx *gorm.DB, limit int64) ([]BriefSummary, error) {
	rows, err := repository.Briefs(tx, limit)
	if err != nil {
		return nil, err
	}
	out := []BriefSummary{}
	for _, row := range rows {
		out = append(out, BriefSummary{Session: row.Session, Status: row.Status,
			Pushed: row.PushedFinalAt != nil || row.PushedErrorAt != nil})
	}
	return out, nil
}

// LatestBrief is the brief of the newest session; no_brief when there is none.
func LatestBrief(tx *gorm.DB) (Brief, error) {
	rows, err := repository.Briefs(tx, 1)
	if err != nil || len(rows) == 0 {
		if err == nil {
			err = pyapi.New("no_brief")
		}
		return Brief{}, err
	}
	return briefView(tx, rows[0])
}

// BriefOf is the brief of one session; no_brief when there is none.
func BriefOf(tx *gorm.DB, session basis.Date) (Brief, error) {
	row, err := repository.Brief(tx, session)
	if err != nil || row == nil {
		if err == nil {
			err = pyapi.New("no_brief")
		}
		return Brief{}, err
	}
	return briefView(tx, *row)
}

func briefView(tx *gorm.DB, row model.Brief) (Brief, error) {
	markdown := row.DraftMd
	if row.FinalMd != nil {
		markdown = *row.FinalMd
	}
	usage := row.Usage
	switch strings.TrimSpace(string(usage)) {
	case "", "null", "[]", "0", `""`, "false": // row["usage"] or {}
		usage = json.RawMessage("{}")
	}
	market, err := briefMarket(tx, row.RunID)
	if err != nil {
		return Brief{}, err
	}
	return Brief{Session: row.Session, Status: row.Status, Markdown: markdown, Error: row.Error, Runtime: row.Runtime,
		Provider: row.Provider, Model: row.Model, Usage: usage, ElapsedSeconds: row.ElapsedSeconds,
		Unfinished: row.Status != "final", Split: SplitBrief(markdown), Market: market}, nil
}

// briefMarket is the market snapshot of the run the brief came from, without its watch list.
func briefMarket(tx *gorm.DB, runID *string) (map[string]json.RawMessage, error) {
	if runID == nil || *runID == "" {
		return nil, nil
	}
	run, err := repository.RunByID(tx, *runID)
	if err != nil || run == nil {
		return nil, err
	}
	var snapshot map[string]json.RawMessage
	if len(run.Market) == 0 || json.Unmarshal(run.Market, &snapshot) != nil || len(snapshot) == 0 {
		return nil, nil
	}
	delete(snapshot, "watch")
	session, err := json.Marshal(run.Session)
	if err != nil {
		return nil, err
	}
	snapshot["session"] = session
	if _, has := snapshot["calc_version"]; !has {
		snapshot["calc_version"] = json.RawMessage("null")
	}
	return snapshot, nil
}
