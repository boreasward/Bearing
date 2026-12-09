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
//
// One message is sent whole, whatever the limit of the run says: all its parts go out under a limit of their own, not
// the run's, so that a limit that runs out between two parts does not leave half a message that the next run would send
// again from its first part. Whether the next message is started is for the caller to decide.
func (d Deps) push(ctx context.Context, session basis.Date, kind, column, text string, o Options) error {
	sending, stop := context.WithTimeout(context.WithoutCancel(ctx), pushTimeout)
	defer stop()
	if err := notify.SendText(sending, d.Notify, notify.Signals, text); err != nil {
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
