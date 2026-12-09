# 文档检查记录（AC-43、AC-46、AC-52）

按任务追加：T12 写运维文档，T13 写其余活文档，T14 写链接检查与残留检索。

## T12：运维文档（`docs/operations/`、`docs/README.md`）

### 归档与改写

| 原文 | 处理 |
| --- | --- |
| `docs/operations/local-service.md`（Python 外壳服务） | 整个挪进 `docs/archive/v3/operations/`，文件头注明归档，指向 `backend/README.md`；`docs/operations/` 没有同名的 Go 版（Go 的服务、端口、接口见 `backend/README.md`，部署见 `deploy/README.md`，切换见 `go-cutover.md`） |
| `docs/operations/pi-unattended.md`（Pi 可行性，v3 第 0 步） | 整个挪进归档；Go 版 agent 的运行已在 `go-agent.md` |
| `daily-run.md`、`migrations-and-backup.md`、`v3-facts.md`、`backtest.md` | 原文挪进归档（文件头指向 Go 版），原位置写 Go 版：命令一律是 `ia …`；业务说明保留；各次真实库执行、试跑、冒烟、验收对照表、实测记录留在归档原文，Go 版里以链接指向 |
| `go-agent.md`、`go-daily.md`、`go-yfinance-parity.md` | 去掉 Python 命令：pi-unattended 链接改指归档；`mcpconfig.py` 对照节改为冻结夹具；`contracts/…` 改成 `backend/testdata/…`；「与 Python 版互斥」改成切换期间的口吻、测试说明不再要 `IA_TEST_PYTHON`；`go-yfinance-parity.md` 的「重跑」「采集对照」两节注明命令已随 Python 删除 |
| `go-shadow-run.md` | T9 已按 `--legacy-root` 改写，T12 没动 |

`docs/README.md`：「系统现在是什么样」改为第 0–6 期完成、待用户验收与切换；运维表更新到 Go 版，新增「v3 运维文档（已归档）」表；删去指向 `scripts/README.md` 的行；维护规则里的 `tests/test_docs_links.py` 改为 `backend/scripts/docslinks_test.go`（T14 建），并加了一句归档规则。

移动带来的链接：归档文件里的相对链接按新位置重算（归档目录内链接检查 0 处断）；`docs/roadmap.md`、`docs/getting-started.md`、`CHANGELOG.md` 里指向被移走文档的链接改到归档位置（只改路径、不改正文；CHANGELOG 的已有条目文字没动，历史条目保留，见 K12），指向仍在原位的文档且带锚点的执行记录链接也改到归档（锚点在归档原文里）。

### Step 5 核对：`git grep -n 'python -m\|\.venv\|pytest\|pip install\|start.command\|requirements.txt\|pyproject.toml' -- docs/operations docs/README.md`

命中全部是有意保留，逐条：

| 文件:内容 | 保留理由 |
| --- | --- |
| `docs/README.md`（归档表里 `local-service.md` 一行写到 `start.command`） | 描述被归档文档的内容 |
| `go-agent.md`「`.pi/mcp.json` 的内容」对照表里 Python 一列的 `.venv` | 对照表说明 Python 版是怎么写这份配置的；Go 一侧由冻结夹具 `mcpconfig_python.json` 守着 |
| `go-cutover.md`：`.venv/bin/python -c …`（第 1 步读库地址）、`.venv`（合并后回滚的符号链接）、`.venv/bin/python -m investment_assistant.daily run`（回滚后手工补跑）、附录 A 的 `./start.command` 与 `investment_assistant.api.server` | 切换手册的合并前步骤与回滚都在 Python 检出里执行，这些命令是执行时的事实；T10 的 `TestCutoverManual` 检查过手册的其余部分 |
| `go-shadow-run.md`：`.venv/bin/python`（`--python` 的例子）、第 175 行 `python -m investment_assistant.facts run` 的 `TypeError` 记录 | 影子运行的 Python 一侧靠保留 Python 的检出；第 175 行是一条已知现象的说明（Python 版自己的 bug，影子工具如何绕开） |
| `go-yfinance-parity.md`：`python -m scripts.contracts.export_yahoo`、`.venv/bin/python -m …`、「已尝试的修正」里的 Python 说明 | 第 0 期闸门的复现记录；这两节顶部已加第 6 期说明：命令已随 Python 删除，保留作记录 |

### 链接

`docs/` 活文档、`README.md`、`backend/`、`frontend/`、`deploy/` 的相对链接（跳过围栏代码块与行内代码，同 T14 的口径）用临时脚本查过：T12 之后只剩 `README.md → contracts/README.md`（`contracts/` 在 T8 搬走，根 `README.md` 属 T13）；T14 的正式检查接手。

