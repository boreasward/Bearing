package eastmoney

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
)

func TestFoundationFeed(t *testing.T) {
	fixture, err := os.ReadFile("testdata/hk_dividend.json")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/suggest/get":
			fmt.Fprint(w, `{"QuotationCodeTable":{"Data":[{"Code":"00700","Name":"腾讯控股","QuoteID":"116.00700","Classify":"HK","SecurityTypeName":"港股","TypeUS":"3"}]}}`)
		case "/api/qt/stock/get":
			fmt.Fprint(w, `{"data":{"f57":"00700","f112":"HK","f172":"HKD"}}`)
		case "/api/qt/stock/kline/get":
			if r.URL.Query().Get("fqt") != "0" || r.URL.Query().Get("secid") != "116.00700" || r.URL.Query().Get("beg") != "20240201" || r.URL.Query().Get("end") != "20240229" {
				t.Error(r.URL)
			}
			fmt.Fprint(w, `{"rc":0,"data":{"code":"00700","market":116,"name":"腾讯控股","klines":["2024-02-01,290,294,296,289,1000,293000"]}}`)
		case "/api/data/v1/get":
			fmt.Fprint(w, string(fixture))
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	start := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)
	request := feed.Request{Symbol: "116.00700", Market: "HK", Zone: "Asia/Hong_Kong", AssetType: "stock", Start: start, End: end, Basis: end}
	got, err := New(feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return end }}).Fetch(context.Background(), request)
	if err != nil || len(got.Bars) != 1 || got.Bars[0].Date != start || got.Bars[0].PriceBasis != feed.Raw || len(got.Attempts) == 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if len(got.Actions) != 1 || got.Actions[0].DividendCurrency != "HKD" || got.Actions[0].CashDividend.String() != "1.08" || got.Actions[0].RawNote == "" {
		t.Fatalf("%+v", got.Actions)
	}
}

func TestFoundationPagination(t *testing.T) {
	for _, tc := range []struct {
		name, page   string
		wantComplete bool
		wantActions  int
	}{
		{"empty", `{"success":true,"result":{"count":0,"pages":0,"data":[]}}`, true, 0},
		{"unavailable", `{"success":false,"result":null}`, false, 0},
		{"duplicate", `{"success":true,"result":{"count":2,"pages":2,"data":[{"SECUCODE":"002594.SZ","EX_DIVIDEND_DATE":"2025-07-29 00:00:00","PRETAX_BONUS_RMB":39.74,"BONUS_RATIO":8,"IT_RATIO":12}]}}`, false, 1},
		{"truncated", `{"success":true,"result":{"count":2,"pages":1,"data":[{"SECUCODE":"002594.SZ","EX_DIVIDEND_DATE":"2025-07-29 00:00:00","PRETAX_BONUS_RMB":39.74,"BONUS_RATIO":8,"IT_RATIO":12}]}}`, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/suggest/get":
					fmt.Fprint(w, `{"QuotationCodeTable":{"Data":[{"Code":"002594","Name":"比亚迪","QuoteID":"0.002594","Classify":"AStock","SecurityTypeName":"深A"}]}}`)
				case "/api/qt/stock/kline/get":
					fmt.Fprint(w, `{"rc":0,"data":{"code":"002594","market":0,"klines":["2025-07-29,100,101,102,99,100,1010000"]}}`)
				case "/api/data/v1/get":
					if r.URL.Query().Get("reportName") == "RPT_IPO_ALLOTMENT" {
						fmt.Fprint(w, `{"success":false,"result":null,"code":9201}`)
					} else {
						fmt.Fprint(w, tc.page)
					}
				default:
					t.Error(r.URL)
				}
			}))
			defer srv.Close()
			day := time.Date(2025, 7, 29, 0, 0, 0, 0, time.UTC)
			result, err := New(feed.Options{BaseURL: srv.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return day }}).Fetch(context.Background(), feed.Request{Symbol: "0.002594", Market: "CN", AssetType: "stock", Zone: "Asia/Shanghai", Start: day, End: day, Basis: day})
			if err != nil || !result.BarsComplete || result.ActionsComplete != tc.wantComplete || len(result.Actions) != tc.wantActions {
				t.Fatalf("%+v %v", result, err)
			}
			if tc.wantActions != 0 && (result.Actions[0].SplitFactor.String() != "3" || result.Actions[0].CashDividend.String() != "3.974") {
				t.Fatalf("%+v", result.Actions[0])
			}
		})
	}
}

