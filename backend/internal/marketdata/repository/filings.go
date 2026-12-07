package repository

import (
	"database/sql"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

// FillFilingAcceptance copies SEC's acceptance time and items onto indexed filings that lack them; never overwrites.
func FillFilingAcceptance(conn *gorm.DB, metas []model.FilingMeta) (int64, error) {
	var filled int64
	for _, meta := range metas {
		if meta.AccessionNumber == "" || (meta.AcceptedAt == nil && meta.Items == nil) {
			continue
		}
		result := conn.Exec("UPDATE filings SET accepted_at = COALESCE(accepted_at, ?), "+
			"items = COALESCE(items, ?::text[]) WHERE accession_number = ? "+
			"AND ((accepted_at IS NULL AND ?::timestamptz IS NOT NULL) OR (items IS NULL AND ?::text[] IS NOT NULL))",
			meta.AcceptedAt, textArray(meta.Items), meta.AccessionNumber, meta.AcceptedAt, textArray(meta.Items))
		if result.Error != nil {
			return filled, result.Error
		}
		filled += result.RowsAffected
	}
	return filled, nil
}

// StoreFilingTexts indexes the downloaded originals and stores one "filings" observation per accession. It must run
// inside a transaction.
func StoreFilingTexts(conn *gorm.DB, ticker string, rows []model.FilingText, now time.Time) (model.ObservationCounts, error) {
	var out model.ObservationCounts
	ticker = strings.ToUpper(ticker)
	securityID, err := identity.StockID(ticker)
	if err != nil {
		return out, err
	}
	var observations []model.Observation
	var metas []model.FilingMeta
	downloaded := 0
	for _, row := range rows {
		var id int64
		scan := func(r *sql.Rows) error { return r.Scan(&id) }
		err := each(conn, scan, "INSERT INTO filings (ticker, form, filing_date, accession_number, primary_document, "+
			"file_path, downloaded_at, created_at, accepted_at, items) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?::text[]) "+
			"ON CONFLICT (accession_number, primary_document) DO NOTHING RETURNING id",
			ticker, row.Form, row.FilingDate, row.AccessionNumber, row.PrimaryDocument, row.Path, now, now,
			row.AcceptedAt, textArray(row.Items))
		if err != nil {
			return out, err
		}
		if id == 0 {
			err = each(conn, scan, "SELECT id FROM filings WHERE accession_number = ? AND primary_document = ?",
				row.AccessionNumber, row.PrimaryDocument)
			if err != nil {
				return out, err
			}
		}
		observation := filingObservation(id, ticker, row)
		observations = append(observations, observation)
		metas = append(metas, model.FilingMeta{AccessionNumber: row.AccessionNumber, AcceptedAt: row.AcceptedAt, Items: row.Items})
		switch {
		case row.DownloadedDocuments != nil:
			downloaded += *row.DownloadedDocuments
		case row.Downloaded:
			downloaded++
		}
	}
	if _, err := FillFilingAcceptance(conn, metas); err != nil {
		return out, err
	}
	out, err = StoreObservationRows(conn, securityID, "filings", observations, now)
	out.DownloadedDocuments = downloaded
	return out, err
}

func filingObservation(id int64, ticker string, row model.FilingText) model.Observation {
	snapshots := []any{}
	var firstHash *string
	for _, source := range sourcesOf(row.Analysis) {
		entry, _ := source.(map[string]any)
		snapshots = append(snapshots, map[string]any{"source_url": entry["url"], "source_hash": entry["sha256"],
			"snapshot_path": entry["path"]})
		if hash, ok := entry["sha256"].(string); ok && firstHash == nil {
			firstHash = &hash
		}
	}
	limitations := []any{}
	var disclosed any
	if row.AcceptedAt != nil {
		// Python hands the content hash the ISO text edgar_acceptance returned ('T'), not str(datetime) (a space).
		disclosed = pyjson.Isoformat(row.AcceptedAt.UTC())
	} else {
		limitations = append(limitations, "SEC接受时间未知；不以申报日推定披露时刻")
	}
	url := row.EdgarURL
	return model.Observation{NaturalKey: row.AccessionNumber, DisclosedAt: disclosed, SourceURL: &url, SourceHash: firstHash,
		Payload: map[string]any{"filing_id": id, "ticker": ticker, "form": row.Form,
			"accession_number": row.AccessionNumber, "filing_date": row.FilingDate.Format(time.DateOnly),
			"source_url": url, "path": row.Path, "analysis": row.Analysis, "snapshots": snapshots,
			"limitations": limitations}}
}

func sourcesOf(analysis map[string]any) []any {
	switch sources := analysis["sources"].(type) {
	case []any:
		return sources
	case []map[string]any:
		out := make([]any, len(sources))
		for i, s := range sources {
			out[i] = s
		}
		return out
	}
	return nil
}

// IndexedFilingPaths maps accession number to the stored file path.
func IndexedFilingPaths(conn *gorm.DB, ticker string) (map[string]string, error) {
	out := map[string]string{}
	err := each(conn, func(r *sql.Rows) error {
		var accession, path string
		if err := r.Scan(&accession, &path); err != nil {
			return err
		}
		out[accession] = path
		return nil
	}, "SELECT accession_number, file_path FROM filings WHERE ticker = ? ORDER BY id", strings.ToUpper(ticker))
	return out, err
}

// FilingAnalysisSources are the sources of the latest stored analysis per accession, so that previously acquired
// exhibits are not dropped.
func FilingAnalysisSources(conn *gorm.DB, ticker string) (map[string][]any, error) {
	securityID, err := identity.StockID(ticker)
	if err != nil {
		return nil, err
	}
	out := map[string][]any{}
	err = each(conn, func(r *sql.Rows) error {
		var key string
		var payload []byte
		if err := r.Scan(&key, &payload); err != nil {
			return err
		}
		decoded, err := pyjson.Decode(payload)
		if err != nil {
			return err
		}
		body, _ := decoded.(map[string]any)
		analysis, _ := body["analysis"].(map[string]any)
		out[key] = append([]any{}, sourcesOf(analysis)...)
		return nil
	}, "SELECT DISTINCT ON (natural_key) natural_key, payload FROM us_research_observations "+
		"WHERE security_id = ? AND dataset = 'filings' ORDER BY natural_key, id DESC", securityID)
	return out, err
}

// LatestTextFilingDates is, per ticker, the newest disclosure of a 10-K or 10-Q text.
func LatestTextFilingDates(conn *gorm.DB, tickers []string, cutoff time.Time) (map[string]time.Time, error) {
	return observationDates(conn, tickers, "filings", "AND payload->>'form' IN ('10-K', '10-Q') ", cutoff)
}

// LatestFilingDates is, per ticker, the greater of the newest filing_date and the New York date of the newest sec_8k
// news item.
func LatestFilingDates(conn *gorm.DB, tickers []string, cutoff time.Time) (map[string]time.Time, error) {
	return latestTimes(conn, "SELECT ticker, max(day) FROM ("+
		"SELECT ticker, max(filing_date) AS day FROM filings WHERE ticker = ANY(?::text[]) AND created_at <= ? GROUP BY ticker "+
		"UNION ALL "+
		"SELECT t.ticker, (max(n.published_at) AT TIME ZONE 'America/New_York')::date AS day "+
		"FROM news_items n JOIN news_item_tickers t ON t.news_item_id = n.id "+
		"WHERE t.ticker = ANY(?::text[]) AND n.source = 'sec_8k' AND n.fetched_at <= ? "+
		"AND n.published_at IS NOT NULL AND n.published_at <= ? GROUP BY t.ticker) days GROUP BY ticker",
		textArray(tickers), cutoff, textArray(tickers), cutoff, cutoff)
}
