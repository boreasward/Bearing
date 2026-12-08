package collectparity

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// Universe is the stock range file as one side loads it.
type Universe struct {
	Name    string   `json:"name"`
	AsOf    string   `json:"as_of"`
	Source  string   `json:"source"`
	Tickers []string `json:"tickers"`
}

// Nasdaq is one side's answer of the backup earnings source: a date, no date, or an error.
type Nasdaq struct {
	Date  *string `json:"earnings_date"`
	Error *string `json:"error"`
}

// Side is everything one implementation produced.
type Side struct {
	Rows         map[string][]Row  `json:"-"` // by table, plus filing_news, news and filing_text (Read)
	UniverseFile Universe          `json:"universe_file"`
	Nasdaq       map[string]Nasdaq `json:"nasdaq"`
}

const newsJoin = "SELECT (to_jsonb(n) || jsonb_build_object('ticker', t.ticker))::text " +
	"FROM news_items n JOIN news_item_tickers t ON t.news_item_id = n.id WHERE n.source = "

// Read takes the compared rows out of one side's database. filings is that side's own text directory: it is written
// as <filings> in file paths, and the stored texts are compared by their hash.
func Read(conn *gorm.DB, filings string) (map[string][]Row, error) {
	queries := map[string]string{"filing_news": newsJoin + "'sec_8k'", "news": newsJoin + "'yfinance'"}
	for _, name := range Tables {
		if name != "filing_news" {
			queries[name] = "SELECT to_jsonb(t)::text FROM " + name + " t"
		}
	}
	out := map[string][]Row{}
	for name, query := range queries {
		var documents []string
		if err := conn.Raw(query).Scan(&documents).Error; err != nil {
			return nil, fmt.Errorf("读 %s：%w", name, err)
		}
		for _, document := range documents {
			decoder := json.NewDecoder(strings.NewReader(document))
			decoder.UseNumber()
			var row Row
			if err := decoder.Decode(&row); err != nil {
				return nil, err
			}
			out[name] = append(out[name], row)
		}
	}
	for _, row := range out["filings"] {
		path, _ := row["file_path"].(string)
		rest, own := strings.CutPrefix(path, filings)
		if !own || filings == "" {
			continue
		}
		row["file_path"] = "<filings>" + rest
		content, err := os.ReadFile(path)
		hash := "读不到文件"
		if err == nil {
			sum := sha256.Sum256(content)
			hash = hex.EncodeToString(sum[:])
		}
		out["filing_text"] = append(out["filing_text"], Row{"accession_number": row["accession_number"],
			"primary_document": row["primary_document"], "sha256": hash})
	}
	return out, nil
}

// Input is what the report is made from.
type Input struct {
	Tickers    []string          // the sample stocks
	BarTickers []string          // everything bars were fetched for
	Families   []string          // the families that ran
	Offline    map[string]string // family → why it was not compared online
	Python, Go Side
}

// Section is one source of the report.
type Section struct {
	Title      string
	Offline    string // why nothing was fetched; empty means compared online
	Local      bool   // read from a local file, no request
	Python, Go int    // rows
	Table      []string
	Diffs      []string
}

func (in Input) section(title, family string) (Section, bool) {
	s := Section{Title: title}
	if reason, off := in.Offline[family]; off {
		s.Offline = reason
		return s, false
	}
	return s, slices.Contains(in.Families, family)
}

func (s *Section) compare(in Input, table string) {
	python, golang := in.Python.Rows[table], in.Go.Rows[table]
	s.Python += len(python)
	s.Go += len(golang)
	s.Diffs = append(s.Diffs, Compare(table, python, golang)...)
}

func countWhere(rows []Row, column, value string) int {
	n := 0
	for _, row := range rows {
		if row[column] == value {
			n++
		}
	}
	return n
}