## T13：其余活文档

### 改了什么

| 文件 | 处理 |
| --- | --- |
| `README.md` | 重写为 Go / React：现在能做什么（`ia daily run`、`agent mcp` 32 个工具、gateway 托管的页面、`ia facts`）、服务关系图（mermaid）、快速开始（`npm ci` / `go build -o bin/`）、四套测试命令；去掉 `./start.command`、`.venv`、`web/`、`contracts/` |
| `docs/getting-started.md` | 重写：前置（Go 1.23、Node 22、PostgreSQL 17）、`.env` 变量表（链到 backend/README 的完整表）、`ia migrate`、`backend/scripts/dev.sh`、`npm run dev`、四套测试；配置文件与关注名单两节原样保留（只改了 `nasdaq100.json` 的目录说法）；常见问题改成 Go 的说法 |
| `docs/design-system.md` | Svelte 5 / shadcn-svelte / Bits UI 改为 React 19 / shadcn/ui / Radix UI；§6 的路径换成 `frontend/src/components/{ui,domain}/`，props 里的 snippet、`bind:` 改成 `ReactNode`、受控的 `open` + `onOpenChange`；6.2.1–6.2.4 整段重写为 `features/`、`shell/`、`api/` 的对应；守护改指 `frontend/src/design-guards.test.ts`；维护表的路径换成 React 的文件 |
| `docs/roadmap.md` | 第 12 步状态加第 6 期并写「第 0 – 6 期完成，待用户验收与切换」 |
| `CHANGELOG.md` | 新增 `[4.0.0 第 6 期] - 未发布`：路径变化、`--legacy-root`、Go 测试不再要 Python、切换手册、第 5 期审查遗留；已有条目文字没动 |
| `CLAUDE.md` | 只改测试分级一条（`git diff CLAUDE.md` 一行删一行增） |
| `backend/OWNERSHIP.md` | 去掉「Python 仍在写」；临时例外的理由改成具体的单事务原因（事实任务里计划复查、体检、信号同事务；总结与工具调用记录同事务）；`grep -in python` 剩下的命中见下表 |
| `backend/README.md`、`frontend/README.md`、`deploy/README.md` | 标题去掉「迁移中」，现状改为第 0 – 6 期完成待切换；`frontend/README.md` 删除已不存在的 `web-parity.test.ts` 与「页面对照」一节（`scripts/page-parity.mjs` 已随 T11 删除），「从 `web/` 移植的部分」改为历史说明；`deploy/README.md`、gateway plist 注释与 `deploy_render_test.go` 注释里的 `start.command` 改成不依赖它的说法 |

### 组件清单对照（`design-system.md` §6.1、§6.2 与 `frontend/src/components/{ui,domain}/`）

`frontend/src/routes/UiGallery.test.tsx` 逐个比对文档两张表的第一列与画廊的 `data-component`：通过（T13 跑过这个测试文件，另有 `design-guards.test.ts` 与 `components/domain/`，共 40 个用例）。

| 差异 | 说明 |
| --- | --- |
| 目录里有、两张表里没有：`Markdown`、`PageCard`、`QueryBlock`、`TonePill` | 页面级组件，画廊不展示（画廊只对应两张表）；在 §6.2.1 的一张小表里登记，不进 §6.1、§6.2，免得画廊测试要求画廊也展示 |
| 目录里有、文档没有同名行：`sonner.tsx` | 文档以 `Toast`（`notify` 与 `Toaster`）登记，路径写 `ui/sonner.tsx` |
| 文档里的 `Table`、`Dialog` 括注 | 括注在 `DataTable`、`ConfirmDialog` 行里（底层 `ui/table.tsx`、`ui/dialog.tsx`） |
| §6.1 里 `DataTable`、`ConfirmDialog`、`TabNav`、`Field` 的路径 | 在 `components/domain/`（React 版放领域层），表第一列保持不变 |

### 文档里写到的路径

`design-system.md` 中反引号里的 `.ts/.tsx/.css/.json` 路径逐个核对（相对 `frontend/src` 及其 `components`、`features`、`shell`、`lib`、`api`、`styles` 子目录，`components.json` 在 `frontend/`）：全部存在。

### `grep -in python backend/OWNERSHIP.md` 的命中

- 第 10 行：说明切换前线上仍是 Python 在写、手册要求先停掉它的 LaunchAgent——这是切换时的事实，保留。
- 第 76–81 行（`price_bars` 等六行）：「这套读法在影子运行里与 Python 版逐项对过」——对照事实，保留。

