package sec

// The 8-K filing index (data/sources/edgar.py exhibit_urls).

import (
	"net/url"
	"slices"
	"strings"

	"github.com/boreasward/Bearing/backend/internal/platform/htmltree"
)

// ExhibitURLs are the EX-99.1 links of a filing index page, which must stay inside the filing's own directory.
func ExhibitURLs(indexURL, edgarURL string, content []byte) ([]string, error) {
	var table *htmltree.Node
	for _, candidate := range htmltree.Parse(string(content)).Find("table") {
		if summary, _ := candidate.Get("summary"); strings.Contains(summary, "Document Format Files") {
			table = candidate
			break
		}
	}
	if table == nil {
		return nil, Invalid("SEC 8-K 文件索引缺少 Document Format Files 表格")
	}
	base, err := url.Parse(indexURL)
	if err != nil {
		return nil, Invalid("SEC 8-K 文件索引地址无效")
	}
	var out []string
	for _, row := range table.Find("tr") {
		cells := row.Elements("td")
		if len(cells) < 4 || strings.ToUpper(strings.TrimSpace(cells[3].Text())) != "EX-99.1" {
			continue
		}
		href, found := "", false
		for _, anchor := range cells[2].Find("a") {
			if href, found = anchor.Get("href"); found {
				break
			}
		}
		if !found {
			return nil, Invalid("SEC EX-99.1 缺少链接")
		}
		reference, err := url.Parse(strings.TrimSpace(href))
		if err != nil {
			return nil, Invalid("SEC EX-99.1 链接不在本申报目录")
		}
		address := base.ResolveReference(reference)
		link := address.String()
		// Inline XBRL links wrap the actual Archives URL.
		if strings.Contains(link, "/ix?doc=") || strings.Contains(link, "/ixviewer/doc/action?doc=") {
			wrapped, err := url.Parse(address.Query().Get("doc"))
			if err != nil {
				return nil, Invalid("SEC EX-99.1 链接不在本申报目录")
			}
			link = (&url.URL{Scheme: "https", Host: "www.sec.gov"}).ResolveReference(wrapped).String()
		}
		if !strings.HasPrefix(link, edgarURL[:strings.LastIndex(edgarURL, "/")+1]) {
			return nil, Invalid("SEC EX-99.1 链接不在本申报目录")
		}
		if !slices.Contains(out, link) {
			out = append(out, link)
		}
	}
	return out, nil
}
