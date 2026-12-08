package handler

// The page writes. Each is routes/{ledger,plans}.py: parse the body, bind the request to the latest session, check the
// body's keys against the function's parameters, then call it.

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

type writeFunc func(db *gorm.DB, env service.Env, body pyapi.Object) (any, error)

func required(name string) pyapi.Param { return pyapi.Param{Name: name, Required: true} }
func optional(name string) pyapi.Param { return pyapi.Param{Name: name} }

func (h *Handler) forward(c *gin.Context, fn writeFunc, body pyapi.Object, params ...pyapi.Param) {
	env, err := h.env(c)
	if err != nil {
		answer(c, nil, err)
		return
	}
	if refused := pyapi.Forward(params, body); refused != nil {
		pyapi.Fail(c, refused)
		return
	}
	out, err := fn(h.DB.WithContext(c.Request.Context()), env, body)
	if quoted, ok := out.(service.Preview); ok && err == nil {
		err = writable(quoted)
	}
	answer(c, out, err)
}

// writable fails a preview that quotes a lone surrogate, as app.py does when it encodes the answer; the position it
// names is counted in the indented body.
func writable(p service.Preview) error {
	quoted, err := pyjson.Dumps(p.Preview)
	if err != nil {
		return err
	}
	return pyapi.Encodable("{\n  \"write\": false,\n  \"preview\": " + quoted + "\n}")
}

// ledgerWrite serves a POST whose body is the function's arguments.
func (h *Handler) ledgerWrite(fn writeFunc, params ...pyapi.Param) gin.HandlerFunc {
	return func(c *gin.Context) {
		body, refused := pyapi.DecodeObjectBody(c.Request)
		if refused != nil {
			pyapi.Fail(c, refused)
			return
		}
		h.forward(c, fn, body, params...)
	}
}

// planWrite serves a POST on one plan: the path's plan_id replaces whatever the body says it is.
func (h *Handler) planWrite(fn writeFunc, params ...pyapi.Param) gin.HandlerFunc {
	params = append([]pyapi.Param{required("plan_id")}, params...)
	return func(c *gin.Context) {
		path := pyapi.NewParams(c)
		id := path.PathInt("plan_id")
		body, refused := pyapi.DecodeObjectBody(c.Request)
		if err := pyapi.Together(path.Err(), refused); err != nil {
			pyapi.Fail(c, err)
			return
		}
		h.forward(c, fn, body.With("plan_id", []byte(strconv.FormatInt(id, 10))), params...)
	}
}

// Trade is POST /api/trades.
func (h *Handler) Trade() gin.HandlerFunc {
	return h.ledgerWrite(service.RecordTrade, required("ticker"), required("side"), required("quantity"), required("price"),
		required("executed_at"), required("request_id"), required("confirmed"), optional("fee"), optional("plan_id"),
		optional("note"))
}

// CashFlow is POST /api/cash-flows.
func (h *Handler) CashFlow() gin.HandlerFunc {
	return h.ledgerWrite(service.RecordCashFlow, required("kind"), required("amount"), required("request_id"),
		required("confirmed"), optional("effective_at"), optional("note"))
}

// Reconcile is POST /api/reconcile.
func (h *Handler) Reconcile() gin.HandlerFunc {
	return h.ledgerWrite(service.RecordEquity, required("equity"), required("request_id"), required("confirmed"),
		optional("as_of"), optional("note"))
}

// Void is POST /api/voids.
func (h *Handler) Void() gin.HandlerFunc {
	return h.ledgerWrite(service.VoidRecord, required("kind"), required("target_id"), required("request_id"),
		required("confirmed"), optional("reason"))
}

// StopOrder is POST /api/plans/{plan_id}/stop-order.
func (h *Handler) StopOrder() gin.HandlerFunc {
	return h.planWrite(service.ConfirmStopOrder, required("price"), required("request_id"), required("confirmed"))
}

// RaiseStop is POST /api/plans/{plan_id}/raise-stop.
func (h *Handler) RaiseStop() gin.HandlerFunc {
	return h.planWrite(service.RaiseStop, required("stop"), required("request_id"), required("confirmed"))
}

// Cancel is POST /api/plans/{plan_id}/cancel.
func (h *Handler) Cancel() gin.HandlerFunc {
	return h.planWrite(service.CancelPlan, required("request_id"), required("confirmed"), optional("reason"))
}
