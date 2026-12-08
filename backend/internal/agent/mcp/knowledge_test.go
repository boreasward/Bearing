package mcp

import "testing"

// The expected text is core.knowledge._agent_body of the same body: links in code stay, an unmatched backtick pairs with
// the next one.
func TestAgentBodyMatchesPython(t *testing.T) {
	const body = "见[止损](plan.stop.md)。\n`[a](plan.stop.md)` 与 ``x ` [b](plan.stop.md)`` 之后[目标](plan.targets.md)\n```text\n[c](plan.stop.md)\n```\n[d](plan.stop.md) ~~删除~~\n~~~~\n[e](plan.stop.md)\n~~~~~  \n孤立的 ` 反引号 [f](plan.stop.md)\n```\n[g](plan.stop.md)"
	const want = "见止损（concept:plan.stop）。\n`[a](plan.stop.md)` 与 ``x ` [b](plan.stop.md)`` 之后目标（concept:plan.targets）\n```text\n[c](plan.stop.md)\n```\nd（concept:plan.stop） ~~删除~~\n~~~~\n[e](plan.stop.md)\n~~~~~  \n孤立的 ` 反引号 [f](plan.stop.md)\n```\ng（concept:plan.stop）"
	if got := agentBody(body); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := agentBody("```\n[h](plan.stop.md)"); got != "```\n[h](plan.stop.md)" {
		t.Errorf("an unclosed fence runs to the end: %q", got)
	}
}
