package collect

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The collection universes below the adapters (data/market_constants.py, core/constants.py).
const benchmark = "SPY"

var macroSeries = []string{"BAMLH0A0HYM2", "T10Y2Y"}

var scopes = []string{"daily", "manual", "research", "screen_new_members", "data_request", "sec_monitor"}

// TargetFacts are the frozen results of the host's pool, position and plan algorithms, never re-derived here.
type TargetFacts struct {
	Pool          []string
	Holdings      []string
	PaperHoldings []string
	ActiveChains  []string
	SectorETFs    []string
}

// Targets are the targets of one family in a scope. explicit (non-nil, even when empty) wins over everything.
func Targets(family, scope string, explicit []string, facts *TargetFacts, universe []string) ([]string, error) {
	if !slices.Contains(scopes, scope) {
		return nil, fmt.Errorf("unknown scope: %s", scope)
	}
	if explicit != nil {
		out := []string{}
		for _, target := range explicit {
			if family != "fred" && family != "universe" {
				target = strings.ToUpper(target)
			}
			out = append(out, target)
		}
		return unique(out), nil
	}
	switch family {
	case "fred":
		return slices.Clone(macroSeries), nil
	case "universe":
		return []string{"nasdaq100"}, nil
	}
	if scope != "daily" {
		return nil, errors.New("explicit targets required outside daily scope")
	}
	if facts == nil {
		return nil, errors.New("daily requires frozen TargetFacts from host pool/position/chain algorithms")
	}
	selected := slices.Concat(facts.Pool, facts.Holdings, facts.ActiveChains)
	wide := family == "bars" || family == "earnings" || family == "sector"
	var head []string
	if wide {
		selected = slices.Concat(selected, facts.PaperHoldings, universe)
		head = append([]string{benchmark}, facts.SectorETFs...)
	}
	rest := []string{}
	for _, target := range unique(selected) {
		if !slices.Contains(head, target) {
			rest = append(rest, target)
		}
	}
	slices.Sort(rest)
	if family == "bars" {
		return append(head, rest...), nil
	}
	return rest, nil
}
