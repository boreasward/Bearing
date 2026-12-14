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
	InitialGaps   []security.Gap // excludes ActionReview and CoverageWatermark items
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

// ActionObservation identifies active revisions returned together in one complete primary response.
// A key is an ex-date at UTC midnight. Revisions are unique within that date and security.
type ActionObservation map[time.Time]int

// CoverageWatermark stores the latest fetch timestamp over an inclusive span. Bars and actions track query
// coverage, while action_presence tracks events positively confirmed by their primary source. These typed
// entries in md_securities.initial_gaps stay separate from Progress.InitialGaps.
type CoverageWatermark struct {
	Kind        string
	Span        security.Span
	ConfirmedAt time.Time
}

// Profile is one md_securities row together with its initial backfill progress, pending action reviews, and coverage
// watermarks.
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
	ActionReviews      []ActionReview
	ActionObservations []ActionObservation
	CoverageWatermarks []CoverageWatermark
	Source             string
	FetchedAt          time.Time
}

// Batch is one atomic per-security write to the multi-market foundation tables.
type Batch struct {
	Profile         Profile
	PreserveProfile bool // apply history and progress without refreshing existing profile metadata
	Bars            []security.Bar
	Actions         []security.Action
	ActionNotes     map[string]string // optional raw_note keyed by ex_date YYYY-MM-DD
	Span            security.Span     // queried range; zero means no history queried (profile-only)
	Gaps            []security.Gap    // uncovered sub-ranges discovered within Span, including expected sessions without a bar
	BarsComplete    bool              // can certify a span with zero bars when no bars were required
	Source          string
	IsBackup        bool
	ActionsComplete bool
	ConfirmedCash   map[time.Time]bool // positive ex-dates from a fully paged dividend query, independent of capital coverage
	// PlannedPending carries the pending calendar span(s) the batch was planned against on an unlocked snapshot. Under
	// the lock, adopting the fixed window clears a pending gap only for one of these spans; gaps that appeared in the
	// meantime keep their place in the checkpoint.
	PlannedPending []security.Gap
	RunID          string
	FetchedAt      time.Time
}

// Receipt reports how many rows StoreFoundation wrote and the resulting initial backfill progress.
type Receipt struct {
	Profiles int
	Bars     int
	Actions  int
	Progress Progress
}

const (
	initialGapItemType        = "gap"
	actionReviewItemType      = "action_review"
	actionReviewKindLabel     = "action_review"
	actionObservationItemType = "action_observation"
	coverageWatermarkItemType = "coverage_watermark"
)

type initialGapItem struct {
	Type            string            `json:"type"`
	Kind            string            `json:"kind,omitempty"`
	Start           string            `json:"start,omitempty"`
	End             string            `json:"end,omitempty"`
	Reason          string            `json:"reason,omitempty"`
	ConfirmedAt     string            `json:"confirmed_at,omitempty"`
	ExDate          string            `json:"ex_date,omitempty"`
	Source          string            `json:"source,omitempty"`
	FirstMissingRun string            `json:"first_missing_run,omitempty"`
	Revision        int               `json:"revision,omitempty"`
	CandidateDates  []string          `json:"candidate_dates,omitempty"`
	Observed        ActionObservation `json:"observed,omitempty"`
}

// EncodeInitialGaps serializes Progress.InitialGaps and ActionReviews into md_securities.initial_gaps JSON.
func EncodeInitialGaps(gaps []security.Gap, reviews []ActionReview) ([]byte, error) {
	return EncodeCheckpoint(gaps, reviews, nil)
}

// EncodeCheckpoint serializes Progress.InitialGaps, ActionReviews, and CoverageWatermarks into one deterministic JSON
// array for md_securities.initial_gaps, tagging each element by type so reviews and watermarks are never confused with
// missing trading days.
func EncodeCheckpoint(gaps []security.Gap, reviews []ActionReview, watermarks []CoverageWatermark) ([]byte, error) {
	return Profile{Progress: Progress{InitialGaps: gaps}, ActionReviews: reviews, CoverageWatermarks: watermarks}.EncodeCheckpoint()
}

