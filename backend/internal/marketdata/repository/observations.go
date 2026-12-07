package repository

import (
	"database/sql"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

// provenance are the keys that describe an acquisition, not an economic revision.
var provenance = map[string]bool{"id": true, "source_url": true, "source_hash": true, "source_locator": true,
	"snapshot_path": true, "collected_at": true, "raw_snapshots": true, "snapshots": true, "first_seen_at": true,
	"last_seen_at": true, "revision": true, "security_id": true, "dataset": true, "natural_key": true,
	"disclosed_at": true}

// guidanceExcluded: a human guidance edit includes source-only corrections, so only these are left out.
var guidanceExcluded = map[string]bool{"collected_at": true, "first_seen_at": true, "last_seen_at": true,
	"revision": true, "snapshot_path": true}

func economic(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, item := range v {
			if !provenance[key] {
				out[key] = economic(item)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = economic(item)
		}
		return out
	case []map[string]any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = economic(item)
		}
		return out
	}
	return value
}

// disclosure turns a DisclosedAt into the value to store and the str() Python hashes.
func disclosure(value any) (stored any, text string, err error) {
	switch v := value.(type) {
	case nil:
		return nil, "None", nil
	case *time.Time:
		if v == nil {
			return nil, "None", nil
		}
		return disclosure(*v)
	case time.Time:
		return v, pyjson.Str(v.UTC()), nil
	case string:
		if len(v) == len(time.DateOnly) {
			day, err := time.Parse(time.DateOnly, v)
			if err != nil {
				return nil, "", err
			}
			return disclosure(day)
		}
		return v, v, nil
	}
	return nil, "", fmt.Errorf("disclosed_at: unsupported %T", value)
}

// StoreObservationRows appends economic revisions of (security, dataset) rows, counting only the ids this call
// created. It takes the dataset's transaction lock, so it must run inside a transaction.
func StoreObservationRows(conn *gorm.DB, securityID, dataset string, rows []model.Observation, now time.Time) (
	model.ObservationCounts, error) {
	var out model.ObservationCounts
	if err := conn.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", "us-research:"+securityID+":"+dataset).Error; err != nil {
		return out, err
	}
	var highWater int64
	err := each(conn, func(r *sql.Rows) error { return r.Scan(&highWater) },
		"SELECT COALESCE(max(id), 0) FROM us_research_observations WHERE security_id = ? AND dataset = ?",
		securityID, dataset)
	if err != nil {
		return out, err
	}
	var ids []int64
	for _, row := range rows {
		id, err := storeObservation(conn, securityID, dataset, row, now)
		if err != nil {
			return out, err
		}
		ids = append(ids, id)
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if !seen[id] && id > highWater {
			out.Inserted++
		}
		seen[id] = true
		var disclosed *time.Time
		err := each(conn, func(r *sql.Rows) error { return r.Scan(&disclosed) },
			"SELECT disclosed_at FROM us_research_observations WHERE id = ?", id)
		if err != nil {
			return out, err
		}
		if disclosed != nil && (out.Latest == nil || disclosed.After(*out.Latest)) {
			out.Latest = disclosed
		}
	}
	out.Existing = len(ids) - out.Inserted
	return out, nil
}

