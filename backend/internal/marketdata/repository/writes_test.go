package repository_test

// The same filing texts written by Python (contracts/scenarios, collect.filing_texts) and by Go: every column but the
// id and the row times must read the same, the content hash and revision included, so that one database collected by
// both sides gets no duplicate revisions.

import (
	"encoding/json"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

func TestFilingTextsAreWrittenLikePython(t *testing.T) {
	c := golden.Named(t, golden.LoadContract(t, "scenarios"), "collect.filing_texts")
	var in struct {
		Ticker string            `json:"ticker"`
		Dumps  map[string]string `json:"dumps"`
		Writes []struct {
			Now  time.Time `json:"now"`
			Rows []struct {
				Form            string         `json:"form"`
				FilingDate      string         `json:"filing_date"`
				AccessionNumber string         `json:"accession_number"`
				PrimaryDocument string         `json:"primary_document"`
				Path            string         `json:"path"`
				EdgarURL        string         `json:"edgar_url"`
				AcceptedAt      *time.Time     `json:"accepted_at"`
				Items           []string       `json:"items"`
				Downloaded      bool           `json:"downloaded"`
				Analysis        map[string]any `json:"analysis"`
			} `json:"rows"`
		} `json:"writes"`
	}
	c.Decode(t, &in)
	var out struct {
		Writes []struct {
			Inserted   int                 `json:"inserted"`
			Existing   int                 `json:"existing"`
			Downloaded int                 `json:"downloaded_documents"`
			Tables     map[string][]string `json:"tables"`
		} `json:"writes"`
	}
	if err := json.Unmarshal(c.Output, &out); err != nil {
		t.Fatal(err)
	}
	conn := open(t)
	for i, write := range in.Writes {
		var rows []model.FilingText
		for _, r := range write.Rows {
			filed, err := time.Parse(time.DateOnly, r.FilingDate)
			if err != nil {
				t.Fatal(err)
			}
			if r.AcceptedAt != nil {
				accepted := r.AcceptedAt.UTC() // as the EDGAR source gives it
				r.AcceptedAt = &accepted
			}
			rows = append(rows, model.FilingText{Form: r.Form, FilingDate: filed, AccessionNumber: r.AccessionNumber,
				PrimaryDocument: r.PrimaryDocument, Path: r.Path, EdgarURL: r.EdgarURL, AcceptedAt: r.AcceptedAt,
				Items: r.Items, Downloaded: r.Downloaded, Analysis: r.Analysis})
		}
		var counts model.ObservationCounts
		err := conn.Transaction(func(tx *gorm.DB) (err error) {
			counts, err = repository.StoreFilingTexts(tx, in.Ticker, rows, write.Now)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		want := out.Writes[i]
		eq(t, []int{counts.Inserted, counts.Existing, counts.DownloadedDocuments},
			[]int{want.Inserted, want.Existing, want.Downloaded})
		dbtest.SameDump(t, "write "+string(rune('1'+i)), want.Tables, dbtest.Dump(t, conn, in.Dumps))
	}
}
