package tencent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

func TestFoundationFeed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		quote := make([]string, 83)
		quote[0], quote[1], quote[2], quote[61], quote[82] = "51", "BYD", "002594", "GP-A", "CNY"
		header, _ := json.Marshal(quote)
		if r.URL.Query().Get("param") != "sz002594,day,2024-02-01,2024-02-29,320," && r.URL.Query().Get("param") != "sz002594,day,2024-02-01,2024-02-29,320,qfq" {
			t.Error(r.URL)
		}
		fmt.Fprintf(w, `{"code":0,"data":{"sz002594":{"qt":{"sz002594":%s},"day":[["2024-02-01","197","199","200","196","1000"]],"qfqday":[["2024-02-01","90","91","92","89","25"]]}}}`, header)
	}))
	defer server.Close()
	start := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)
	request := feed.Request{Symbol: "sz002594", Market: "CN", Zone: "Asia/Shanghai", AssetType: "stock", Start: start, End: end, Basis: end}
	got, err := New(feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return end }}).Fetch(context.Background(), request)
	if err != nil || len(got.Bars) != 1 || got.Bars[0].Date != start || got.Bars[0].PriceBasis != feed.Raw || len(got.Attempts) == 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if got.Bars[0].Close.String() != "199" || got.ActionsComplete || got.Bars[0].VolumeUnit != feed.Lots {
		t.Fatalf("%+v", got)
	}
}

func TestFoundationTencentNDXIdentity(t *testing.T) {
	day := feed.DateField("2025-07-29")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		quote := make([]string, 57)
		quote[0], quote[1], quote[2], quote[35], quote[56] = "200", "纳斯达克100", ".NDX", "USD", "ZS"
		rows := `[["2025-07-28","23000","23100","23200","22900","1250"],["2025-07-29","23477.84","23308.30","23510.92","23283.40","1274990208"]]`
		if r.URL.Path != "/appstock/app/usfqkline/get" || r.URL.Query().Get("param") != "us.NDX,day,2025-07-29,2025-07-29,320,qfq" {
			quote[0], quote[2], quote[56] = "delay", "DX.N", "GP"
		}
		header, _ := json.Marshal(quote)
		fmt.Fprintf(w, `{"code":0,"data":{"us.NDX":{"day":%s,"qt":{"us.NDX":%s}}}}`, rows, header)
	}))
	defer server.Close()
	r, err := New(feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0)}).Fetch(context.Background(), feed.Request{Symbol: "us.NDX", Market: "US", AssetType: "index", Start: day, End: day})
	if err != nil || len(r.Bars) != 1 || r.Bars[0].Close.String() != "23308.3" || r.Bars[0].Date != day {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestFoundationTencentRawRoute(t *testing.T) {
	day := feed.DateField("2025-07-29")
	quote := make([]string, 83)
	quote[0], quote[1], quote[2], quote[61], quote[82] = "51", "比亚迪", "002594", "GP-A", "CNY"
	header, _ := json.Marshal(quote)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/appstock/app/fqkline/get" {
			w.WriteHeader(http.StatusNotImplemented)
			return
		}
		if r.URL.Path != "/appstock/app/kline/kline" || r.URL.Query().Get("param") != "sz002594,day,2025-07-29,2025-07-29,320," {
			t.Error(r.URL)
		}
		fmt.Fprintf(w, `{"code":0,"data":{"sz002594":{"day":[["2025-07-29","112.01","111.42","112.50","109.77","387360",{"fh_sh":"39.74","cqr":"2025-07-29","FHcontent":"10派39.74元送8股转12股"}]],"qt":{"sz002594":%s}}}}`, header)
	}))
	defer server.Close()
	r, err := New(feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return day }}).Fetch(context.Background(), feed.Request{Symbol: "sz002594", Market: "CN", AssetType: "stock", Start: day, End: day})
	if err != nil || len(r.Bars) != 1 || len(r.Actions) != 1 || r.Actions[0].CashDividend.String() != "3.974" || r.Actions[0].SplitFactor.String() != "3" || r.ActionsComplete {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestFoundationEmptyHistoryPage(t *testing.T) {
	from := feed.DateField("2024-01-01")
	for _, tc := range []struct {
		name                     string
		first, second            bool
		span, wantBars, wantGaps int
	}{
		{"first page empty", false, true, 320 + 5, 1, 1},
		{"last page empty", true, false, 320 + 5, 1, 1},
		{"both pages empty", false, false, 320 + 5, 0, 2},
		{"single short closure window", false, false, 2, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := from
			if tc.span == 2 {
				start = feed.DateField("2024-02-10")
			}
			end := start.AddDate(0, 0, tc.span-1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				date := strings.Split(r.URL.Query().Get("param"), ",")[2]
				quote := make([]string, 83)
				quote[0], quote[1], quote[2], quote[61], quote[82] = "1", "沪深300", "000300", "ZS", "CNY"
				header, _ := json.Marshal(quote)
				rows := "[]"
				if tc.first && date == start.Format(time.DateOnly) || tc.second && date != start.Format(time.DateOnly) {
					rows = fmt.Sprintf(`[[%q,"3200","3210","3220","3190","1000"]]`, date)
				}
				fmt.Fprintf(w, `{"code":0,"data":{"sh000300":{"day":%s,"qt":{"sh000300":%s}}}}`, rows, header)
			}))
			defer srv.Close()
			r, err := New(feed.Options{BaseURL: srv.URL, Limiter: feed.NewLimiter(0)}).Fetch(context.Background(), feed.Request{Symbol: "sh000300", Market: "CN", AssetType: "index", Start: start, End: end})
			if len(r.Bars) != tc.wantBars || r.BarsComplete || len(r.Gaps) != tc.wantGaps || (err != nil) != (tc.wantBars == 0) {
				t.Fatalf("%+v %v", r, err)
			}
			if tc.wantBars == 0 {
				if kind, _ := httpx.Classify(err); kind != httpx.Empty {
					t.Fatalf("wrong kind %s", kind)
				}
			}
			for _, gap := range r.Gaps {
				if gap.Kind != "bars" || gap.Start.Before(start) || gap.End.After(end) || gap.End.Before(gap.Start) {
					t.Fatalf("%+v", gap)
				}
			}
			if !tc.first && !r.Gaps[0].Start.Equal(start) || !tc.second && tc.span > 320 && !r.Gaps[len(r.Gaps)-1].End.Equal(end) {
				t.Fatalf("incorrect page scope: %+v", r.Gaps)
			}
		})
	}
}