func (in Input) bars() []Section {
	s, ran := in.section("日线", "bars")
	if ran {
		s.compare(in, "price_bars")
		s.Table = []string{"| 股票 | Python 行 | Go 行 | 差异 |", "| --- | --- | --- | --- |"}
		for _, ticker := range in.BarTickers {
			python := countWhere(in.Python.Rows["price_bars"], "ticker", ticker)
			golang := countWhere(in.Go.Rows["price_bars"], "ticker", ticker)
			if python == 0 && golang == 0 {
				s.Diffs = append(s.Diffs, ticker+"：两边都没有取到日线")
			}
			n := 0
			for _, diff := range s.Diffs {
				if strings.HasPrefix(diff, "price_bars "+ticker+" ") || strings.HasPrefix(diff, ticker+"：") {
					n++
				}
			}
			s.Table = append(s.Table, fmt.Sprintf("| %s | %d | %d | %d |", ticker, python, golang, n))
		}
	}
	return []Section{s}
}

func (in Input) earnings() []Section {
	primary, ran := in.section("财报日", "earnings")
	backup := Section{Title: "财报日（Nasdaq 备源）", Offline: primary.Offline}
	if !ran {
		return []Section{primary, backup}
	}
	primary.compare(in, "earnings_dates")
	for _, ticker := range in.Tickers {
		python, golang := in.Python.Nasdaq[ticker], in.Go.Nasdaq[ticker]
		shown := func(n Nasdaq) string {
			switch {
			case n.Error != nil:
				return "出错：" + *n.Error
			case n.Date != nil:
				return *n.Date
			}
			return "没有公布日期"
		}
		backup.Python++
		backup.Go++
		switch {
		case python.Error != nil && golang.Error != nil:
			backup.Diffs = append(backup.Diffs, fmt.Sprintf("%s：两边的 Nasdaq 请求都失败（Python %s；Go %s）", ticker,
				*python.Error, *golang.Error))
		case shown(python) != shown(golang):
			backup.Diffs = append(backup.Diffs, fmt.Sprintf("%s：Python %s，Go %s", ticker, shown(python), shown(golang)))
		}
	}
	return []Section{primary, backup}
}

func (in Input) news() []Section {
	s, ran := in.section("资讯", "news")
	if !ran {
		return []Section{s}
	}
	s.Python, s.Go = len(in.Python.Rows["news"]), len(in.Go.Rows["news"])
	s.Table = []string{"口径（同第 0 期）：每条标题与链接非空、发布时间是可解析的时间；参照非 0 时条数不少于参照的一半；" +
		"链接不重合只记录。", "", "| 股票 | Python 条数 | Go 条数 | 相同链接 | 判断 |", "| --- | --- | --- | --- | --- |"}
	for _, line := range News(in.Tickers, in.Python.Rows["news"], in.Go.Rows["news"]) {
		verdict := "通过"
		if len(line.Problems) > 0 {
			verdict = "不通过"
			s.Diffs = append(s.Diffs, line.Problems...)
		}
		s.Table = append(s.Table, fmt.Sprintf("| %s | %d | %d | %d | %s |", line.Ticker, line.Python, line.Go, line.Shared,
			verdict))
	}
	if s.Python == 0 && s.Go == 0 {
		s.Diffs = append(s.Diffs, "两边一条资讯都没有取到")
	}
	return []Section{s}
}

func (in Input) universe() []Section {
	s := Section{Title: "股票范围文件", Local: true}
	python, golang := in.Python.UniverseFile, in.Go.UniverseFile
	s.Python, s.Go = len(python.Tickers), len(golang.Tickers)
	a, _ := json.Marshal(python)
	b, _ := json.Marshal(golang)
	switch {
	case s.Python == 0 || s.Go == 0:
		s.Diffs = []string{"范围文件有一边是空的"}
	case string(a) != string(b):
		s.Diffs = []string{fmt.Sprintf("Python %s，Go %s", a, b)}
	}
	return []Section{s}
}