### 仍有「Python」字样的活文档（有意保留）

- `backend/README.md`：「与 Python 的已知差异」「`.env` 的解析规则与 Python 的差异」等对照节，以及 gateway 的 `IA_PYTHON_UPSTREAM` 兜底（代码仍有这个设置，第 6 期不动）；这些是对照事实，不是「Python 仍在运行」的说法。
- `CHANGELOG.md`：历史条目。
- `docs/design-system.md` 第 3 行与状态词汇表两处：说明词汇的来历。

### getting-started 照做记录（`.local/` 下的干净检出，库 `p6_getting_started`，用完已删库与 worktree）

在 HEAD（T12 提交）的 detached worktree 里，按新 `docs/getting-started.md` 的顺序逐条执行：

| 步骤 | 命令 | 结果 |
| --- | --- | --- |
| 前端 | `cd frontend && npm ci && npm run build` | 通过，产出 `dist/`（`npm ci` 只有 fsevents 的 install-scripts 提示） |
| 后端 | `cd backend && GOTOOLCHAIN=local go build -o bin/ ./cmd/gateway … ./cmd/ia` | 通过，`bin/` 下七个可执行文件 |
| 建库 | `createdb -h 127.0.0.1 -p 55433 -U test p6_getting_started`；`backend/bin/ia migrate` | 一行 JSON，`applied` 为 001–041，再跑一次 `{"applied":[],"count":0}` |
| 示例数据 | `psql … -f backend/testdata/http/seed.sql` | 通过，`v3_plans` 3 行 |
| 起服务 | `backend/scripts/dev.sh`（`INVESTMENT_ASSISTANT_DATABASE_URL` 指向上面的库） | 六个服务就绪，`GET :8790/healthz` → `{"status":"ok"}`，`/` → 200，`/api/plans?group=holdings` 返回种子里的两份持仓计划 |
| 开发服务器 | `cd frontend && npm run dev` | `:5173` 返回 200，`/healthz` 经代理 200 |
| 命令行 | `ia daily settings show`、`ia facts show` | 前者输出 `{"runtime": "fake", …}`；后者在没有草稿的库上打印空草稿标题（没跑 `facts run`、`backtest-fetch`：它们联网，也不在文档的「照做」范围内） |
| 收尾 | 停服务（没有残留监听）、`dropdb`、`git worktree remove --force` | `p6_%` 库无残留，`git worktree list` 里没有 `.local/gs-wt` |

文档里的四套测试命令没有在这里跑（测试分级：留给 T15）。照做过程没有发现需要改文档的出入。

## T14：残留检索（AC-52）

命令：`git grep -n 'investment_assistant\|\.venv\|pytest\|python -m\|svelte\|web/' -- . ':!docs/archive' ':!docs/specs' ':!docs/plans' ':!docs/team'`，T14 提交前共 2793 行命中。逐行的原始输出在 `.local/t14-grep.txt`（不入库）。T12、T13 已把活文档里能改的命令与路径改掉；剩下的都是下面八类，**没有一条是「活文档里让读者照着执行一个已删除的命令」**（G、F 类里的命令都带「已删除」「回滚时」之类的限定，见各条理由）。

| 类 | 行数 | 范围 |
| --- | --- | --- |
| A | 2570 | 冻结的契约夹具 |
| B | 88 | `CHANGELOG.md` 历史条目 |
| C | 38 | 概念卡 `sources:` |
| D | 56 | Go / TS 的注释与测试 |
| E | 2 | `roadmap.md` 历史行 |
| F | 19 | 切换、影子、对照、agent 对照的运维文档 |
| G | 17 | 前端 README 与设计标准里的 `web/` |
| H | 3 | `backend/testdata/README.md` |

### A 冻结的契约夹具（2570 行）

`backend/testdata/golden/`、`brief/`、`cli/` 与 `internal/agent/runtime/testdata/` 里的 JSON 与文本。命中的是每条金样的 `source` 字段（Python 纯函数的全名，如 `investment_assistant.execution.basis`）和 Python 命令行帮助输出里的程序名。这些夹具冻结（`backend/testdata/README.md`）：它们是 Python 当时的输出，来源名正是它们要保留的信息；改了来源名，夹具就不再是 Python 的结果。按目录与来源名统计：

