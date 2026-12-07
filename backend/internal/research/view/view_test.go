package view_test

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	client "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// The expected values are what core.schedule.next_run_at(...).isoformat() prints.
func TestNextRunAtMatchesPython(t *testing.T) {
	usual := []int{2, 3, 4, 5, 6}
	for _, c := range []struct {
		now          string
		weekdays     []int
		hour, minute int
		want         string
	}{
		{"2026-11-05T03:30:00Z", usual, 11, 30, "2026-11-06T11:30:00+08:00"},
		{"2026-11-05T03:29:59.999999Z", usual, 11, 30, "2026-11-05T11:30:00+08:00"},
		{"2026-11-07T04:00:00Z", usual, 11, 30, "2026-11-10T11:30:00+08:00"},
		{"2026-11-05T03:30:00Z", []int{4}, 11, 30, "2026-11-12T11:30:00+08:00"},
		{"2026-12-31T23:00:00Z", []int{1, 7}, 0, 0, "2027-01-03T00:00:00+08:00"},
	} {
		now, err := time.Parse(time.RFC3339Nano, c.now)
		if err != nil {
			t.Fatal(err)
		}
		got, err := view.NextRunAt(now, c.weekdays, c.hour, c.minute)
		if err != nil || basis.Isoformat(got) != c.want {
			t.Errorf("%s %v: %s %v, want %s", c.now, c.weekdays, basis.Isoformat(got), err, c.want)
		}
	}
}

// change_pct is f"{(last - prev) / prev * 100:.2f}": two places, half-even, the sign kept on a rounded-away loss.
func TestChangePercent(t *testing.T) {
	for _, c := range []struct{ last, prev, want string }{
		{"40.0", "40.0", "0.00"}, {"100.005", "100.0", "0.00"}, {"100.015", "100.0", "0.02"},
		{"99.999999", "100.0", "-0.00"}, {"110.0", "100.0", "10.00"}, {"1.0", "3.0", "-66.67"},
	} {
		got, err := view.ChangePercent(basis.MustParse(c.last), basis.MustParse(c.prev))
		if err != nil || got != c.want {
			t.Errorf("%s/%s: %q %v, want %q", c.last, c.prev, got, err, c.want)
		}
	}
}

func day(t *testing.T) basis.Date {
	t.Helper()
	var d basis.Date
	if err := d.UnmarshalJSON([]byte(`"2026-11-04"`)); err != nil {
		t.Fatal(err)
	}
	return d
}

