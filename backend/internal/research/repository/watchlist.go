package repository

// The watchlist (db.py's reads and writes, and the two reads of facts/checkups.py).

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/research/model"
)

const watchColumns = "ticker, status, thesis, array_to_json(tags), industry, chain_note, created_at, updated_at"

// ErrWatchlistConflict says the record was edited or removed since the client read it.
var ErrWatchlistConflict = errors.New("关注记录已修改或删除，请重新读取后再编辑")

// WatchChange is a partial write of one watchlist row: a nil field stays as it is. Thesis, Industry and ChainNote
// point to the new value, which may itself be nil (cleared).
type WatchChange struct {
	Ticker            string
	Status            *string
	Thesis            **string
	Tags              *[]string
	Industry          **string
	ChainNote         **string
	ExpectedUpdatedAt *time.Time // compare-and-set: no insert, and a conflict when the row moved on
}

func readWatch(rows scanner) (model.WatchlistItem, error) {
	var w model.WatchlistItem
	var tags []byte
	if err := rows.Scan(&w.Ticker, &w.Status, &w.Thesis, &tags, &w.Industry, &w.ChainNote, &w.CreatedAt,
		&w.UpdatedAt); err != nil {
		return w, err
	}
	return w, json.Unmarshal(tags, &w.Tags)
}

// Watchlist are the items not archived, by ticker.
func Watchlist(conn *gorm.DB) ([]model.WatchlistItem, error) {
	return all(conn, readWatch, "SELECT "+watchColumns+" FROM watchlist_items WHERE status <> 'archived' ORDER BY ticker")
}

// ActiveWatch are the active items, by ticker.
func ActiveWatch(conn *gorm.DB) ([]model.WatchlistItem, error) {
	return all(conn, readWatch, "SELECT "+watchColumns+" FROM watchlist_items WHERE status = 'active' ORDER BY ticker")
}

// WatchIndustries is ticker to industry for every row that has one, whatever its status.
func WatchIndustries(conn *gorm.DB) (map[string]string, error) {
	out := map[string]string{}
	_, err := all(conn, func(rows scanner) (struct{}, error) {
		var ticker, industry string
		err := rows.Scan(&ticker, &industry)
		out[strings.ToUpper(ticker)] = industry
		return struct{}{}, err
	}, "SELECT ticker, industry FROM watchlist_items WHERE industry IS NOT NULL AND btrim(industry) <> ''")
	return out, err
}

// CountActiveWatch counts the active names (only they count toward the cap).
func CountActiveWatch(conn *gorm.DB) (int, error) {
	var n int
	err := conn.Raw("SELECT count(*) FROM watchlist_items WHERE status = 'active'").Row().Scan(&n)
	return n, err
}

func watchTicker(ticker string) (string, error) {
	normalized := identity.NormalizeTicker(ticker)
	if normalized == "" {
		return "", errors.New("ticker is required")
	}
	rest := strings.NewReplacer(".", "", "-", "").Replace(normalized)
	if rest == "" || strings.IndexFunc(rest, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) >= 0 {
		return "", errors.New("ticker contains unsupported characters")
	}
	return normalized, nil
}

// UpsertWatch inserts or partially updates one row.
func UpsertWatch(conn *gorm.DB, change WatchChange) (model.WatchlistItem, error) {
	var none model.WatchlistItem
	ticker, err := watchTicker(change.Ticker)
	if err != nil {
		return none, err
	}
	status := "active"
	if change.Status != nil {
		status = *change.Status
	}
	if status != "active" && status != "paused" && status != "archived" {
		return none, errors.New("status must be active, paused, or archived")
	}
	value := func(field **string) *string {
		if field == nil {
			return nil
		}
		return *field
	}
	tags := textArray{} // a nil slice would be NULL, and the column has none
	if change.Tags != nil {
		tags = *change.Tags
	}
	fields := []struct {
		name     string
		supplied bool
		value    any
		cast     string
	}{
		{"status", change.Status != nil, status, ""},
		{"thesis", change.Thesis != nil, value(change.Thesis), ""},
		{"tags", change.Tags != nil, tags, "::text[]"},
		{"industry", change.Industry != nil, value(change.Industry), ""},
		{"chain_note", change.ChainNote != nil, value(change.ChainNote), ""},
	}
	var set []string
	var setArgs, insertArgs []any
	for _, f := range fields {
		insertArgs = append(insertArgs, f.value)
		if f.supplied {
			set, setArgs = append(set, f.name+" = ?"+f.cast), append(setArgs, f.value)
		}
	}
	set = append(set, "updated_at = clock_timestamp()")
	query := "UPDATE watchlist_items SET " + strings.Join(set, ", ") + " WHERE ticker = ? AND updated_at = ?"
	args := append(setArgs, ticker, change.ExpectedUpdatedAt)
	if change.ExpectedUpdatedAt == nil {
		query = "INSERT INTO watchlist_items (ticker, status, thesis, tags, industry, chain_note) " +
			"VALUES (?, ?, ?, ?::text[], ?, ?) ON CONFLICT (ticker) DO UPDATE SET " + strings.Join(set, ", ")
		args = append(append([]any{ticker}, insertArgs...), setArgs...)
	}
	saved, err := one(conn, readWatch, query+" RETURNING "+watchColumns, args...)
	if err != nil {
		return none, err
	}
	if saved == nil {
		return none, ErrWatchlistConflict
	}
	return *saved, nil
}

// DeleteWatch removes a name and reports whether it was there.
func DeleteWatch(conn *gorm.DB, ticker string) (bool, error) {
	normalized, err := watchTicker(ticker)
	if err != nil {
		return false, err
	}
	result := conn.Exec("DELETE FROM watchlist_items WHERE ticker = ?", normalized)
	return result.RowsAffected > 0, result.Error
}