| 目录 | 行数 |
| --- | --- |
| `backend/internal/agent/runtime/testdata/` | 1 |
| `backend/testdata/brief/` | 76 |
| `backend/testdata/cli/daily/` | 6 |
| `backend/testdata/golden/account/` | 91 |
| `backend/testdata/golden/adapters/bars/` | 13 |
| `backend/testdata/golden/adapters/earnings/` | 18 |
| `backend/testdata/golden/adapters/filing_analysis/` | 13 |
| `backend/testdata/golden/adapters/fred/` | 6 |
| `backend/testdata/golden/adapters/fundamentals/` | 28 |
| `backend/testdata/golden/adapters/news/` | 3 |
| `backend/testdata/golden/adapters/sec_directory/` | 5 |
| `backend/testdata/golden/adapters/sec_filings/` | 13 |
| `backend/testdata/golden/adapters/sec_text/` | 13 |
| `backend/testdata/golden/adapters/sector/` | 10 |
| `backend/testdata/golden/adapters/universe/` | 8 |
| `backend/testdata/golden/basis/` | 549 |
| `backend/testdata/golden/brief_discord/` | 5 |
| `backend/testdata/golden/calendar/` | 6 |
| `backend/testdata/golden/checkup/` | 23 |
| `backend/testdata/golden/collect/` | 8 |
| `backend/testdata/golden/facts/` | 18 |
| `backend/testdata/golden/htmltree/` | 15 |
| `backend/testdata/golden/identity/` | 15 |
| `backend/testdata/golden/indicators/` | 39 |
| `backend/testdata/golden/notify/` | 19 |
| `backend/testdata/golden/plan/` | 998 |
| `backend/testdata/golden/regime/` | 5 |
| `backend/testdata/golden/retrospect/` | 411 |
| `backend/testdata/golden/rules/` | 20 |
| `backend/testdata/golden/signals/` | 18 |
| `backend/testdata/golden/swings/` | 8 |
| `backend/testdata/golden/targets/` | 93 |
| `backend/testdata/golden/utf8_replace/` | 12 |
| `backend/testdata/golden/weekly/` | 4 |

来源名（`investment_assistant.*`，每行一个计数）：

