// Package handler is the internal API of marketdata. It listens on loopback only and has no authentication.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

// Service is what the API calls; collect.Service implements it.
type Service interface {
	Collect(ctx context.Context, run collect.Run, scope string, families []string, facts collect.TargetFacts,
		explicit []string) ([]model.FetchRun, collect.WriteStatus, error)
	BacktestBars(ctx context.Context, ticker string, start, end time.Time) (collect.BarRows, error)
	BacktestSectors(ctx context.Context, tickers []string, now time.Time) (collect.Sectors, error)
}

// Register adds the collection routes.
func Register(engine *gin.Engine, s Service) {
	engine.POST("/internal/collect", func(c *gin.Context) { collectFamilies(c, s) })
	engine.POST("/internal/backtest/bars", func(c *gin.Context) { backtestBars(c, s) })
	engine.POST("/internal/backtest/sectors", func(c *gin.Context) { backtestSectors(c, s) })
}

func fail(c *gin.Context, status int, kind, message string) {
	c.JSON(status, marketdata.ErrorBody{Kind: kind, Message: message})
}

func refuse(c *gin.Context, message string) {
	fail(c, http.StatusBadRequest, marketdata.KindInvalidRequest, message)
}

// failed answers a service error; otherwise is the status and kind of any other one.
func failed(c *gin.Context, err error, status int, kind string) {
	var unavailable *collect.UnavailableError
	var invalid *collect.InvalidError
	switch {
	case errors.As(err, &unavailable):
		fail(c, http.StatusServiceUnavailable, marketdata.KindDatabaseUnavailable, err.Error())
	case errors.As(err, &invalid):
		refuse(c, err.Error())
	default:
		fail(c, status, kind, err.Error())
	}
}

func decode(c *gin.Context, into any) bool {
	if err := json.NewDecoder(c.Request.Body).Decode(into); err != nil {
		refuse(c, "请求体不是有效的 JSON："+err.Error())
		return false
	}
	return true
}

// detached keeps a collection running when its caller goes away: what was fetched still gets stored and recorded.
func detached(c *gin.Context) context.Context { return context.WithoutCancel(c.Request.Context()) }

func collectFamilies(c *gin.Context, s Service) {
	var in marketdata.CollectRequest
	if !decode(c, &in) {
		return
	}
	session, err := time.Parse(time.DateOnly, in.Session)
	switch {
	case len(in.Families) == 0:
		refuse(c, "families 不能为空")
		return
	case in.Scope != "daily" && in.Scope != "screen_new_members":
		refuse(c, "scope 只能是 daily 或 screen_new_members")
		return
	case in.Scope == "daily" && in.Facts == nil:
		refuse(c, "daily 需要 facts")
		return
	case err != nil || in.Now.IsZero() || in.RunID == "" || in.Trigger == "":
		refuse(c, "需要 session（YYYY-MM-DD）、now、run_id 与 trigger")
		return
	}
	var facts collect.TargetFacts
	if in.Facts != nil {
		facts = collect.TargetFacts(*in.Facts)
	}
	rows, status, err := s.Collect(detached(c), collect.Run{Session: session, Now: in.Now.UTC(), RunID: in.RunID,
		Trigger: in.Trigger}, in.Scope, in.Families, facts, in.Explicit)
	if err != nil {
		failed(c, err, http.StatusInternalServerError, marketdata.KindInternal)
		return
	}
	collectionResponse(c, rows, status)
}

func collectionResponse(c *gin.Context, rows []model.FetchRun, status collect.WriteStatus) {
	out := make([]marketdata.FetchRun, len(rows))
	for i, row := range rows {
		out[i] = collect.RowJSON(row)
	}
	c.JSON(http.StatusOK, struct {
		Rows        []marketdata.FetchRun `json:"rows"`
		WriteStatus collect.WriteStatus   `json:"write_status"`
	}{out, status})
}

func backtestBars(c *gin.Context, s Service) {
	var in marketdata.BarsRequest
	if !decode(c, &in) {
		return
	}
	start, errStart := time.Parse(time.DateOnly, in.Start)
	end, errEnd := time.Parse(time.DateOnly, in.End)
	if in.Ticker == "" || errStart != nil || errEnd != nil {
		refuse(c, "需要 ticker、start、end（YYYY-MM-DD）")
		return
	}
	found, err := s.BacktestBars(c.Request.Context(), in.Ticker, start, end)
	if err != nil {
		failed(c, err, http.StatusBadGateway, marketdata.KindFetchFailed)
		return
	}
	out := marketdata.BarsResponse{Bars: make([]marketdata.Bar, len(found.Rows)), Skipped: []string{}}
	for i, bar := range found.Rows {
		out.Bars[i] = marketdata.Bar{Date: bar.Date.Format(time.DateOnly), Open: indicators.Dec(bar.Open),
			High: indicators.Dec(bar.High), Low: indicators.Dec(bar.Low), Close: indicators.Dec(bar.Close),
			AdjClose: indicators.Dec(bar.AdjClose), Volume: bar.Volume, SplitFactor: indicators.Dec(bar.SplitFactor)}
	}
	for _, day := range found.Skipped {
		out.Skipped = append(out.Skipped, day.Format(time.DateOnly))
	}
	c.JSON(http.StatusOK, out)
}

func backtestSectors(c *gin.Context, s Service) {
	var in marketdata.SectorsRequest
	if !decode(c, &in) {
		return
	}
	if in.Now.IsZero() {
		refuse(c, "需要 now")
		return
	}
	found, err := s.BacktestSectors(detached(c), in.Tickers, in.Now.UTC())
	if err != nil {
		failed(c, err, http.StatusInternalServerError, marketdata.KindInternal)
		return
	}
	c.JSON(http.StatusOK, marketdata.SectorsResponse{Added: found.Added, Groups: found.Groups, Failed: found.Failed})
}
