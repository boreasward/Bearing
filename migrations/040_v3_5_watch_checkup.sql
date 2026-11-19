-- 040: v3.5 关注名单与每日体检（spec §5.1、§5.4、§5.5、§5.7）。可重跑：IF NOT EXISTS，约束先 DROP IF EXISTS 再建，
-- 旧数据转换都是条件更新，转换过的行不会再被命中。
-- 不改任何已有的账户、成交、计划、事件记录，只做下面列出的三项转换，且只动各自点名的列。

-- ---------------------------------------------------------------- 名单与计划的新列
ALTER TABLE watchlist_items
  ADD COLUMN IF NOT EXISTS industry TEXT,
  ADD COLUMN IF NOT EXISTS chain_note TEXT;

ALTER TABLE v3_plans
  ADD COLUMN IF NOT EXISTS target2 NUMERIC,
  ADD COLUMN IF NOT EXISTS target3 NUMERIC,
  ADD COLUMN IF NOT EXISTS target_sources JSONB,
  ADD COLUMN IF NOT EXISTS stage SMALLINT NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS tranche_shares INTEGER,
  ADD COLUMN IF NOT EXISTS signal_kinds JSONB;

-- ---------------------------------------------------------------- 约束（写法照 037）
ALTER TABLE v3_plans DROP CONSTRAINT IF EXISTS v3_plans_sell_instruction_check;
ALTER TABLE v3_plans ADD CONSTRAINT v3_plans_sell_instruction_check
  CHECK (sell_instruction IS NULL OR sell_instruction IN ('max_hold','thesis_broken','rotation','target','trend_broken'));

-- 换仓指令仍成对出现；卖出数量跟 rotation / target 两种指令走（trend_broken 等不带数量）。
ALTER TABLE v3_plans DROP CONSTRAINT IF EXISTS v3_plans_rotation_check;
ALTER TABLE v3_plans DROP CONSTRAINT IF EXISTS v3_plans_sell_quantity_check;
ALTER TABLE v3_plans ADD CONSTRAINT v3_plans_sell_quantity_check CHECK (
  (sell_instruction IS NOT DISTINCT FROM 'rotation') = (rotation_id IS NOT NULL)
  AND (COALESCE(sell_instruction, '') IN ('rotation','target')) = (sell_quantity IS NOT NULL));

ALTER TABLE v3_plans DROP CONSTRAINT IF EXISTS v3_plans_targets_check;
ALTER TABLE v3_plans ADD CONSTRAINT v3_plans_targets_check CHECK (
  (target2 IS NULL OR target1 < target2)
  AND (target3 IS NULL OR (target2 IS NOT NULL AND target2 < target3)));
ALTER TABLE v3_plans DROP CONSTRAINT IF EXISTS v3_plans_stage_check;
ALTER TABLE v3_plans ADD CONSTRAINT v3_plans_stage_check CHECK (stage BETWEEN 0 AND 3);

ALTER TABLE v3_plan_events DROP CONSTRAINT IF EXISTS v3_plan_events_event_check;
ALTER TABLE v3_plan_events ADD CONSTRAINT v3_plan_events_event_check CHECK (event IN (
  'created','adopted','continued','revised','expired','invalidated','replaced','cancelled','bought','added',
  'sold','closed','stop_hit','target_hit','stop_raised','stop_set','stop_order_confirmed','sell_instruction',
  'split_adjusted','deviation',
  'rotation_instruction','rotation_withdrawn','rotation_superseded','stop_quantity_stale',
  'target2_hit','target3_hit','weakening'));

-- ---------------------------------------------------------------- 新表
CREATE TABLE IF NOT EXISTS v3_checkups (
  id BIGSERIAL PRIMARY KEY,
  run_id TEXT NOT NULL,
  session DATE NOT NULL,
  ticker TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('watch','holding')),
  status TEXT NOT NULL CHECK (status IN ('ok','no_bar','insufficient')),
  trend TEXT NOT NULL CHECK (trend IN ('up','down','flat','insufficient')),
  body JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (run_id, ticker));