- `investment_assistant.execution.basis` ×424
- `investment_assistant.execution.plan_line.holding_check` ×400
- `investment_assistant.execution.plan_line.next_action` ×200
- `investment_assistant.execution.retrospect.deviation_tags` ×100
- `investment_assistant.execution.retrospect.hypothetical` ×100
- `investment_assistant.execution.retrospect.plan_record` ×100
- `investment_assistant.execution.plan_line.close_outcome` ×82
- `investment_assistant.data.calendar.add_trading_days` ×81
- `investment_assistant.facts.brief.split_brief` ×53
- `investment_assistant.execution.positions.build` ×49
- `investment_assistant.execution.retrospect.is_week_end` ×48
- `investment_assistant.execution.retrospect.week_bounds` ×48
- `investment_assistant.execution.targets.signal_levels` ×48
- `investment_assistant.core.texts` ×46
- `investment_assistant.execution.basis.price_as_of` ×45
- `investment_assistant.data.calendar.nyse_holidays` ×40
- `investment_assistant.execution.plan_line.pending_check` ×40
- `investment_assistant.execution.plan_levels.size` ×40
- `investment_assistant.execution.account.ledger` ×36
- `investment_assistant.execution.targets.adopted_targets` ×34
- `investment_assistant.execution.plan_line.deviations` ×30
- `investment_assistant.data.adapters.fundamentals` ×28
- `investment_assistant.execution.basis.factor_after` ×25
- `investment_assistant.execution.plan_line.held_sessions` ×20
- `investment_assistant.execution.plan_line.split_adjust` ×20
- `investment_assistant.execution.plan_levels.validity` ×20
- `investment_assistant.facts.brief.render_brief` ×19
- `investment_assistant.data.adapters.sec_text` ×18
- `investment_assistant.notify.discord.chunk` ×17
- `investment_assistant.data.sec.extraction` ×15
- `investment_assistant.toolsurface.validation.normalize_ticker` ×15
- `investment_assistant.data.sources.nasdaq.fetch_earnings_date` ×14
- `investment_assistant.analysis.checkup.checkup` ×14
- `investment_assistant.analysis.signals.signals_on` ×14
- `investment_assistant.data.adapters.bars._fetch` ×13
- `investment_assistant.data.sec.extraction.analyze_filing` ×13
- `investment_assistant.data.adapters.sec_listing` ×13
- `investment_assistant.analysis.rules.evaluate` ×13
- `investment_assistant.data.sec.extraction.analyze_files` ×12
- `investment_assistant.execution.targets.tranche_shares` ×11
- `investment_assistant.data.adapters.sector` ×10
- `investment_assistant.execution.basis.bars_as_of` ×10
- `investment_assistant.execution.plan_levels.earnings_flags` ×10
- `investment_assistant.execution.plan_levels.rule_levels` ×10
- `investment_assistant.data.adapters.universe.load` ×8
- `investment_assistant.data.tally.Tally.row` ×8
- `investment_assistant.execution.retrospect.rule_stats` ×8
- `investment_assistant.data.calendar.last_completed_trading_day` ×7
- `investment_assistant.analysis.swings.swing_points` ×7
- `investment_assistant.data.adapters.fred` ×6
- `investment_assistant.analysis.background` ×6
- `investment_assistant.analysis.pool.from_watchlist` ×6
- `investment_assistant.derivation.indicators.price.atr` ×6
- `investment_assistant.derivation.indicators._price_math` ×6
- `investment_assistant.facts.brief.discord_lines` ×5
- `investment_assistant.derivation.indicators.breadth.breadth` ×5
- `investment_assistant.analysis.rules.precondition` ×5
- `investment_assistant.data.adapters.earnings.fetch_next` ×4
- `investment_assistant.facts.coverage.coverage` ×4
- `investment_assistant.facts.factors.industry_strength` ×4
- `investment_assistant.derivation.indicators.price.indicators` ×4
- `investment_assistant.derivation.indicators.fiscal.financial_series` ×4
- `investment_assistant.derivation.indicators.breadth.sector_strength` ×4
- `investment_assistant.analysis.regime.snapshot` ×4
- `investment_assistant.execution.retrospect.weekly_summary` ×4
- `investment_assistant.facts.brief.render_weekly` ×4
- `investment_assistant.execution.account.reconcile` ×3
- `investment_assistant.execution.account.sizing_snapshot` ×3
- `investment_assistant.facts.market.market_view` ×3
- `investment_assistant.derivation.indicators.breadth.macro_view` ×3
- `investment_assistant.derivation.indicators.fiscal.performance_view` ×3
- `investment_assistant.derivation.indicators.fiscal.valuation_view` ×3
- `investment_assistant.execution.retrospect.validity_window` ×3
- `investment_assistant.analysis.signals.signals_at` ×3
- `investment_assistant.facts.brief.render_error_brief` ×2
- `python -m investment_assistant.daily settings set ` ×2
- `python -m investment_assistant.daily settings set` ×2
- `investment_assistant.data.adapters.news.normalize_yfinance` ×2
- `investment_assistant.data.calendar.is_trading_day` ×2
- `investment_assistant.analysis.checkup.key_levels` ×2
- `investment_assistant.notify.discord.render_discord` ×2
- `investment_assistant.toolsurface` ×1
- `investment_assistant.facts.exposure.exposure` ×1
- `python -m investment_assistant.daily run ` ×1
- `python -m investment_assistant.daily run` ×1
- `investment_assistant.data.adapters.news.filing_news` ×1
- `investment_assistant.data.adapters.bars.latest_closed_session` ×1
- `investment_assistant.data.calendar.trading_days_between` ×1
- `investment_assistant.analysis.checkup` ×1
- `investment_assistant.facts.factors.regime_tier` ×1
- `investment_assistant.derivation.indicators.screen_metrics` ×1
- `investment_assistant.analysis.regime.label` ×1
- `investment_assistant.analysis.rules.earnings_session` ×1
- `investment_assistant.analysis.rules.filing_session` ×1
- `investment_assistant.analysis.signals.SignalParams` ×1
- `investment_assistant.analysis.swings.swing_low_since` ×1

### B `CHANGELOG.md` 历史条目（88 行）

变更记录是历史：每一版当时的命令与路径照原样保留（只有指向被移走文档的链接路径在 T12 改过）。第 6 期新条目（T13 写）里的命中是在描述被删除的东西。行号：11、40、114、115、123、200、201、207、213、226、230、244、245、246、254、256、260、271、273、298、307、319、327、350、351、355、362、363、368、376、401、437、455、457、471、505、516、518、519、521、522、523、525、531、532、568、620、628、629、645、678、684、688、692、693、694、696、697、699、705、707、711、713、719、721、736、737、747、748、761、788、789、790、794、810、934、941、958、1107、1124、1193、1205、1242、1259、1297、1309、1364、1423。

### C 概念卡 `sources:`（38 行）

