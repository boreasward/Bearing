package repository_test

import (
	"encoding/json"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/scheduler/repository"
)

func TestBriefUpsertAndUpdate(t *testing.T) {
	conn := dbtest.Migrated(t)
	var day basis.Date
	if err := json.Unmarshal([]byte(`"2026-11-04"`), &day); err != nil {
		t.Fatal(err)
	}
	row := repository.BriefRow{Session: day, RunID: "", Status: "error", DraftMD: "d"}
	if err := conn.Exec("INSERT INTO v3_runs (run_id, session, trigger, status, draft_md, started_at, finished_at) VALUES " +
		"('', '2026-11-04', 'scheduled', 'ok', '', now(), now())").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := repository.UpsertBrief(conn, row); err != nil {
		t.Fatal(err)
	}
	saved, err := repository.UpdateBrief(conn, day, repository.BriefFields{"pushed_error_at": conn.NowFunc(),
		"agenda": `{"a":1}`, "elapsed_seconds": 2.5, "weekly_md": "w"})
	if err != nil || saved.PushedErrorAt == nil || saved.PushedFinalAt != nil {
		t.Fatalf("%+v %v", saved, err)
	}
	// written again: what the run does not give is emptied, the pushed time and the weekly report stay
	row.Status = "draft"
	saved, err = repository.UpsertBrief(conn, row)
	if err != nil || saved.Status != "draft" || saved.PushedErrorAt == nil {
		t.Fatalf("%+v %v", saved, err)
	}
	var got string
	if err := conn.Raw("SELECT agenda::text || ' ' || COALESCE(elapsed_seconds::text, '-') || ' ' || weekly_md " +
		"FROM v3_briefs").Row().Scan(&got); err != nil || got != "{} - w" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := repository.UpdateBrief(conn, day, repository.BriefFields{"session": day}); err == nil {
		t.Error("the session of a brief can be changed")
	}
}

func TestCurrentSpecNeedsAllThree(t *testing.T) {
	conn := dbtest.Migrated(t)
	set := func(key, value string) {
		if err := conn.Exec("INSERT INTO v3_settings (key, value) VALUES (?, ?)", key, value).Error; err != nil {
			t.Fatal(err)
		}
	}
	set("runtime", "pi")
	set("provider", "p")
	if spec, err := repository.CurrentSpec(conn); err != nil || spec != nil {
		t.Fatalf("%+v %v", spec, err)
	}
	set("model", "m")
	if spec, err := repository.CurrentSpec(conn); err != nil || spec == nil || spec.Model != "m" {
		t.Fatalf("%+v %v", spec, err)
	}
}
