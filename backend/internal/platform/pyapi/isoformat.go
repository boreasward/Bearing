package pyapi

import (
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// Isoformat is datetime.isoformat() of a timezone-aware value (see basis.Isoformat). The services convert to UTC first.
func Isoformat(t time.Time) string { return basis.Isoformat(t) }

// Date is date.isoformat(): YYYY-MM-DD.
func Date(t time.Time) string { return t.Format("2006-01-02") }
