package mcp

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// The concept cards (core/knowledge.py), for get_concept: docs/knowledge/concepts/<id>.md, YAML frontmatter and
// Markdown. The cards are checked in the repository by `knowledge check`; here only what is shown is required.

const (
	knowledgeVersion = "knowledge-1"
	agentNote        = "概念卡随代码版本走，不按截止时间回读"
)

var (
	groupOrder  = []string{"indicator", "rule", "plan"}
	frontmatter = regexp.MustCompile(`(?s)\A---[ \t]*\n(.*?)\n---[ \t]*(?:\n|\z)(.*)\z`)
	conceptRef  = regexp.MustCompile(`^(?:concept:)?((?:indicator|rule|plan)\.[a-z0-9_]+)(?:@[1-9][0-9]*)?$`)
	cardLink    = regexp.MustCompile(`^\[([^\[\]]*)\]\(((?:indicator|rule|plan)\.[a-z0-9_]+)\.md\)`)
	fenceOpen   = regexp.MustCompile("^(`{3,}|~{3,})[^\n]*\n")
)

type card struct {
	ID        string   `yaml:"id"`
	Title     string   `yaml:"title"`
	Group     string   `yaml:"group"`
	Version   int      `yaml:"version"`
	AppliesTo []string `yaml:"applies_to"`
	Summary   string   `yaml:"summary"`

	body string
}

type catalog struct {
	cards []card // by group, then id
}

type conceptListing struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Group string `json:"group"`
}

type conceptList struct {
	KnowledgeVersion string           `json:"knowledge_version"`
	PointInTime      bool             `json:"point_in_time"`
	Concepts         []conceptListing `json:"concepts"`
}

type conceptCard struct {
	ConceptRef       string   `json:"concept_ref"`
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	Group            string   `json:"group"`
	Version          int      `json:"version"`
	AppliesTo        []string `json:"applies_to"`
	Summary          string   `json:"summary"`
	Body             string   `json:"body"`
	ContentSha256    string   `json:"content_sha256"`
	KnowledgeVersion string   `json:"knowledge_version"`
	PointInTime      bool     `json:"point_in_time"`
	Note             string   `json:"note"`
}

// concept is get_concept: without an id the list of cards, with one that card.
func (d *Dispatcher) concept(id string) (any, error) {
	cat, err := d.catalog()
	if err != nil {
		return nil, err
	}
	if id == "" {
		out := conceptList{KnowledgeVersion: knowledgeVersion, Concepts: []conceptListing{}}
		for _, c := range cat.cards {
			out.Concepts = append(out.Concepts, conceptListing{ID: c.ID, Title: c.Title, Group: c.Group})
		}
		return out, nil
	}
	i := -1
	if match := conceptRef.FindStringSubmatch(id); match != nil {
		i = slices.IndexFunc(cat.cards, func(c card) bool { return c.ID == match[1] })
	}
	if i < 0 {
		return nil, fmt.Errorf("未知概念 %s，不给 id 可取全部列表", id)
	}
	c := cat.cards[i]
	return conceptCard{
		ConceptRef: fmt.Sprintf("concept:%s@%d", c.ID, c.Version), ID: c.ID, Title: c.Title, Group: c.Group,
		Version: c.Version, AppliesTo: append([]string{}, c.AppliesTo...), Summary: c.Summary, Body: agentBody(c.body),
		ContentSha256: fmt.Sprintf("%x", sha256.Sum256([]byte(c.body))), KnowledgeVersion: knowledgeVersion, Note: agentNote,
	}, nil
}

// catalog reads the cards once; a failure is not kept.
func (d *Dispatcher) catalog() (*catalog, error) {
	d.cards.Lock()
	defer d.cards.Unlock()
	if d.known != nil {
		return d.known, nil
	}
	files, err := filepath.Glob(filepath.Join(d.KnowledgeDir, "concepts", "*.md"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("概念卡加载失败")
	}
	out := &catalog{}
	for _, file := range files {
		c, err := readCard(file)
		if err != nil {
			return nil, fmt.Errorf("concepts/%s: %w", filepath.Base(file), err)
		}
		out.cards = append(out.cards, c)
	}
	slices.SortFunc(out.cards, func(a, b card) int {
		return cmp.Or(cmp.Compare(slices.Index(groupOrder, a.Group), slices.Index(groupOrder, b.Group)), cmp.Compare(a.ID, b.ID))
	})
	d.known = out
	return out, nil
}

func readCard(path string) (card, error) {
	var c card
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	match := frontmatter.FindStringSubmatch(strings.ReplaceAll(string(data), "\r\n", "\n"))
	if match == nil {
		return c, errors.New("缺少 frontmatter（文件须以 --- 包起来的 YAML 开头）")
	}
	if err := yaml.Unmarshal([]byte(match[1]), &c); err != nil {
		return c, fmt.Errorf("frontmatter 不是合法 YAML（%w）", err)
	}
	c.Title, c.Summary, c.body = strings.TrimSpace(c.Title), strings.TrimSpace(c.Summary), strings.TrimSpace(match[2])
	if c.ID == "" || c.Title == "" || c.Summary == "" || c.body == "" || c.Version < 1 || !slices.Contains(groupOrder, c.Group) {
		return c, errors.New("frontmatter 缺少字段或分组未知")
	}
	return c, nil
}

// agentBody rewrites the inline card links as `文字（concept:<id>）`; code blocks and code spans stay as they are.
func agentBody(body string) string {
	var out strings.Builder
	for i := 0; i < len(body); {
		if end := codeEnd(body, i); end > i {
			out.WriteString(body[i:end])
			i = end
			continue
		}
		if match := cardLink.FindStringSubmatch(body[i:]); match != nil {
			out.WriteString(match[1] + "（concept:" + match[2] + "）")
			i += len(match[0])
			continue
		}
		out.WriteByte(body[i])
		i++
	}
	return out.String()
}

// codeEnd is where the fenced block or code span that starts at i ends, or i when none does.
func codeEnd(body string, i int) int {
	if body[i] != '`' && body[i] != '~' {
		return i
	}
	if i == 0 || body[i-1] == '\n' {
		if open := fenceOpen.FindStringSubmatch(body[i:]); open != nil {
			for at := i + len(open[0]); at < len(body); {
				end := strings.IndexByte(body[at:], '\n')
				if end < 0 {
					end = len(body) - at
				}
				line := body[at : at+end]
				if strings.HasPrefix(line, open[1]) && strings.TrimRight(strings.TrimLeft(line[len(open[1]):], "`~"), " \t") == "" {
					return at + end
				}
				at += end + 1
			}
			return len(body) // an unclosed fence runs to the end
		}
	}
	run := 0
	for i+run < len(body) && body[i+run] == '`' {
		run++
	}
	// a span closes with as many backticks as it opened with, after at least one other character
	for n := run; n > 0; n-- {
		ticks := body[i : i+n]
		if from := i + n; from < len(body) && !strings.HasPrefix(body[from:], ticks) {
			if at := strings.Index(body[from+1:], ticks); at >= 0 {
				return from + 1 + at + n
			}
		}
	}
	return i
}
