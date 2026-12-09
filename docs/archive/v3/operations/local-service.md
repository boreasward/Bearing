> 归档于 2026-12-09（v4 第 6 期）：本文描述 Python 版，Python 已从分支删除；Go 版见 [后端 README 的服务与接口](../../../../backend/README.md)。

# 本机服务

本机服务是 v3 保留下来的外壳：托管前端构建产物，并承载 v3.1 的页面接口（`/api/...`，见下）。没有调度线程：每日的采集、体检与信号由命令行的 `facts run` 完成（见 [v3-facts.md](v3-facts.md)），定时简报由独立的 LaunchAgent 跑（见 [daily-run.md](daily-run.md)）。v2 的调度、任务、通知、Agent 连接都随旧系统移除（见 [roadmap](../../../roadmap.md)；原来的运维说明在 [archive/v2/operations/](../../v2/operations/scheduling-and-notifications.md)）。

## 当前状态

**v3.6（回测）2026-11-20 重载上线，观察中：迁移 041 已在真实库执行，回测日线与第一次回测运行已做，`npm run build` 重建 `web/dist`（HEAD `7faeb73`）、`launchctl kickstart -k` 重启服务（22:50，pid 58777 → 81074，状态 running），首页 200。** 线上页面核对过：回测页有运行信息、固定的三句说明、四张表，超跌企稳每行「偏乐观」，实盘列写「样本不足」（还没有实盘信号被计分）；关注页 NVDA 有历史块（最近 10 条，共 37 条，回测截至 2026-11-19）；「工具」面板写 32 个工具、列出「历史参照」；控制台无错误。接口：`/api/backtest` 回 `ok`（run 2）；`/api/backtest/reference` 按 `kind` 与 `ticker` 查回 `ok`，按 `plan_id=8`（不是由买入信号生成的旧计划）查回 `insufficient`，不带参数回 400；`/api/backtest/history?ticker=FER` 回 `ok`。**没有核对到的：**真实计划卡上的参照块（没有待入场计划，三份持仓是 v3.5 之前的计划）；经过模型的对话工具（页面里新开对话发了一个问题，模型调用被用户的模型网关回 404，那里选中的模型提供方被关了，与回测无关，对话列表里留下一个标题为「新对话」的对话；改为直接只读调用工具函数，回 `ok`、数字相同）。下一次定时简报（2026-11-21 11:30）也还没观察。执行记录见 [migrations-and-backup.md](migrations-and-backup.md#041-与-v36-上线第-1-5-步已执行第-6-步待观察)，回测的命令与运维见 [backtest.md](backtest.md)。

**v3.5（关注名单与趋势体检）2026-11-20 上线：迁移 040 执行后 `npm run build` 重建 `web/dist`、`launchctl kickstart -k` 重启服务（09:48，pid 58777），首页 200、`/api/account` 与操作前只差总仓位上限（60% → 80%）、`/api/research` 404、左栏有「关注」页；执行记录见 [migrations-and-backup.md](migrations-and-backup.md#040-与-v35-上线第-1-3-步已执行第-4-步待定时任务完成)。** 页面对话重载后还没有实际发一轮确认。

**服务在运行（v3.3 已于 2026-11-11 上线：迁移 037 已执行、页面服务已重载，观察中，见下文 [v3.3 上线五步](#v33-上线五步第-1-4-步已执行第-5-步观察中)）。** 2026-11-06 移除 v2 之前曾 `launchctl bootout` 停掉旧服务；2026-11-07 v3.1 上线时经用户授权重新 `bootstrap`，页面与 `/api/...` 接口在 `http://127.0.0.1:8787/` 对外。2026-11-09 v3.2 上线：迁移 035 执行后 `npm run build` 重建 `web/dist`、`launchctl kickstart -k` 重启服务；冒烟时 `/api/research`（两组）、`/api/research/{id}`（不存在 404 `unknown_research`）、`/api/retrospect`（空库 `empty` 为真、周界 2026-11-02–11-06）与非法参数的 400 都符合契约，首页「研究」「复盘」两块渲染、控制台无错误。同日 v3.2.1 上线：迁移 036 执行后重建 `web/dist` 并 `kickstart -k` 重启，首页换成三栏工作台；执行记录见下文 [v3.2.1 上线四步](#v321-上线四步2026-11-09-已执行)。2026-11-10 v3.2.2 上线：重建 `web/dist` 并 `kickstart -k` 重启，「今日」「账户」换成卡片、抽屉加「工具」面板；执行记录见下文 [v3.2.2 上线两步](#v322-上线两步2026-11-10-已执行)。v3.4（多市场与 A 股）已于 2026-11-19 撤销：v3.3.2 当天上线，迁移 039 执行后 `npm run build` 重建 `web/dist`、`launchctl kickstart -k` 重启服务（13:35，pid 72276），首页 200、`/api/account` 与操作前逐字节相同、`/api/markets` 404、顶栏没有市场开关；执行记录见 [migrations-and-backup.md](migrations-and-backup.md#039-与-v332-上线五步前四步已执行第五步观察中)。重载之前约一小时（12:32–13:35）页面对话拿不到工具（旧进程给工具面传 `--market`，磁盘上恢复后的工具面不认），已随重载结束。
每日任务另有一个 LaunchAgent `local.investment-assistant.daily`（同日安装，见 [daily-run.md](daily-run.md)）；两者的 `INVESTMENT_ASSISTANT_RUNTIME_BASE` 都是 `~/Library/Application Support/investment-assistant`，共用其下的 `pi.lock`。

## 启动链路

```
~/Library/LaunchAgents/local.investment-assistant.plist（不在仓库里）
  Label = local.investment-assistant，RunAtLoad + KeepAlive，WorkingDirectory = 仓库根目录
  └─ ./start.command
       └─ .venv/bin/python scripts/start_local.py
            读取仓库 .env（缺文件就退出）；强制监听 127.0.0.1
            └─ investment_assistant.api.server（uvicorn，端口 HERMES_DASHBOARD_PORT，默认 8787）
```

服务处理这些请求：

- **页面接口（v3.1，`investment_assistant/api/routes/`）**，全部 JSON（金额与价位为字符串，日期 `YYYY-MM-DD`），错误一律 `{"error": "<code>[: 说明]"}`，校验错误 400，没有运行记录 404 `no_run`，运行时忙 409：
  - `GET /api/today`：今日操作与账户条。v3.5：`counts: { actions, holdings, pending, signals }`，分别统计操作、持仓计划、待入场计划与当天有买入信号的股票（`counts.watching` 已去掉，v3.2.1 到 v3.3 它统计观察中研究）；多一个顶层 `signals` 列表，每只当天有信号的股票一行（`kinds`、`kind_texts`、`close`、`stop` 为字符串，`outcome` / `outcome_text` 是这个信号当天的去向：计划已出、被否决、无法判断、已有计划、财报临近、未处理，`reason`，`plan_id`）；空库四项为 0、`signals` 为空。`account.exposure = { pct, cap, room, incomplete }`（仓位占比、上限、剩余额度均为字符串，没有资金记录时 `pct` 与 `room` 为 null；`incomplete` 为真表示有持仓缺最新收盘、占比偏低；上限现在是 0.8）；`actions[]` 的 `kind` 依次有 `stop_hit_unresolved`、`sell_next_open`、`target_sell`（到目标位的卖出，带 `sell_quantity`）、`unchecked`、`stop_order`，没有 `rotation_sell` 与 `counterpart`，`stale_quantity` 仍在（止损单数量待改）。
  - `GET /api/market`（v3.2.1）：最新成功运行的市场快照（含 `session`、`calc_version`）与 `watch[]`。关注表按持仓计划 → 待入场计划对股票去重，带计划 id（v3.5 起不再有研究）；两根最近日线给出收盘价与两位小数百分比字符串，缺一根时三个价格 / 涨跌字段均为 null；没有成功运行返回 404 `no_run`。
  - `GET /api/runs?limit=20`（v3.2.1）：按交易日倒序的事实运行与对应简报（含未完成、推送、周报状态），以及配置的 `schedule`；`next_at` 是北京时间、ISO 带 `+08:00`。空库仍返回完整计划表与空 `runs`。`limit` 为 1–100，否则 400 `invalid_argument`。
  - `GET /api/briefs`、`GET /api/briefs/latest`、`GET /api/briefs/{session}`：简报列表与单份简报；两个单份简报接口除原字段外还返回 `sections`（按正文顺序的小节，含 `key` / `title` / `markdown`）、`lead`（错误简报提示）、`footer`（页脚）与 `market`（该简报对应运行的市场快照，不含 `watch`，取不到时为 `null`）。
  - `GET /api/plans`、`GET /api/plans/{id}`：计划三组卡片与单份计划（含变化记录）；`POST /api/plans/{id}/stop-order`、`/raise-stop`、`/cancel`：计划写入口。v3.5：卡片的 `levels` 加 `target2`、`target3`，另有 `target_sources`（三个目标位各自的来源文字）、`stage`（0–3，已过几个目标位）、`tranche_shares`（每档卖出的股数）、`signal_kinds` 与 `signal_kind_texts`（计划来自哪几个买入信号）、`short` 与 `short_amount`（钱不够与差多少）、`sell_instruction` 与 `sell_quantity`（卖出指令，`target` 与 `trend_broken` 是 v3.5 新增的两种）、`stop_quantity_stale`、`warnings`；`rotation`、`funded_by`、`max_hold_sessions` 已去掉；`next_action.kind` 加 `target_sell`，没有 `rotation_sell`。`POST /api/plans/{id}/rotation/withdraw` 已删除（404）。
  - `GET /api/watchlist`（v3.5）：关注名单一览 `{ session, cap, items[] }`，每只股票（名单上的与持仓）一行：代码、角色（`watch` / `holding`）、行业、趋势、今天的状态（`signal` 有买入信号、`instruction` 有卖出指令、`warning` 形态走弱预警、`none`）与文字、离收盘上下最近关键价位的距离；有信号或指令的在前，持仓其次，其余按离最近关键价位的距离从近到远。名单项优先读最近一次运行存下的体检，加入名单之后还没跑过事实任务的现算、不写库。`GET /api/watchlist/{ticker}`：单只股票的体检（结论与理由、关键价位、背景）、计划卡与它当天信号的计分，不在名单上也没有持仓的 404 `unknown_ticker`。`GET /api/signals/stats`：按信号类型汇总（出现次数、第 5 / 10 / 20 个交易日的样本数、上涨次数与平均涨跌，不足 `v3.signal_min_sample` 次时 `sufficient` 为假）。`/api/research*` 三条路由（v3.2 起）已删除，现在是 404 `{"error": "not found"}`。
  - `GET /api/backtest`、`GET /api/backtest/reference`、`GET /api/backtest/history`（v3.6）：回测的三个只读接口，数字只来自最近一次 `done` 的运行；没有运行、表还不在（迁移 041 没执行）时回 `status: "no_run"` 的视图，不是错误；全新的库连每日运行记录都没有时交易日退到最近一个已收盘的交易日，不回 404。`/api/backtest` 是回测页：`status`（`ok` / `no_run` / `stale_params`）与 `note`、`run`（运行号、截止日 `through`、`stale`（距今超过 `backtest.stale_days`）、起始日、股票池 `as_of` 与只数、取数失败的股票、各类计数、参数）、固定的三句说明 `notes`，以及 `by_kind`（按信号类型的总表，带对照与实盘信号计分并排）、`by_kind_regime`、`by_kind_industry`、`by_year` 四张表。`/api/backtest/reference` 给历史参照，**`plan_id` 与 `kind` 必须给且只给一个**（`kind` 可再带 `ticker`：按它的行业与当天的市场环境查，不带 `ticker` 就只按信号类型查；两个都给或都不给回 400 `invalid_argument`，计划不存在 404 `unknown_plan`）：返回 `status`（`ok` / `no_run` / `stale_params` / `insufficient`）、`run`、`level` 与 `level_text`（用的分组层级）、`stats`（次数、成交、胜率、每笔平均 R、盈亏比等，样本不足时为 null）、`control`、`others`（计划有多种信号时其余信号各一项，各带自己的层级）、`optimistic`（超跌企稳为真）；不是由买入信号生成的计划没有参照，`note` 写明原因。`/api/backtest/history?ticker=` 是这只股票自己最近 10 条历史信号与总数，只陈述不给胜率；股票在最近一次运行里却没出过买入信号是 `ok` 且总数 0，不在运行里是 `insufficient`（「上次回测不含这只股票，重跑后才有」）。简报里待入场计划下的参照一行由事实任务现算，读回测出错时只丢这一行（在自己的保存点里），不影响简报。
  - `GET /api/retrospect`（v3.2）：复盘——执行复盘记录（`limit` 阶梯 20 / 50 / 100）、周报（`week` 切换以前的周）与规则检验两张表。v3.5：规则检验按信号类型与行业分组（上线前的旧计划保留原来的触发规则标签），周报多 `signals`（本周各类信号出现与出计划的次数）；v3.3 的 `rotations` 已去掉。全部由宿主现算。
  - `POST /api/trades`、`/api/cash-flows`、`/api/reconcile`、`/api/voids`、`GET /api/account`：账本（写入口先复述，`confirmed` 为真才写）；v3.3：`GET /api/account` 加 `exposure`（同上），`POST /api/trades` 的返回加 `over_cap`（买入后仓位占比高于上限）与 `stop_order_quantity`（部分卖出后止损单需改成的股数）。
  - `GET /api/ledger?limit=20`（v3.2.1）：成交、出入金、对账、作废记录四张表各最近 `limit` 行，金额与价格为字符串；成交与出入金带 `voided_by` 和 `void_reason`。空库返回四个空数组；`limit` 为 1–100，否则 400 `invalid_argument`。
  - `GET /api/chats`、`POST /api/chats`、`GET /api/chats/{id}`：对话列表、新建、详情。v3.2.1 列表增加 `last_message_at` 并按它倒序（无消息时等于创建时间），消息增加 `agent_session`；`POST /api/chats/{id}/messages`：一轮提问，响应是 `text/event-stream`（SSE），每个事件一帧 `event: <kind>\ndata: <json>\n\n`。首帧 `event: start` 的数据为 `{"kind":"start","agent_session":"chat-…"}`，其余帧保留原字段，末帧必为 `done`/`error`/`cancelled`；`POST /api/chats/{id}/cancel`：取消当轮。对话轮次与每日简报共用一个运行时锁，简报运行期间提问得到 409 `brief_running`。
  - `GET /api/chats/{id}/calls?agent_session=chat-…&ref=call:N`（v3.2.1）：读取保存的 `{ ref, tool, args, result, error, called_at, truncated, result_available }`；会话必须以该对话的 `chat-{id}-` 开头，非法编号、其他对话或缺行均返回 404 `unknown_call`。`result_available` 是 `result IS NOT NULL` 的派生布尔值：历史 SQL NULL 为 false，成功 JSON null 为 true（JSON 中两者的 result 都是 null）；不新增数据库列。截断结果保持存储的占位对象和标记，工具错误来自保存行的 `error`。
  - `GET /api/settings`、`GET /api/settings/options`、`PUT /api/settings`：运行时与模型设置。
- `/` 返回 `web/dist/index.html`（页面构建产物）；`/assets/…` 返回构建产物里的文件。
- 其余路径，以及未登记的方法，一律 404 `{"error": "not found"}`。
- 这两类兜底（`GET` 的静态托管与其他方法的 404）是 `create_app()` 里最后注册的两个路由；新的 `/api/...` 路由必须在它们之前 `include_router`，否则会被拦成 404（有测试守着这个顺序）。
- 没有 `web/dist` 时 `/` 返回 503 `{"error": "frontend_not_built", …}`。
- 组件画廊（`#_ui`）只在开发模式（`cd web && npm run dev`）可用，构建产物不含它。

## v3.5 上线五步（未执行）

依据 [v3.5 设计](../../../specs/2026-11-19-v3.5-watchlist-checkup-design.md) §5.10 与 [实施 plan](../../../plans/2026-11-19-v3.5-watchlist-checkup.md) 的「上线」一节；每一步需用户单独授权，子代理不执行。步骤全文（备份、迁移 040、前后行数核对、对真实库现状的核对、回滚）与执行记录在 [migrations-and-backup.md](migrations-and-backup.md#040-与-v35-上线第-1-3-步已执行第-4-步待定时任务完成)，这里只写与本机服务有关的两步：

3. **重建前端并重载页面服务**（迁移 040 执行之后）：`cd web && npm run build`，`launchctl kickstart -k gui/$(id -u)/local.investment-assistant`。核对：首页 200；顶栏入口有「关注」、没有「研究」；`#watch` 能列出名单上每只股票的体检；账户数字与上线前的快照一致，总仓位上限显示 80%；页面的「工具」面板列出 31 个工具；对话里 `get_watchlist` 能调到。
4. **手动跑一次事实任务**：`.venv/bin/python -m investment_assistant.facts run`，名单上每只股票都有体检、草稿的标题齐全（草稿九个标题：「一句话」由 agent 写、只在最终简报里，「今日操作」只在有操作时出现，见 [CHANGELOG](../../../../CHANGELOG.md) 3.5.0 实施记录第 11 条）；不调模型。

执行记录：尚无。

## v3.3 上线五步（第 1–4 步已执行，第 5 步观察中）

依据 [设计 spec](../../../specs/2026-11-11-v3.3-account-cap-and-rotation-design.md) §14。**2026-11-11 经用户授权（「备份真实库并执行迁移 037，完成上线」）执行了第 1–4 步**：备份、迁移 037、重载页面服务、核对账户页；每日任务的 LaunchAgent 没有动。v3.2.0 仍在观察期（roadmap 第 6 步），本版的迁移编号 037 排在 036 之后，不改动观察安排。

1. **备份真实库**（已执行）：`pg_dump -Fc` 全库备份到 `.local/v3/backup-before-037.dump`，记大小与 sha256，`pg_restore --list` 核对；命令见 [migrations-and-backup.md](migrations-and-backup.md#037-与-v33-上线五步第-1-4-步已执行第-5-步观察中)。
2. **在真实库执行迁移 037**（已执行）：走 `migrate` 入口，预期输出恰为 `{"applied": ["037_v3_3_rotation.sql"], "count": 1}`；只新建一张表、给 `v3_plans` 加四列并放宽两处约束，不改旧行。执行前先确认没有进行中的 daily / facts / 对话轮次。新代码读新列，所以必须先于第 3 步。
3. **重建前端并重新加载页面服务**（已执行）：每日任务随下一次定时运行生效，不需要另装 LaunchAgent。

   ```bash
   git rev-parse HEAD
   cd web && npm run build
   cd ..
   test -s web/dist/index.html
   launchctl kickstart -k gui/$(id -u)/local.investment-assistant
   launchctl print gui/$(id -u)/local.investment-assistant | grep -E 'state|pid'
   curl --fail --silent --show-error http://127.0.0.1:8787/api/account
   ```

   重载后 `/api/account` 与 `/api/today` 的 `account.exposure` 应有值；页面的「工具」面板应列出 38 个工具。
4. **核对账户页的仓位占比**（接口与页面已核对；与券商对账需用户自己看）：此时如果仓位已高于 60%，系统只显示，不要求卖出，也不产生任何卖出指令（spec §5.3）；`total_cap` 默认值改为 0.6 随第 3 步生效（本机 `config/local.json` 没有设这个键）。
5. **观察并记发布**（观察中，需用户另行授权）：观察到第一次真实的换仓比较，或连续 5 个定时交易日没有触发而简报正常之后，把执行记录补到本文与迁移文档、更新 roadmap 第 7 行与 CHANGELOG 的 3.3.0 发布日期；打 tag 与 push 仍需单独授权。

**执行记录（2026-11-11）**：
- 备份与迁移：见 [migrations-and-backup.md](migrations-and-backup.md#037-与-v33-上线五步第-1-4-步已执行第-5-步观察中)（备份 13,948,556 字节，sha256 `d53bd25e…de475e8`；`applied` 恰为 `037_v3_3_rotation.sql`）。
- 构建：HEAD `b44e60a`，`npm run build` 成功，`web/dist/index.html` 非空。
- 重载：`launchctl kickstart -k gui/$(id -u)/local.investment-assistant`，服务 pid 892 → 71000，状态 running。
- 接口：`/api/account` 与 `/api/today` 的 `account.exposure` 都有值（仓位 0.9855、上限 0.6、剩余额度 0.00、`incomplete` 为假）；今日待办仍只有 RKLB 的 `sell_next_open`，没有出现换仓卖出；`/api/plans` 两份计划（FER、RKLB）的 `sell_instruction` 与 `rotation` 都为空；`v3_rotations` 0 行；对话模式工具 38 个（简报模式 25 个）。
- 页面：首页渲染正常，浏览器控制台无错误。
- 仓位 98.55% 高于 60%：按 spec §5.3 只显示，不产生卖出指令。

## v3.2.2 上线两步（2026-11-10 已执行）

依据 [设计 spec](../../../specs/2026-11-10-v3.2.2-page-cards-and-tool-list-design.md) §10，以下两步在 2026-11-10 经用户授权（「验收并完成发布」）依次执行。本版没有数据库迁移。

1. **重建 `web/dist` 并重载页面服务**：后端简报接口新增 `sections`、`lead`、`footer`、`market` 字段，部署需同时更新后端代码与前端构建产物，再重载本机页面服务。

   ```bash
   git rev-parse HEAD
   cd web && npm run build
   cd ..
   test -s web/dist/index.html
   launchctl kickstart -k gui/$(id -u)/local.investment-assistant
   launchctl print gui/$(id -u)/local.investment-assistant | grep -E 'state|pid'
   curl --fail --silent --show-error http://127.0.0.1:8787/api/briefs/latest
   ```

2. **真实页面核对**：在真实页面上按[设计 spec §12](../../../specs/2026-11-10-v3.2.2-page-cards-and-tool-list-design.md#12-验收)核对九项验收，包括今日与账户卡片、抽屉工具清单、深浅主题与响应式布局。

**执行记录（2026-11-10，本机服务，未启用 Basic）：**

- 上线前三套全量（HEAD `483d72a`）：离线 919 passed / 416 skipped，一次性库 1335 passed，前端 71 个文件 500 passed（`--maxWorkers=2`），svelte-check 951 个文件 0 错误 0 警告。
- 第 1 步：构建 HEAD `483d72a`，`web/dist/index.html` 非空；`launchctl kickstart -k` 后服务 pid 29603 → 52065，`state = running`，首页 200。`/api/briefs/latest`（2026-11-09，final）返回十个小节（`actions` … `unresolved`）、`lead` 为 null、`footer` 以「数据截至 2026-11-09 收盘」开头、`market` 为当天快照（`regime-2`、neutral，无 `watch`）；`/api/briefs/2026-11-06` 返回八个小节与 2026-11-06 的快照。
- 第 2 步核对中发现：页内改 hash（前进 / 后退、`#today` → `#today?session=2026-11-06`）时历史简报一直停在骨架、不发请求（新开页面或用日期下拉切换正常）。修复为 `e235623`（`path` 改为可写 derived，补 `TodayView.test.ts` 用例），定向 20 passed、前端全量 501 passed、svelte-check 0 错误；只重建 `web/dist`（静态资源每次从磁盘读，后端未变，未再重启）。
- 第 2 步页面（修复后）：1600px 宽两栏，右栏 320px，左栏「今日操作」「一句话」「和昨天比变了什么」「持仓」「待入场计划」「研究」「规则名单」「今天下不了结论的」各一张卡，「市场环境」「账户」小节不重复；页内切到 2026-11-06：行情卡交易日 2026-11-06、账户卡标「最新」、今日操作无按钮，后退回最新正常。「账户」页五张卡，「记成交」「记出入金」「对账」在各自标题行（未提交写入）。「工具」面板五组 35 个、写入标记齐全、行不可点、`ws.drawer = tools`（核对后切回「仪表」）。700px 账户与行情并排、抽屉为右侧 Sheet，420px 单列，均无横向滚动；深色主题卡片边框 `rgb(42, 42, 42)`、12px 圆角、无阴影。对话 `f341edc7…` 的 MarketCard 仍是「市场温度」与 `get_market · call:1` 来源行。控制台无错误。
- 真实库没有草稿或出错的简报，§12 第 4 项（「二次确认未完成」、出错简报只显示一条原因、没有简报时照常打开）由 `TodayView.test.ts` 覆盖，未在真实页面上看到。
- 上线时的外观问题：右栏 320px 时行情卡 ETF 表的百分比折行（如 `12.77%`、`-12.98%`）。原因是 `MetricValue` 的 `break-all` 让表格把三列数字压到约 43px 内容宽，不折行需约 340px 的表格宽度；把右栏放到 spec 上限 340px 时卡片内容宽只有 314px，仍然折行。
- 2026-11-11 经用户同意收紧表格修复：`MarketCard` 的 `brief` 形态给 ETF 表加紧凑样式（12px 字、单元格左右 4px、首尾列贴边、百分比不折行），右栏宽度仍是 320px。只重建 `web/dist`（后端未变，未重启）。真实页面量测：1600px 下右栏带 15px 滚动条，表格 279px 正好放下，行高 33px、无数字折行；700px 并排时表格 276px、420px 单列时 362px，均无折行、无横向滚动，深色主题同样。对话与抽屉里的 `MarketCard` 其他形态不变。仍未处理：700px 下账户卡「浮动盈亏」金额折行。

## v3.2.1 工作台前端（2026-11-09 已部署）

`Home.svelte` 是工作台根组件，浏览器前进 / 后退可用：

| hash | 中间区域 |
| --- | --- |
| `#` | 最近对话；没有对话时显示新开空态与五个快捷提问 |
| `#chat/{chat_id}` | 指定对话 |
| `#today`、`#today?session=YYYY-MM-DD` | 今日操作与指定日期简报 |
| `#account`、`#market` | 账户与流水、完整行情 |
| `#plans`、`#plans/{plan_id}` | 计划与持仓；带 id 时展开变化记录 |
| `#watch`、`#watch/{TICKER}`（v3.5） | 关注：名单一览；带股票代码时展开单只体检（取代原来的 `#research`，旧链接落到默认对话） |
| `#retrospect`、`#jobs` | 复盘、定时任务 |
| `#_ui` | 仅开发模式的组件画廊 |
| 未知 hash | 默认对话 `#` |

计划列表首屏之外的对象会单独读取。

对话卡片用 SSE 首帧的 agent_session 与 tool_end 的 call:N 调用 calls 接口；历史回放在卡片进入视口时并发取结果，统一放在回答文字之上。历史 SQL NULL 的 empty 提示、成功 JSON null 的普通空结果、截断结果与取卡失败都有独立提示，不影响文字阅读。页面对象可带入上下文芯片，芯片按固定前缀随原文存储；五句固定的快捷入口可直接发送。切视图、收起侧览与切对话均保留当前 SSE；刷新或关闭页面仍会取消该轮，取消按钮按原对话 id 请求。

所有写入口沿用 preview → 复述确认 → confirmed，完成后共享 store 失效重取并保留简报日期、复盘周与分页。已观察到写工具完成的轮次即使随后出错、取消或断流，也在最终清理时统一刷新一次；只见调用开始不视为已写入，取消不表示回滚。本页操作说明不存消息表。`⌘/Ctrl+K` 在任意完整视图返回最近对话并聚焦提问；设置仍为 Sheet。

本版收尾执行三套全量检查；2026-11-09 经用户授权按设计 spec §15 完成真实库迁移、重建 `web/dist`、重载服务与真实 Pi 冒烟，记录见下节。

## v3.2.1 上线四步（2026-11-09 已执行）

依据 [设计 spec](../../../specs/2026-11-09-v3.2.1-workbench-shell-and-data-views-design.md) §15，以下四步在 2026-11-09 经用户授权（「验收并完成发布」）依次执行，执行记录在本节末尾。

1. **备份真实库并执行 036**：按 [迁移 036 步骤](migrations-and-backup.md#036-与-v321-上线四步2026-11-09-已执行) 先确认只待执行 036、留存工具记录行数，`pg_dump -Fc` 后核对 SHA-256 与 `pg_restore --list`，再运行 `migrate`。验证追踪行、新列类型 / 默认值、旧行数与 NULL 结果；此步通过后再重载新代码。
2. **构建并重载页面服务**（这一步会替换正在服务的前端，收尾测试只用 scratch）：

   ```bash
   git rev-parse HEAD
   cd web && npm run build
   cd ..
   test -s web/dist/index.html
   launchctl kickstart -k gui/$(id -u)/local.investment-assistant
   launchctl print gui/$(id -u)/local.investment-assistant | grep -E 'state|pid'
   curl --fail --silent --show-error --user '<Basic 用户名>' http://127.0.0.1:8787/ -o .local/v3/workbench-index.html
   test -s .local/v3/workbench-index.html
   ```

   未启用 Basic 时去掉 `--user`；启用时交互输入密码，不把密码写进命令或报告。保存构建与重载日志，检查新进程及首页 200；静态资源每次请求从磁盘读取，但本版后端也变了，仍须重载。
3. **真实 Pi 与页面冒烟**：打开 `http://127.0.0.1:8787/#`，确认最近对话；新开对话问「昨天的市场热度怎么样？」，看到 MarketCard 的 `get_market · call:N · {session}` 来源行；刷新后相同引用与数据仍可回放。逐个打开仪表 / 行情 / 定时任务侧览、七个完整视图，切浅深主题并用窄屏验证 Sheet 互斥。保留对话 id、agent_session、call:N 与界面证据；此步会使用真实运行时并写入对话 / 调用记录。

   ```bash
   curl --fail --silent --show-error --user '<Basic 用户名>' http://127.0.0.1:8787/api/market -o .local/v3/workbench-market.json
   curl --fail --silent --show-error --user '<Basic 用户名>' http://127.0.0.1:8787/api/runs -o .local/v3/workbench-runs.json
   curl --fail --silent --show-error --user '<Basic 用户名>' http://127.0.0.1:8787/api/ledger -o .local/v3/workbench-ledger.json
   .venv/bin/python - <<'CHECK'
   import json
   from pathlib import Path
   def read(name):
       return json.loads(Path(f'.local/v3/workbench-{name}.json').read_text())
   assert {'session', 'calc_version', 'label', 'breadth', 'etf_table', 'watch'} <= read('market').keys()
   runs = read('runs')
   assert {'schedule', 'runs'} <= runs.keys()
   assert {'weekdays', 'hour', 'minute', 'tz', 'next_at'} <= runs['schedule'].keys()
   assert runs['schedule']['tz'] == 'Asia/Shanghai'
   assert runs['schedule']['next_at'].endswith('+08:00')
   assert {'trades', 'cash_flows', 'equity', 'voids'} <= read('ledger').keys()
   print('workbench API shapes verified')
   CHECK
   ```

   另用浏览器 Network 核对 calls 响应 `{ ref, tool, args, result, error, called_at, truncated, result_available }` 与卡片一致。完整形状见本页接口清单与 spec §11。若没有成功运行，market 应为 404 `no_run`，runs 仍含 schedule；这只验证空库路径，尚不能通过真实 MarketCard 冒烟，不为此自动触发每日任务。
4. **记录通过并发布**：前三步通过后，把备份校验、036 applied 输出、构建 HEAD、服务 pid、API 与真实 Pi 回放证据补到本文与迁移文档；将 CHANGELOG 的 v3.2.1 未发布段改为实际日期，更新 roadmap 的 v3.2 行。验证：

   ```bash
   git diff --check
   env -u INVESTMENT_ASSISTANT_DATABASE_URL -u INVESTMENT_ASSISTANT_TEST_DATABASE_URL -u TEST_DATABASE_URL .venv/bin/python -m pytest tests/test_docs_links.py -q
   git diff -- CHANGELOG.md docs/roadmap.md docs/operations/local-service.md docs/operations/migrations-and-backup.md
   ```

   推送与打 tag 仍需各自授权。

**执行记录（2026-11-09，真实库与本机服务）：**

- 上线前三套全量：离线 910 passed / 412 skipped，一次性库 1322 passed，前端 68 个文件 472 passed；`npm run build` 的 svelte-check 943 个文件 0 错误 0 警告。
- 第 1 步：迁移 036 已执行，备份与核对见 [迁移文档](migrations-and-backup.md#036-与-v321-上线四步2026-11-09-已执行)。
- 第 2 步：构建 HEAD `97c5e53`，`web/dist/index.html` 非空；`launchctl kickstart -k` 后服务 pid 70480 → 29603，`state = running`，首页 200（未启用 Basic）。
- 第 3 步接口：`/api/market` 200（`session` 2026-11-06、`calc_version` `regime-2`、`label` neutral、`watch` 5 只）；`/api/runs` 200（8 次运行，`schedule` 周二至周六 11:30 `Asia/Shanghai`，`next_at` `2026-11-10T11:30:00+08:00`）；`/api/ledger` 200（成交 1、出入金 1、对账 0、作废 0）；`/api/today.counts` 为 `{actions 1, holdings 1, pending 3, watching 1}`；上面的形状校验脚本输出 `workbench API shapes verified`。
- 第 3 步真实 Pi：`#` 打开最近对话、抽屉缺省「仪表」。新开对话 `f341edc74edf4196a3890b81bedc5536` 点快捷提问「昨天市场热度」，先出现「调用中」占位，随后换成 MarketCard，来源行 `get_market · call:1 · 2026-11-06 · regime-2`；助手消息 `agent_session = chat-f341edc74edf4196a3890b81bedc5536-1`、`tool_refs = ['call:1']`；`v3_tool_calls` 该行工具名为裸名 `get_market`、`result` 2182 字节、`truncated` 为假；calls 接口 200、`result_available` 为真，换成别的对话的 `agent_session` 得到 404 `unknown_call`。对话标题写成「昨天的市场热度怎么样？」并归入「今天」。刷新后回放出同一张卡（同一 `call:1`），在回答文字之上。
- 第 3 步页面：七个 hash（含 `#plans/1`）都渲染对应标题，未知 hash 回到对话；仪表 / 行情 / 定时任务三个侧览都能打开；深色主题生效；900px 宽度下左栏与侧览变成 Sheet，打开左栏时只有一个对话框；控制台无错误。
- 已知外观问题（不阻断发布）：288px 侧览里的 ETF 表数字会折行（如 `8.1` / `9%`）；窄屏左栏 Sheet 比栏宽，右侧留白。

## 常用操作

```bash
# 加载（仅在服务未加载时使用；当前服务已运行）
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.investment-assistant.plist
```

```bash
# 停止（卸载当前加载的服务；plist 保留，下次登录仍会加载）
launchctl bootout gui/$(id -u)/local.investment-assistant
```

```bash
# 彻底卸载（停止并删除 plist，之后登录不再启动）
launchctl bootout gui/$(id -u)/local.investment-assistant
rm ~/Library/LaunchAgents/local.investment-assistant.plist
```

服务在运行时：

```bash
# 重启（改了 .env 之后）
launchctl kickstart -k gui/$(id -u)/local.investment-assistant

# 看服务是否在跑
launchctl print gui/$(id -u)/local.investment-assistant | grep -E 'state|pid'

# 健康检查：首页应返回 200（配置了密码时加 -u 用户名:密码）
curl -i http://127.0.0.1:8787/
```

前端构建产物在每次请求时从磁盘读取，`cd web && npm run build` 之后不必重启。`web/dist` 不入库。

## 路径

| 用途 | 本机位置 |
| --- | --- |
| 服务日志 | `~/Library/Application Support/investment-assistant/logs/service.stdout.log`、`service.stderr.log`（plist 里的 `StandardOutPath` / `StandardErrorPath`） |
| 事实任务草稿目录 | `INVESTMENT_ASSISTANT_RUNTIME_BASE` 下的 `briefs/`，本机为 `~/Library/Application Support/investment-assistant/briefs/`，见 [v3-facts.md](v3-facts.md) |
| 配置文件（`INVESTMENT_ASSISTANT_CONFIG`） | `config/local.json` |
| 迁移前备份、验收证据 | `.local/`（不入库） |

## 认证

配置 `SERVER_PWD`（或 `HERMES_DASHBOARD_PASSWORD`，前者优先）后，全部路径都要 HTTP Basic，用户名取 `HERMES_DASHBOARD_USER`（默认 `jianjustin`）。密码为空即无认证，只适合只监听 `127.0.0.1` 的本机服务。`start.command` 启动时地址被强制为 `127.0.0.1`；直接运行 `python -m investment_assistant.api.server` 并把 `HERMES_DASHBOARD_HOST` 设成非本机地址时，需要同时设置 `HERMES_DASHBOARD_ALLOW_PUBLIC=1` 和密码，否则拒绝启动。
