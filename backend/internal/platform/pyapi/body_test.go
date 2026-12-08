package pyapi_test

import (
	"net/http"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Python's json.loads takes NaN and Infinity and turns 1e400 into inf; the Go side refuses all three on purpose
// (backend/README.md 已知差异).
func TestBodyRejectsNonFiniteNumbers(t *testing.T) {
	for _, value := range []string{"NaN", "Infinity", "-Infinity", "1e400", "-1e400", `[1, 1e400]`, `{"deep": 1e400}`} {
		_, refused := pyapi.ParseObject([]byte(`{"amount": ` + value + `}`))
		if refused == nil || refused.Status != http.StatusBadRequest {
			t.Errorf("%s: %v, want 400", value, refused)
		}
	}
	// large but finite numbers stay as written
	object, refused := pyapi.ParseObject([]byte(`{"amount": 1e308, "id": 99999999999999999999999999, "note": "1e400"}`))
	if refused != nil || string(object.Raw("amount")) != "1e308" {
		t.Errorf("finite: %v", refused)
	}
}