CREATE INDEX IF NOT EXISTS idx_v3_checkups_session ON v3_checkups (session DESC, ticker);

CREATE TABLE IF NOT EXISTS v3_signals (
  id BIGSERIAL PRIMARY KEY,
  ticker TEXT NOT NULL,
  session DATE NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('pullback_end','range_breakout','oversold_base','trend_break','weakening')),
  close NUMERIC NOT NULL,
  stop NUMERIC,
  outcome TEXT CHECK (outcome IN ('planned','vetoed','unknown','active_plan','earnings','unprocessed')),
  outcome_reason TEXT,
  plan_id BIGINT,
  ret5 NUMERIC, ret10 NUMERIC, ret20 NUMERIC,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (ticker, session, kind));
CREATE INDEX IF NOT EXISTS idx_v3_signals_session ON v3_signals (session DESC);

-- ---------------------------------------------------------------- 旧数据转换（条件更新，重跑不再生效）
-- 1. 有效计划补三个目标位：原目标是 3 倍风险，补 4、5 倍。风险 R = (目标1 − 初始止损) / 3，取到 6 位小数。
UPDATE v3_plans SET
  target2 = target1 + ROUND((target1 - initial_stop) / 3, 6),
  target3 = target1 + 2 * ROUND((target1 - initial_stop) / 3, 6),
  target_sources = '["原目标","风险的 3 倍","风险的 4 倍"]'::jsonb,
  stage = CASE WHEN "trailing" THEN 1 ELSE 0 END
WHERE status IN ('pending','open') AND target2 IS NULL
  AND target1 IS NOT NULL AND initial_stop IS NOT NULL
  AND target1 - initial_stop >= 0.000003;

-- 2. 还挂着换仓指令的 open 计划：先记事件，再清掉指令、数量与换仓记录的关联（其它列不动）。
INSERT INTO v3_plan_events (plan_id, session, event, reason, before, after, source, refs)
SELECT id, COALESCE(reviewed_through, start_session, session), 'rotation_withdrawn',
       '换仓功能下线（v3.5）',
       jsonb_build_object('sell_instruction', sell_instruction, 'rotation_id', rotation_id,
                          'sell_quantity', sell_quantity),
       jsonb_build_object('sell_instruction', NULL, 'rotation_id', NULL, 'sell_quantity', NULL),
       'host', '[]'::jsonb
FROM v3_plans WHERE status = 'open' AND sell_instruction = 'rotation'
ON CONFLICT (plan_id, session, event) WHERE source = 'host' DO NOTHING;
UPDATE v3_plans SET sell_instruction = NULL, rotation_id = NULL, sell_quantity = NULL
WHERE status = 'open' AND sell_instruction = 'rotation';

-- 3. 观察中的研究并入关注名单：名单没有就加，有而没写理由就补上；研究改成已放弃，各记一条事件。
INSERT INTO watchlist_items (ticker, status, thesis)
SELECT ticker, 'active', thesis FROM v3_research WHERE status = 'watching'
ON CONFLICT (ticker) DO UPDATE SET thesis = EXCLUDED.thesis, updated_at = clock_timestamp()
  WHERE watchlist_items.thesis IS NULL OR btrim(watchlist_items.thesis) = '';
INSERT INTO v3_research_events (research_id, session, event, reason, before, after, source, refs)
SELECT id, COALESCE(checked_through, created_session), 'dropped', '并入关注名单（v3.5）',
       jsonb_build_object('status', 'watching'), jsonb_build_object('status', 'dropped'), 'host', '[]'::jsonb
FROM v3_research WHERE status = 'watching'
ON CONFLICT (research_id, session, event) WHERE source = 'host' DO NOTHING;
UPDATE v3_research SET status = 'dropped', ended_session = COALESCE(checked_through, created_session),
  end_reason = '并入关注名单（v3.5）', updated_at = clock_timestamp()
WHERE status = 'watching';
