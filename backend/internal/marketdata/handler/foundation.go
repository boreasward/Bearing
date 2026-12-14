package handler

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

// FoundationService is independent of the existing collection and backtest service.
type FoundationService interface {
	CollectFoundation(context.Context, collect.FoundationInput) ([]model.FetchRun, collect.WriteStatus, error)
}

func RegisterFoundation(r gin.IRoutes, s FoundationService) {
	r.POST("/internal/foundation/collect", func(c *gin.Context) {
		var req marketdata.FoundationRequest
		if !decode(c, &req) {
			return
		}
		rows, status, err := s.CollectFoundation(detached(c), collect.FoundationInput(req))
		if err != nil {
			failed(c, err, http.StatusInternalServerError, marketdata.KindInternal)
			return
		}
		collectionResponse(c, rows, status)
	})
}