func storeObservation(conn *gorm.DB, securityID, dataset string, row model.Observation, now time.Time) (int64, error) {
	payload := map[string]any{}
	for key, value := range row.Payload {
		if key != "id" { // adapter hashes are never database references
			payload[key] = value
		}
	}
	var content any = economic(payload)
	if dataset == "guidance" {
		authored := map[string]any{}
		for key, value := range payload {
			if !guidanceExcluded[key] {
				authored[key] = value
			}
		}
		content = authored
	}
	disclosed, text, err := disclosure(row.DisclosedAt)
	if err != nil {
		return 0, err
	}
	hashed, err := pyjson.Dumps(map[string]any{"payload": content, "disclosed_at": text})
	if err != nil {
		return 0, err
	}
	fingerprint := digest(hashed)
	var id int64
	var revision, contentHash string
	err = each(conn, func(r *sql.Rows) error { return r.Scan(&id, &revision, &contentHash) },
		"SELECT id, revision, content_hash FROM us_research_observations "+
			"WHERE security_id = ? AND dataset = ? AND natural_key = ? ORDER BY id DESC LIMIT 1",
		securityID, dataset, row.NaturalKey)
	if err != nil {
		return 0, err
	}
	if id != 0 && contentHash == fingerprint {
		return id, conn.Exec("UPDATE us_research_observations SET last_seen_at = ? WHERE id = ?", now, id).Error
	}
	body, err := pyjson.Dumps(payload)
	if err != nil {
		return 0, err
	}
	err = each(conn, func(r *sql.Rows) error { return r.Scan(&id) },
		"INSERT INTO us_research_observations (security_id, dataset, natural_key, revision, content_hash, payload, "+
			"source_url, source_hash, disclosed_at, first_seen_at, last_seen_at) "+
			"VALUES (?, ?, ?, ?, ?, ?::jsonb, ?, ?, ?, ?, ?) RETURNING id",
		securityID, dataset, row.NaturalKey, digest(fingerprint+revision), fingerprint, body, row.SourceURL,
		row.SourceHash, disclosed, now, now)
	return id, err
}

// SaveCollectionState upserts the latest outcome; a failure keeps the last success's time, count and details.
func SaveCollectionState(conn *gorm.DB, securityID, dataset string, state model.CollectionState, now time.Time) error {
	var succeeded *time.Time
	switch state.Status {
	case "ready", "partial", "empty":
		succeeded = &now
	}
	details := map[string]any{}
	if state.Details != nil {
		details = state.Details
	}
	text, err := pyjson.Dumps(details)
	if err != nil {
		return err
	}
	success := "{}"
	if succeeded != nil {
		success = text
	}
	return conn.Exec(`INSERT INTO us_research_collection_state
		(security_id, dataset, status, attempted_at, succeeded_at, row_count, error, details, last_success_details)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb)
		ON CONFLICT (security_id, dataset) DO UPDATE SET status = excluded.status,
		attempted_at = excluded.attempted_at, error = excluded.error, details = excluded.details,
		succeeded_at = COALESCE(excluded.succeeded_at, us_research_collection_state.succeeded_at),
		row_count = CASE WHEN excluded.succeeded_at IS NULL THEN us_research_collection_state.row_count
			ELSE excluded.row_count END,
		last_success_details = CASE WHEN excluded.succeeded_at IS NULL THEN us_research_collection_state.last_success_details
			ELSE excluded.last_success_details END`,
		securityID, dataset, state.Status, now, succeeded, state.Count, state.Error, text, success).Error
}

// observationDates reads the newest disclosure per ticker for a dataset, with an extra condition.
func observationDates(conn *gorm.DB, tickers []string, dataset, condition string, cutoff time.Time) (
	map[string]time.Time, error) {
	identities := map[string]string{}
	ids := textArray{}
	for _, ticker := range tickers {
		id, err := identity.StockID(ticker)
		if err != nil {
			return nil, err
		}
		identities[id] = ticker
		ids = append(ids, id)
	}
	found, err := latestTimes(conn, "SELECT security_id, max(disclosed_at) FROM us_research_observations "+
		"WHERE security_id = ANY(?::text[]) AND dataset = ? "+condition+
		"AND first_seen_at <= ? AND disclosed_at <= ? GROUP BY security_id", ids, dataset, cutoff, cutoff)
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	for id, latest := range found {
		out[identities[id]] = latest
	}
	return out, nil
}

// LatestObservationDates is latest_observation_dates.
func LatestObservationDates(conn *gorm.DB, tickers []string, dataset string, cutoff time.Time) (map[string]time.Time, error) {
	return observationDates(conn, tickers, dataset, "", cutoff)
}
