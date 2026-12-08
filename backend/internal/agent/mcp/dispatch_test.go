package mcp_test

import (
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

// The checks come in the order of dispatch.call: the object, the name, the mode, the extra, the missing and the types.
func TestCheckArgsOrder(t *testing.T) {
	s := newSurface(t, contracttest.MCPSeededDB(t))
	for _, tc := range []struct{ mode, tool, args, want string }{
		{"brief", "nope", `[1]`, "invalid_argument: arguments 必须是对象"},
		{"brief", "nope", `null`, "invalid_argument: arguments 必须是对象"},
		{"brief", "nope", `{"x":1}`, "unknown_tool"},
		{"brief", "record_trade", `{"x":1}`, "not_available_in_mode"},
		{"chat", "get_price_bars", `{"lookback":"1","b":1,"a":2}`, "unknown_argument: b"},
		{"chat", "save_plan", `{"zz":1,"stop":1}`, "unknown_argument: zz"},
		{"chat", "save_plan", `{"stop":1,"zz":1}`, "invalid_argument: stop 由宿主计算，agent 不能指定"},
		{"chat", "get_price_bars", `{"quantity":1}`, "unknown_argument: quantity"},
		{"chat", "get_price_bars", `{"lookback":true}`, "missing_argument: ticker"},
		{"chat", "save_verdict", `{"ticker":"A"}`, "missing_argument: verdict"},
		{"chat", "get_price_bars", `{"ticker":"AAPL","lookback":true}`, "invalid_argument: lookback 的类型需为 integer"},
		{"chat", "get_price_bars", `{"ticker":"AAPL","lookback":1.0}`, "invalid_argument: lookback 的类型需为 integer"},
		{"chat", "get_price_bars", `{"lookback":1e2,"ticker":5}`, "invalid_argument: lookback 的类型需为 integer"},
		{"chat", "get_price_bars", `{"ticker":null}`, "invalid_argument: ticker 的类型需为 string"},
		// an integer is a number: the call gets past the checks and the owner refuses the value
		{"chat", "record_equity", `{"equity":0,"request_id":"r","confirmed":true}`, "invalid_argument: equity 必须大于零"},
		{"chat", "record_equity", `{"equity":false,"request_id":"r","confirmed":true}`, "invalid_argument: equity 的类型需为 number"},
	} {
		if got := s.call(env(tc.mode, "order"), tc.tool, tc.args).Error; got != tc.want {
			t.Errorf("%s %s %s: %q, want %q", tc.mode, tc.tool, tc.args, got, tc.want)
		}
	}
	rows := s.records("order")
	if len(rows) != 16 || rows[0].Args != "{}" || rows[2].Args != `{"x": 1}` {
		t.Errorf("every call is recorded: %d rows %+v", len(rows), rows[:min(len(rows), 3)])
	}
}
