package facts

// Industry strength and the regime tier. Tiers are fixed a priori (v3 spec §5.4): they label, never filter.

import (
	"cmp"
	"slices"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

const aboveMASamples = 50

// Industry is one group's strength, stored under v3_runs.factors.industry.
type Industry struct {
	Members    int      `json:"members"`
	Eligible   int      `json:"eligible"`
	PctAbove50 *float64 `json:"pct_above_50"`
	MedianRS20 *float64 `json:"median_rs20"`
	Rank       *int     `json:"rank"`
	Tier       string   `json:"tier"` // favorable / neutral / unfavorable / insufficient
}

func median(values []float64) float64 {
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

// IndustryStrength is, per industry group, the share of members above their 50-day mean and the median 20-day relative
// strength against SPY, ranked across the groups with at least minGroup eligible members. A stock with no group (nil)
// forms none.
func IndustryStrength(bars map[string][]indicators.Bar, spy []indicators.Bar, groups map[string]*string,
	session time.Time, minGroup int) map[string]*Industry {
	spyRet := ret20(adjCloses(spy, session))
	out := map[string]*Industry{}
	above := map[string]int{}
	relative := map[string][]float64{}
	for ticker, name := range groups {
		if name == nil {
			continue
		}
		group := *name
		if out[group] == nil {
			out[group] = &Industry{Tier: "insufficient"}
		}
		out[group].Members++
		history := indicators.UpTo(bars[ticker], session)
		if len(history) == 0 || !history[len(history)-1].Date.Equal(session) {
			continue
		}
		closes := adjCloses(history, session)
		last := closes[len(closes)-1]
		if len(closes) >= aboveMASamples {
			out[group].Eligible++
			sum := 0.0
			for _, c := range closes[len(closes)-aboveMASamples:] {
				sum += c
			}
			if last > sum/aboveMASamples {
				above[group]++
			}
		}
		if own := ret20(closes); spyRet != nil && own != nil {
			relative[group] = append(relative[group], *own-*spyRet)
		}
	}
	var ranked []string
	for group, row := range out {
		if row.Eligible > 0 {
			pct := float64(above[group]) / float64(row.Eligible)
			row.PctAbove50 = &pct
		}
		if len(relative[group]) > 0 {
			m := median(relative[group])
			row.MedianRS20 = &m
		}
		if row.Eligible >= minGroup && row.PctAbove50 != nil {
			ranked = append(ranked, group)
		}
	}
	slices.SortFunc(ranked, func(a, b string) int {
		x, y := out[a], out[b]
		if c := cmp.Compare(*y.PctAbove50, *x.PctAbove50); c != 0 {
			return c
		}
		switch { // a group with no median goes last
		case x.MedianRS20 == nil && y.MedianRS20 == nil:
		case x.MedianRS20 == nil:
			return 1
		case y.MedianRS20 == nil:
			return -1
		case *x.MedianRS20 != *y.MedianRS20:
			return cmp.Compare(*y.MedianRS20, *x.MedianRS20)
		}
		return cmp.Compare(a, b)
	})
	k := len(ranked)
	cut := (k + 2) / 3
	for i, group := range ranked {
		rank := i + 1
		out[group].Rank = &rank
		switch {
		case k < 3:
			out[group].Tier = "neutral"
		case rank <= cut:
			out[group].Tier = "favorable"
		case rank > k-cut:
			out[group].Tier = "unfavorable"
		default:
			out[group].Tier = "neutral"
		}
	}
	return out
}

// RegimeTier is the regime label as one of the four factor tiers.
func RegimeTier(label string) string {
	switch label {
	case "risk_on":
		return "favorable"
	case "neutral":
		return "neutral"
	case "risk_off":
		return "unfavorable"
	}
	return "insufficient"
}