// The day's buy signals, one row per stock, in the order of the buy kinds; holding signals are left out.
func TestSignalsToday(t *testing.T) {
	conn := contracttest.SeededDB(t)
	if err := conn.Exec(`DELETE FROM v3_signals;
	  INSERT INTO v3_signals (ticker, session, kind, close, stop, outcome, outcome_reason, plan_id) VALUES
	    ('ZZZ', '2026-11-04', 'oversold_base', 40.5, NULL, NULL, NULL, NULL),
	    ('AAA', '2026-11-04', 'range_breakout', 12.345, 10.005, 'vetoed', '理由', NULL),
	    ('AAA', '2026-11-04', 'pullback_end', 12.345, 10.005, 'vetoed', '理由', NULL),
	    ('AAA', '2026-11-04', 'weakening', 12.345, NULL, NULL, NULL, NULL),
	    ('BBB', '2026-11-03', 'pullback_end', 1, 1, NULL, NULL, NULL)`).Error; err != nil {
		t.Fatal(err)
	}
	rows, err := view.SignalsToday(conn, day(t))
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"ticker":"AAA","kinds":["pullback_end","range_breakout"],"kind_texts":["回调结束","整理突破"],"close":"12.35","stop":"10.01","outcome":"vetoed","outcome_text":"已否决","reason":"理由","plan_id":null},` +
		`{"ticker":"ZZZ","kinds":["oversold_base"],"kind_texts":["超跌企稳"],"close":"40.50","stop":null,"outcome":null,"outcome_text":null,"reason":null,"plan_id":null}]`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Scored statistics: the three buy kinds always, a hold kind once it has occurred; mean is the database average.
func TestSignalStats(t *testing.T) {
	conn := contracttest.SeededDB(t)
	if err := conn.Exec(`INSERT INTO v3_signals (ticker, session, kind, close, ret5, ret10) VALUES
	    ('AAA', '2026-10-01', 'weakening', 1, 0.01, NULL), ('BBB', '2026-10-01', 'weakening', 1, -0.02, 0.5)`).Error; err != nil {
		t.Fatal(err)
	}
	stats, err := view.SignalStats(conn, []int{5, 10}, 2)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, k := range stats.Kinds {
		kinds = append(kinds, k.Kind)
	}
	last := stats.Kinds[len(stats.Kinds)-1]
	data, _ := json.Marshal(last)
	want := `{"kind":"weakening","text":"形态走弱","count":2,"sufficient":true,"horizons":{"10":{"n":1,"wins":1,"mean":"0.50000000000000000000"},"5":{"n":2,"wins":1,"mean":"-0.00500000000000000000"}}}`
	if len(kinds) != 4 || kinds[0] != "pullback_end" || string(data) != want {
		t.Errorf("kinds %v, last %s", kinds, data)
	}
}

// testdata/overview.json holds the rows facts.watchlist._item and _sort_key give for the inputs: the sell instruction,
// the weakening warning, the thesis fallback, a zero close and the order by distance, which the seed does not reach.
func TestOverviewRowsMatchPython(t *testing.T) {
	data, err := os.ReadFile("testdata/overview.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Inputs []struct {
			Body  map[string]any `json:"body"`
			Watch *struct {
				Thesis    *string `json:"thesis"`
				Industry  *string `json:"industry"`
				ChainNote *string `json:"chain_note"`
			} `json:"watch"`
			Plan *struct {
				ID     int64  `json:"id"`
				Thesis string `json:"thesis"`
			} `json:"plan"`
			Action *client.Action `json:"action"`
		} `json:"inputs"`
		Want json.RawMessage `json:"want"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	conn := contracttest.EmptyDB(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := conn.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO v3_runs (run_id, session, trigger, status, draft_md, started_at, finished_at) VALUES ('r', '2026-11-04', 'scheduled', 'ok', '', now(), now())`)
	plans := client.PlanContext{Actions: map[string]client.Action{}}
	for _, in := range file.Inputs {
		ticker := in.Body["ticker"].(string)
		body, _ := json.Marshal(in.Body)
		exec(`INSERT INTO v3_checkups (run_id, session, ticker, role, status, trend, body) VALUES ('r', '2026-11-04', ?, ?, 'ok', 'up', ?::jsonb)`,
			ticker, in.Body["role"], string(body))
		if in.Watch != nil || in.Body["role"] == "watch" {
			var thesis, industry, note *string
			if in.Watch != nil {
				thesis, industry, note = in.Watch.Thesis, in.Watch.Industry, in.Watch.ChainNote
			}
			exec(`INSERT INTO watchlist_items (ticker, status, thesis, industry, chain_note, tags) VALUES (?, 'active', COALESCE(?, ''), ?, ?, '{}')`,
				ticker, thesis, industry, note)
		}
		if in.Plan != nil {
			status := "pending"
			if in.Body["role"] == "holding" {
				status = "open"
			}
			plans.Plans = append(plans.Plans, client.PlanRef{ID: in.Plan.ID, Ticker: ticker, Status: status, Thesis: in.Plan.Thesis})
		}
		if in.Action != nil {
			plans.Actions[ticker] = *in.Action
		}
	}
	got, err := view.ReadOverview(conn, view.Env{Session: day(t), Cfg: config.DefaultAssistant()}, plans)
	if err != nil {
		t.Fatal(err)
	}
	items, err := json.Marshal(got.Items)
	if err != nil {
		t.Fatal(err)
	}
	if err := contracttest.Exact(file.Want, items); err != nil {
		t.Fatal(err)
	}
}
