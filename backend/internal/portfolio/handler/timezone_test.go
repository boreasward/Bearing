package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

// On an Asia/Shanghai session every timestamp reads as the Python pages write it there, +08:00 and all.
func TestTimestampsFollowSessionTimeZone(t *testing.T) {
	c := golden.ContractOne(t, "scenarios", "timezone.shanghai")
	var in struct {
		Zone     string
		Requests []string
	}
	c.Decode(t, &in)
	var want map[string]json.RawMessage
	if err := json.Unmarshal(c.Output, &want); err != nil {
		t.Fatal(err)
	}
	a := newApp(t, contracttest.SeededDBIn(t, in.Zone))
	for _, path := range in.Requests {
		recorder := httptest.NewRecorder()
		a.http.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, recorder.Code, recorder.Body.String())
		}
		if err := contracttest.Exact(want[path], recorder.Body.Bytes()); err != nil {
			t.Errorf("%s:\n%v", path, err)
		}
	}
}
