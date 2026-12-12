// Package handler is the scheduler's internal API: it only listens on loopback and has no authentication.
package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
)

// Handler triggers the daily job.
type Handler struct {
	// Context is the service's lifetime: a run is stopped when the service is, not when its caller goes away.
	Context context.Context
	Now     func() time.Time
	Run     func(ctx context.Context, o service.Options) (service.RunResult, error)
	// Getenv reads the environment (os.Getenv when nil): IA_DAILY_TIMEOUT is the time limit of a run.
	Getenv func(string) string
}

type answer struct {
	ExitCode int                `json:"exit_code"`
	Result   *service.RunResult `json:"result"`
	Error    *string            `json:"error"`
}

// statuses are the HTTP statuses of the exit codes; a refused request is 400 and exit code 2.
var statuses = map[int]int{0: http.StatusOK, 1: http.StatusInternalServerError, 2: http.StatusServiceUnavailable,
	3: http.StatusConflict}

func refuse(c *gin.Context, message string) {
	c.PureJSON(http.StatusBadRequest, answer{ExitCode: 2, Error: &message})
}

// options reads {"collect"?: bool, "spec"?: {"runtime", "provider", "model"}}; an empty body is a run as ia daily run
// does it.
func options(body io.Reader) (service.Options, string) {
	out := service.Options{Collect: true}
	data, err := io.ReadAll(io.LimitReader(body, 1<<16))
	if err != nil {
		return out, "请求体读不到"
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return out, ""
	}
	var in struct {
		Collect *bool         `json:"collect"`
		Spec    *service.Spec `json:"spec"`
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return out, `请求体需为 {"collect"?: true|false, "spec"?: {…}}`
	}
	if in.Collect != nil {
		out.Collect = *in.Collect
	}
	if spec := in.Spec; spec != nil {
		if !slices.Contains([]string{"pi", "agy", "fake"}, spec.Runtime) || spec.Provider == "" || spec.Model == "" {
			return out, "spec 需要 runtime（pi、agy 或 fake）、provider、model 全部给出"
		}
		out.Spec = spec
	}
	return out, ""
}

// Daily is POST /internal/daily/run: one run, answered when it has ended.
func (h *Handler) Daily(c *gin.Context) {
	o, refused := options(c.Request.Body)
	if refused != "" {
		refuse(c, refused)
		return
	}
	o.Now = h.Now().UTC()
	getenv := h.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	var err error
	if o.Timeout, err = service.TimeoutFromEnv(getenv); err != nil {
		message := err.Error()
		c.PureJSON(http.StatusInternalServerError, answer{ExitCode: 1, Error: &message})
		return
	}
	result, err := h.Run(h.Context, o)
	out := answer{ExitCode: service.ExitCode(result, err)}
	if err != nil {
		message := err.Error()
		out.Error = &message
	} else {
		out.Result = &result
	}
	c.PureJSON(statuses[out.ExitCode], out)
}
