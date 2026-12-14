package collect

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/eastmoney"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

func fixtureOptions(t *testing.T, now time.Time, handler http.HandlerFunc) feed.Options {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return now }}
}

func TestProviderEnvelopeFallback(t *testing.T) {
	day := foundationDay("2025-01-06")
	now := day.Add(23 * time.Hour)
	for _, tc := range []struct {
		vendor, body string
		empty        bool
	}{
		{"eastmoney", `{}`, false},
		{"eastmoney", `{"rc":777,"data":null}`, false},
		{"eastmoney", `{"rc":0,"data":{"code":"002594","market":0}}`, false},
		{"eastmoney", `{"rc":0,"data":{"code":"002594","market":0,"klines":[]}}`, true},
		{"yfinance", `{}`, false},
		{"yfinance", `{"chart":{}}`, false},
		{"yfinance", `{"chart":{"error":{"code":"Forbidden"},"result":null}}`, false},
		{"yfinance", `{"chart":{"error":{"code":"Not Found"},"result":[{}]}}`, false},
		{"yfinance", `{"chart":{"error":{"code":"Not Found"},"result":null}}`, true},
		{"yfinance", `{"chart":{"error":null,"result":[]}}`, true},
	} {
		t.Run(tc.vendor, func(t *testing.T) {
			calls := 0
			opts := fixtureOptions(t, now, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/suggest/get":
					fmt.Fprint(w, `{"QuotationCodeTable":{"Data":[{"Code":"002594","Name":"比亚迪","QuoteID":"0.002594","Classify":"AStock","SecurityTypeName":"深A"}]}}`)
				case "/api/data/v1/get":
					fmt.Fprint(w, `{"success":false,"result":null,"code":9201}`)
				default:
					calls++
					fmt.Fprint(w, tc.body)
				}
			})
			target, backup := "CN:stock:002594.SZ", "tencent"
			var primary feed.Source = eastmoney.New(opts)
			if tc.vendor == "yfinance" {
				target, backup = "US:stock:AAPL", "tiingo"
				c, err := yahoo.New(yahoo.Options{Foundation: opts})
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				primary = c
			}
			p := reviewFoundationBatch(t, target, "2025-01-06", "2025-01-06").Profile
			cfg, err := LoadFoundationConfig("../../../..")
			if err != nil {
				t.Fatal(err)
			}
			backups := 0
			f := Foundation{Config: cfg, Deps: Deps{Sleep: func(time.Duration) {}, Clock: opts.Now}, Sources: FoundationSources{History: map[string]feed.Source{tc.vendor: primary, backup: foundationFeed(func(context.Context, feed.Request) (feed.Result, error) {
				backups++
				return feed.Result{}, feed.Empty("no backup prices")
			})}}}
			out := f.history(context.Background(), p, true, security.Span{Start: day, End: day}, now)
			kind, _ := httpx.Classify(out.err)
			if tc.empty && (backups != 1 || kind != httpx.Empty) || !tc.empty && (backups != 0 || calls != 1 || kind != httpx.Parse) {
				t.Fatalf("%s: primary=%d backup=%d kind=%v", tc.body, calls, backups, kind)
			}
		})
	}
}