`docs/knowledge/concepts/*.md` 的 `sources:` 行记录每张概念卡的依据在哪份（现已删除的）Python 源码里。概念卡由 Go 的 `get_concept` 读取并展示，`sources:` 是元数据、不是命令；改写它们等于改概念卡内容（概念卡有版本），不在本期范围。文件：
`indicator.atr14.md`, `indicator.breadth.md`, `indicator.dollar_volume_20.md`, `indicator.gap.md`, `indicator.high_low.md`, `indicator.hy_oas.md`, `indicator.moving_average.md`, `indicator.regime.md`, `indicator.registry.md`, `indicator.screen_rs.md`, `indicator.sector_strength.md`, `indicator.t10y2y.md`, `indicator.volatility_20.md`, `indicator.volume_ratio.md`, `plan.backtest.md`, `plan.context_flags.md`, `plan.earnings.md`, `plan.entry_type.md`, `plan.entry_zone.md`, `plan.open_scenarios.md`, `plan.own.md`, `plan.ref_price.md`, `plan.retrospect.md`, `plan.signals.md`, `plan.sizing.md`, `plan.status.md`, `plan.stop.md`, `plan.targets.md`, `plan.validity.md`, `plan.watchlist.md`, `rule.abnormal_move.md`, `rule.earnings_gap_down.md`, `rule.earnings_gap_up.md`, `rule.new_filing.md`, `rule.plan_stop.md`, `rule.plan_target.md`, `rule.position_drawdown.md`, `rule.trend_break.md`。

### D Go / TS 的注释与测试（56 行）

