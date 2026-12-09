package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
)

// AC-10: a plan card passes signal_kinds on as stored, as list(plan["signal_kinds"]) does in Python; the texts keep
// what has no name.
func TestPlanCardSignalKindsPassthrough(t *testing.T) {
	conn := contracttest.SeededDB(t)
	if err := conn.Exec(`UPDATE v3_plans SET signal_kinds = '["pullback_end", 5, null, 1.5, true, "unknown"]'`).Error; err != nil {
		t.Fatal(err)
	}
	engine := portfolio.New(portfolio.Deps{DB: conn, Now: func() time.Time { return contracttest.SeedNow },
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil }})
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/plans", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("%d %s", recorder.Code, recorder.Body)
	}
	var page struct {
		Active []struct {
			Kinds []any `json:"signal_kinds"`
			Texts []any `json:"signal_kind_texts"`
		} `json:"active"`
		Plans []struct {
			Kinds []any `json:"signal_kinds"`
			Texts []any `json:"signal_kind_texts"`
		} `json:"plans"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	cards := append(page.Active, page.Plans...)
	if len(cards) == 0 {
		t.Fatalf("no cards: %.400s", recorder.Body)
	}
	for _, card := range cards {
		kinds, _ := json.Marshal(card.Kinds)
		texts, _ := json.Marshal(card.Texts)
		if string(kinds) != `["pullback_end",5,null,1.5,true,"unknown"]` {
			t.Errorf("kinds %s", kinds)
		}
		if len(card.Texts) != 6 || card.Texts[0] == "pullback_end" || !strings.HasSuffix(string(texts), `,5,null,1.5,true,"unknown"]`) {
			t.Errorf("texts %s", texts)
		}
	}
}
