package handler_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
)

// The weekly report of a week, as the daily job asks for it.
func TestWeeklyEndpoint(t *testing.T) {
	server := httptest.NewServer(portfolio.New(portfolio.Deps{DB: contracttest.SeededDB(t),
		Now:       func() time.Time { return contracttest.SeedNow },
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil }}))
	defer server.Close()
	var friday basis.Date
	if err := friday.UnmarshalJSON([]byte(`"2026-11-06"`)); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Date(2026, 11, 7, 3, 30, 0, 0, time.UTC)
	got, err := portfolioclient.NewDaily(server.URL, nil).Weekly(context.Background(), friday, cutoff, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# 周报 · 2026-11-02–2026-11-06\n\n## 结束的计划\n", "## 账户\n- 周初总资产 ", "## 本周信号\n",
		"数据截至 2026-11-06 收盘（采集于北京时间 2026-11-07 11:30）。规则未经验证，不构成投资建议。金额单位美元。\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("without %q:\n%s", want, got)
		}
	}
}