func TestHKAdapterRestartPartialAndNames(t *testing.T) {
	conn := dbtest.Migrated(t)
	input := foundationTestInput("HK:stock:00700.HK")
	input.VerifyBackup = true
	seed := reviewFoundationBatch(t, input.Targets[0], input.Start, input.Session)
	reviewFoundationSeed(t, conn, seed)
	day := foundationDay(input.Start)
	stamp := day.Add(8 * time.Hour).Unix()
	for step := 0; step < 4; step++ {
		input.Now = input.Now.Add(time.Hour)
		input.RunID += "-hk"
		primary := eastmoney.New(fixtureOptions(t, input.Now, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/suggest/get":
				name := "腾讯控股"
				if step == 3 {
					name = ""
				}
				fmt.Fprintf(w, `{"QuotationCodeTable":{"Data":[{"Code":"00700","Name":"%s","QuoteID":"116.00700","Classify":"HK","SecurityTypeName":"港股","TypeUS":"3"}]}}`, name)
			case "/api/qt/stock/get":
				fmt.Fprint(w, `{"data":{"f57":"00700","f112":"HK","f172":"HKD"}}`)
			case "/api/qt/stock/kline/get":
				if step == 2 {
					fmt.Fprint(w, `{"rc":0,"data":{"code":"00700","market":116,"klines":[]}}`)
					return
				}
				fmt.Fprint(w, `{"rc":0,"data":{"code":"00700","market":116,"klines":["2025-01-06,290,294,296,289,1000,293000"]}}`)
			case "/api/data/v1/get":
				if r.URL.Query().Get("pageNumber") == "2" {
					if step == 0 {
						w.WriteHeader(503)
						return
					}
					fmt.Fprint(w, `{"success":true,"result":{"pages":2,"count":2,"data":[{"SECUCODE":"00700.HK","EX_DIVIDEND_DATE":"2024-02-01","PLAN_EXPLAIN":"每股派人民币1元"}]}}`)
					return
				}
				amount := "每股派人民币1元"
				if step > 0 {
					amount += "（相当于港元1.08元）"
				}
				fmt.Fprintf(w, `{"success":true,"result":{"pages":2,"count":2,"data":[{"SECUCODE":"00700.HK","EX_DIVIDEND_DATE":"2025-01-06","PLAN_EXPLAIN":"%s"}]}}`, amount)
			default:
				t.Errorf("unexpected Eastmoney path %s", r.URL.Path)
			}
		}))
		calls := 0
		backup, err := yahoo.New(yahoo.Options{Foundation: fixtureOptions(t, input.Now, func(w http.ResponseWriter, r *http.Request) {
			calls++
			fmt.Fprintf(w, `{"chart":{"error":null,"result":[{"meta":{"symbol":"0700.HK","longName":"Tencent Holdings","exchangeTimezoneName":"Asia/Hong_Kong","instrumentType":"EQUITY","currency":"HKD","regularMarketTime":%d},"timestamp":[%d],"indicators":{"quote":[{"open":[290],"close":[294],"high":[296],"low":[289],"volume":[1000]}]}}]}}`, stamp, stamp)
		})})
		if err != nil {
			t.Fatal(err)
		}
		svc := reviewFoundationService(conn, FoundationSources{Directories: map[string]feed.Directory{"eastmoney": primary}, History: map[string]feed.Source{"eastmoney": primary, "yfinance": backup}})
		deps, _ := svc.Deps()
		deps.Clock = func() time.Time { return input.Now }
		svc.Deps = func() (Deps, error) { return deps, nil }
		rows := reviewFoundationCollect(t, svc, input)
		backup.Close()
		p := reviewFoundationProfile(t, conn, input.Targets[0])
		if len(rows) != 2 || rows[1].Status != "partial" || p.InitialStatus != "partial" || len(p.InitialGaps) == 0 || p.InitialGaps[0].Kind != security.GapActions || calls != 1 {
			t.Fatalf("step %d calls=%d progress=%+v rows=%+v", step, calls, p.Progress, rows)
		}
		if step != 2 {
			parity := rows[1].Detail["parity"].(map[string][]foundationParity)[p.ID.String()]
			if len(parity) != 1 || parity[0].Status != "unverifiable" || parity[0].Reason != "incomplete event coverage" {
				t.Fatal(parity)
			}
		}
		_, actions, err := repository.LoadHistory(conn, p.ID, security.Span{Start: day, End: day}, input.Now)
		want := "HKD"
		if step == 0 {
			want = "CNY"
		}
		if err != nil || len(actions) != 1 || actions[0].DividendCurrency != want || step > 0 && actions[0].CashDividend.String() != "1.08" {
			t.Fatalf("step %d: %v %v", step, actions, err)
		}
		if p.NameZH == nil || *p.NameZH != "腾讯控股" || step < 2 && p.NameEN != nil || step >= 2 && (p.NameEN == nil || *p.NameEN != "Tencent Holdings") {
			t.Errorf("step %d name fields: zh=%v en=%v", step, p.NameZH, p.NameEN)
		}
	}
}