| 文件:行 | 理由 |
| --- | --- |
| `backend/cmd/ia/daily.go:3` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/cmd/ia/daily_lock_test.go:9` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/cmd/ia/disposable_test.go:33` | 守护测试的反例：`investment_assistant` 是真实库的库名，测试要证明它被拒绝 |
| `backend/cmd/ia/disposable_test.go:35` | 守护测试的反例：`investment_assistant` 是真实库的库名，测试要证明它被拒绝 |
| `backend/cmd/ia/disposable_test.go:39` | 守护测试的反例：`investment_assistant` 是真实库的库名，测试要证明它被拒绝 |
| `backend/cmd/ia/disposable_test.go:87` | 守护测试的反例：`investment_assistant` 是真实库的库名，测试要证明它被拒绝 |
| `backend/cmd/ia/facts.go:3` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/cmd/ia/shadow.go:246` | `--legacy-root` 检出里的目录名与帮助文字：影子工具从保留 Python 的检出（`68e8a440`）里取 `investment_assistant/` |
| `backend/cmd/ia/shadow.go:266` | `--legacy-root` 检出里的目录名与帮助文字：影子工具从保留 Python 的检出（`68e8a440`）里取 `investment_assistant/` |
| `backend/cmd/ia/shadow.go:442` | `--legacy-root` 检出里的目录名与帮助文字：影子工具从保留 Python 的检出（`68e8a440`）里取 `investment_assistant/` |
| `backend/cmd/ia/shadow_legacy_test.go:29` | `--legacy-root` 检出里的目录名与帮助文字：影子工具从保留 Python 的检出（`68e8a440`）里取 `investment_assistant/` |
| `backend/cmd/ia/shadow_legacy_test.go:33` | `--legacy-root` 检出里的目录名与帮助文字：影子工具从保留 Python 的检出（`68e8a440`）里取 `investment_assistant/` |
| `backend/cmd/ia/shadow_legacy_test.go:71` | `--legacy-root` 检出里的目录名与帮助文字：影子工具从保留 Python 的检出（`68e8a440`）里取 `investment_assistant/` |
| `backend/cmd/ia/shadow_legacy_test.go:91` | `--legacy-root` 检出里的目录名与帮助文字：影子工具从保留 Python 的检出（`68e8a440`）里取 `investment_assistant/` |
| `backend/cmd/ia/shadow_legacy_test.go:93` | `--legacy-root` 检出里的目录名与帮助文字：影子工具从保留 Python 的检出（`68e8a440`）里取 `investment_assistant/` |
| `backend/cmd/ia/shadow_test.go:149` | 守护测试的反例：`investment_assistant` 是真实库的库名，测试要证明它被拒绝 |
| `backend/cmd/ia/shadow_test.go:157` | 守护测试的反例：`investment_assistant` 是真实库的库名，测试要证明它被拒绝 |
| `backend/internal/agent/runtime/mcpconfig_test.go:171` | 冻结夹具里的 Python 来源名 `investment_assistant.*`：测试核对夹具的 `source` 字段，改不得 |
| `backend/internal/agent/runtime/mcpconfig_test.go:172` | 冻结夹具里的 Python 来源名 `investment_assistant.*`：测试核对夹具的 `source` 字段，改不得 |
| `backend/internal/agent/runtime/mcpconfig_test.go:208` | 冻结夹具里的 Python 来源名 `investment_assistant.*`：测试核对夹具的 `source` 字段，改不得 |
| `backend/internal/agent/service/busycode_test.go:5` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/domain/calendar/calendar.go:1` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/domain/rules/rules_test.go:70` | 冻结夹具里的 Python 来源名 `investment_assistant.*`：测试核对夹具的 `source` 字段，改不得 |
| `backend/internal/gateway/auth.go:15` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/gateway/static.go:13` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/marketdata/datasource/yahoo/yahoo.go:2` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/platform/config/assistant.go:1` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/platform/config/assistant.go:22` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/platform/config/config.go:116` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/platform/db/migrate.go:18` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/platform/golden/golden_test.go:68` | 冻结夹具里的 Python 来源名 `investment_assistant.*`：测试核对夹具的 `source` 字段，改不得 |
| `backend/internal/platform/httpx/policy.go:1` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/platform/runlock/locktest/locktest.go:6` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/platform/runlock/runlock_test.go:210` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/platform/runlock/runlock_test.go:275` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/research/facts/market.go:1` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/research/facts/observations_test.go:19` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/internal/research/shadow/shadow_test.go:142` | 守护测试的反例：`investment_assistant` 是真实库的库名，测试要证明它被拒绝 |
| `backend/internal/scheduler/notify/message.go:1` | Go 注释的出处说明：这段逻辑移植自已删除的 Python 模块（最后版本 `68e8a440`），读代码时用来对照 |
| `backend/migrations/033_drop_v2_tables.sql:4` | 迁移文件冻结（100% 重命名、内容不改，AC-24/26），注释里的旧命令名不动 |
| `backend/scripts/devscript_test.go:17` | 守护测试的反例：`investment_assistant` 是真实库的库名，测试要证明它被拒绝 |
| `frontend/src/features/bring.test.tsx:1` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/features/bring.test.tsx:100` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/features/chat/ResultCards.tsx:1` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/features/chat/chat.test.tsx:156` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/features/chat/labels.ts:1` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/features/chat/panel.test.tsx:1` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/features/retrospect/retrospect.test.tsx:116` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/features/today/TodayPage.tsx:1` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/features/writes/CashFlowForm.tsx:1` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/features/writes/ReconcileForm.tsx:1` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/features/writes/TradeForm.tsx:1` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/page-states.test.tsx:221` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/page-states.test.tsx:236` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/shell/layout.ts:1` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |
| `frontend/src/shell/tool-catalog.ts:1` | TS 注释的出处说明：这段逻辑与用例来自已删除的 `web/`（最后版本 `68e8a440`） |

### E `roadmap.md` 历史行（2 行）

| 文件:行 | 理由 |
| --- | --- |
| `docs/roadmap.md:17` | 第 8、9 步的历史行（A 股与市场档案的做法与撤销），按当时的做法描述，roadmap 的历史行不改写 |
| `docs/roadmap.md:52` | 第 8、9 步的历史行（A 股与市场档案的做法与撤销），按当时的做法描述，roadmap 的历史行不改写 |

### F 运维文档（19 行）

| 文件:行 | 理由 |
| --- | --- |
| `docs/operations/go-agent.md:111` | Python 与 Go 的对照表：说明 Python 版是怎么写 Pi 配置的，Go 一侧由冻结夹具 `mcpconfig_python.json` 守着 |
| `docs/operations/go-agent.md:112` | Python 与 Go 的对照表：说明 Python 版是怎么写 Pi 配置的，Go 一侧由冻结夹具 `mcpconfig_python.json` 守着 |
| `docs/operations/go-cutover.md:86` | 切换手册：合并前的步骤与合并后的回滚都在保留 Python 的检出里执行，命令是执行时的事实；T10 的 `TestCutoverManual` 检查过其余部分 |
| `docs/operations/go-cutover.md:244` | 切换手册：合并前的步骤与合并后的回滚都在保留 Python 的检出里执行，命令是执行时的事实；T10 的 `TestCutoverManual` 检查过其余部分 |
| `docs/operations/go-cutover.md:247` | 切换手册：合并前的步骤与合并后的回滚都在保留 Python 的检出里执行，命令是执行时的事实；T10 的 `TestCutoverManual` 检查过其余部分 |
| `docs/operations/go-cutover.md:288` | 切换手册：合并前的步骤与合并后的回滚都在保留 Python 的检出里执行，命令是执行时的事实；T10 的 `TestCutoverManual` 检查过其余部分 |
| `docs/operations/go-cutover.md:327` | 切换手册：合并前的步骤与合并后的回滚都在保留 Python 的检出里执行，命令是执行时的事实；T10 的 `TestCutoverManual` 检查过其余部分 |
| `docs/operations/go-cutover.md:363` | 切换手册：合并前的步骤与合并后的回滚都在保留 Python 的检出里执行，命令是执行时的事实；T10 的 `TestCutoverManual` 检查过其余部分 |
| `docs/operations/go-cutover.md:381` | 切换手册：合并前的步骤与合并后的回滚都在保留 Python 的检出里执行，命令是执行时的事实；T10 的 `TestCutoverManual` 检查过其余部分 |
| `docs/operations/go-shadow-run.md:5` | 影子运行工具的 Python 一侧：靠保留 Python 的检出（`--legacy-root`）与它的 `.venv` |
| `docs/operations/go-shadow-run.md:21` | 影子运行工具的 Python 一侧：靠保留 Python 的检出（`--legacy-root`）与它的 `.venv` |
| `docs/operations/go-shadow-run.md:29` | 影子运行工具的 Python 一侧：靠保留 Python 的检出（`--legacy-root`）与它的 `.venv` |
| `docs/operations/go-shadow-run.md:43` | 影子运行工具的 Python 一侧：靠保留 Python 的检出（`--legacy-root`）与它的 `.venv` |
| `docs/operations/go-shadow-run.md:46` | 影子运行工具的 Python 一侧：靠保留 Python 的检出（`--legacy-root`）与它的 `.venv` |
| `docs/operations/go-shadow-run.md:175` | 影子运行工具的 Python 一侧：靠保留 Python 的检出（`--legacy-root`）与它的 `.venv` |
| `docs/operations/go-yfinance-parity.md:39` | 第 0 期闸门的复现记录：文中已注明命令随 Python 删除，保留作记录 |
| `docs/operations/go-yfinance-parity.md:75` | 第 0 期闸门的复现记录：文中已注明命令随 Python 删除，保留作记录 |
| `docs/operations/go-yfinance-parity.md:80` | 第 0 期闸门的复现记录：文中已注明命令随 Python 删除，保留作记录 |
| `docs/operations/go-yfinance-parity.md:92` | 第 0 期闸门的复现记录：文中已注明命令随 Python 删除，保留作记录 |

### G 前端 README 与设计标准（17 行）

| 文件:行 | 理由 |
| --- | --- |
| `docs/design-system.md:3` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `docs/design-system.md:256` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:3` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:5` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:48` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:50` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:54` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:55` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:56` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:57` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:58` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:59` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:60` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:61` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:62` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:84` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |
| `frontend/README.md:103` | `web/` 的来历说明（照搬了哪些文件、与旧页面的差异）；文中已注明 `web/` 在第 6 期删除、最后版本 `68e8a440` |

### H `backend/testdata/README.md`（3 行）

| 文件:行 | 理由 |
| --- | --- |
| `backend/testdata/README.md:72` | 冻结夹具的来历：说明导出脚本只在 `68e8a440` 里，以及用保留 Python 的检出重新导出的做法 |
| `backend/testdata/README.md:236` | 冻结夹具的来历：说明导出脚本只在 `68e8a440` 里，以及用保留 Python 的检出重新导出的做法 |
| `backend/testdata/README.md:274` | 冻结夹具的来历：说明导出脚本只在 `68e8a440` 里，以及用保留 Python 的检出重新导出的做法 |

### 本任务改掉的命中

- `backend/README.md` 四处「与 `python -m investment_assistant.…` 相同 / 一致」「移植自 `investment_assistant/runtime/`」改成不带命令的说法。
- `backend/testdata/fixtures/tool_results/README.md` 的重新导出命令（`.venv/bin/python -m scripts.dev.export_tool_fixtures`，脚本已删）改为指向 `68e8a440` 的说明，并去掉对已删除的 `test_tool_result_fixtures.py` 的引用（夹具内容未变，只改说明文字；提交信息带 `testdata:` 说明）。

### gateway 的 Python 上游

`gateway` 的 `PythonUpstream` / `IA_PYTHON_UPSTREAM` 与「python → …」日志行按设计 K 条目本期不改行为；它们不含 `investment_assistant`、`.venv`、`pytest`、`python -m`、`svelte`、`web/` 任何一个检索词，所以不在上面的清单里。

### 链接检查

`backend/scripts/docslinks_test.go`（`TestLiveDocLinks`、`TestDocLinkCheckerCatches`）：在仓库上通过；在 `t.TempDir()` 里的样例上只报出普通的坏链接，不报围栏代码块、行内代码、`docs/specs/`、`docs/archive/`、`node_modules/` 里的。T13 提交前用临时脚本查出的 `README.md → contracts/README.md` 已在 T13 随根 README 的重写消失，所以 T14 没有需要再修的坏链接。
