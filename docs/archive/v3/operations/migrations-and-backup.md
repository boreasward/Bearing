> 归档于 2026-12-09（v4 第 6 期）：本文描述 Python 版，Python 已从分支删除；Go 版见 [迁移与备份](../../../operations/migrations-and-backup.md)。

# 迁移与备份

## 迁移清单

迁移文件只增不改：已执行的文件不再编辑，改 schema 一律新增编号。业务表只追加，迁移不回填、不改写旧行（`021` 删除 A 股数据是唯一例外；`033` 整体删除 v2 的业务表，见下文）。

| 编号 | 内容 | 组 |
| --- | --- | --- |
| 001 | `market_signals`：SPY/VIX 市场信号 | v1 遗留（022 已删） |
| 002 | `watchlist_items`：观察名单 | 共享 |
| 003 | `ticker_signal_snapshots`：个股趋势快照 | v1 遗留（022 已删） |
| 004–005 | `strategy_scores` 及指向快照的外键 | v1 遗留（022 已删） |
| 006 | `job_reports`：运行报告（写入即剪枝，保留 30 天） | 共享 |
| 007 | `scheduled_jobs`：调度表，种子 `metrics`/`filings`/`scores` | 共享 |
| 008 | `notify_settings`：通知设置 | 共享 |
| 009 | `event_studies`：事件研究 | v1 遗留（022 已删） |
| 010 | `job_reports` 加指定日期与触发来源 | 共享 |
| 011 | `filings`：SEC 文件索引 | 共享 |
| 012 | 通知渠道单选（Discord / 邮件）与邮件配置 | 共享 |
| 013 | 研究观察卡表（及已删除的 A 股表，见 021） | v1 遗留（022 已删） |
| 014 | `us_research_*`：美股财季数据与指引 | 主线 · 基本面 |
| 015 | `ticker_signal_snapshots`、`strategy_scores` 加来源元数据（可空） | v1 遗留（022 已删） |
| 016 | 工作台 P0：日线、资讯、候选、解读、决定、成交、周度复盘；`workbench` 任务（北京 06:30，周二至周六） | 主线 |
| 017 | P1：交易计划、财报日、资金快照、出入金、月度复盘；`signal_decisions.plan_id` | 主线 |
| 018 | P2：`pool_tiers`、`macro_observations`、`market_regimes`、`rule_backchecks` | 主线 |
| 019 | P3：`agent_runs`、`agent_tool_calls`；`trade_plans.kind` 放宽为含 `agent` | 主线 |
| 020 | P4：`agent_runs.mode`、`signal_briefs.agent_run_id`、`review_pushes`；`workbench_review` 任务（北京 08:00，插入为关闭） | 主线 |
| 021 | 删除 A 股：`cn_*` 两张表、CN 观察名单行、`CN:` 研究卡、`ashares` 任务行；`job_reports` 历史保留 | 共享 |
| 022 | 删除 v1 遗留：`strategy_scores`、`ticker_signal_snapshots`、`market_signals`、`event_studies`、`research_observation_card_versions`、`research_observation_cards` 六张表与 `metrics`、`scores`、`event_study` 调度行；`job_reports` 历史与已冻结的 `backcheck-1` 记录保留 | 共享 |
| 023 | v2.2：`screen_runs`、`screen_results`、`pool_tiers.source`（默认 `watchlist`）；`filings` 任务改为北京 09:30（只改仍是纽约时区的行） | 主线 + 共享 |
| 024 | v2.3：`data_fetch_runs`：每次某族被拉取一次追加一行记录成败与原因；只建表与索引，不动旧表（2026-10-27 已在真实库执行，见下文） | 主线 |
| 025 | v2.4：`stage_runs`：每次 `workbench` 任务、每个阶段追加一行证据（计数、原因、产出引用、耗时）；只建表与索引，不动旧表（2026-10-27 已在真实库手动执行，见下文） | 主线 |
| 026 | v2.5：计划时间线。新建只追加的 `agent_plan_versions`（版本链）、`plan_reviews`（每日复查记录，每条链每个交易日至多一条有效批处理复查）、`user_inputs`（用户输入）；`signal_decisions` 加可空列 `agent_plan_id`、`review_view`；放宽 `agent_runs.mode`（加 `review`、`revise`）及两条相关 CHECK、`agent_tool_calls.phase`（加 `review`）、`stage_runs.stage`（加 `review`）；`idx_trade_plans_agent_unique` 只管 `agent-1`。不改旧行、可重跑；三张新表不进 `WORKBENCH_TABLES`，就绪与否由 `repository.timeline_ready` 判定。对旧代码无害（只新增表 / 列、放宽约束）。必须先于重启执行（spec D19）；2026-10-28 已在真实库手动执行，见下文 | 主线 |
| 027 | v2.7：我的成长闭环。新建十一张只追加的表：`review_cards`、`review_card_drafts`、`review_card_verdicts`（复盘卡及其起草与审定）、`discussions`、`discussion_turns`（就此计划讨论）、`knowledge_items`、`knowledge_versions`、`knowledge_status`（我的知识）、`knowledge_drafts`、`knowledge_draft_verdicts`（教训草稿及其决定）、`knowledge_citations`（计划与复查引用了哪一版知识）；放宽 `agent_runs.mode`（加 `retro`、`discuss`）、`agent_tool_calls.phase`（加 `retro`、`discuss`）、`stage_runs.stage`（加 `retro`）。约束名查不到时按定义找出后删除（同 026 的 `DO` 块），不改旧行、不加种子行、可重跑；十一张新表不进 `WORKBENCH_TABLES`，就绪与否由 `repository.growth_ready` 判定。对 v2.6 代码无害（只新增表、放宽约束）。必须先于重启执行（spec D29）；真实库执行需单独授权，见下文 | 主线 |
| 028 | v2.8：每日工作流。`stage_runs` 增加 `attempt`（默认 1）与 `job` 取值 `daily`、`stage` 取值 `sec_monitor`，唯一键改为 `(run_id, stage, attempt)`（约束名查不到时按定义找出后删除，同 026 / 027 的 `DO` 块）；新建 `agent_connections`（单行，**含令牌**）、`agent_connection_events`、`agent_attempt_resets`；`scheduled_jobs` 删 `workbench`、`workbench_review`、`filings` 三行并插入 `daily`（北京 11:30、周二至周六，`enabled` 沿用原 `workbench` 行，`next_run_at` 直接写下一个 11:30）；加索引 `idx_job_reports_run_id`。不改任何证据行、可重跑；新表不进 `WORKBENCH_TABLES`，就绪与否由 `repository.daily_ready` 判定（`attempt` 列、重置记录表、`daily` 调度行都在）。**必须先于重启执行**：028 未执行时 v2.8 代码拒绝运行 `daily`（`job_reports` 记一行 `error / migration_028_missing`），不做半新半旧的降级；028 执行后、重启前旧代码的调度器只会对 `daily` 记一条「未注册」警告。真实库执行需单独授权，见下文 | 主线 |
| 029 | v2.9：可执行的计划。`trades` 加可空 `plan_id`（指向 `trade_plans`）与 `trades_link_one_check`（`plan_id` 与 `decision_id` 不并存），建部分索引 `idx_trades_plan`；`trade_plans` 加 `entry_type`（`zone_limit` / `breakout_stop` / `next_open`）、`max_hold_sessions`（3–30）两列，两列同有同无，并把 017 内联的价位 CHECK 换成具名的 `trade_plans_levels_check`（持仓期 Agent 计划可以止损高于入场价，R3）；新建三张只追加的表：`chain_retriggers`（再次触发并入哪条链）、`holding_status`（每个持仓标的每个复查交易日一行，`stop_mode` 取 `initial` / `trailing`）、`plan_notes`（给自己看的备注，接口支持更正 / 撤回，页面暂未提供）；放宽 `plan_reviews` 的 `decided_by` CHECK（再次触发的直接修订可以只带修订运行）。约束名查不到时按定义找出后删除（同 026 – 028 的 `DO` 块），不改旧行、不加种子行、可重跑；三张新表不进 `WORKBENCH_TABLES`，就绪与否由 `repository.executable_ready` 判定（三张表、`trades.plan_id`、两个执行字段都在）。对 v2.8 代码无害（只新增列 / 表、放宽约束）。**必须先于重启执行**：029 未执行时 v2.9 代码拒绝运行 `daily`（`job_reports` 记一行 `error / migration_029_missing`），`plan-table`、`plan-history`、`holding-status`、`plan-notes`、`linkable-plans` 与带 `plan_id` 的成交返回 503；除这些 503 外，其余读写成交 / 计划的入口（例如 `/today`、不带 `plan_id` 的 `POST /trades`、周报生成）因为查询里含 029 的列，直接报错（500 / 任务失败）。不做半新半旧的降级。价位约束按 spec §21.1 R3 带 `kind = 'agent'` 与 `inputs->>'chain_mode' = 'holding'` 两个条件，并用 `COALESCE(inputs->>'chain_mode', '')` 兜底：`inputs` 没有 `chain_mode` 键时 `->>` 得 NULL、CHECK 会把 NULL 当作通过，比 spec 原文更严（实现偏差）。真实库执行需单独授权，见下文 | 主线 |
| 030 | v2.11：账户与模拟交易（spec §7）。新建六张表：`accounts`（真实 / 模拟、策略、初始现金与开户日、参数、关闭，部分唯一索引保证全库恰一个真实账户，另有只前进的 `settled_through` 水位列）、`account_param_changes`（参数与开账变更，下一交易日生效）、`account_equity_days`（每日权益，只追加，读取每 `(account_id, session)` 取 `computed_at` 最新）、`paper_orders`（订单全生命周期，状态列可更新，部分唯一索引「同账户同链至多一个在挂买单」）、`paper_decisions`（每账户每交易日一行，`UNIQUE (account_id, session)`）、`paper_chain_done`（每账户每链的消耗记录）；`trades`、`account_snapshots`、`cash_flows`、`holding_status` 各加 `account_id UUID NOT NULL DEFAULT <真实账户 id>` 与三个索引，`trades` 另加 `recorded_by`（`user` / `host`）与 `detail JSONB`；`holding_status` 的唯一约束从 `(ticker, session)` 换成 `(account_id, ticker, session)`（旧约束按 `pg_constraint` 定义找出后删除，同 029 的做法）。三处放宽：`stage_runs.stage` 加 `accounts`（`stages-5` 的 11 个阶段）、`agent_runs.mode` 加 `portfolio` 且 `ticker` / `signal_date` / `pool` 转可空（新约束 `agent_runs_portfolio_ticker_check`：`ticker` 为空当且仅当 `mode = 'portfolio'`，D27）、`agent_tool_calls.phase` 加 `portfolio`。**本项目第一次写种子行**：只插默认真实账户一行（固定 id `00000000-0000-0000-0000-000000000001`，初始现金与开户日为空），`ON CONFLICT (id) DO NOTHING` 可重跑；旧行由四列默认值归入真实账户，不改写任何旧行。六张新表不进 `WORKBENCH_TABLES`，就绪与否由 `repository.accounts_ready` 判定（六表与 `trades.account_id` 都在）。对 v2.10 代码无害（只新增表 / 列、放宽约束、换唯一键——旧行都满足新键）。**必须先于重启执行**（spec D22）：030 未执行时 v2.11 代码拒绝运行 `daily`（`job_reports` 记 `error / migration_030_missing`），`/api/accounts/*` 返回 503。真实库执行需单独授权，见下文 | 主线 |
| 031 | v2.12–v2.15 五层与 Agent 角色：新建十二张表 `feature_flag_changes`、`data_requests`、`sector_classifications`、`research_requests`、`research_versions`、`portfolio_checks`、`roadmap_goals`、`roadmap_versions`、`roadmap_decisions`、`roadmap_evidence`、`roadmap_proposals`、`roadmap_briefs`。放宽 `stage_runs.stage`（13 阶段）、`data_fetch_runs.family`（9 族）/ `trigger`（5 来源）、`agent_runs.mode` / 研究 pass / 空 ticker 与 `agent_tool_calls.phase` CHECK；增加 `price_bars.source`（yfinance/stooq）、`earnings_dates.source`（yfinance/nasdaq）CHECK，`news_items_source_check` 不变。不改旧行、不加种子、可重跑。`core.schema.five_layers_ready` 检查十二表与允许 portfolio 的具名阶段 CHECK；未就绪时 daily 的 run / resume / ensure_ready 拒绝并记 `job_reports: error / migration_031_missing`。执行顺序：**备份 → 031 → roadmap import → 重启**；真实库各步需单独授权，导入须等整版代码就绪，见下文 | 主线 |
| 032 | v3：七张 `v3_` 表（`v3_runs`、`v3_candidates`、`v3_verdicts`、`v3_plans`、`v3_trades`、`v3_equity`、`v3_tool_calls`），只建表，不动任何旧表；2026-11-06 已在真实库执行，记录见 [v3-facts.md](v3-facts.md#迁移-032-的执行记录2026-11-06真实库) | v3 |
| 033 | 删除 v2 的业务表：57 张表（账户、成交、计划、Agent 运行与连接、复盘、成长闭环、五层、调度与运行报告、通知设置等）加 LangGraph 的四张检查点表（有就删）；保留 11 张事实表、`feature_flag_changes` 与七张 `v3_` 表。一个事务、全部 `IF EXISTS`、不用 `CASCADE`、可重跑。先在一次性库验证，2026-11-06 经用户授权在真实库执行，步骤与记录见下文 | 删 v2 |
| 034 | v3.1（spec §13）：`v3_plans` 改造为计划线——新增 `status` / `kind` / `initial_stop` / `atr` / `trailing`（PostgreSQL 保留字，建列时带双引号） / `confirmed_stop_order` / `start_session` / `reviewed_through` / `stop_hit_session` / `target_hit_session` / `sell_instruction` / `ended_session` / `end_reason` / `outcome`，四个价位列转可空，032 时代的行（无 `initial_stop`、未复查过的 `pending`）一律记 `expired` / `migrated_034`；`(session, ticker)` 唯一换成按状态的部分唯一索引 `uq_v3_plans_one_active_per_ticker`（一只股票最多一份有效计划），旧价位约束换成新具名约束 `v3_plans_levels_check`：价位全空或全有，全有时要求 `entry_low <= entry_high` 且 `entry_high < target1`，**不要求止损低于入场**（实施期间 ruling R5 放宽：补录计划的止损以补录时最新收盘为基准，可能高于入场区间；起算日收盘判定的持仓止损同理）；`v3_runs` 加 `dropped`；新建 `v3_plan_events`（变化记录，宿主同计划同交易日同类型唯一）、`v3_holding_reviews`、`v3_cash_flows`、`v3_voids`、`v3_briefs`、`v3_chats`、`v3_chat_messages`、`v3_settings` 八张表（只追加表见 `tests/test_no_update_on_append_only_tables.py`）。可重跑（`IF EXISTS` / `IF NOT EXISTS`，约束先 `DROP ... IF EXISTS` 再建）；不改证据行、不加种子行。**注意（Task 1 审查发现 M4）：手工重跑 034 会把 034 之后无价位（补录缺日线）的 pending 计划误标 expired——`migrate` 不会自动重跑，手工重跑前先核对。**033 已于 2026-11-06、034 已于 2026-11-07 经用户授权在真实库执行，步骤与记录见下文 | v3 |
| 035 | v3.2（spec §11）：新建 `v3_research`（研究记录：股票、论点、状态五值 CHECK、发起交易日、有效期末日、条件 JSON 与文案、结论与理由与引用、`checked_through` / `triggered_session` / `plan_id` / 结束交易日与原因、来源、agent 会话；部分唯一索引 `uq_v3_research_one_watching_per_ticker`：`status = 'watching'` 时每只股票一份）与 `v3_research_events`（只追加的变化记录，形状同 `v3_plan_events`；宿主事件按（研究、交易日、类型）唯一，已加进 `tests/test_no_update_on_append_only_tables.py` 的清单）；`v3_plans` 加 `research_id`（可空，指向研究；`entry_type` 四种由代码的 `ENTRY_TYPES` 保证，无数据库 CHECK）；`v3_briefs` 加 `weekly_md`、`pushed_weekly_at`。只建对象、不动任何旧行、不加种子，`IF EXISTS` / `IF NOT EXISTS` 可重跑。2026-11-09 已在真实库执行，记录见下文 | v3 |
| 036 | v3.2.1：`v3_tool_calls` 加 `result JSONB`（可空）与 `truncated BOOLEAN NOT NULL DEFAULT FALSE`。历史行 `result` 为 NULL、`truncated` 为 false，不回填；仍只追加。两列均用 `ADD COLUMN IF NOT EXISTS`，可重跑。2026-11-09 已在真实库执行（先于新代码重载），记录见下文 | v3 |
| 037 | v3.3（spec §11）：新建 `v3_rotations`（换仓记录：交易日、来源 `brief` / `chat`、候选、结论 `hold` / `half` / `full`、选定的 A（计划与股票）、理由、A 的问题、反证、对那笔账的回应、引用、当时摆出的整张比较表 `snapshot`、卖出股数与 B 的股数、`request_id` 唯一；半仓或全仓的约束：A、卖出股数、买入股数都有且 `weakness` 与 `cost_response` 非空；部分唯一索引 `uq_v3_rotations_brief_once`：简报来源每个交易日一行；只追加，已加进 `tests/test_no_update_on_append_only_tables.py` 的清单）；`v3_plans` 加 `sell_quantity`、`rotation_id`、`funded_by_rotation_id`、`stop_quantity_stale`，部分唯一索引 `uq_v3_plans_funded_by_rotation`（一次换仓只供一份 B 的计划），`sell_instruction` 约束放开到 `rotation`，新约束 `v3_plans_rotation_check`（`sell_instruction = 'rotation'` ⇔ 有 `rotation_id` ⇔ 有 `sell_quantity`，三列必须同一条 UPDATE 一起改）；`v3_plan_events` 的事件约束加 `rotation_instruction`、`rotation_withdrawn`、`rotation_superseded`、`stop_quantity_stale`。可重跑（`IF NOT EXISTS`，约束先 `DROP ... IF EXISTS` 再建）；不改任何旧行、不加种子行。对 v3.2 代码无害（只新增表 / 列、放宽约束）。**已在一次性库验证（`tests/test_migration_037.py`）；2026-11-11 经用户授权已在真实库执行，步骤与记录见下文** | v3 |
| 038 | v3.4 的 A 股迁移：放宽 `price_bars`、`news_items`、`earnings_dates` 的来源与 `data_fetch_runs` 的数据族约束，`price_bars` 加可空列 `prev_close`、`cash_dividend`，新建 `announcements`、`suspensions`，`v3_plans` 加可空列 `confirmed_stop_quantity`；对美股与 A 股（schema `cn`）两套表都执行。2026-11-12 已在真实库执行。v3.4 已于 2026-11-19 撤销，038 由 039 撤销；文件按「只增不改」保留。v3.4 期间真实库操作的执行记录（v3.4 上线前备份的大小与 sha256、阶段一 `migrate --market cn`、038 的 R0 / R1）随运维文档恢复到 `eee5c8c` 的版本而不在本页：038 的 R0 / R1 与阶段一的步骤见 `git show cfd5062:docs/operations/migrations-and-backup.md`，阶段一备份的大小与 sha256 及其执行记录见 `git show cfd5062:docs/operations/local-service.md` | v3.4（已撤销） |
| 039 | v3.3.2（[spec](../../../specs/2026-11-19-a-share-removal-design.md) §5.2）：撤销 A 股。单事务、可重跑：`DROP SCHEMA IF EXISTS cn CASCADE`（A 股那套表）；删除 038 加的 `announcements`、`suspensions` 与 `price_bars.prev_close`、`price_bars.cash_dividend`、`v3_plans.confirmed_stop_quantity`；`price_bars.source`（`yfinance`、`stooq`）、`news_items.source`（`yfinance`、`sec_8k`）、`earnings_dates.source`（`yfinance`、`nasdaq`）、`data_fetch_runs.family`（`bars`、`news`、`sec_filings`、`fred`、`universe`、`earnings`、`fundamentals`、`sec_text`、`sector`）四条约束恢复到 038 之前的定义。跑完之后美股表结构与只跑 001–037 时一致（`tests/test_migration_039.py`）。**保护**：删除之前检查美股表，`announcements` / `suspensions` 有行、`prev_close` / `cash_dividend` 有非空值，或四张表里出现只有 038 才允许的取值，就报错中止，整个迁移不生效；A 股那套表有数据是预期的，不拦，靠先整库备份。**已在一次性库验证；2026-11-19 经用户授权已在真实库执行，记录见下文** | v3 |
| 040 | v3.5（[spec](../../../specs/2026-11-19-v3.5-watchlist-checkup-design.md) §5.1、§5.4、§5.5、§5.7）：关注名单与每日体检。可重跑（`IF NOT EXISTS`、约束先 `DROP IF EXISTS` 再建，旧数据转换都是条件更新）。`watchlist_items` 加 `industry`、`chain_note`；`v3_plans` 加 `target2`、`target3`、`target_sources`、`stage`（0–3）、`tranche_shares`、`signal_kinds`；`sell_instruction` 约束放开到 `trend_broken`、`target`（`max_hold` 仍在约束里，只是不再产生），`v3_plans_sell_quantity_check` 取代 `v3_plans_rotation_check`（换仓指令仍成对，卖出数量跟 `rotation` / `target` 两种指令走），新增 `v3_plans_targets_check`（目标位严格递增）与 `v3_plans_stage_check`；`v3_plan_events.event` 约束加 `target2_hit`、`target3_hit`、`weakening`；新建 `v3_checkups`（每次运行每只股票一行体检，`UNIQUE (run_id, ticker)`）与 `v3_signals`（每个信号每次出现一行，`UNIQUE (ticker, session, kind)`，之后补第 5、10、20 日涨跌幅与去向）。**三项旧数据转换，只动各自点名的列，不改任何成交、出入金与账户记录**：（1）有效计划（`pending` / `open`）补 `target2`、`target3`：R 取原目标到 `initial_stop` 距离的三分之一，补的两个目标在 3 倍、4 倍风险处（`target_sources` 记 `原目标` / `风险的 3 倍` / `风险的 4 倍`），按分取整，取整后不再满足 目标1 < 目标2 < 目标3 的不转换；`trailing` 的有效计划 `stage` 记 1；（2）还挂着换仓指令的 `open` 计划：先写一条 `rotation_withdrawn` 事件（原因「换仓功能下线（v3.5）」，记下原指令、关联与数量），再清掉 `sell_instruction`、`rotation_id`、`sell_quantity`，没写进事件的不清；（3）观察中的研究并入关注名单（代码转大写去空白；名单没有就加，有而没写理由就补上研究的论点，暂停或归档的恢复为在列），研究改成已放弃并各记一条 `dropped` 事件（原因「并入关注名单（v3.5）」）。研究、换仓记录的表保留只读。**2026-11-19 代码与测试已落地，未在真实库执行**，步骤与对真实库现状的核对见下文 [040 与 v3.5 上线](#040-与-v35-上线第-1-3-步已执行第-4-步待定时任务完成) | v3.5 |
| 041 | v3.6（[spec](../../../specs/2026-11-20-v3.6-backtest-design.md) §5.1、§5.7）：历史回测的存储。可重跑（全是 `CREATE ... IF NOT EXISTS`）。只新增三张表与一个索引，**不改任何已有的表、行或约束**：`v3_backtest_bars`（回测的日线：`ticker, price_date, open, high, low, close, adj_close, volume, fetched_at`，主键 `(ticker, price_date)`；每次补数据对一只股票整段替换；放在自己的表里，不写 `price_bars`）、`v3_backtest_runs`（每次运行一行：`status` 取 `running` / `done` / `failed`，`params` 当时的信号与成本参数，`summary` 汇总，`report` 取数失败与各类计数，`through` 截止日，起止时间）、`v3_backtest_trades`（每个历史信号与每个对照一行，带运行号 `run_id`、`control` 标记、假设计划的价位、成交与各笔卖出、结束原因、扣成本前后的 R、第 5 / 10 / 20 日涨跌幅、信号日的市场环境与行业等特征；索引 `(run_id, ticker, session)`）。**2026-11-20 代码与测试已落地，同日 22:15 在真实库执行（先于备份，见下文）**，步骤与记录见下文 [041 与 v3.6 上线](#041-与-v36-上线第-1-5-步已执行第-6-步待观察) | v3.6 |

016–031 建出的业务表，除 033 的保留清单外都由 033 删除；033 已于 2026-11-06 在真实库执行，这些表已不在库里。

LangGraph 的检查点表不是迁移建的（v2 时由 `analysis.agent setup` 命令建，该命令随旧系统移除），033 用 `DROP TABLE IF EXISTS` 一并删除。

## 新库

```bash
INVESTMENT_ASSISTANT_DATABASE_URL=... .venv/bin/python -m investment_assistant.migrate
```

`migrate` 入口按文件名顺序执行未执行过的迁移，并记入 `schema_migrations`，重复运行不做任何事。**它没有状态或预演（dry-run）选项，也不解析命令行参数：任何调用（包括 `--status` 这样的参数）都会应用待执行的迁移**（2026-11-20 对真实库误用 `--status`，当场执行了 041，见 [041 的记录](#041-与-v36-上线第-1-5-步已执行第-6-步待观察)）。要看哪些迁移待执行，只读查询 `SELECT filename FROM schema_migrations`，与 `migrations/` 里的文件名对一遍。新库从 001 一路执行到 041（038 与 039 在美股表上相互抵消），最终只剩保留的表。`migrate` 不读 `.env`，连接串要在进程环境里给。

## 真实库：备份后单事务执行

真实库的迁移曾逐个手动执行（下面是那套做法，也是 033 的备份写法）：

```bash
pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/us-workbench/backups/investment_assistant-before-<编号>-<时间戳>.dump
shasum -a 256 .local/us-workbench/backups/investment_assistant-before-<编号>-<时间戳>.dump
psql "$INVESTMENT_ASSISTANT_DATABASE_URL" --single-transaction -v ON_ERROR_STOP=1 -f migrations/<编号>_<名称>.sql
```

执行后统计受影响表的行数并记录下来。

> 历史注意：2026-11-06 之前真实库的 `schema_migrations` 只记录到 `017`，`018`–`031` 都是用 `psql` 手动执行的，当时不能对真实库运行 `migrate` 入口。2026-11-06 执行 032 时已核对物理 schema 并补记追踪行，此后追踪表与物理 schema 一致，`migrate` 入口可以使用，经过见 [v3-facts.md](v3-facts.md#迁移-032-的执行记录2026-11-06真实库)。

恢复备份：`pg_restore --clean --if-exists -d "$INVESTMENT_ASSISTANT_DATABASE_URL" <备份文件>`，执行前先停服务。

以下 022–031 各节是 v2 时期在真实库执行迁移的步骤与记录，按当时的代码与服务写成，保留作历史；其中涉及的表由 033 删除。

### 022 的真实库执行（逐步手动，每步先征得用户同意）

代码先上（提交合入并重启 LaunchAgent）之后才执行 022；期间 `scheduled_jobs` 里的 `metrics`、`scores` 行只会被记为 `unregistered job` 并照常重排。

1. 只读预检：确认 `schema_migrations` 最大编号为 `017`；统计 6 张表行数；查 `pg_constraint`、`pg_depend` 确认 6 张表之外没有对象依赖它们。
2. 全库备份：

   ```bash
   pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/us-workbench/backups/investment_assistant-before-022-<时间戳>.dump
   ```

3. 6 张表单独导出（便于单表恢复）：

   ```bash
   pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" \
     -t market_signals -t ticker_signal_snapshots -t strategy_scores -t event_studies \
     -t research_observation_cards -t research_observation_card_versions \
     -f .local/us-workbench/backups/investment_assistant-v1-legacy-tables-<时间戳>.dump
   ```

4. 执行（手动 psql，不走 `migrate` 入口）：

   ```bash
   psql "$INVESTMENT_ASSISTANT_DATABASE_URL" --single-transaction -v ON_ERROR_STOP=1 -f migrations/022_drop_v1_legacy.sql
   ```

5. 验证：6 张表的 `to_regclass` 都为 null；`scheduled_jobs` 无 `metrics`、`scores`、`event_study`，`workbench`、`workbench_review`、`filings` 行还在；手动跑一次工作台批处理成功。

#### 执行记录（2026-10-25，手动 psql 执行）

| 步骤 | 结果 |
| --- | --- |
| 上线前置 | `notify_settings` 只读查询：`filings` → `earnings`、`workbench` → `signals`、`workbench_review` 未存（默认 `signals`），无主线任务路由到 `daily`；代码 `691641c` 已上线、LaunchAgent 已重启 |
| 1. 只读预检 | `schema_migrations` 17 条、最新 `017_trade_plans.sql`；行数 `strategy_scores` 568、`ticker_signal_snapshots` 568、`market_signals` 71，`event_studies`、`research_observation_cards`、`research_observation_card_versions` 为 0（共 792 kB）；唯一外键 `fk_strategy_scores_snapshot` 两端都在 6 张表内；`pg_depend` 中 6 张表之外无依赖对象 |
| 2. 全库备份 | `.local/us-workbench/backups/investment_assistant-before-022-20261025-204403.dump`（4,268,871 字节，sha256 `e77c76ad0db7fd68022d017cb08b5bb18e693bea51b9a7e19d2212fddd480e2b`）；`pg_restore --list` 可读，38 张表与线上一致 |
| 3. 遗留表导出 | `.local/us-workbench/backups/investment_assistant-v1-legacy-tables-20261025-204504.dump`（38,244 字节，sha256 `0bffe4d87b28a10dd361832cc31b65f60ed5bafda0d980ff50bdaa4e61ea8e81`）；6 张表、4 个序列、3 个索引、外键都在，行数与预检一致 |
| 4. 执行 | 20:48:30 +0800，`psql --single-transaction -v ON_ERROR_STOP=1`：`DELETE 2`（`metrics`、`scores`；库里本无 `event_study` 行）与 6 次 `DROP TABLE`，退出码 0；`schema_migrations` 仍只到 `017` |
| 5. 验证 | 6 张表 `to_regclass` 均为 null，`public` 表数 38 → 32；`scheduled_jobs` 只剩 `filings`、`workbench`、`workbench_review`；`job_reports` 的 `metrics`、`scores` 历史各 9 行保留；`us_research_observations`（29,648 行）、`us_research_collection_state`、`price_bars`（3,802 行）未动；服务接口全部 200，健康检查数据库与调度线程 up；手动批处理 `workbench-20261025125234-aff00057` `success`（交易日 2026-10-23，`errors` 为空，手动运行不推送） |

单表恢复：`pg_restore -d "$INVESTMENT_ASSISTANT_DATABASE_URL" .local/us-workbench/backups/investment_assistant-v1-legacy-tables-20261025-204504.dump`，再按需插回两行调度。

### 023 的真实库执行（逐步手动，每步先征得用户同意）

023 只新增表和带默认值的列，旧代码照常运行，所以先迁移、后重启（反过来新代码会读不存在的列）。

#### 执行记录（2026-10-26，手动 psql 执行）

| 步骤 | 结果 |
| --- | --- |
| 1. 只读预检 | `schema_migrations` 最新仍为 `017_trade_plans.sql`；`screen_runs`、`screen_results` 不存在，`pool_tiers` 无 `source` 列、共 8 行；`public` 表数 32；`filings` 为 `America/New_York 20:30`（周一至周五，下次 2026-10-27 08:30 +0800） |
| 2. 全库备份 | `.local/us-workbench/backups/investment_assistant-before-023-20261026-101340.dump`（4,235,781 字节，sha256 `dae881b7e2e0e263363a0934985cb079347e602012e73d4f2f6a2197d5515480`）；`pg_restore --list` 可读，32 张表与线上一致 |
| 3. 执行 | 用户在终端手动执行（10:13 备份之后、10:25 核对之前），`psql --single-transaction -v ON_ERROR_STOP=1 -f migrations/023_screen_and_beijing_jobs.sql`；`schema_migrations` 仍只到 `017` |
| 4. 验证 | `screen_runs`、`screen_results` 已建（各 0 行），索引 `idx_screen_runs_session`、`idx_screen_results_ticker` 在；`pool_tiers.source` 为 `text NOT NULL DEFAULT 'watchlist'`，CHECK `pool_tiers_source_check` 在，8 行旧数据全部为 `watchlist`；`filings` 为 `Asia/Shanghai 09:30`（周一至周五），`next_run_at` = 2026-10-27 09:30 +0800（周二，当天 09:30 已过）；`workbench`（06:30 周二至周六）与 `workbench_review`（08:00 每天）未变；`public` 表数 32 → 34 |
| 5. 重启服务 | 重启前进程 pid 1196 启动于 2026-10-25 18:04（旧代码，`GET /api/workbench/screen` 为 404），无运行中任务；10:28:30 +0800 `launchctl kickstart -k`，新进程 pid 42156 启动于 10:29:00；`/api/health`：数据库、调度线程（轮询运行中）、SEC、Yahoo、Discord、FRED 均 up，3 项 `systemctl` 检查在 macOS 上为 down（重启前即如此，与本次无关）；`/api/workbench/screen`（`report: null`，尚无筛选记录）、`/api/workbench/today`、`/api/jobs/scheduled`、`/api/status` 均 200；`/api/jobs/scheduled` 三个任务都是 `Asia/Shanghai` 并带 `description` |

服务重启与手动验收（spec §11.2）见 [v2.2 验收记录](../../v2/roadmap/v2.2-acceptance.md)。

### 024 的真实库执行（逐步手动，每步先征得用户同意）

024 只新增一张表，旧代码照常运行；新代码在没表时也只降级。先迁移、后重启。

#### 执行记录（2026-10-27，手动 psql 执行）

| 步骤 | 结果 |
| --- | --- |
| 1. 只读预检 | `data_fetch_runs` 不存在；`public` 表数 34；`schema_migrations` 最新仍为 `017_trade_plans.sql`；`job_reports` 无 `running` 行；服务进程 pid 83648 启动于 2026-10-26 15:36（v2.3 代码提交之前，`GET /api/data/families` 为 404） |
| 2. 全库备份 | `.local/us-workbench/backups/investment_assistant-before-024-20261027-100426.dump`（5,367,773 字节，sha256 `8c8e09dec0d5139fbfd6fa24180952381a0933d66c53093a334a64dd7533c244`）；`pg_restore --list` 可读，34 张表与线上一致 |
| 3. 执行 | 10:04:57 +0800，`psql --single-transaction -v ON_ERROR_STOP=1 -f migrations/024_data_fetch_runs.sql`（`CREATE TABLE`、`CREATE INDEX`）；`schema_migrations` 仍只到 `017` |
| 4. 验证 | `data_fetch_runs` 0 行，索引 `data_fetch_runs_pkey`、`idx_data_fetch_runs_family` 在，CHECK 约束 7 条；`public` 表数 34 → 35；`trade_plans` 8、`signal_candidates` 12、`pool_tiers` 30、`job_reports` 65、`scheduled_jobs` 3，与预检相同 |
| 5. 重启服务 | 10:05:19 +0800 `launchctl kickstart -k`，新进程 pid 96706 启动于 10:05:49；`/api/health`：数据库、调度线程（轮询运行中）、Yahoo、Discord、FRED up，SEC 首次探测为代理 SSL 中断、数秒后复查 up，3 项 `systemctl` 检查在 macOS 上为 down（与本次无关）；`/api/data/families`、`/api/data/families/bars`、`/api/data/browse/bars?ticker=MU`、`/api/workbench/today`、`/api/jobs/scheduled`、`/api/status` 均 200 |

手动验收（spec §11.2）见 [v2.3 验收记录](../../v2/roadmap/v2.3-acceptance.md)。

### 025 的真实库执行（逐步手动，每步先征得用户同意）

025 只新增一张表，旧代码照常运行；新代码在没表时也只降级（`stage_status.error`）。先迁移、后重启。

#### 执行记录（2026-10-27，手动 psql 执行）

| 步骤 | 结果 |
| --- | --- |
| 1. 只读预检 | `stage_runs` 不存在；`public` 表数 35；`schema_migrations` 最新仍为 `017_trade_plans.sql`；`job_reports` 无 `running` 行；服务进程 pid 6694 启动于 2026-10-27 10:47（v2.4 代码提交之前） |
| 2. 全库备份 | `.local/us-workbench/backups/investment_assistant-before-025-20261027-175527.dump`（5,372,345 字节，sha256 `1c46d0030a78bb0455add9f7277f38649224e2f0adef93e1c52b982533465f97`）；`pg_restore --list` 可读，35 张表与线上一致 |
| 3. 执行 | 17:55:36 +0800，`psql --single-transaction -v ON_ERROR_STOP=1 -f migrations/025_stage_runs.sql`（`CREATE TABLE`、`CREATE INDEX`）；`schema_migrations` 仍只到 `017` |
| 4. 验证 | `stage_runs` 0 行，索引 `stage_runs_pkey`、`stage_runs_run_id_stage_key`、`idx_stage_runs_session` 在，CHECK 约束 9 条；`public` 表数 35 → 36；`trade_plans` 8、`signal_candidates` 12、`job_reports` 65、`data_fetch_runs` 7、`scheduled_jobs` 3，与预检相同 |
| 5. 重启服务 | 17:55:42 +0800 `launchctl kickstart -k`，新进程 pid 97239 启动于 17:56:12；`/api/health`：数据库、调度线程（轮询运行中）、SEC、Discord、FRED up，Yahoo 首次探测为代理 SSL 中断、复查 up，3 项 `systemctl` 检查在 macOS 上为 down（与本次无关）；`/api/workbench/today`、`/api/workbench/stage-runs?session=2026-10-26`（`stage_runs_ready: true`）、`/api/data/families`、`/api/jobs/scheduled`、`/api/status` 均 200 |

### 026 的真实库执行（逐步手动，用户 2026-10-28 授权执行 v2.5 plan Task 14）

026 只新增表、列与放宽约束，对旧代码无害；新代码在缺表时降级为 `stages-1`。与 025 不同，**必须先迁移、后重启**（spec D19）。

#### 执行记录（2026-10-28，手动 psql 执行）

| 步骤 | 结果 |
| --- | --- |
| 1. 只读预检 | 16:30 +0800：`agent_plan_versions`、`plan_reviews`、`user_inputs` 都不存在，`signal_decisions` 无 `agent_plan_id` / `review_view`；`public` 表数 36；`job_reports` 无 `running` 行；服务进程 pid 97239 启动于 2026-10-27 17:56（v2.4 代码）；行数 `trade_plans` 9、`signal_candidates` 15、`agent_runs` 8、`agent_tool_calls` 72、`signal_decisions` 4、`stage_runs` 14、`job_reports` 69 |
| 2. 全库备份 | `.local/us-workbench/backups/investment_assistant-before-026-20261028-163044.dump`（5,582,037 字节，sha256 `e555371b5306ceec709b0fbb50920683186be8d1382ddf212ef7356118f3babf`）；`pg_restore --list` 可读，36 张表与线上一致 |
| 3. 执行 | 16:30:49 +0800，`psql --single-transaction -v ON_ERROR_STOP=1 -f migrations/026_plan_timeline.sql`（3 个 `CREATE TABLE`、4 个 `CREATE INDEX`、12 个 `ALTER TABLE`、3 个 `DO` 块、1 个 `DROP INDEX`）；三条 `NOTICE` 是首次执行时 `DROP CONSTRAINT IF EXISTS` 找不到具名约束，属预期；`schema_migrations` 仍只到 `017` |
| 4. 验证 | 三张新表各 0 行；`signal_decisions.agent_plan_id`（`uuid`）、`review_view`（`jsonb`）在；`agent_runs_mode_check` 允许 `propose`、`interpret`、`review`、`revise`，`agent_runs_mode_plan_check`、`agent_runs_interpret_no_pass_check` 与 spec §6.4 逐字一致；`agent_tool_calls_phase_check` 允许 `review`；`stage_runs_stage_check` 为 8 个阶段；`idx_trade_plans_agent_unique` 只管 `plan_version = 'agent-1'`；`public` 表数 36 → 39；旧表行数与预检相同 |
| 5. 重启服务 | 16:31:08 +0800 `launchctl kickstart -k`，新进程 pid 8923 启动于 16:31:38；`/api/health`：数据库、调度线程（轮询运行中）、Filings 存储、Discord、FRED up，SEC 与 Yahoo 经代理时有 SSL 中断（复查时交替 up / down，与 v2.4 验收日相同），3 项 `systemctl` 检查在 macOS 上为 down（与本次无关）；`/api/workbench/today`（`timeline_ready: true`）、`/api/jobs/scheduled`、`/api/status`、`/api/workbench/plan-reviews`、`/api/workbench/chains?ticker=QCOM`、`/api/workbench/user-inputs?ticker=QCOM` 均 200 |

回滚：`pg_restore --clean -d "$INVESTMENT_ASSISTANT_DATABASE_URL" <上面的 dump>`，再重启到 v2.4 代码。

### 027 的真实库执行（逐步手动，每一步单独授权）

027 只新增表并放宽三处约束，对 v2.6 代码无害；v2.7 代码在缺表时降级：批处理按 `stages-2` 记 8 行（没有 `retro` 行，`summary.errors` 有 `growth: migration_027_missing`）、`get_knowledge` 返回错误信封、新接口 503「迁移 027 未执行」、`today` / 链视图的 `knowledge_refs` 为空列表。与 026 一样**必须先迁移、后重启**（spec D29）：

1. **只读预检**：十一张表都不存在（`to_regclass` 为 null）；`job_reports` 没有 `running` 行；记下 `public` 表数与 `agent_runs`、`stage_runs` 的行数。
2. **全库备份**：`pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/us-workbench/backups/investment_assistant-before-027-<时间戳>.dump`，`shasum -a 256` 记下，`pg_restore --list` 确认可读。
3. **执行**：`psql "$INVESTMENT_ASSISTANT_DATABASE_URL" --single-transaction -v ON_ERROR_STOP=1 -f migrations/027_growth_loop.sql`；首次执行时 `DROP CONSTRAINT IF EXISTS` 找不到具名约束的 `NOTICE` 属预期；`schema_migrations` 仍只到 `017`。
4. **验证**：十一张新表各 0 行；`agent_runs_mode_check` 含 `retro`、`discuss`，`agent_runs_mode_plan_check`、`agent_runs_interpret_no_pass_check` 不变；`agent_tool_calls_phase_check` 含 `retro`、`discuss`；`stage_runs_stage_check` 为 9 个阶段；`public` 表数 +11；旧表行数与预检相同。
5. **重启服务**（[本机服务](local-service.md)）：新进程起来后手动跑一次批处理，`stage_runs` 该 `run_id` 有 9 行；`python -m investment_assistant.review.retro_cards check --since <首次批处理交易日 S 之前的第 4 个交易日>`（即 S−4，`retro.window_start(S)`：首次批处理只检测 S−4 到 S，起点再早会把窗口外的旧结束事件当成「缺卡」；要核对更早的事件，先 `retro_cards detect --since <日期>` 补卡再核对） 与 `python -m investment_assistant.review.knowledge.my_knowledge check-cutoff --since <上线日>` 通过。

回滚：`pg_restore --clean -d "$INVESTMENT_ASSISTANT_DATABASE_URL" <上面的 dump>`，再重启到 v2.6 代码。执行记录写进 `docs/roadmap/v2.7-acceptance.md` 的「迁移 027 执行记录」一节。

2026-10-29 已在真实库执行（13:39 备份、执行，13:40 重启），记录见 [v2.7 验收记录](../../v2/roadmap/v2.7-acceptance.md)。

### 028 的真实库执行（逐步手动，每一步单独授权）

028 改了调度行和 `stage_runs` 的唯一键，新旧代码混跑会产出无法守护的证据，所以**先迁移、后重启，两步之间只差一次重启**：

1. **确认状态**：当前库已到 027（`repository.growth_ready` 为真），服务仍在 v2.7 代码上运行。
2. **全库备份**：`pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/us-workbench/backups/investment_assistant-before-028-<时间戳>.dump`，`shasum -a 256` 记下，`pg_restore --list` 确认可读。**提醒**：028 之后库里有 `agent_connections`，其中的 ChatGPT 访问 / 刷新令牌是**明文**（与 `.env` 同一安全级别，决定 D29），所以之后的 `pg_dump` 备份文件同样含令牌——备份放 `.local/`（不入库），不要上传或共享。
3. **执行**：`psql "$INVESTMENT_ASSISTANT_DATABASE_URL" --single-transaction -v ON_ERROR_STOP=1 -f migrations/028_daily_workflow.sql`；首次执行时 `DROP CONSTRAINT IF EXISTS` 找不到具名约束的 `NOTICE` 属预期。
4. **核对**：三张新表存在，`stage_runs` 的 `attempt` 列与新约束在位，`scheduled_jobs` 只剩 `daily`（及其它非本版任务）且 `enabled` / `next_run_at` 合理。
5. **立即重启服务**到 v2.8 代码。

回滚：`pg_restore --clean -d "$INVESTMENT_ASSISTANT_DATABASE_URL" <上面的 dump>`，再重启到 v2.7 代码（回滚会丢掉 028 之后的所有写入，包括令牌）。执行记录写进 `docs/roadmap/v2.8-acceptance.md` 的「迁移 028 执行记录」一节。

#### 执行记录（2026-10-30，手动 psql 执行）

| 步骤 | 结果 |
| --- | --- |
| 1. 确认状态 | 09:36 +0800：`review_cards` 在（027 已执行），`agent_connections` 不存在；当天三个旧任务都已结束（`workbench` 06:30–06:47、`workbench_review` 08:00、`filings` 09:30–09:30:51，均 `success`），没有运行中的任务；服务进程 pid 16874（v2.7 代码）；`public` 表数 50，`job_reports` 77 行，`stage_runs` 48 行 |
| 2. 全库备份 | `.local/us-workbench/backups/investment_assistant-before-028-20261030-093702.dump`（6,793,707 字节，sha256 `09fde910f1e2c6853b2b49e8fb2490987a8d9d944db05365dae6f32c4a83f6f3`）；`pg_restore --list` 可读，50 张表与线上一致 |
| 3. 执行 | 09:37:12 +0800，`psql --single-transaction -v ON_ERROR_STOP=1 -f migrations/028_daily_workflow.sql`，退出码 0（12 个 `ALTER TABLE`、1 个 `DO` 块、3 个 `CREATE TABLE`、3 个 `CREATE INDEX`、`INSERT 0 1`、`DELETE 3`）；四条 `NOTICE` 是首次执行时 `DROP CONSTRAINT IF EXISTS` 找不到具名约束，属预期 |
| 4. 核对 | `scheduled_jobs` 只剩 `daily`：`11:30`、`2-6`、`Asia/Shanghai`、`enabled = true`（沿用原 `workbench` 行）、`next_run_at = 2026-10-30 11:30 +08`；`stage_runs` 有 `stage_runs_attempt_check`、`stage_runs_job_check`（`workbench`、`daily`）、`stage_runs_stage_check`（十个阶段）、`stage_runs_run_stage_attempt_key`，旧唯一键 `(run_id, stage)` 已删，48 行旧行全部 `attempt = 1`；`agent_connections`、`agent_connection_events`、`agent_attempt_resets` 各 0 行，`idx_job_reports_run_id` 在；`repository.daily_ready` 为真；`public` 表数 50 → 53，`job_reports`、`stage_runs` 行数不变 |
| 5. `.env` 与 plist | `.env` 删旧模型层的密钥变量（文件里本无 `WORKBENCH_AGENT_BASE_URL`、`WORKBENCH_AGENT_MODEL`），加 `WORKBENCH_AGENT_PROVIDER=chatgpt`；改前的 `.env` 另存于 `.local/us-workbench/backups/`（权限 600，含密钥，不入库）。LaunchAgent plist 的 `EnvironmentVariables` 只有代理变量与 `PATH`，没有这三个键，plist 未改 |
| 6. 重启服务 | 09:37:41 +0800 `launchctl kickstart -k`，新进程 pid 22589 启动于 09:38:11（v2.8 代码，`main@2e0bff2`）；`web/dist` 按 `main@2e0bff2` 重新构建（09:38）；`/api/health`：数据库、调度线程（轮询运行中）、Filings、SEC、Yahoo、Discord、FRED 均 up，3 项 `systemctl` 检查在 macOS 上为 down（与本版无关）；`/api/jobs/scheduled` 只有 `daily`（下次 2026-10-30 11:30 +08）与只手动的 `sec_backfill`；`/api/settings/agent-connection` 为 `disconnected`、`provider_setting = chatgpt`；`/api/workbench/today`、`/api/status`、`/api/jobs/reports?task=daily`、`/api/data/families` 均 200 |

**测试库**：`tests/conftest.WORKBENCH_MIGRATIONS` 已含 028（v2.8 收尾时加入），`tests/_daily_db.py` 的 `daily_db` 直接用这个 schema。


### 029 的真实库执行（逐步手动，每一步单独授权）

029 给 `trades` 与 `trade_plans` 加列、换掉一条价位约束并新建三张表；新代码在 029 之前拒绝运行 `daily`，所以**先迁移、后重启，两步之间只差一次重启**，并排在 v2.8 的手动验收（手动运行 `daily`、失败续跑演练）完成之后（spec D37）：

1. **确认状态**：当前库已到 028（`repository.daily_ready` 为真），服务在 v2.8 代码上运行，没有运行中的 `daily`。
2. **全库备份**：`pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/us-workbench/backups/investment_assistant-before-029-<时间戳>.dump`，`shasum -a 256` 记下，`pg_restore --list` 确认可读。备份含 `agent_connections` 里的明文令牌，放 `.local/`（不入库），不要上传或共享。
3. **执行**：`psql "$INVESTMENT_ASSISTANT_DATABASE_URL" --single-transaction -v ON_ERROR_STOP=1 -f migrations/029_executable_plans.sql`；首次执行时 `DROP CONSTRAINT IF EXISTS` 找不到具名约束的 `NOTICE` 属预期。
4. **核对**：`repository.executable_ready` 为真；`trades` 有 `plan_id` 与 `trades_link_one_check`；`trade_plans` 有 `entry_type`、`max_hold_sessions` 与新的 `trade_plans_levels_check`，旧行两列全为空；三张新表各 0 行；`plan_reviews` 的 `decided_by` 约束已放宽；旧表行数不变。
5. **重启服务**到 v2.9 代码，并核对 `web/dist` 是收尾 Task 之后构建的（`operations/local-service.md`）。

回滚：`pg_restore --clean -d "$INVESTMENT_ASSISTANT_DATABASE_URL" <上面的 dump>`，再重启到 v2.8 代码（回滚会丢掉 029 之后的所有写入，包括成交与备注）。执行记录写进 `docs/roadmap/v2.9-acceptance.md`（验收开始时新建）。

#### 执行记录（2026-10-30，手动 psql 执行）

| 步骤 | 结果 |
| --- | --- |
| 1. 确认状态 | 20:41 +0800：`agent_connections` 在（028 已执行），`chain_retriggers` 不存在；没有运行中的任务（最近一次是 11:30 的定时 `daily`，11:42 结束）；服务进程 pid 29512，10:33 启动（v2.8 代码，早于 v2.9 的第一个提交）；`public` 表数 53。v2.8 的手动 `daily` 与失败续跑演练已于同日上午完成（D37）。上线前只读核查见 [v2.9 验收记录](../../v2/roadmap/v2.9-acceptance.md) 第 1 节 |
| 2. 全库备份 | 20:42:02 +0800，`.local/us-workbench/backups/investment_assistant-before-029-20261030-204202.dump`（6,995,224 字节，sha256 `52db024683502ea558c6a54d488b4f40cbfa26c1431ba5639f7d20471703bd43`）；`pg_restore --list` 可读，53 张表与线上一致 |
| 3. 执行 | 20:42:17 +0800，`psql --single-transaction -v ON_ERROR_STOP=1 -f migrations/029_executable_plans.sql`，退出码 0（15 个 `ALTER TABLE`、2 个 `DO` 块、3 个 `CREATE TABLE`、3 个 `CREATE INDEX`）；六条 `NOTICE` 都是首次执行时 `DROP CONSTRAINT IF EXISTS` 找不到具名约束，属预期 |
| 4. 核对 | `repository.executable_ready` 与 `daily_ready` 为真；`trades` 有 `plan_id` 与 `trades_link_one_check`；`trade_plans` 有 `entry_type`、`max_hold_sessions`、`trade_plans_entry_type_check`、`trade_plans_max_hold_check`、`trade_plans_exec_fields_check` 与新的 `trade_plans_levels_check`（017 的旧价位约束已删，只剩这一条）；17 行旧计划两列全为空；`plan_reviews_agent_run_check` 允许 `decided_by = 'host'`；`chain_retriggers`、`holding_status`、`plan_notes` 各 0 行；`public` 表数 53 → 56；`trades` 0、`trade_plans` 17、`plan_reviews` 2、`signal_decisions` 4、`agent_plan_versions` 3、`job_reports` 84、`stage_runs` 105、`agent_runs` 23，与执行前一致 |
| 5. 重启服务 | `web/dist` 原是 18:55 的构建，早于发布提交 `c370103`（19:09），所以在 `main@676842b` 重新构建（20:42:43）；20:42:48 `launchctl kickstart -k`，新进程 pid 92196 启动于 20:43:18（v2.9 代码）。`/api/health` 与 v2.8 时一致：数据库、调度线程、Filings、SEC、Yahoo、Discord、FRED 均 up，3 项 `systemctl` 检查在 macOS 上为 down。`/api/jobs/scheduled` 只有 `daily`（下次 2026-10-31 11:30 +08）；`/api/settings/agent-connection` 为 `connected`（`gpt-6-astra`）；`/api/workbench/today`、`plan-table`、`holding-status`、`instruments/FER/plan-history`、`trades/linkable-plans`、`/api/data/families` 均 200；`POST /api/workbench/decisions` 返回 410 `decisions_retired`。`.env` 与 LaunchAgent plist 未改（本版无配置变化） |

**测试库**：`tests/conftest.WORKBENCH_MIGRATIONS` 已含 029。

### 030 的真实库执行（逐步手动，每一步单独授权；2026-11-01 已执行）

030 建六张新表、给四张账本表加 `account_id`（默认真实账户）并换掉 `holding_status` 的唯一键，还带本项目的第一行种子（默认真实账户）；v2.11 代码在 030 之前拒绝运行 `daily`、`/api/accounts/*` 返回 503，所以**先迁移、后重启，两步之间只差一次重启**（spec D22），排在 v2.10 的手动验收完成之后：

1. **确认状态**：当前库已到 029（`repository.executable_ready` 为真），服务在 v2.10 代码上运行，没有运行中的 `daily`。
2. **全库备份**：`pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/us-workbench/backups/investment_assistant-before-030-<时间戳>.dump`，`shasum -a 256` 记下，`pg_restore --list` 确认可读。备份含 `agent_connections` 里的明文令牌，放 `.local/`（不入库），不要上传或共享。
3. **执行**：`psql "$INVESTMENT_ASSISTANT_DATABASE_URL" --single-transaction -v ON_ERROR_STOP=1 -f migrations/030_accounts.sql`；首次执行时 `DROP CONSTRAINT IF EXISTS` 找不到具名约束的 `NOTICE` 属预期。
4. **核对**：`repository.accounts_ready` 为真；`accounts` 恰一行（默认真实账户，初始现金与开户日为空）；`trades` 有 `account_id`、`recorded_by`、`detail`，旧行 `account_id` 全为真实账户、`recorded_by` 全为 `user`；`holding_status` 的唯一键是 `(account_id, ticker, session)`；`agent_runs_portfolio_ticker_check`、放宽后的 `agent_runs_mode_check`（含 `portfolio`）、`agent_tool_calls_phase_check`（含 `portfolio`）、`stage_runs_stage_check`（11 个阶段，含 `accounts`）都在；六张新表除 `accounts` 外各 0 行；旧表行数不变。
5. **重启服务**到 v2.11 代码，并核对 `web/dist` 是收尾 Task 之后构建的（[本机服务](local-service.md)）。

回滚：`pg_restore --clean -d "$INVESTMENT_ASSISTANT_DATABASE_URL" <上面的 dump>`，再重启到 v2.10 代码（回滚会丢掉 030 之后的所有写入）。执行记录写进 `docs/roadmap/v2.11-acceptance.md`（验收开始时新建）。

#### 执行记录（2026-11-01，手动 psql 执行）

10:06:51 +0800 全库备份 `.local/us-workbench/backups/investment_assistant-before-030-20261101-100649.dump`（7,882,416 字节，sha256 `2b19b706…2b01`，`pg_restore --list` 可读，56 张表）；10:06:57 单事务执行，退出码 0，七条 `NOTICE` 属预期；核对全部通过（`accounts` 一行、四列默认值、`holding_status` 新唯一键、三处放宽、`paper_orders` 约束与索引，`public` 表数 56 → 62，旧表行数不变）；10:07 在 `main@d32a9a3` 重建 `web/dist`，10:08:06 重启到 v2.11 代码。逐项结果见 [v2.11 验收记录](../../v2/roadmap/v2.11-acceptance.md) 第 2、3 节。

**测试库**：`tests/conftest.WORKBENCH_MIGRATIONS` 已含 030（v2.11 Task 1 加入）；`tests/_daily_db.py::daily_db` 在此基础上执行 031，031 专项测试则从 001–030 建独立 schema。

### 031 的真实库执行（逐步单独授权；2026-11-03 已执行）

本节是执行前写下的步骤，031、roadmap 导入与重启已于 2026-11-03 在真实库完成，逐项记录见 [v2.12–v2.15 验收记录](../../v2/roadmap/v2.12-v2.15-acceptance.md) §1–§4 与 §6。当时整版代码已就绪（`stages-6` / `daily-3`、十三个节点、`agent-portfolio-2`、研究 / 路线 / 功能开关三页和 `/api/research`、`/api/roadmap`、`/api/settings/features` 等入口都在），但真实库还没有执行 031 和导入。当时的顺序是 **备份 → 031 → roadmap import → 重建 `web/dist` → 重启**：

1. **只读预检**：确认 030 就绪、没有运行中的 daily；记录旧表行数，核对历史 `price_bars.source` / `earnings_dates.source` 满足上表枚举。031 增加这两条 CHECK，不自动修正历史来源。
2. **全库备份**：`pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/us-workbench/backups/investment_assistant-before-031-<时间戳>.dump`；保存 SHA-256，`pg_restore --list` 确认可读。备份含明文 Agent 令牌，留在 `.local/`，不上传、不共享。
3. **单事务执行**：`psql "$INVESTMENT_ASSISTANT_DATABASE_URL" --single-transaction -v ON_ERROR_STOP=1 -f migrations/031_five_layers.sql`。旧 CHECK 按定义删除后以具名约束重建；首次执行的 `DROP CONSTRAINT IF EXISTS` 缺失 NOTICE 属预期。
4. **核对并导入**：`core.schema.five_layers_ready` 为真；十二张新表在导入前各 0 行、旧表行数不变，行业索引在位。B 方案保留 `agent_runs_mode_plan_check`、`agent_plan_versions.origin`、`agent_attempt_resets.mode`，研究不创建交易链。再运行 `python -m investment_assistant.optimize.roadmap import --dir config/roadmap`（`--dir` 必填；输出每个文件的 `{inserted, skipped}`），预期首次导入 `goals` 1、`versions` 17、`decisions` 124、`evidence` 11 全部为 inserted；立刻再跑一次，四项应全部为 skipped、0 条 inserted（同键同内容跳过，不同内容报冲突且整次不写入）。再核对导入记录与原文，页面条数与 `export` 导出一致。
5. **重建前端并重启**：本版新增研究、路线、功能开关三页，必须先 `cd web && npm run build` 重建 `web/dist`，并核对构建时间晚于发布提交（漏了这一步会重启到旧前端，三页都没有）；再单独授权重启到整版代码（[本机服务](local-service.md)），确认 daily 的 031 门通过，再按发布验收步骤操作；这里不提前触发任务或通知。

八张只追加表不得 UPDATE / DELETE。`data_requests` 只能从 queued 结算一次；后续只可为 fetched 且 rows>0 的行补空的 `rerun_run_id`。`roadmap_proposals` 仅从 proposed 决定一次；`portfolio_checks` 仅当 commentary 为 NULL 时补一次评论与 pm_run_id，不改硬结果。按 D51，`research_requests` 可多次合法转移，但每次必须匹配期望前态；`research_versions` 仍只追加。

031 未就绪时，run 返回 error；resume / 手动 ensure_ready 抛 `migration_031_missing`（HTTP 503），三者都尝试追加一条 error 报告。ensure_ready 只是预检，不发送失败通知；实际 run / resume 沿用失败通知路径。数据库不可写时只能记录日志，不保证报告入库。

证据计账：`data_fetch_runs.detail.targets` 仍最多保留 600 个目标；`detail.source_counts` 在截断前按每个目标的**最终成功结果**统计来源（重试 / 覆盖只算最后一次，失败备源不计成功）。`source_counts_complete` 仅在全部成功目标都有非空来源时为 true；旧调用未提供来源时不猜成主源。备源 SQL 的 `backup_used` 只计 stooq / nasdaq 成功目标；新记录优先用全量来源汇总，旧记录只用仍保留的成功来源证据。`backup_incomplete_runs` 按族计来源证据不完整的运行数（每次运行最多一次）：旧截断记录或成功来源覆盖不足时，`backup_used` 只能解释为已知下界，不能把零称作「没有用过备源」。不回填历史证据，也不据此启用任何备源适配器。

roadmap 待验收天数按版本顺序中的**当前连续 pending 时期**计算，同状态修正文案不会重置起点；离开 `user_acceptance_pending` 后再进入才重新起算。仍返回最新版本字段，严格超过 30 天才进入默认逾期证据（保留小数天）。

回滚须另行授权：停服务、按本页恢复备份，再重启到兼容的旧代码；恢复会丢掉备份后的所有写入（包括开关、研究与 roadmap 记录）。

### 033 的真实库执行（用户 2026-11-06 授权；当日已执行）

**状态：已在真实库执行。** 下面是执行步骤，执行记录在本节末尾。

**删表保护**：`migrate` 在 `033_drop_v2_tables.sql` 待执行、且它要删的表里至少有一张存在并且有行时，会拒绝执行并退出，一条迁移都不应用（包括排在 033 前后的其他待执行迁移）；设置环境变量 `INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES=1` 才确认执行。空库、全新建库（那些表不存在或都是空的）不受影响，不需要这个变量。注意迁移 007、008、013、016、020、028、030 会往 `scheduled_jobs`、`notify_settings`、`accounts` 里写入种子行，所以任何已经应用到 032 的库（哪怕没有业务数据）都会被拒绝，需要带上这个变量。所以在完成 `pg_dump` 并得到授权之前，对真实库运行 `migrate` 会被拒绝，这是预期行为。**033 没执行之前，034 及以后的迁移也无法对真实库执行**（整个 `migrate` 被拒），后续步骤若需要新迁移，要先完成 033 的备份与授权。

**影响**：033 删除 57 张 v2 业务表和 LangGraph 的四张检查点表，其中有 `agent_connections`（含旧的 ChatGPT OAuth 登录态与令牌）和账户、成交、计划、复盘等全部 v2 数据。**执行后不可恢复，只能从备份还原。** 保留的表有 19 张：11 张事实表（日线、资讯与资讯标的、申报、财报日、宏观、行业归类、美股基本面观察与采集状态、拉取记录、关注列表）、`feature_flag_changes`（`core.features.current` 仍读它）和七张 `v3_` 表。完整清单以 [`migrations/033_drop_v2_tables.sql`](../../../../backend/migrations/033_drop_v2_tables.sql) 的 `DROP TABLE` 语句和 ``tests/test_migration_033.py``（Python 测试，已随 Python 删除） 的 `DROPPED`、`KEPT_FACT_TABLES` 为准。

1. **只读预检**：确认没有正在跑的 `facts run`；`schema_migrations` 最新一条是 `032_v3_agent_first.sql`；记下保留表的行数，执行后对照。

   ```bash
   psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -Atc "SELECT max(filename) FROM schema_migrations"
   for t in price_bars news_items news_item_tickers filings earnings_dates macro_observations sector_classifications \
            us_research_observations us_research_collection_state data_fetch_runs watchlist_items feature_flag_changes \
            v3_runs v3_candidates v3_verdicts v3_plans v3_trades v3_equity v3_tool_calls; do
     psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -Atc "SELECT '$t', count(*) FROM $t"
   done
   ```

2. **全库备份**（照 032 的先例放 `.local/v3/`）：

   ```bash
   pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/v3/backup-before-033.dump
   shasum -a 256 .local/v3/backup-before-033.dump
   pg_restore --list .local/v3/backup-before-033.dump | head
   ```

   备份含 `agent_connections` 里的明文令牌，留在 `.local/`（不入库），不要上传或共享。

3. **执行**（照 032 的先例走 `migrate` 入口；它只会应用 033，并记入 `schema_migrations`）：

   ```bash
   INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES=1 INVESTMENT_ASSISTANT_DATABASE_URL=... .venv/bin/python -m investment_assistant.migrate
   ```

   不带 `INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES=1` 时，真实库上会被删表保护拒绝。预期输出 `{"applied": ["033_drop_v2_tables.sql"], "count": 1}`。迁移文件自带 `BEGIN` / `COMMIT`，整个迁移是一个事务；失败会整体回滚。

4. **核对**：被删的表用 `to_regclass` 逐张查，应全部为空（表已不存在）；保留的表都在，行数与预检一致。

   ```bash
   for t in $(sed -n 's/^DROP TABLE IF EXISTS \([a-z_0-9]*\);$/\1/p' migrations/033_drop_v2_tables.sql); do
     psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -Atc "SELECT '$t', to_regclass('$t')"
   done
   ```

   再重复第 1 步里的行数循环，与预检逐张对照；最后 `.venv/bin/python -m investment_assistant.facts show` 应照常打印最新草稿。

回滚：`pg_restore --clean --if-exists -d "$INVESTMENT_ASSISTANT_DATABASE_URL" .local/v3/backup-before-033.dump`（会丢掉备份之后的所有写入，包括之后的 `facts run` 记录）。执行后把结果（备份大小与 sha256、`applied` 输出、核对结论）补记到本节。

### 034 的真实库执行（用户 2026-11-07 授权；当日已执行）

033 已执行，追踪表与物理 schema 一致，`migrate` 入口可用；034 只新建对象与放宽约束，不动任何旧行。步骤（每一步都需用户单独授权，v3.1 spec §15 第 2 步）：

1. **只读预检**：确认没有正在跑的 `facts run` 或 `daily run`；`schema_migrations` 最新一条是 `033_drop_v2_tables.sql`；记下 `v3_plans`、`v3_runs` 的行数（真实库预计为空，见 spec §13），执行后对照。
2. **全库备份**（照 033 的先例放 `.local/v3/`）：

   ```bash
   pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/v3/backup-before-034.dump
   shasum -a 256 .local/v3/backup-before-034.dump
   pg_restore --list .local/v3/backup-before-034.dump | head
   ```

3. **执行**（走 `migrate` 入口，只会应用 034；迁移文件自带 `BEGIN` / `COMMIT`，失败整体回滚）：

   ```bash
   INVESTMENT_ASSISTANT_DATABASE_URL=... .venv/bin/python -m investment_assistant.migrate
   ```

   预期输出 `{"applied": ["034_v3_1_plan_line.sql"], "count": 1}`。真实库已过 033，不会被删表保护拦。
4. **核对**：八张新表各 0 行；`v3_plans` 有 034 的新列与 `uq_v3_plans_one_active_per_ticker`；`v3_runs` 有 `dropped`；旧表行数与预检一致；`.venv/bin/python -m investment_assistant.facts show` 照常。

回滚：`pg_restore --clean --if-exists -d "$INVESTMENT_ASSISTANT_DATABASE_URL" .local/v3/backup-before-034.dump`。执行后把结果补记到本节。**不要手工重跑 034**（见迁移清单 034 行的 M4 注意）。

**034 执行记录（2026-11-07，真实库，PostgreSQL 17.10）：**

- 预检：没有正在运行的 `facts run` / `daily run`，库上没有其他活跃连接；`schema_migrations` 33 行、最新一条为 `033_drop_v2_tables.sql`。行数：`price_bars` 37410、`news_items` 4124、`news_item_tickers` 4737、`filings` 72、`earnings_dates` 191、`macro_observations` 188、`sector_classifications` 102、`us_research_observations` 75858、`us_research_collection_state` 24、`data_fetch_runs` 229、`watchlist_items` 8、`feature_flag_changes` 2、`v3_runs` 7、`v3_candidates` 80、`v3_tool_calls` 7，`v3_plans` / `v3_verdicts` / `v3_trades` / `v3_equity` 为 0。
- 备份：`.local/v3/backup-before-034.dump`，11,723,164 字节，sha256 `85d1b4fe81aa46df7a119520c17b655c3f0117b8149e92cf7886afcba9f1106a`，`pg_restore --list` 含 20 张表的数据；文件权限 600。
- 执行：`migrate` 输出 `{"applied": ["034_v3_1_plan_line.sql"], "count": 1}`。
- 核对：八张新表（`v3_plan_events`、`v3_holding_reviews`、`v3_cash_flows`、`v3_voids`、`v3_briefs`、`v3_chats`、`v3_chat_messages`、`v3_settings`）各 0 行；`v3_plans` 的 14 个新列、`uq_v3_plans_one_active_per_ticker`、`v3_plans_levels_check` 都在；`v3_runs` 有 `dropped`；旧表行数与预检逐张一致，`schema_migrations` 为 34 行；`facts show` 退出码 0。

### 035 的真实库执行（v3.2 spec §13 第 1 步；2026-11-09 经用户授权已执行）

034 已执行、追踪表与物理 schema 一致，`migrate` 入口可用；035 只新建对象（两张表、两个索引、三列），不动任何旧行，新旧代码混跑无冲突。步骤：

1. **只读预检**：确认没有正在跑的 `facts run` 或 `daily run`；`schema_migrations` 最新一条是 `034_v3_1_plan_line.sql`；记下 `v3_research`、`v3_research_events` 应不存在（`to_regclass` 为 null）、`v3_plans` / `v3_briefs` 的行数，执行后对照。
2. **全库备份**（照 034 的先例放 `.local/v3/`）：

   ```bash
   pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/v3/backup-before-035.dump
   shasum -a 256 .local/v3/backup-before-035.dump
   pg_restore --list .local/v3/backup-before-035.dump | head
   ```

3. **执行**（走 `migrate` 入口，只会应用 035；迁移文件是一个事务，失败整体回滚）：

   ```bash
   INVESTMENT_ASSISTANT_DATABASE_URL=... .venv/bin/python -m investment_assistant.migrate
   ```

   预期输出 `{"applied": ["035_v3_2_research_and_retro.sql"], "count": 1}`。
4. **核对**：`v3_research` / `v3_research_events` 各 0 行，`uq_v3_research_one_watching_per_ticker` 与状态 CHECK 在；`v3_plans.research_id`、`v3_briefs.weekly_md` / `pushed_weekly_at` 列在；旧表行数与预检一致；`.venv/bin/python -m investment_assistant.facts show` 照常。

回滚：`pg_restore --clean --if-exists -d "$INVESTMENT_ASSISTANT_DATABASE_URL" .local/v3/backup-before-035.dump`（会丢掉备份之后的所有写入）。执行后把结果（备份大小与 sha256、`applied` 输出、核对结论）补记到本节。

**执行记录（2026-11-09，真实库，PostgreSQL 17.10）：**

- 预检：没有正在运行的 `facts` / `daily` 进程；`schema_migrations` 34 行、最新一条 `034_v3_1_plan_line.sql`；`v3_research` / `v3_research_events` 的 `to_regclass` 为 null；28 张表逐张记下行数（`v3_plans` 4、`v3_briefs` 1、`v3_trades` 1、`v3_plan_events` 8、`v3_runs` 8、`v3_candidates` 100、`price_bars` 38115 等）。
- 备份：`.local/v3/backup-before-035.dump`，12,513,125 字节，sha256 `324a1e5fe0319d411e9dee9bd317a77264921a4620f27f65ed108faf1ba444c8`，`pg_restore --list` 含 28 张表的数据；文件权限 600。
- 执行：`migrate` 输出 `{"applied": ["035_v3_2_research_and_retro.sql"], "count": 1}`；重跑输出 `{"applied": [], "count": 0}`。
- 核对：`v3_research`、`v3_research_events` 各 0 行；索引 `uq_v3_research_one_watching_per_ticker`、`idx_v3_research_status`、`uq_v3_research_events_host_once`、`idx_v3_research_events_session` 与 CHECK `v3_research_status_check` / `origin_check` / `verdict_check` 都在；`v3_plans.research_id`、`v3_briefs.weekly_md` / `pushed_weekly_at` 列在；其余 28 张表行数与预检逐张一致，`schema_migrations` 为 35 行；`facts show` 退出码 0。

**执行记录（2026-11-06，真实库，PostgreSQL 17.10）：**

- 预检：没有正在运行的 `investment_assistant` 进程；`schema_migrations` 最新一条为 `032_v3_agent_first.sql`。保留表行数：`price_bars` 37410、`news_items` 4124、`news_item_tickers` 4737、`filings` 72、`earnings_dates` 191、`macro_observations` 188、`sector_classifications` 102、`us_research_observations` 75858、`us_research_collection_state` 24、`data_fetch_runs` 229、`watchlist_items` 8、`feature_flag_changes` 2、`v3_runs` 7、`v3_candidates` 80、`v3_tool_calls` 7，`v3_verdicts` / `v3_plans` / `v3_trades` / `v3_equity` 为 0。
- 备份：`.local/v3/backup-before-033.dump`，17,581,746 字节，sha256 `a144d3463e01dba73dfe2b29b405d7e21af73f1819f700382a10a97b663b13a7`，`pg_restore --list` 含 81 张表的数据（其中有 `accounts`、`agent_connections`）；文件权限 600。
- 执行：`INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES=1 … migrate` 输出 `{"applied": ["033_drop_v2_tables.sql"], "count": 1}`；不带该变量重跑输出 `{"applied": [], "count": 0}`。
- 核对：033 删除清单中的 61 张表（57 张业务表加 4 张检查点表）用 `to_regclass` 查全部不存在；`public` 下剩 20 张表（19 张保留表加 `schema_migrations`）；19 张保留表的行数与预检逐张一致；`facts show` 照常打印 2026-11-05 的草稿（退出码 0）。

## 036 与 v3.2.1 上线四步（2026-11-09 已执行）

2026-11-09 经用户授权执行，真实库现记录到 036；执行记录在本节末尾。与 [本机服务上线步骤](local-service.md#v321-上线四步2026-11-09-已执行) 同一套顺序（spec §15），每一步分别取得用户授权。

1. **备份真实库并迁移 036**。先确认没有进行中的 daily / facts / 对话轮次；连接串由授权后的运维环境提供，不在本轮读取 `.env`。确认最新迁移为 `035_v3_2_research_and_retro.sql`、036 尚未记录，保存工具调用总数与旧列状态：

   ```bash
   mkdir -p .local/v3
   psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -X -v ON_ERROR_STOP=1 -Atc 'SELECT max(filename) FROM schema_migrations'
   psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -X -v ON_ERROR_STOP=1 -Atc 'SELECT count(*) FROM v3_tool_calls' > .local/v3/tool-calls-before-036.txt
   psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -X -v ON_ERROR_STOP=1 -c "SELECT column_name, data_type, is_nullable, column_default FROM information_schema.columns WHERE table_schema='public' AND table_name='v3_tool_calls' AND column_name IN ('result','truncated') ORDER BY column_name"
   pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/v3/backup-before-036.dump
   chmod 600 .local/v3/backup-before-036.dump
   shasum -a 256 .local/v3/backup-before-036.dump
   pg_restore --list .local/v3/backup-before-036.dump > .local/v3/backup-before-036.list
   test -s .local/v3/backup-before-036.list
   .venv/bin/python -m investment_assistant.migrate
   ```

   首次输出必须恰为 `{"applied": ["036_v3_2_1_tool_results.sql"], "count": 1}`。如果预检有其他待迁移或追踪不一致，先查明再执行。迁移只追加两列，事务失败整体回滚，不回填旧结果。迁移后在恢复写入前核对：

   ```bash
   psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -X -v ON_ERROR_STOP=1 -Atc 'SELECT max(filename) FROM schema_migrations'
   psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -X -v ON_ERROR_STOP=1 -c "SELECT column_name, data_type, is_nullable, column_default FROM information_schema.columns WHERE table_schema='public' AND table_name='v3_tool_calls' AND column_name IN ('result','truncated') ORDER BY column_name"
   psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -X -v ON_ERROR_STOP=1 -Atc 'SELECT count(*) FROM v3_tool_calls' > .local/v3/tool-calls-after-036.txt
   cmp .local/v3/tool-calls-before-036.txt .local/v3/tool-calls-after-036.txt
   psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -X -v ON_ERROR_STOP=1 -Atc 'SELECT count(*) FROM v3_tool_calls WHERE result IS NOT NULL OR truncated'
   .venv/bin/python -m investment_assistant.migrate
   ```

   两列应为 `result jsonb` 可空、`truncated boolean` 不可空且默认 false；旧行数相同、最后 count 为 0，重跑输出 `{"applied": [], "count": 0}`。保存验证输出，不把连接串或工具结果内容写进共享记录。迁移前历史行从此显示「这次调用早于 v3.2.1，没有保留结果」。
2. **构建并重载**：授权后 `cd web && npm run build`，验证 `test -s web/dist/index.html`；`launchctl kickstart -k gui/$(id -u)/local.investment-assistant` 后用 `launchctl print` 核对 pid、`curl` 检查首页 200。完整命令见本机服务上线第 2 步。2026-11-09 已替换并重载。
3. **真实冒烟**：授权后从 `#` 新开对话问「昨天的市场热度怎么样？」，验证真实 Pi 的 MarketCard / call:N、刷新回放、三侧览与七视图；用本机服务上线第 3 步的 curl 与 Python 命令核对 market / runs / ledger JSON，并核对该轮 calls 响应和引用。失败先保留证据并处理，不自动触发每日任务或改真实记录。
4. **记发布**：冒烟通过后补迁移 / 部署执行记录、CHANGELOG 发布日期与 roadmap v3.2 行；执行 `git diff --check`、`pytest tests/test_docs_links.py -q` 并检查文档 diff（完整隔离命令见本机服务上线第 4 步）。

**执行记录（2026-11-09，真实库，PostgreSQL 17.10）：**

- 预检：没有正在运行的 `facts` / `daily` 进程，库内其他连接空闲；`schema_migrations` 35 行、最新一条 `035_v3_2_research_and_retro.sql`；`v3_tool_calls` 85 行，`result` / `truncated` 两列不存在；各表行数另存 `.local/v3/rowcounts-before-036.txt`。
- 备份：`.local/v3/backup-before-036.dump`，12,531,978 字节，sha256 `b38f11c206ad72546dc2f3066e14375d0cbadbde2a965f8101ed06b9bb08df6a`，`pg_restore --list` 含 30 条表数据；文件权限 600。
- 执行：`migrate` 输出 `{"applied": ["036_v3_2_1_tool_results.sql"], "count": 1}`；重跑输出 `{"applied": [], "count": 0}`。
- 核对：`schema_migrations` 36 行、最新一条 036；`result jsonb` 可空、`truncated boolean` 不可空默认 false；`v3_tool_calls` 前后都是 85 行（`cmp` 一致），`result IS NOT NULL OR truncated` 为 0。之后才重建前端并重载服务（见 [本机服务上线记录](local-service.md#v321-上线四步2026-11-09-已执行)）。


036 只新增列，旧代码可以保留这两列运行；应用回退先另获授权，再按旧版构建与重载。若必须恢复整个备份，另行授权停服务后使用本页的 `pg_restore --clean --if-exists` 流程；恢复会丢失备份后的所有写入。

## 037 与 v3.3 上线五步（第 1–4 步已执行，第 5 步观察中）

**状态：2026-11-11 经用户授权（「备份真实库并执行迁移 037，完成上线」）执行了第 1–4 步，第 5 步观察中；执行记录见本节末。**依据 [v3.3 设计](../../../specs/2026-11-11-v3.3-account-cap-and-rotation-design.md) §14；v3.2.0 仍在观察期，037 排在 036 之后，只新建一张表、给 `v3_plans` 加四列并放宽两处约束，不动任何旧行，新旧代码混跑时旧代码读不到新列也不受影响，但新代码读新列，所以必须先迁移、后重载。

1. **备份真实库**（2026-11-11 已执行）。先确认没有进行中的 daily / facts / 对话轮次；连接串由授权后的运维环境提供：

   ```bash
   mkdir -p .local/v3
   psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -X -v ON_ERROR_STOP=1 -Atc 'SELECT max(filename) FROM schema_migrations'
   psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -X -v ON_ERROR_STOP=1 -Atc "SELECT to_regclass('v3_rotations'), (SELECT count(*) FROM v3_plans)" > .local/v3/before-037.txt
   pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/v3/backup-before-037.dump
   chmod 600 .local/v3/backup-before-037.dump
   shasum -a 256 .local/v3/backup-before-037.dump
   pg_restore --list .local/v3/backup-before-037.dump > .local/v3/backup-before-037.list
   test -s .local/v3/backup-before-037.list
   ```

   预检应见最新一条为 `036_v3_2_1_tool_results.sql`、`v3_rotations` 不存在（`to_regclass` 为空）。
2. **执行迁移 037**（2026-11-11 已执行）：

   ```bash
   INVESTMENT_ASSISTANT_DATABASE_URL=... .venv/bin/python -m investment_assistant.migrate
   ```

   首次输出必须恰为 `{"applied": ["037_v3_3_rotation.sql"], "count": 1}`，重跑输出 `{"applied": [], "count": 0}`；如果预检有其他待迁移或追踪不一致，先查明再执行。迁移文件在一个事务里，失败整体回滚。核对：`v3_rotations` 为 0 行，索引 `uq_v3_rotations_brief_once`、`uq_v3_plans_funded_by_rotation` 与约束 `v3_rotations_half_full_check`、`v3_plans_rotation_check`、`v3_plans_sell_instruction_check`、`v3_plan_events_event_check` 都在；`v3_plans` 有 `sell_quantity`、`rotation_id`、`funded_by_rotation_id`、`stop_quantity_stale` 四列，`stop_quantity_stale` 不可空默认 false；`v3_plans` 行数与预检一致；`schema_migrations` 多一行；`.venv/bin/python -m investment_assistant.facts show` 照常。
3. **重建前端并重新加载页面服务**（2026-11-11 已执行）：命令见 [local-service.md](local-service.md#v33-上线五步第-1-4-步已执行第-5-步观察中)；每日任务随下一次定时运行生效。
4. **核对账户页的仓位占比**（2026-11-11 已执行接口与页面核对；与券商对账需用户自己看）：仓位已高于 60% 时系统只显示，不要求卖出。
5. **观察并记发布**（观察中，需用户另行授权）：第一次真实的换仓比较，或连续 5 个定时交易日没有触发而简报正常之后，补执行记录、更新 roadmap 与 CHANGELOG；打 tag 与 push 另行授权。

回滚：037 只新增对象，旧代码可以保留新表与新列运行；应用回退先另获授权。若必须恢复整个备份，另行授权停服务后用 `pg_restore --clean --if-exists -d "$INVESTMENT_ASSISTANT_DATABASE_URL" .local/v3/backup-before-037.dump`，恢复会丢失备份后的所有写入。执行后把结果补记到本节。

**执行记录（2026-11-11）**：
- 预检：`schema_migrations` 最新一条 `036_v3_2_1_tool_results.sql`（共 36 行）；`to_regclass('v3_rotations')` 为空；`v3_plans` 7 行；无进行中的 daily / facts 进程。
- 备份：`.local/v3/backup-before-037.dump`，13,948,556 字节，sha256 `d53bd25e1082e08fd5cb3f3fa823db1f0b5d91e03b992a6153d039c04de475e8`，权限 600；`pg_restore --list` 可读，30 张表的数据段。
- 迁移：首次输出 `{"applied": ["037_v3_3_rotation.sql"], "count": 1}`，重跑 `{"applied": [], "count": 0}`。
- 核对：`v3_rotations` 0 行；索引 `uq_v3_rotations_brief_once`、`uq_v3_plans_funded_by_rotation` 与约束 `v3_rotations_half_full_check`、`v3_plans_rotation_check`、`v3_plans_sell_instruction_check`、`v3_plan_events_event_check` 都在；`v3_plans` 四个新列都在，`stop_quantity_stale` 不可空默认 false；`v3_plans` 仍 7 行；`schema_migrations` 37 行；`facts show` 照常。
- 回滚点：上面的备份；未使用。

## 039 与 v3.3.2 上线五步（前四步已执行，第五步观察中）

**状态：2026-11-19 经用户授权（「1–3 步一并授权」）做了上线前的账户快照与第 1–3 步，核对全部通过；同日经用户授权（「授权删除」）做了第 4 步；第 5 步观察中；执行记录见本节末。下面的步骤说明写于执行之前，原文保留。** 依据 [v3.3.2 设计](../../../specs/2026-11-19-a-share-removal-design.md) §5.3 与 [实施 plan](../../../plans/2026-11-19-a-share-removal.md) 的「上线」一节（下文照抄）。038 已于 2026-11-12 在真实库执行，039 撤销它。

**第 2 步执行之前，数据库测试只能指向一次性测试库**（039 已于 2026-11-19 在真实库执行，`cn` 已不存在，这条不再有后果）**。** 测试夹具的迁移清单现在包含 039，而 039 里有 `DROP SCHEMA IF EXISTS cn CASCADE`；如果测试的连接串指向真实库，会在备份之前把真实库里 A 股那套表删掉。

**过渡期页面对话没有工具**（过渡期从 2026-11-19 12:32 提交 `03d97e6` 起，到 13:35 第 3 步重载页面服务为止，已结束）**。** 常驻的页面服务进程里还是 v3.4 的代码：每轮页面对话写 `.pi/mcp.json` 时，工具面进程的参数带 `--market <市场>`（v3.4 的 `investment_assistant/runtime/mcpconfig.py`，见 `git show cfd5062:investment_assistant/runtime/mcpconfig.py`）；agent 随后从磁盘上已恢复的代码启动 `python -m investment_assistant.toolsurface`，它的参数解析（`investment_assistant/toolsurface/__main__.py` 的 `parse_args`）不认 `--market`，直接退出。所以从提交 `03d97e6` 起到第 3 步做完之前：不要用页面对话（拿不到任何工具）；其余页面仍是 v3.4 的旧前端；不要在页面上记成交。每日任务不受影响（每次从磁盘起新进程，恢复后的代码写 `mcp.json` 时不带 `--market`）。

第 1–3 步尽快做，并在同一个时段做完，避开北京时间 11:15–12:30。如果页面要早点能用，第 3 步可以先于第 1–2 步做，两种顺序都安全：恢复后的代码已在停在 038 的表上验证过（`03d97e6` 时测试夹具的迁移清单以 038 结尾，金样 `tests/test_us_golden.py` 与一次性库全量都通过）；反过来，039 执行之后、第 3 步之前，内存里的 v3.4 服务的美股路径也照常工作（`plan_repo.confirmed_quantity_supported` 先查 `v3_plans.confirmed_stop_quantity` 这一列在不在，不在就不读不写）。每做完一步，把结果记进本节末的「执行记录」。

**第 1 步之前：留一份上线前的账户快照**（在五步中的任何一步之前做，第 3 步之后用来对照）：

```bash
mkdir -p .local/v3
curl --fail --silent --show-error http://127.0.0.1:8787/api/account -o .local/v3/before-039-account.json
```

启用了 Basic 认证时加 `--user '<Basic 用户名>'`（交互输入密码，不把密码写进命令）。端口与写法见 [local-service.md](local-service.md)。

**第 1 步：整库备份。** 连接串由授权后的运维环境提供（同 037 一节）；`pg_dump`、`psql` 与 `migrate` 都不读 `.env`。

```bash
pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/v3/backup-before-039.dump
ls -l .local/v3/backup-before-039.dump && shasum -a 256 .local/v3/backup-before-039.dump
pg_restore --list .local/v3/backup-before-039.dump > .local/v3/backup-before-039.list
grep -c ' cn ' .local/v3/backup-before-039.list     # 大于 0：备份里有 A 股的表
```

这份备份同时是 A 股数据的存档。

**第 2 步：执行迁移 039。** 执行前后各跑一次下面的查询，两次结果必须相同：

```sql
SELECT (SELECT count(*) FROM price_bars) AS bars, (SELECT count(*) FROM v3_plans) AS plans,
       (SELECT count(*) FROM v3_trades) AS trades, (SELECT count(*) FROM v3_plan_events) AS events,
       (SELECT count(*) FROM v3_candidates) AS candidates, (SELECT count(*) FROM v3_runs) AS runs,
       (SELECT count(*) FROM v3_cash_flows) AS cash_flows, (SELECT count(*) FROM v3_briefs) AS briefs,
       (SELECT count(*) FROM v3_rotations) AS rotations, (SELECT count(*) FROM v3_holding_reviews) AS holding_reviews;
```

另外前后各查一次 `SELECT count(*) FROM schema_migrations`，执行后应恰好多一行。

039 里的 `ALTER TABLE … ADD CONSTRAINT … CHECK` 对 `price_bars`、`news_items`、`earnings_dates`、`data_fetch_runs` 取 ACCESS EXCLUSIVE 锁并逐行校验（删列对 `price_bars`、`v3_plans` 也是同一种锁），锁到事务提交为止：不要在每日任务或 `facts run` 运行时执行，也不要留着挂起的事务；按现在的数据量（美股 `price_bars` 2026-11-12 约 39,450 行）很快。

执行：`.venv/bin/python -m investment_assistant.migrate`（环境变量的加载方式同 037 一节）。预期输出里只有 `039_drop_a_share.sql`。执行后再核对：

```sql
SELECT to_regnamespace('cn') IS NULL;                         -- t
SELECT conname, pg_get_constraintdef(oid) FROM pg_constraint  -- 四条的取值与 spec §5.2 一致
 WHERE conname IN ('price_bars_source_check', 'news_items_source_check',
                   'earnings_dates_source_check', 'data_fetch_runs_family_check');
```

**第 3 步：重建前端并重载页面服务。** 上线前的账户数字已在第 1 步之前存下。

```bash
cd web && npm run build
launchctl kickstart -k gui/$(id -u)/local.investment-assistant
launchctl print gui/$(id -u)/local.investment-assistant | grep -E 'state|pid'
```

核对：首页 200；顶栏没有市场开关；再取一次 `/api/account` 存为 `.local/v3/after-039-account.json`（写法同第 1 步之前的快照），与 `before-039-account.json` 比对，数字一致（有差异先查明再往下走），今日页与账户页显示的数字与之相符；页面对话能调到工具；打开一个旧的 `#cn/today` 链接，落到首页、不报错。

**第 4 步：清理仓库之外的 A 股产物。** 先列出、给用户看过再删：

```bash
ls -la .local/cn-workbench
find "$HOME/Library/Application Support/investment-assistant" -maxdepth 2 -name cn
```

再只读确认没有 A 股的 LaunchAgent：`ls ~/Library/LaunchAgents | grep -i invest` 应只列出 `local.investment-assistant.plist` 与 `local.investment-assistant.daily.plist`（2026-11-19 已查过一次，就是这两个）。

`.venv` 里的 `baostock`、`xlrd`、`openpyxl` 可以卸载，留着也无害。

**第 5 步：观察。** 下一次美股定时简报照常产出，账户数字不变。通过后：`CHANGELOG.md` 的 3.3.2 填日期，roadmap 第 9 步改为已上线，是否打 `v3.3.2` 标签由用户定，删除本地标签 `pre-a-share-removal`。

**回滚。** 数据库：停服务后 `pg_restore --single-transaction --clean --if-exists -d "$INVESTMENT_ASSISTANT_DATABASE_URL" .local/v3/backup-before-039.dump`（会丢掉备份之后的所有写入；`--single-transaction` 让恢复中途失败时整体回滚，不会留下恢复了一半的库）。代码：`git restore --source=pre-a-share-removal --staged --worktree -- .` 后作为一个新提交提交，再重建前端、重载服务；第 5 步删掉本地标签 `pre-a-share-removal` 之后，改用它指向的提交 `cfd5062`（`--source=cfd5062`）。

**执行记录（2026-11-19，北京时间 13:31–13:36，用户授权「1–3 步一并授权」）**

| 步骤 | 结果 |
| --- | --- |
| 之前：账户快照 | 13:33 `GET /api/account` 200（未启用 Basic 认证），存为 `.local/v3/before-039-account.json`（2,123 字节）。开始前确认没有每日任务或 `facts run` 在跑 |
| 1. 整库备份 | `.local/v3/backup-before-039.dump`（19,826,832 字节，sha256 `bce3c28284035397b12ff37f7ee3206bb6e8386435670181a7f3c4ee82ee2822`）；服务端与 `pg_dump` 都是 17.10；`pg_restore --list` 可读，清单存为 `backup-before-039.list`，其中 ` cn ` 271 行，`public` 与 `cn` 的表数据各 33 项 |
| 2. 执行迁移 039 | 执行前（`.local/v3/before-039.txt`）：`price_bars` 42,681、`v3_plans` 8、`v3_trades` 6、`v3_plan_events` 40、`v3_candidates` 280、`v3_runs` 17、`v3_cash_flows` 2、`v3_briefs` 9、`v3_rotations` 5、`v3_holding_reviews` 18，`schema_migrations` 38 行，没有挂起的事务。`migrate` 输出 `{"applied": ["039_drop_a_share.sql"], "count": 1}`（`.local/v3/migrate-039.txt`）。执行后（`.local/v3/after-039.txt`）：十张表的行数与执行前逐项相同，`schema_migrations` 39 行；`to_regnamespace('cn') IS NULL` 为真；四条约束的取值与 spec §5.2 一致；`announcements`、`suspensions` 不存在，`prev_close`、`cash_dividend`、`confirmed_stop_quantity` 三列不存在 |
| 3. 重建前端并重载 | 13:35 `npm run build` 成功（`web/dist` 里搜不到 `X-Market`）；`launchctl kickstart -k` 后服务 `state = running`、pid 72276；首页 200；`GET /api/account` 存为 `.local/v3/after-039-account.json`，与操作前的快照逐字节相同（`cmp`）；`/api/markets` 404；浏览器里顶栏没有市场开关，打开 `#cn/today` 落到首页、控制台无错误。**没有核对的一项**：没有在页面上实际发一轮对话确认工具可调（会往对话记录里写一轮），只确认了磁盘上的 `runtime/mcpconfig.py` 不带 `--market`；待用户下次使用页面对话时确认 |
| 4. 清理仓库之外的 A 股产物 | 2026-11-19 下午，先列给用户看、用户授权（「授权删除」）后删除 4 个文件（约 36 KB）及其空目录：`.local/cn-workbench/names.json`、`.local/cn-workbench/universe/2026-11-12.json`、`.local/cn-workbench/universe/2026-11-13.json`、运行目录下的 `briefs/cn/2026-11-12.draft.md`。删除后 `.local/cn-workbench/` 与 `briefs/cn/` 都不存在，运行目录下搜不到名为 `cn` 的目录；`~/Library/LaunchAgents` 里只有 `local.investment-assistant.plist` 与 `local.investment-assistant.daily.plist`。`.venv` 里的 `baostock`、`xlrd`、`openpyxl` 没有卸载（留着无害） |
| 5. 观察 | 进行中：等下一次美股定时简报（2026-11-20 11:30） |

## 040 与 v3.5 上线（第 1–3 步已执行，第 4 步待定时任务完成）

**状态：2026-11-20 经用户授权（「1–4 步一并授权」）做了账户快照与第 1–3 步，核对通过；第 4 步手动事实任务因当天日线还没发布而出了错误运行（见执行记录），改由当天 11:30 的定时任务完成第一次真实运行；第 5 步观察中。下面的步骤说明写于执行之前，原文保留。** 依据 [v3.5 设计](../../../specs/2026-11-19-v3.5-watchlist-checkup-design.md) §5.10 与 [实施 plan](../../../plans/2026-11-19-v3.5-watchlist-checkup.md) 的「上线」一节（下文照抄）。

**迁移 040 执行之前，`main` 上的代码与真实库的表结构对不上**（缺 `v3_checkups`、`v3_signals` 与 `v3_plans` 的新列）：不要在迁移之前把页面服务重载到这份代码，也不要让定时任务从这个工作树运行；数据库测试同样只能指向一次性测试库。

**迁移之前会怎样（大声失败）：** 每日任务与事实任务一开头先查 `schema_migrations` 里有没有 `040_v3_5_watch_checkup.sql`；没有就不采集、不算体检，写一份错误简报（原因「数据库还没有执行迁移 040，今天不出简报」，有持仓时第一行是「今天无法检查止损」加这句原因）并像其他错误日一样推送一次，退出码 1。所以万一定时任务先于迁移跑了，用户会在 Discord 收到这条通知，而不是一份算在旧表上的静默错误；迁移（第 2 步用 `migrate` 入口，会写 `schema_migrations`）执行后，下一次运行恢复正常。

**对真实库现状的核对（2026-11-19，只读查询，没有写任何东西）：**

- 有效计划 3 份（GILD、FER、REGN），都是 `open`，没有一份在移动止损（`trailing` 都为假），都有 `initial_stop`。所以转换（1）会给这 3 份补 `target2`、`target3`（3 倍、4 倍风险处），`stage` 都不动（保持 0）；只要取整后仍满足目标位递增，三份都会转换。
- 没有挂着的换仓指令：转换（2）不命中，不会多出 `rotation_withdrawn` 事件。
- 观察中的研究 1 条：SNDK（`watching`），而 SNDK 已经是关注名单上的 `active` 项。所以转换（3）不会新增名单行：只在名单项没有关注理由时补上研究的论点，并把这条研究改成已放弃、记一条 `dropped` 事件。

执行时仍要照下面的步骤前后各查一次行数，不以这次核对代替。

**之前：** 存一份 `/api/account` 快照到 `.local/v3/before-040-account.json`；确认没有每日任务在跑；确认用户的运行配置里有没有写 `workbench.total_cap`（写了就改成 0.8，没写用新默认值）。

**第 1 步：整库备份。** `pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/v3/backup-before-040.dump`，记大小与 sha256，`pg_restore --list` 可读。

**第 2 步：执行迁移 040。** 迁移里有改表（加列、改约束），会等表上的其他会话：执行前先停页面服务，或者给迁移进程加锁等待上限（`PGOPTIONS='-c lock_timeout=10s'`，等不到锁就失败、不会把页面卡住，失败后重试）。前后各查一次 `v3_plans`、`v3_trades`、`v3_plan_events`、`v3_cash_flows`、`watchlist_items`、`v3_research` 的行数：成交与出入金不变；计划行数不变；事件只多出换仓撤回的那几条（没有挂着的换仓指令就不多）；名单行数增加数等于并入的研究数。执行 `.venv/bin/python -m investment_assistant.migrate`，预期只有 `040_v3_5_watch_checkup.sql`。执行后逐份看有效计划的 `target1..3`、`stage`、`stop`。

**第 3 步：重建前端并重载页面服务。** `cd web && npm run build`，`launchctl kickstart -k gui/$(id -u)/local.investment-assistant`。核对：首页 200；有「关注」页，没有「研究」页；账户数字与快照一致（总仓位上限显示 80%）；对话里 `get_watchlist` 能调到。

**第 4 步：手动跑一次事实任务。** `.venv/bin/python -m investment_assistant.facts run`（环境变量加载方式同以往），确认名单上每只股票都有体检、草稿有十个章节（plan 原文；实施时定为草稿显示九个标题：「一句话」由 agent 写、只在最终简报里，「今日操作」只在有操作时出现，见 CHANGELOG 3.5.0 实施记录第 11 条）。这一步不调模型。

**第 5 步：观察。** 下一次定时简报照常产出；连着看三个交易日的体检与信号是否合理。通过后：CHANGELOG 填日期，roadmap 第 10 步改为已上线，是否打 `v3.5.0` 标签由用户定。

**回滚。** 数据库：停服务后 `pg_restore --single-transaction --clean --if-exists -d "$INVESTMENT_ASSISTANT_DATABASE_URL" .local/v3/backup-before-040.dump`（会丢掉备份之后的写入）。代码：`git restore --source=<Task 2 开始之前的提交> --staged --worktree -- .` 后作为新提交提交，重建前端、重载服务。

**时段与期限。** 第 1–3 步在同一个时段内做完，避开定时简报的运行时段（北京时间周二至周六 11:15–12:30）。**期限：第 1–3 步必须在下一个交易日的北京时间 11:15 之前做完。** 做不完就走退路：北京时间 10:45 时先记下 `git branch v3.5-wip`（把 v3.5 的全部提交留在这个分支上），再把工作树恢复到 v3.5 之前的 `fa31301` 并作为新提交提交（`git restore --source=fa31301 --staged --worktree -- .` 后提交，不重置历史），这样 11:30 的定时任务跑的是旧代码、与还没迁移的库一致；之后再从 `v3.5-wip` 继续上线。

**上线期间的注意：**

- **第 3 步做完之前，不要用页面对话，也不要通过它记成交。** 对话的 MCP 工具进程每次从工作树启动，跑的是新代码：迁移之前是「新代码对 039 的库」（缺表缺列，工具会出错），迁移之后到重载之前，页面服务本身还是旧代码对新表。需要记成交，等第 3 步做完再记。
- 第 4 步的手动事实任务如果在下一次定时任务之前跑，那天的买入信号会留着空结果（只有每日任务的收尾会把没处理完的信号标成「未处理」），可以接受：定时任务当天重跑时同一交易日的信号不会重复，结果由那次会话与收尾补上。

**上线之后与旧数据的关系**：三份有效计划的第二、第三目标位是转换补出来的（来源写「风险的 3 倍」「风险的 4 倍」），第一目标位沿用原目标；止损不动，之后按新规则逐日走。用户说过可能先清仓，那样这条用不上。

**执行记录（2026-11-20 北京时间 09:47–09:51，用户授权「1–4 步一并授权」）**

| 步骤 | 结果 |
| --- | --- |
| 之前：账户快照 | 09:47 `GET /api/account` 200，存为 `.local/v3/before-040-account.json`（2,123 字节）。没有每日任务或 `facts run` 在跑。运行配置 `config/local.json` 只有 `filings`、`sec_monitor`、`watchlist` 三节，没有写 `workbench.total_cap`，用新默认值 0.8 |
| 1. 整库备份 | `.local/v3/backup-before-040.dump`（17,155,699 字节，sha256 `be886ed680e28ef7adc006aa55dc067a5575c08aafe831a677127a837f815008`）；`pg_restore --list` 可读，清单存为 `backup-before-040.list`，`public` 的表数据 31 项 |
| 2. 执行迁移 040 | 用 `PGOPTIONS='-c lock_timeout=10s'` 执行，输出 `{"applied": ["040_v3_5_watch_checkup.sql"], "count": 1}`（`.local/v3/migrate-040.txt`）。行数前后（`before-040.txt`、`after-040.txt`）：计划 8、成交 6、计划事件 40、出入金 2、关注名单 8、研究 2、日线 42,681 均不变；研究事件 4 → 5；`schema_migrations` 39 → 40。三份有效计划补上第二、第三目标位，来源「原目标 / 风险的 3 倍 / 风险的 4 倍」，`stop` 与 `target1` 不变、`stage` 0：GILD 188.98 / 200.02 / 211.07，FER 68.63 / 72.25 / 75.87，REGN 1114.45 / 1192.80 / 1271.14。SNDK 的研究改为已放弃（理由「并入关注名单（v3.5）」），名单项仍是 `active`、已有理由不变。`v3_checkups`、`v3_signals` 两张表已建。执行前那条逐份计划的查询因 `trailing` 是保留字写错没跑成，执行前的价位以前一天的只读核对与备份为准 |
| 3. 重建前端并重载 | 09:48 `npm run build` 成功；`launchctl kickstart -k` 后 `state = running`、pid 58777；首页 200；`/api/account` 与快照只差总仓位上限一项（`cap` 0.6 → 0.8、`room` 247.07 → 2035.00），其余逐字相同；`/api/research` 404；`/api/watchlist` 200（11 只，按 2026-11-18 的日线现算体检，趋势、关键价位、背景都有值，例如 MSFT、REGN 有 PE，GILD、NVDA 的 PE 为「无数据」）；`/api/signals/stats` 200（三类都是 0 次、样本不足）；浏览器里左栏有「关注」、没有「研究」，控制台无错误。页面对话没有实际发一轮 |
| 4. 手动跑一次事实任务 | 09:49 加载运行环境后执行 `facts run --trigger manual_batch`，116 只股票的日线采集全部成功，但交易日 2026-11-19 的日线数据源还没发布（SPY、QQQ 最新仍是 11-18），按设计写了一条错误运行（「基准日线缺失：SPY: missing_signal_bar」），没有体检、没有信号、没有计划变化，也不推送（`facts run` 不推送）。第一次真实运行改由当天 11:30 的定时任务完成 |
| 5. 观察 | 2026-11-20 11:30 定时任务按时跑完（11:35 定稿并推送，复查三份持仓都为成立，没有买入信号，GILD 记一次形态走弱），但 116 只里 29 只没拿到 11-19 的日线：数据源在多日窗口里把最后一天的收盘价给成空值，单取那一天却完整；持仓 FER 因此当天没检查止损（实际最低 59.00，高于止损 57.77），CRDO、GOOG、RKLB 没有体检，简报的「日线：116/116」也不实。经用户同意（「修复并补跑」）修了采集（`e8b887b`：当天收盘缺失时单独重取那一天；覆盖只数拿到当天日线的股票；简报金额取到分、复查理由不再出现「。。」），12:01 补跑 `daily run`：116 只全部拿到 11-19 日线，11 只体检全部正常，FER 复查到 11-19，简报已更新（同一交易日只推送一次，补跑没有再推）。之后连着看三个交易日 |

## 041 与 v3.6 上线（第 1–5 步已执行，第 6 步待观察）

**状态：2026-11-20（北京时间 22:15–22:50）经用户授权（一条消息：「完成上线6个步骤」）执行了第 1–5 步。第 1 步的顺序做反了：迁移 041 先于备份执行（误操作，见执行记录）；第 4 步发现回测的成交规则有缺陷，修复后重跑，页面展示的是重跑的那次；第 5 步页面与接口核对通过，但有两项没核对到（见执行记录末尾「没有核对到的」）。第 6 步：文档由这次提交更新；发布没有宣布，要等下一次定时简报（2026-11-21 11:30）和模型提供方恢复后的一次对话核对，打 tag 与推送各需用户另行授权。2026-11-21 的定时简报照常产出、每日流程没受回测影响（第 3 步已核对）；对话工具仍没有经模型核对，因为模型提供方当天仍是关着的（见执行记录末尾「2026-11-21 定时简报后的核对」）。** 下面各步的说明与回滚写于执行之前，原文保留，每步前面加了执行结果。依据 [v3.6 设计](../../../specs/2026-11-20-v3.6-backtest-design.md) §5.10 与 [实施 plan](../../../plans/2026-11-20-v3.6-backtest.md) 的「上线」一节；回测命令与运行报告的读法见 [backtest.md](backtest.md)。全程避开定时简报的运行时段（北京时间周二至周六 11:15–12:30）。

**迁移 041 没执行时，`main` 上的代码照常运行**（与 040 不同，没有「迁移之前不要重载」的限制）：每日任务、简报与页面把回测当作「还没有回测结果」，不报错；只有 `backtest-fetch` 与 `backtest-run` 会因此退出码 1（「数据库还没有执行迁移 041」）。迁移只新建三张表，不改旧表，所以不需要停页面服务，也没有等锁的风险。

1. **已执行（顺序做反了：先迁移、后备份）。备份真实库，执行迁移 041。** `pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/v3/backup-before-041.dump`，记大小与 sha256，`pg_restore --list` 可读；前后各查一次 `price_bars`、`v3_plans`、`v3_trades`、`v3_signals`、`sector_classifications` 的行数，再执行 `.venv/bin/python -m investment_assistant.migrate`，预期只有 `041_v3_6_backtest.sql`。核对：三张新表存在（`v3_backtest_bars`、`v3_backtest_runs`、`v3_backtest_trades`），其余表行数与执行前相同。
2. **已执行。补数据：`backtest-fetch`。** 约 515 只池内股票加纳指 100 成员与 SPY 的日线与行业分类，联网，估计 15–25 分钟（实际 22:16–22:34，约 18 分钟），中断后用 `--only-missing` 接着跑（见 [backtest.md](backtest.md)）。核对：最后那行 JSON 里取不到的股票清单；`price_bars` 行数不变（回测不写它）；`sector_classifications` 只多不少。
3. **已核对（2026-11-20 夜间一次；2026-11-21 定时简报之后一次，见执行记录末尾）。核对每日流程没变。** 当天或下一个交易日的定时简报照常产出，体检与计划的数字正常（简报里还没有参照那一行）。
4. **已执行（run 1 发现成交规则缺陷，修复后 run 2 是展示的那次）。`backtest-run`。** 估计约 3 分钟（实际 3 分 11 秒）。核对：命令打印 `status` 为 `done`、`counts` 里的交易行数、`report` 里的失败与出错清单；抽三只关注股票，把回测页上它们的历史信号与日线图对一遍（实际抽了 NVDA、MU、RKLB 各最近三个信号，用 `checkup()` 在同一份日线上重算，见执行记录）。
5. **已执行，核对有两项缺。重建前端、重载页面服务。** `cd web && npm run build`，`launchctl kickstart -k gui/$(id -u)/local.investment-assistant`。核对：计划卡的历史参照、关注页体检卡的历史信号、回测页、对话里问一次 `get_backtest_reference`；页面的「工具」面板列出 32 个工具。
6. **文档已更新；发布未宣布；对话工具仍未经模型核对（2026-11-21 模型提供方仍关着）。** 通过后更新 [roadmap](../../../roadmap.md) 与 [CHANGELOG](../../../../CHANGELOG.md)，发布 v3.6.0（是否打 `v3.6.0` 标签由用户定）。现在 CHANGELOG 的标题仍是「3.6.0 - 未发布」；等下一次定时简报（2026-11-21 11:30）照常产出、对话工具经模型核对之后再宣布，打 tag 与推送各需用户另行授权。

**回滚。** 三张表是新增的，旧代码与旧表都不读它们：不想要时可以留着不管；要删就按外键顺序 `DROP TABLE v3_backtest_trades, v3_backtest_runs, v3_backtest_bars`，再删 `schema_migrations` 里 `041_v3_6_backtest.sql` 那一行。`sector_classifications` 里补进去的新股票分类行是只追加的事实，留着无害。整库恢复用备份（会丢掉备份之后的写入）；这次实际的备份是迁移之后取的（见下），里面已经有这三张空表，所以要回到没有这三张表的状态只能用上面的 `DROP TABLE`。

**执行记录（2026-11-20 北京时间 22:15–22:50，用户授权「完成上线6个步骤」）**

第 1 步：迁移 041 与备份（顺序做反了）

- 22:15:31 迁移 041 在备份之前被应用，是误操作：操作员运行 `python -m investment_assistant.migrate --status`，本意是列出待执行的迁移；入口忽略命令行参数，直接应用了待执行的迁移。只应用了 `041_v3_6_backtest.sql`（三张新的空表与一个索引，没有改任何已有的表）。已告知用户，用户说继续。
- 备份紧接着取，在任何后续写入之前：`.local/v3/backup-after-041-before-fetch.dump`，17,385,171 字节，sha256 `b4d63c86f3f915110f53cc1b1ad542755b54e21248b1cfd8e3823095ee418e04`，`pg_restore --list` 可读，36 张表。它与迁移之前的状态只差那三张空表。
- 行数是迁移之后才查的，不是之前：`price_bars` 44,006（最大 id 44006）、`v3_plans` 8、`v3_trades` 6、`v3_signals` 1、`sector_classifications` 102、`v3_checkups` 22、`v3_runs` 20。迁移之前的行数没有记录；它们没变，依据只是 041 里全是 `CREATE … IF NOT EXISTS`。
- 教训：`migrate` 没有状态或预演（dry-run）选项，任何调用都会应用待执行的迁移。要看哪些迁移待执行，查 `schema_migrations`（`SELECT filename FROM schema_migrations`），与 `migrations/` 目录里的文件名对一遍。这一条也写在本文「新库」一节与 [getting-started.md](../../../getting-started.md) 的迁移一节。

第 2 步：`backtest-fetch`，22:16–22:34

- 日线：取了 518 只，没有失败。行业分类：新增 415 只，没有失败，没有留作未分类。
- `v3_backtest_bars`：518 只、1,536,088 行，2014-07-01 至 2026-11-19；有 5 只不足 320 根日线。
- `price_bars` 没变：44,006 行，最大 id 44006，对 (id, revision, close) 算的 md5 前后相同。`sector_classifications` 102 → 517。
- 命令的进度行在输出重定向到文件时是块缓冲的（命令退出之前日志一直是空的）；要看进度就用 `python -u` 运行。

第 3 步：每日流程没变（夜间能核对的部分）

- 每日股票池（纳指 100 文件 ∪ 关注名单）的 102 只股票没有一只多出新的行业分类行；`price_bars` 相同；计划、成交、信号、体检与运行行的行数没变。
- 还没有观察到的：下一次定时简报（2026-11-21 11:30）。

第 4 步：`backtest-run`

- run 1，22:35：3 分 11 秒跑完，截止 2026-11-19，信号行 21,232、对照 21,616、进行中 72，516 只股票，`failed`、`errors`、`market_missing`、`behind` 都是空。
- 抽了九个信号（NVDA、MU、RKLB 各最近三个），用 `checkup()` 在同一份日线上重算：信号类型一致。
- run 1 发现的缺陷：价格跳空到入场区间下方时，计划在区间之下「成交」（信号交易 1,083 笔、对照交易 1,135 笔），风险近乎为零；一笔净 R 到 −56,166，超跌企稳的平均 R 为 −6.32。修复在提交 `7faeb73`（回测只在价格进入入场区间的那天成交，成交价是开盘价夹到区间内；每周复盘保留旧读法）。修复之后：离线 pytest 1093 passed / 596 skipped，一次性库 pytest 1689 passed；前端测试没有重跑，因为 `web/` 下没有文件改动（`40a80d2` 时 574 passed）。
- run 2，22:46：跑完，截止 2026-11-19，仍是 21,232 / 21,616 / 72；信号行按状态：已结束 15,725、跳过（已有计划）4,947、未成交 488、进行中 72；没有任何一笔在区间之下成交。
- run 2 按信号类型（信号数 / 已结束 / 胜率 / 平均 R / 盈亏比 / 持有交易日中位数 / 20 日平均涨幅）：回调结束 741 / 713 / 37.4% / 0.01 / 1.71 / 16 / 0.3%；整理突破 6,969 / 6,719 / 43.0% / 0.10 / 1.63 / 18 / 1.0%；超跌企稳 8,790 / 8,570 / 46.2% / 0.16 / 1.58 / 12 / 2.2%。对照：已结束 21,082，平均 R 0.10，20 日平均涨幅 1.4%。
- run 1 留在表里，状态仍是 `done`，但它记下的参数里没有 `zone_fill`，所以算「参数已变」、不会展示；可见的运行是 run 2。
- 数字里看到的两件事，作为已知限制写进 [backtest.md](backtest.md)：（a）早年日线几乎不动的股票（ATR 只有 0.02–0.04 美元，见于 FER、FERG）上有少数对照交易的 R 在 −31.6 到 +69.5 之间，对对照平均的影响不到 0.01R；（b）最长连亏是按成交日顺序、数一组里所有股票，市场下跌时许多股票同时止损会连成一条长串（信号类型这一级是 21 / 51 / 68），不是一个只拿一两只的人会经历的连亏。

第 5 步：重建与重载，22:50

- 在 HEAD `7faeb73` 上 `npm run build` 成功，`web/dist/index.html` 非空；`launchctl kickstart -k`：pid 58777 → 81074，状态 running；首页 200。
- 在线上页面看到的：`#backtest` 有运行信息与参数、成本那一行、固定的三句说明、四张表、超跌企稳每一行的「偏乐观」，实盘列写「样本不足」（还没有任何实盘信号被计分）；`#watch/NVDA` 有历史块（最近 10 条，共 37 条，回测截至 2026-11-19）；「工具」面板写 32 个工具，列出「历史参照」；控制台无错误。
- 通过接口核对：`/api/backtest` 回 `ok`，run 2；`/api/backtest/reference?kind=pullback_end&ticker=NVDA` 回 `ok`，层级 回调结束 × 电子，已结束 41 笔、平均 R −0.20，对照 电子 已结束 1,291 笔、平均 R 0.15；`/api/backtest/reference?plan_id=8`（不是由买入信号生成的旧计划）回 `insufficient`、`kind` 为空，计划卡上没有参照块；`/api/backtest/history?ticker=FER` 回 `ok`，共 9 条；不带参数的参照路由回 400。
- 没有核对到的：（a）真实计划卡上的参照块——现在没有待入场计划，三份持仓是 v3.5 之前的计划，没有买入信号类型；（b）经过模型的对话工具——开了一个新对话发了一个问题，模型调用被用户的模型网关回 404（那里选中的模型提供方被关了），与回测无关。改为直接只读调用该工具的函数，对真实库回 `ok`、数字相同；对话模式有 32 个工具，简报模式 21 个、不含它。对话列表里留下一个标题为「新对话」、只有那个失败问题的对话。

第 6 步

- 文档由这次提交更新。发布没有宣布：等下一次定时简报（2026-11-21 11:30）和模型提供方恢复后的对话核对；打 tag 与推送各需用户另行授权。CHANGELOG 的标题仍是「3.6.0 - 未发布」。

**2026-11-21 定时简报后的核对**（2026-11-22 只读核对，用户 11-20 晚上同意；没有改任何数据，没有重跑任务）

查询都用 `SET default_transaction_read_only = on` 连真实库；文件与日志在 `~/Library/Application Support/investment-assistant/` 下。

1. **定时简报照常产出。** `v3_runs` id 21（`v3-20261121033006-6e553ffb`）：`trigger` 为 `scheduled`、交易日 2026-11-20、`status` 为 `ok`，北京时间 2026-11-21 11:30:06 开始、11:31:28 结束（第 1–4 步，与前几天的一分半左右相当）。`v3_briefs` 2026-11-20 那行 `status` 为 `final`，最终稿 1,884 字符，不是错误简报；`briefs/2026-11-20.md` 与 `.draft.md` 都在，`daily.stdout.log` 最后一行 `"status": "final", "attempts": 44, "complete": false, "pushed": true, "weekly_pushed": true`。当天是本周最后一个交易日，周报也产出并推送了（`weekly_md` 非空）。
2. **简报内容：宿主算的部分齐全。** 有「今日操作」（FER 止损已触及，未见卖出记录）、和昨天比变了什么、市场环境、持仓体检（FER、GILD、REGN 三只都有止损、目标位、趋势与浮动盈亏）、新信号与待入场计划（「今天没有新的买入信号」「今天没有待入场计划」）、关注名单一览（11 只，每只都有趋势与上下方价位）、信号计分、账户、今天下不了结论的（各类数据覆盖都是满的，只有基本面 10/11 缺 FER）。缺「一句话」：它由 agent 写，agent 当天没有产出（见第 6 项），这符合 [daily-run.md](daily-run.md) 写的行为。
3. **没有历史参照行，符合预期。** 没有待入场的信号计划（`v3_plans` 只有 3 份 `open` 持仓、其余已结束，当天没有新的买入信号），最终稿与草稿里都没有「历史参照」字样，所以没有可与 `/api/backtest/reference?plan_id=` 对的数字。
4. **回测没有碰每日数据。** `price_bars` 45,069 行、最大 id 45069：比 11-20 晚上多 1,063 行（id 44007–45069），`fetched_at` 全部是 2026-11-21 11:30:06（当天的每日采集，116 只）；id ≤ 44006 的仍是 44,006 行。`v3_backtest_bars` 仍是 1,536,088 行，最晚 `fetched_at` 仍是 2026-11-20 22:16；`v3_backtest_runs` 仍是 2 行（run 1、run 2，都是 `done`，截止 2026-11-19）。
5. **日志里没有与回测有关的报错。** `daily.stderr.log` 最后修改于 2026-11-07，只有一行旧的 cookie 提示；`daily.stdout.log` 只有每天一行 JSON。两个文件里搜 `backtest`、`Traceback`、`the backtest reference was left out` 都没有结果。
6. **agent 部分没有跑成。** 简报会话尝试 44 次（`briefs/2026-11-20/attempt-1` 至 `attempt-44`，11:31–11:51），用满 1,200 秒，token 输入输出都是 0；`v3_briefs.error` 是模型网关回的 404，原因与 11-20 晚上相同：用户在模型网关里选中的模型提供方被关掉了，与回测无关。简报里三只持仓的复查与一句话总结都写成「未完成」，宿主算的部分照常。
7. **对话工具没有核对。** 第 6 项显示模型当天不可用，对话调用会同样失败，所以没有在页面上发问题；`get_backtest_reference` 仍没有经模型调用过。

结论：第 3 步已核对（定时简报照常产出、每日数据没被回测改动、没有回测相关的报错）；第 6 步还差模型提供方恢复后的一次对话工具核对，发布由用户决定。

## 一次性测试库

数据库测试只在设置了 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL` 时运行，每个测试在独立 schema 中建表、结束后删除。永远不要把它指向真实库。夹具（`tests/conftest.py`）的显式迁移清单按顺序应用到 041 为止（038 与 039 相互抵消，表结构与 037 之后相同再加 040、041；039 会 `DROP SCHEMA IF EXISTS cn CASCADE`，所以更不能指向真实库），所以保留的数据库测试都在已删掉 v2 表、含 v3.2 研究表与周报列、v3.2.1 工具结果列、v3.3 换仓记录与计划新列的 schema 上跑。

```bash
initdb -D <临时目录>/pg/data -U test -A trust --no-locale -E UTF8
LC_ALL=C pg_ctl -D <临时目录>/pg/data -o "-p 55433 -k '' -c listen_addresses=127.0.0.1" start
createdb -h 127.0.0.1 -p 55433 -U test workbench_test
INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test \
  env -u INVESTMENT_ASSISTANT_DATABASE_URL .venv/bin/python -m pytest tests/ -q
```

Unix socket 路径太长时启动会失败，所以用 `-k ''` 关掉 socket、只走 TCP；不加 `LC_ALL=C` 时服务会拒绝启动。

迁移 031 及复用它的旧夹具有额外的精确 URL 白名单：上面的 `postgresql://test@127.0.0.1:55433/workbench_test`，以及隔离工作台验证用的 `postgresql://test@127.0.0.1:55433/workbench_v321_test`；主机、端口、用户、数据库名或查询参数不同都会在连接前拒绝。两者都必须先确认是一次性实例；创建 / 复用按本节流程，测试仅在唯一 schema 内建表与清理，不使用真实库。
