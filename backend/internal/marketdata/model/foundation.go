package model

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
)

// Progress tracks the fixed initial backfill window of a security and the remaining uncovered gaps inside it.
type Progress struct {
	InitialStart  *time.Time
	InitialEnd    *time.Time
	InitialStatus string         // pending | partial | complete
	InitialGaps   []security.Gap // excludes ActionReview items
}

// ActionReview records a corporate action awaiting human or second-run verification (stored as a typed item inside
// md_securities.initial_gaps, kept separate from Progress.InitialGaps on read).
type ActionReview struct {
	ExDate          time.Time
	Source          string
	FirstMissingRun string
	Revision        int
	Reason          string
	CandidateDates  []time.Time
}

// Profile is one md_securities row together with its initial backfill progress and pending action reviews.
type Profile struct {
	ID            security.ID
	Exchange      string
	NameZH        *string
	NameEN        *string
	Currency      string
	LotSize       *int
	Status        string // active | delisted | halted | unknown
	ListedDate    *time.Time
	DelistedDate  *time.Time
	VendorSymbols map[string]string
	Progress
	ActionReviews []ActionReview
	Source        string
	FetchedAt     time.Time
}

// Batch is one atomic per-security write to the multi-market foundation tables.
type Batch struct {
	Profile         Profile
	Bars            []security.Bar
	Actions         []security.Action
	ActionNotes     map[string]string // optional raw_note keyed by ex_date YYYY-MM-DD
	Span            security.Span     // queried range; zero means no history queried (profile-only)
	Gaps            []security.Gap    // uncovered sub-ranges discovered within Span, including expected sessions without a bar
	BarsComplete    bool              // can certify a span with zero bars when no bars were required
	Source          string
	IsBackup        bool
	ActionsComplete bool
	RunID           string
	FetchedAt       time.Time
}

// Receipt reports how many rows StoreFoundation wrote and the resulting initial backfill progress.
type Receipt struct {
	Profiles int
	Bars     int
	Actions  int
	Progress Progress
}

const (
	initialGapItemType    = "gap"
	actionReviewItemType  = "action_review"
	actionReviewKindLabel = "action_review"
)

type initialGapItem struct {
	Type            string   `json:"type"`
	Kind            string   `json:"kind,omitempty"`
	Start           string   `json:"start,omitempty"`
	End             string   `json:"end,omitempty"`
	Reason          string   `json:"reason,omitempty"`
	ExDate          string   `json:"ex_date,omitempty"`
	Source          string   `json:"source,omitempty"`
	FirstMissingRun string   `json:"first_missing_run,omitempty"`
	Revision        int      `json:"revision,omitempty"`
	CandidateDates  []string `json:"candidate_dates,omitempty"`
}

// EncodeInitialGaps serializes Progress.InitialGaps and ActionReviews into one deterministic JSON array for
// md_securities.initial_gaps, tagging each element by type so reviews are never confused with missing trading days.
func EncodeInitialGaps(gaps []security.Gap, reviews []ActionReview) ([]byte, error) {
	mergedGaps := security.MergeGaps(gaps)
	sortedReviews := make([]ActionReview, len(reviews))
	copy(sortedReviews, reviews)
	sort.Slice(sortedReviews, func(i, j int) bool {
		if !sortedReviews[i].ExDate.Equal(sortedReviews[j].ExDate) {
			return sortedReviews[i].ExDate.Before(sortedReviews[j].ExDate)
		}
		return sortedReviews[i].Source < sortedReviews[j].Source
	})

	items := make([]initialGapItem, 0, len(mergedGaps)+len(sortedReviews))
	for _, g := range mergedGaps {
		items = append(items, initialGapItem{
			Type:   initialGapItemType,
			Kind:   g.Kind,
			Start:  g.Span.Start.UTC().Format(time.DateOnly),
			End:    g.Span.End.UTC().Format(time.DateOnly),
			Reason: g.Reason,
		})
	}
	for _, r := range sortedReviews {
		var cands []string
		if len(r.CandidateDates) > 0 {
			sortedCands := make([]time.Time, len(r.CandidateDates))
			copy(sortedCands, r.CandidateDates)
			sort.Slice(sortedCands, func(i, j int) bool { return sortedCands[i].Before(sortedCands[j]) })
			for _, d := range sortedCands {
				s := d.UTC().Format(time.DateOnly)
				if len(cands) == 0 || cands[len(cands)-1] != s {
					cands = append(cands, s)
				}
			}
		}
		items = append(items, initialGapItem{
			Type:            actionReviewItemType,
			Kind:            actionReviewKindLabel,
			ExDate:          r.ExDate.UTC().Format(time.DateOnly),
			Source:          r.Source,
			FirstMissingRun: r.FirstMissingRun,
			Revision:        r.Revision,
			Reason:          r.Reason,
			CandidateDates:  cands,
		})
	}
	return json.Marshal(items)
}

// DecodeInitialGaps splits the JSON array stored in md_securities.initial_gaps back into Progress.InitialGaps and
// Profile.ActionReviews.
func DecodeInitialGaps(raw []byte) ([]security.Gap, []ActionReview, error) {
	if len(raw) == 0 {
		return nil, nil, nil
	}
	var items []initialGapItem
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, nil, fmt.Errorf("decode initial_gaps: %w", err)
	}
	var gaps []security.Gap
	var reviews []ActionReview
	for _, item := range items {
		if item.Type == actionReviewItemType || item.Kind == actionReviewKindLabel {
			exDate, err := time.Parse(time.DateOnly, item.ExDate)
			if err != nil {
				return nil, nil, fmt.Errorf("decode action_review ex_date %q: %w", item.ExDate, err)
			}
			var cands []time.Time
			for _, cs := range item.CandidateDates {
				cd, err := time.Parse(time.DateOnly, cs)
				if err != nil {
					return nil, nil, fmt.Errorf("decode action_review candidate_date %q: %w", cs, err)
				}
				cands = append(cands, cd.UTC())
			}
			reviews = append(reviews, ActionReview{
				ExDate:          exDate.UTC(),
				Source:          item.Source,
				FirstMissingRun: item.FirstMissingRun,
				Revision:        item.Revision,
				Reason:          item.Reason,
				CandidateDates:  cands,
			})
			continue
		}
		start, err := time.Parse(time.DateOnly, item.Start)
		if err != nil {
			return nil, nil, fmt.Errorf("decode gap start %q: %w", item.Start, err)
		}
		end, err := time.Parse(time.DateOnly, item.End)
		if err != nil {
			return nil, nil, fmt.Errorf("decode gap end %q: %w", item.End, err)
		}
		gaps = append(gaps, security.Gap{
			Span:   security.Span{Start: start.UTC(), End: end.UTC()},
			Kind:   item.Kind,
			Reason: item.Reason,
		})
	}
	return security.MergeGaps(gaps), reviews, nil
}
