-- `ia shadow-run --daily` runs these on both restored databases, in this order: they take back what the day's own run
-- left of its brief session and its pushes, so that both sides have the day to do again. A dump taken before the day's
-- job simply has nothing to take back. @session is the trading day, @brief matches its brief-mode agent sessions.
-- What the host review did to plans is not taken back (the facts job comparison covers it).
-- Each statement is one line of the report: "-- 步骤：<name>", then the SQL.

-- 步骤：删当日持仓复查
DELETE FROM v3_holding_reviews WHERE session = CAST(@session AS date);

-- 步骤：删当日信号复核结论
DELETE FROM v3_verdicts WHERE session = CAST(@session AS date);

-- 步骤：当日买入信号的结果置空
-- the outcomes a session or its end writes (save_verdict, save_plan, close_unprocessed); active_plan and earnings are
-- the facts job's own and stay
UPDATE v3_signals SET outcome = NULL, outcome_reason = NULL, plan_id = NULL
WHERE session = CAST(@session AS date) AND outcome IN ('planned', 'vetoed', 'unknown', 'unprocessed');

-- 步骤：恢复当日被否决作废的待入场计划
UPDATE v3_plans SET status = 'pending', ended_session = NULL, end_reason = NULL
WHERE status = 'invalidated' AND id IN (SELECT plan_id FROM v3_plan_events
  WHERE session = CAST(@session AS date) AND source = 'agent' AND event = 'invalidated');

-- 步骤：恢复当日因论点失效改过的卖出指令
UPDATE v3_plans p SET sell_instruction = e.before ->> 'sell_instruction',
  sell_quantity = CAST(e.before ->> 'sell_quantity' AS numeric)
FROM v3_plan_events e
WHERE e.plan_id = p.id AND e.session = CAST(@session AS date) AND e.source = 'agent' AND e.event = 'sell_instruction'
  AND p.sell_instruction = 'thesis_broken';

-- 步骤：删当日 agent 的作废与卖出指令事件
DELETE FROM v3_plan_events WHERE session = CAST(@session AS date) AND source = 'agent'
  AND event IN ('invalidated', 'sell_instruction');

-- 步骤：删记在当日新建计划上的成交
-- made after the brief, so it was not there when the day was run
DELETE FROM v3_trades WHERE plan_id IN (SELECT id FROM v3_plans WHERE agent_session LIKE @brief);

-- 步骤：删当日新建计划的持仓复查
DELETE FROM v3_holding_reviews WHERE plan_id IN (SELECT id FROM v3_plans WHERE agent_session LIKE @brief);

-- 步骤：删当日新建计划的事件
DELETE FROM v3_plan_events WHERE plan_id IN (SELECT id FROM v3_plans WHERE agent_session LIKE @brief);

-- 步骤：解开指向当日新建计划的信号
UPDATE v3_signals SET plan_id = NULL, outcome = NULL, outcome_reason = NULL
WHERE plan_id IN (SELECT id FROM v3_plans WHERE agent_session LIKE @brief);

-- 步骤：删当日简报会话新建的计划
DELETE FROM v3_plans WHERE agent_session LIKE @brief;

-- 步骤：删当日简报行
DELETE FROM v3_briefs WHERE session = CAST(@session AS date);

-- 步骤：删当日简报模式的工具调用
DELETE FROM v3_tool_calls WHERE agent_session LIKE @brief;