func TestFoundationHongKongDividendEstimate(t *testing.T) {
	row := actionRow{PLAN_EXPLAIN: "每股派人民币0.201元(相当于港币0.232375元(计算值))"}
	got, ok := hongKongPayout(row, feed.Action{}, "HKD")
	if !ok || got.DividendCurrency != "CNY" || got.CashDividend.String() != "0.201" || got.RawNote != row.PLAN_EXPLAIN {
		t.Fatalf("%+v", got)
	}
}

func TestFoundationEastmoneyNasdaqSeedSymbols(t *testing.T) {
	raw, err := os.ReadFile("../../../../../config/universes/core_indices.json")
	if err != nil {
		t.Fatal(err)
	}
	var seed struct {
		Indices []struct {
			ID      string            `json:"security_id"`
			Symbols map[string]string `json:"vendor_symbols"`
		}
	}
	if err := json.Unmarshal(raw, &seed); err != nil {
		t.Fatal(err)
	}
	symbols := make(map[string]string)
	for _, index := range seed.Indices {
		symbols[index.ID] = index.Symbols["eastmoney"]
	}
	for _, tc := range []struct{ id, symbol, code, name, close string }{
		{"US:index:NDX", "100.NDX100", "NDX100", "纳斯达克100", "23308.30"},
		{"US:index:IXIC", "100.NDX", "NDX", "纳斯达克", "21098.29"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			if sym := symbols[tc.id]; sym != tc.symbol {
				t.Errorf("configured symbol = %q, want %q", sym, tc.symbol)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/suggest/get":
					fmt.Fprintf(w, `{"QuotationCodeTable":{"Data":[{"QuoteID":%q,"Code":%q,"Name":%q,"Classify":"UniversalIndex","SecurityTypeName":"指数"}]}}`, tc.symbol, tc.code, tc.name)
				case "/api/qt/stock/kline/get":
					if sym := r.URL.Query().Get("secid"); sym != tc.symbol {
						t.Errorf("outbound secid = %q, want %q", sym, tc.symbol)
					}
					fmt.Fprintf(w, `{"rc":0,"data":{"code":%q,"market":100,"klines":["2025-07-29,%s,%s,%s,%s,0,0"]}}`, tc.code, tc.close, tc.close, tc.close, tc.close)
				default:
					t.Error(r.URL.Path)
				}
			}))
			defer server.Close()
			day := feed.DateField("2025-07-29")
			result, err := New(feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0)}).Fetch(context.Background(), feed.Request{Symbol: tc.symbol, Market: "US", AssetType: "index", Start: day, End: day})
			if err != nil || result.Metadata.Symbol != tc.symbol || len(result.Bars) != 1 || !result.Bars[0].Close.Equal(*feed.Decimal(tc.close)) {
				t.Fatalf("%+v %v", result, err)
			}
		})
	}
}