// runs compares the fetch-run rows and refuses to call a collection that did not succeed a comparison.
func (in Input) runs() []Section {
	s := Section{Title: "运行记录"}
	s.compare(in, "data_fetch_runs")
	status := map[string]string{}
	for _, row := range in.Python.Rows["data_fetch_runs"] {
		family, _ := row["family"].(string)
		status[family], _ = row["status"].(string)
	}
	for _, family := range in.Families {
		want := "success"
		if _, off := in.Offline[family]; off {
			continue
		}
		if status[family] != want {
			s.Diffs = append(s.Diffs, fmt.Sprintf("%s：Python 的采集状态是 %s，比对不完整（先查代理与限流再重跑）", family,
				status[family]))
		}
	}
	return []Section{s}
}

// Sections builds the report of one comparison.
func Sections(in Input) []Section {
	simple := func(title, family string, tables ...string) []Section {
		s, ran := in.section(title, family)
		if ran {
			for _, table := range tables {
				s.compare(in, table)
			}
		}
		return []Section{s}
	}
	return slices.Concat(
		in.bars(),
		in.earnings(),
		in.news(),
		in.universe(),
		simple("FRED 宏观序列", "fred", "macro_observations"),
		simple("行业分类", "sector", "sector_classifications"),
		simple("SEC filing 列表", "sec_filings", "filings", "filing_news"),
		simple("SEC filing 文本", "sec_text", "filing_text"),
		simple("SEC 财务事实", "fundamentals", "us_research_observations", "us_research_collection_state"),
		in.runs(),
	)
}

// Differences is the total over the sections.
func Differences(sections []Section) int {
	n := 0
	for _, s := range sections {
		n += len(s.Diffs)
	}
	return n
}

const shownDiffs = 50

// Render writes the report in Markdown.
func Render(title string, preamble []string, sections []Section) string {
	var out strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&out, format+"\n", args...) }
	line("# %s", title)
	line("")
	for _, text := range preamble {
		line("- %s", text)
	}
	line("- 比对规则：除下列几项外逐位相等。日线的 adj_close 按相对容差 5e-6（第 0 期裁决）；同一时刻写成不同时区算相等；" +
		"资讯按资讯口径；运行记录不比 detail 里的 run_id 与 elapsed_ms（资讯族另不比写入条数与最新时间）。")
	var volatile []string
	for _, table := range Tables {
		volatile = append(volatile, table+"（"+strings.Join(Volatile(table), "、")+"）")
	}
	line("- 不比的列：%s。", strings.Join(volatile, "；"))
	line("- 差异合计：%d", Differences(sections))
	line("")
	line("| 来源 | 方式 | Python 行 | Go 行 | 差异 |")
	line("| --- | --- | --- | --- | --- |")
	mode := func(s Section) string {
		switch {
		case s.Offline != "":
			return "只做了离线验证"
		case s.Local:
			return "本地文件"
		case s.Python == 0 && s.Go == 0 && len(s.Diffs) == 0:
			return "本次没有数据"
		}
		return "联网"
	}
	for _, s := range sections {
		line("| %s | %s | %d | %d | %d |", s.Title, mode(s), s.Python, s.Go, len(s.Diffs))
	}
	for _, s := range sections {
		line("")
		line("## %s", s.Title)
		line("")
		line("方式：%s；差异 %d。", mode(s), len(s.Diffs))
		if s.Offline != "" {
			line("")
			line("%s，没有联网对照；只做了离线验证（`go test ./internal/marketdata/...` 用 Python 录出的夹具对照）。", s.Offline)
		}
		if len(s.Table) > 0 {
			line("")
			for _, row := range s.Table {
				line("%s", row)
			}
		}
		if len(s.Diffs) > 0 {
			line("")
			for i, diff := range s.Diffs {
				if i == shownDiffs {
					line("- …共 %d 处", len(s.Diffs))
					break
				}
				line("- %s", diff)
			}
		}
	}
	return out.String()
}
