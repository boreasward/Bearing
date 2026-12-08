package service

import (
	"context"
	"strings"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/scheduler/notify"
	"github.com/boreasward/Bearing/backend/internal/scheduler/repository"
)

// stopCheckWarning is in an error brief only when there are holdings (facts.brief.render_error_brief).
const stopCheckWarning = "今天无法检查止损"

// errorNotice is the first line of the error brief: what the error day pushes.
func errorNotice(reason, draft string) string {
	lead := "今天没有简报："
	if strings.Contains(draft, stopCheckWarning) {
		lead = stopCheckWarning + "："
	}
	lead += reason
	if end := strings.IndexAny(lead, "\r\n"); end >= 0 {
		lead = lead[:end]
	}
	return lead
}

// push sends text to the signals channel and then records the time in column, so that a message that did not go out is
// sent again by the next run.
func (d Deps) push(ctx context.Context, session basis.Date, kind, column, text string, o Options) error {
	if err := notify.SendText(ctx, d.Notify, notify.Signals, text); err != nil {
		d.logf("push", "failed", "%s: %v", kind, err)
		return &PushFailed{Kind: kind, Reason: err.Error()}
	}
	// the message has gone: recorded even when the run is being stopped
	_, err := repository.UpdateBrief(d.DB.WithContext(context.WithoutCancel(ctx)), session,
		repository.BriefFields{column: o.Now})
	if err != nil {
		return d.fail("push", err)
	}
	d.logf("push", "ok", "%s", kind)
	return nil
}
