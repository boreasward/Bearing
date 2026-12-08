package collect

// SIC classification from the SEC submissions file (data/adapters/sector.py). Unknown companies do not get a made-up
// industry.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
)

// SectorGroupsFrom reads config/sic_groups.json and config/sector_overrides.json under root, afresh every time.
func SectorGroupsFrom(root string) func() (map[string]*string, map[string]*string, error) {
	read := func(name string) (out map[string]*string, err error) {
		content, err := os.ReadFile(filepath.Join(root, "config", name))
		if err != nil {
			return nil, err
		}
		return out, json.Unmarshal(content, &out)
	}
	return func() (map[string]*string, map[string]*string, error) {
		groups, err := read("sic_groups.json")
		if err != nil {
			return nil, nil, err
		}
		overrides, err := read("sector_overrides.json")
		return groups, overrides, err
	}
}

// ClassifySector is the ticker's override, else the group of the code's first two digits.
func ClassifySector(sic *string, ticker string, groups, overrides map[string]*string) *string {
	if group, found := overrides[ticker]; found {
		return group
	}
	if sic == nil || len(*sic) < 2 {
		return nil
	}
	return groups[(*sic)[:2]]
}

func fetchSector(ds Datasources) func(context.Context, Request) (Output, error) {
	return func(ctx context.Context, r Request) (Output, error) {
		var trace sec.Trace
		row, err := func() (model.Sector, error) {
			answer, err := ds.SEC.SIC(ctx, &trace, r.Target)
			if err != nil {
				return model.Sector{}, err
			}
			groups, overrides, err := ds.SectorGroups()
			if err != nil {
				return model.Sector{}, err
			}
			return model.Sector{SIC: answer.Code, SICDescription: answer.Description,
				Group: ClassifySector(answer.Code, r.Target, groups, overrides)}, nil
		}()
		return secOutcome(&trace, row, err)
	}
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// storeSector appends only when the answer changed.
func storeSector(tx *gorm.DB, target, source string, rows any, now time.Time) (Receipt, error) {
	answer, ok := rows.(model.Sector)
	if !ok {
		return Receipt{}, fmt.Errorf("sector: unexpected rows %T", rows)
	}
	latest, err := repository.LatestSectors(tx, []string{target}, now)
	if err != nil {
		return Receipt{}, err
	}
	if old, found := latest[strings.ToUpper(target)]; found && sameText(old.SIC, answer.SIC) &&
		sameText(old.SICDescription, answer.SICDescription) && sameText(old.Group, answer.Group) {
		return Receipt{Existing: 1, Latest: latestMoment([]time.Time{old.FetchedAt})}, nil
	}
	answer.Ticker, answer.Source, answer.FetchedAt = target, source, now
	if _, err := repository.InsertSector(tx, answer); err != nil {
		return Receipt{}, err
	}
	return Receipt{Inserted: 1, Latest: latestMoment([]time.Time{now})}, nil
}
