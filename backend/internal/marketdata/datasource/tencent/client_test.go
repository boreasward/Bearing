package tencent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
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
