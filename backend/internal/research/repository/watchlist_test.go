package repository_test

// db.py's watchlist reads and writes (test_db_watchlist.py's rules), and the two reads of facts/checkups.py.

import (
	"errors"
	"slices"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

func TestWatchlistWritesAndCheckupReads(t *testing.T) {
	conn := schema(t)
	made := check[model.WatchlistItem](t)(repository.UpsertWatch(conn, repository.WatchChange{Ticker: " nvda ",
		Thesis: ptr(ptr("AI")), Industry: ptr(ptr("半导体")), ChainNote: ptr(ptr("上游"))}))
	if made.Ticker != "NVDA" || made.Status != "active" || *made.Thesis != "AI" || len(made.Tags) != 0 ||
		*made.Industry != "半导体" || *made.ChainNote != "上游" {
		t.Errorf("made %+v", made)
	}
	// only the supplied fields change
	changed := check[model.WatchlistItem](t)(repository.UpsertWatch(conn, repository.WatchChange{Ticker: "NVDA",
		Status: ptr("paused"), Tags: ptr([]string{"a b", `q"`}), Thesis: ptr[*string](nil)}))
	if changed.Status != "paused" || changed.Thesis != nil || *changed.Industry != "半导体" ||
		!slices.Equal(changed.Tags, []string{"a b", `q"`}) || !changed.UpdatedAt.After(made.UpdatedAt) {
		t.Errorf("changed %+v", changed)
	}
	// compare-and-set: a stale timestamp or a deleted row is a conflict, never a new row
	_, err := repository.UpsertWatch(conn, repository.WatchChange{Ticker: "NVDA", Status: ptr("active"), ExpectedUpdatedAt: &made.UpdatedAt})
	if !errors.Is(err, repository.ErrWatchlistConflict) {
		t.Errorf("stale: %v", err)
	}
	check[model.WatchlistItem](t)(repository.UpsertWatch(conn, repository.WatchChange{Ticker: "NVDA", Status: ptr("active"),
		ExpectedUpdatedAt: &changed.UpdatedAt}))
	for _, bad := range []repository.WatchChange{{Ticker: " "}, {Ticker: "A B"}, {Ticker: "A", Status: ptr("watching")}} {
		if _, err := repository.UpsertWatch(conn, bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	check[model.WatchlistItem](t)(repository.UpsertWatch(conn, repository.WatchChange{Ticker: "AMD", Status: ptr("archived"),
		Industry: ptr(ptr("芯片"))}))
	check[model.WatchlistItem](t)(repository.UpsertWatch(conn, repository.WatchChange{Ticker: "BRK.B", Industry: ptr(ptr("  "))}))
	if n := check[int](t)(repository.CountActiveWatch(conn)); n != 2 {
		t.Errorf("active %d", n)
	}
	active := check[[]model.WatchlistItem](t)(repository.ActiveWatch(conn))
	if len(active) != 2 || active[0].Ticker != "BRK.B" || active[1].Ticker != "NVDA" || *active[1].ChainNote != "上游" {
		t.Errorf("active rows %+v", active)
	}
	industries := check[map[string]string](t)(repository.WatchIndustries(conn))
	if len(industries) != 2 || industries["AMD"] != "芯片" || industries["NVDA"] != "半导体" {
		t.Errorf("industries %v", industries)
	}
	if !check[bool](t)(repository.DeleteWatch(conn, "amd")) || check[bool](t)(repository.DeleteWatch(conn, "AMD")) {
		t.Error("delete")
	}
}

func TestFilingsKnownByTheCutoff(t *testing.T) {
	conn := schema(t)
	insert := "INSERT INTO filings (ticker, form, filing_date, accession_number, primary_document, file_path, items, created_at) " +
		"VALUES ('NVDA', ?, ?, ?, 'a.htm', 'p', ?::text[], ?)"
	exec(t, conn, insert, "8-K", "2026-12-01", "2", "{2.02,9.01}", "2026-12-02T00:00Z")
	exec(t, conn, insert, "10-Q", "2026-11-01", "1", nil, "2026-11-02T00:00Z")
	exec(t, conn, insert, "10-K", "2026-01-01", "3", nil, "2026-01-02T00:00Z") // before `since`
	exec(t, conn, insert, "4", "2026-12-03", "4", nil, "2027-01-01T00:00Z")    // stored after the cutoff
	got := check[[]model.Filing](t)(repository.Filings(conn, "nvda", day("2026-11-01"), now))
	if len(got) != 2 || got[0].Form != "10-Q" || got[0].Items != nil || got[1].AccessionNumber != "2" ||
		!slices.Equal(got[1].Items, []string{"2.02", "9.01"}) || got[1].AcceptedAt != nil {
		t.Errorf("%+v", got)
	}
}