// EncodeCheckpoint includes revision-specific evidence of actions observed together.
func (p Profile) EncodeCheckpoint() ([]byte, error) {
	reviews, watermarks := p.ActionReviews, p.CoverageWatermarks
	mergedGaps := security.MergeGaps(p.InitialGaps)
	sortedReviews := make([]ActionReview, len(reviews))
	copy(sortedReviews, reviews)
	sort.Slice(sortedReviews, func(i, j int) bool {
		if !sortedReviews[i].ExDate.Equal(sortedReviews[j].ExDate) {
			return sortedReviews[i].ExDate.Before(sortedReviews[j].ExDate)
		}
		return sortedReviews[i].Source < sortedReviews[j].Source
	})
	sortedWatermarks := make([]CoverageWatermark, len(watermarks))
	copy(sortedWatermarks, watermarks)
	sort.Slice(sortedWatermarks, func(i, j int) bool {
		a, b := sortedWatermarks[i], sortedWatermarks[j]
		switch {
		case a.Kind != b.Kind:
			return a.Kind < b.Kind
		case !a.Span.Start.Equal(b.Span.Start):
			return a.Span.Start.Before(b.Span.Start)
		case !a.Span.End.Equal(b.Span.End):
			return a.Span.End.Before(b.Span.End)
		default:
			return a.ConfirmedAt.Before(b.ConfirmedAt)
		}
	})

	items := make([]initialGapItem, 0, len(mergedGaps)+len(sortedReviews)+len(sortedWatermarks))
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
		items = append(items, encodeActionReviewItem(r))
	}
	for _, w := range sortedWatermarks {
		if w.Span.Start.IsZero() || w.Span.End.IsZero() || w.Span.End.Before(w.Span.Start) || w.ConfirmedAt.IsZero() {
			continue
		}
		items = append(items, initialGapItem{
			Type:        coverageWatermarkItemType,
			Kind:        w.Kind,
			Start:       w.Span.Start.UTC().Format(time.DateOnly),
			End:         w.Span.End.UTC().Format(time.DateOnly),
			ConfirmedAt: w.ConfirmedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	for _, observed := range p.ActionObservations {
		items = append(items, initialGapItem{Type: actionObservationItemType, Observed: observed})
	}
	return json.Marshal(items)
}

func encodeActionReviewItem(r ActionReview) initialGapItem {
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
	return initialGapItem{
		Type:            actionReviewItemType,
		Kind:            actionReviewKindLabel,
		ExDate:          r.ExDate.UTC().Format(time.DateOnly),
		Source:          r.Source,
		FirstMissingRun: r.FirstMissingRun,
		Revision:        r.Revision,
		Reason:          r.Reason,
		CandidateDates:  cands,
	}
}

// DecodeInitialGaps splits md_securities.initial_gaps into Progress.InitialGaps and Profile.ActionReviews.
func DecodeInitialGaps(raw []byte) ([]security.Gap, []ActionReview, error) {
	gaps, reviews, _, err := DecodeCheckpoint(raw)
	return gaps, reviews, err
}

// DecodeCheckpoint splits the JSON array stored in md_securities.initial_gaps back into Progress.InitialGaps,
// Profile.ActionReviews, and Profile.CoverageWatermarks.
func DecodeCheckpoint(raw []byte) ([]security.Gap, []ActionReview, []CoverageWatermark, error) {
	var p Profile
	if err := p.DecodeCheckpoint(raw); err != nil {
		return nil, nil, nil, err
	}
	return p.InitialGaps, p.ActionReviews, p.CoverageWatermarks, nil
}

// DecodeCheckpoint restores all typed entries, including co-observations when present.
func (p *Profile) DecodeCheckpoint(raw []byte) error {
	var items []initialGapItem
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &items); err != nil {
			return fmt.Errorf("decode initial_gaps: %w", err)
		}
	}
	var observations []ActionObservation
	var gaps []security.Gap
	var reviews []ActionReview
	var watermarks []CoverageWatermark
	for _, item := range items {
		switch {
		case item.Type == actionObservationItemType:
			observations = append(observations, item.Observed)
		case item.Type == actionReviewItemType || item.Kind == actionReviewKindLabel:
			review, err := decodeActionReviewItem(item)
			if err != nil {
				return err
			}
			reviews = append(reviews, review)
		case item.Type == coverageWatermarkItemType:
			wm, err := decodeWatermarkItem(item)
			if err != nil {
				return err
			}
			watermarks = append(watermarks, wm)
		default:
			gap, err := decodeGapItem(item)
			if err != nil {
				return err
			}
			gaps = append(gaps, gap)
		}
	}
	p.InitialGaps, p.ActionReviews = security.MergeGaps(gaps), reviews
	p.CoverageWatermarks, p.ActionObservations = watermarks, observations
	return nil
}

func decodeActionReviewItem(item initialGapItem) (ActionReview, error) {
	exDate, err := time.Parse(time.DateOnly, item.ExDate)
	if err != nil {
		return ActionReview{}, fmt.Errorf("decode action_review ex_date %q: %w", item.ExDate, err)
	}
	var cands []time.Time
	for _, cs := range item.CandidateDates {
		cd, err := time.Parse(time.DateOnly, cs)
		if err != nil {
			return ActionReview{}, fmt.Errorf("decode action_review candidate_date %q: %w", cs, err)
		}
		cands = append(cands, cd.UTC())
	}
	return ActionReview{
		ExDate:          exDate.UTC(),
		Source:          item.Source,
		FirstMissingRun: item.FirstMissingRun,
		Revision:        item.Revision,
		Reason:          item.Reason,
		CandidateDates:  cands,
	}, nil
}

func decodeWatermarkItem(item initialGapItem) (CoverageWatermark, error) {
	span, err := parseSpanDates("coverage_watermark", item.Start, item.End)
	if err != nil {
		return CoverageWatermark{}, err
	}
	confirmedAt, err := time.Parse(time.RFC3339Nano, item.ConfirmedAt)
	if err != nil {
		return CoverageWatermark{}, fmt.Errorf("decode coverage_watermark confirmed_at %q: %w", item.ConfirmedAt, err)
	}
	return CoverageWatermark{Kind: item.Kind, Span: span, ConfirmedAt: confirmedAt.UTC()}, nil
}

func decodeGapItem(item initialGapItem) (security.Gap, error) {
	span, err := parseSpanDates("gap", item.Start, item.End)
	if err != nil {
		return security.Gap{}, err
	}
	return security.Gap{Span: span, Kind: item.Kind, Reason: item.Reason}, nil
}

func parseSpanDates(label, startText, endText string) (security.Span, error) {
	start, err := time.Parse(time.DateOnly, startText)
	if err != nil {
		return security.Span{}, fmt.Errorf("decode %s start %q: %w", label, startText, err)
	}
	end, err := time.Parse(time.DateOnly, endText)
	if err != nil {
		return security.Span{}, fmt.Errorf("decode %s end %q: %w", label, endText, err)
	}
	return security.Span{Start: start.UTC(), End: end.UTC()}, nil
}