func TestFoundationEastmoneyActionCategories(t *testing.T) {
	empty := `{"success":true,"result":{"pages":0,"count":0,"data":[]}}`
	page := func(row string) string { return `{"success":true,"result":{"pages":1,"count":1,"data":[` + row + `]}}` }
	for _, tc := range []struct {
		name, bonus, rights    string
		splits, cash, rightsOK bool
		wantActions            int
		wantCash               bool
	}{
		{"undated rights", empty, page(`{"SECUCODE":"002594.SZ","PLACING_RATIO":3,"ISSUE_PRICE":2.99}`), true, true, false, 0, false},
		{"announced split without structured ratio", page(`{"SECUCODE":"002594.SZ","EX_DIVIDEND_DATE":"2025-07-29","IMPL_PLAN_PROFILE":"10派39.74元送8股转12股","PRETAX_BONUS_RMB":39.74}`), empty, false, true, true, 1, true},
		{"announced cash without structured amount", page(`{"SECUCODE":"002594.SZ","EX_DIVIDEND_DATE":"2025-07-29","IMPL_PLAN_PROFILE":"10派39.74元送8股转12股","BONUS_IT_RATIO":20}`), empty, true, false, true, 1, false},
		{"conflicting split ratio", page(`{"SECUCODE":"002594.SZ","EX_DIVIDEND_DATE":"2025-07-29","IMPL_PLAN_PROFILE":"10派39.74元送8股转12股","BONUS_IT_RATIO":10,"PRETAX_BONUS_RMB":39.74}`), empty, false, true, true, 1, true},
		{"aggregate smaller than bonus shares", page(`{"SECUCODE":"002594.SZ","EX_DIVIDEND_DATE":"2025-07-29","PRETAX_BONUS_RMB":0,"BONUS_IT_RATIO":0,"BONUS_RATIO":8}`), empty, false, true, true, 0, false},
		{"aggregate smaller than capitalized shares", page(`{"SECUCODE":"002594.SZ","EX_DIVIDEND_DATE":"2025-07-29","PRETAX_BONUS_RMB":0,"BONUS_IT_RATIO":7,"IT_RATIO":8}`), empty, false, true, true, 0, false},
		{"partial components compatible with aggregate", page(`{"SECUCODE":"002594.SZ","EX_DIVIDEND_DATE":"2025-07-29","PRETAX_BONUS_RMB":0,"BONUS_IT_RATIO":20,"BONUS_RATIO":8}`), empty, true, true, true, 1, false},
		{"explicit no distribution", page(`{"SECUCODE":"002594.SZ","ASSIGN_PROGRESS":"不分配","IMPL_PLAN_PROFILE":"不分配不转增"}`), empty, true, true, true, 0, false},
		{"provider proved empty", empty, empty, true, true, true, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/suggest/get":
					fmt.Fprint(w, `{"QuotationCodeTable":{"Data":[{"Code":"002594","Name":"比亚迪","QuoteID":"0.002594","Classify":"AStock","SecurityTypeName":"深A"}]}}`)
				case "/api/qt/stock/kline/get":
					fmt.Fprint(w, `{"rc":0,"data":{"code":"002594","market":0,"klines":["2025-07-29,100,101,102,99,100,1010000"]}}`)
				case "/api/data/v1/get":
					if r.URL.Query().Get("reportName") == "RPT_IPO_ALLOTMENT" {
						fmt.Fprint(w, tc.rights)
					} else {
						fmt.Fprint(w, tc.bonus)
					}
				default:
					t.Error(r.URL.Path)
				}
			}))
			defer s.Close()
			day := feed.DateField("2025-07-29")
			r, err := New(feed.Options{BaseURL: s.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return day }}).Fetch(context.Background(), feed.Request{Symbol: "0.002594", Market: "CN", AssetType: "stock", Start: day, End: day})
			if err != nil || r.SplitsComplete != tc.splits || r.SplitChainComplete != tc.splits || r.DividendsComplete != tc.cash || r.RightsComplete != tc.rightsOK || r.ActionsComplete != (tc.splits && tc.cash && tc.rightsOK) || len(r.Actions) != tc.wantActions {
				t.Fatalf("%+v %v", r, err)
			}
			if !tc.splits && (len(r.Gaps) == 0 || !r.Gaps[0].Start.Equal(day) || !r.Gaps[0].End.Equal(day)) {
				t.Fatalf("missing action evidence gap: %+v", r.Gaps)
			}
			if tc.wantActions != 0 {
				a := r.Actions[0]
				if (a.SplitFactor != nil) != tc.splits || (a.CashDividend != nil) != tc.wantCash {
					t.Fatalf("%+v", a)
				}
			}
		})
	}
}
