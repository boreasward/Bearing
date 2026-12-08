# 需求：迁移到 Go + React 第 3 期（采集与事实任务）

把投资助手从 Python + Svelte 渐进迁移到 Go + React。第 0 期（地基与闸门）已完成，go-yfinance 对照按用户裁决的办法 A 通过（`adj_close` 相对容差 5e-6，其余逐位相等）。本次运行做**第 3 期**：数据采集、指标与信号等计算、事实任务与回测移植到 Go。线上仍由 Python 采集与出简报，本期 Go 版只在一次性库上跑。

**另有一个运行在同时做第 1+2 期**（读写接口与 React 页面），两边从同一个提交切出，之后由编排者合并。请严格守住下面"文件归属"一节，别碰对方的目录。

## 必读（都在本 worktree 里）

1. `docs/specs/2026-12-05-go-react-migration-design.md`：§6.1 金样、§6.4 影子运行、§7 第 3 期、§8 风险，§11 服务划分，**§12 第 1–3 期的切分与归属（最新，优先）**。
2. 第 0 期成果：`backend/README.md`、`backend/OWNERSHIP.md`、`contracts/README.md`、`docs/operations/go-yfinance-parity.md`；Yahoo 封装 `backend/internal/marketdata/datasource/yahoo/` 已有，直接用。
3. 项目约定 `CLAUDE.md`、`docs/README.md`。
4. Python 现状：
   - 命令 `investment_assistant/facts/__main__.py`：`run [--no-collect] [--trigger scheduled|manual_batch]`、`show [--session]`、`backtest-fetch [--only-missing]`、`backtest-run`。
   - 事实任务 `facts/job.py::run_facts`：采集 → SPY / 基准前置检查（`analysis/rules`）→ market_view、industry_strength → `review.review_plans` → `checkups.build` → `record_signals` → `fill_returns` → `collect_extra` → 覆盖率 → `render_brief`，写 `v3_runs`、体检，产出 `briefs_dir/{session}.draft.md`；缺迁移 040 或基准数据时写错误运行与错误简报。
   - 采集 `facts/collect.py`（`DAILY_FAMILIES`、`EXTRA_FAMILIES`）、注册表 `data/registry.py` 的 9 个适配器（`data/adapters/`：bars、news、earnings（Nasdaq 兜底）、sec_filings、sec_text、fundamentals、sector、fred、universe），写入统一经 `data/repo.py`，每次写 `data_fetch_runs`；抓取策略 `data/fetch_policy.py`、`core/http.py`、`data/http.py`；来源 `data/sources/`、`data/sec/`。
   - 计算：`derivation/indicators/`、`analysis/`（signals、backtest、backtest_stats、rules、checkup、pool、background、regime、swings）、`facts/`（checkups、brief、review、backtest_data、backtest）。
   - 现成金样：`tests/fixtures/numbers_snapshot.json`（59 个用例：指标、rules、plans.atr14 / rule_levels / size、regime、screen、paper_fill）；相关测试 `tests/test_signals.py`、`test_backtest_*.py`、`test_v3_checkups.py`、`test_swings.py` 等的夹具；种子工具 `tests/*_support.py`。

## 本次交付

- **采集（`marketdata` 服务，`127.0.0.1:8791` 起点已有）**：`internal/platform/httpx` 抓取策略（超时、重试、代理、抓取记录，对齐 `core/http.py` 与 `data/fetch_policy.py`）；`internal/marketdata/datasource/` 下 9 个适配器的 Go 版（yahoo 用已有封装；含 Yahoo 拆股前一晚改口径的处理）；采集注册表；写入与 `data/repo.py` 一致（同样的表、同样的去重 / 覆盖规则、同样的 `data_fetch_runs` 记录）。`marketdata` 提供内部接口供事实任务触发采集（`POST /internal/collect` 或同类，经 `internal/clients/marketdata` 调用）。
- **计算（`internal/domain/` 分析侧）**：calendar、indicators、signals、checkup、swings、regime、rules、backtest（含 backtest_stats）的纯函数，与 Python 数值一致。
- **事实任务与回测（`research` 的计算侧）**：`internal/research/model`、`repository`（research 写的表：`v3_runs`、`v3_checkups`、`v3_signals`、`v3_backtest_bars`、`v3_backtest_runs`、`v3_backtest_trades`、`watchlist_items`），事实任务与回测的编排；`ia facts run / show / backtest-fetch / backtest-run`，参数、输出、退出码与 Python 一致；草稿简报写到同样的位置、同样的格式。事实任务写计划与计划事件、信号表的临时例外按 spec §12.2 第 3 条登记在 `OWNERSHIP.md`。
- **金样**：新增 `scripts/contracts/export_golden.py`（分析侧部分），按 spec §6.1 导出 `contracts/golden/<模块>/<用例>.json`，覆盖 `numbers_snapshot.json` 的全部用例以及信号、体检、波段、回测的代表性用例（输入取现有测试夹具与 `contracts/yahoo/` 的真实日线截取，不含账户数据）；Go 测试读同一份文件。比较规则：Decimal 按字符串逐字相等，Python 里本来是 float 的结果按相对误差 1e-9。
- **采集对照**：同一组股票、同一天，Python 与 Go 各采集到两个一次性库，比对写入的行（`adj_close` 按办法 A 的容差，其余逐位相等；资讯按第 0 期对照的口径）。SEC / FRED 等来源也各取一小组样本比对。
- **影子运行工具**（spec §6.4）：一个命令或脚本，给定一个 `pg_dump` 文件和交易日，把它还原到两个一次性库，在一个上跑 Python 的事实任务、另一个上跑 Go 的（都 `--no-collect`，同样的输入），比对草稿简报、体检、信号、计划复查结论与价位，输出差异报告。**本运行里不要接触真实库，也不要自己做真实库的 dump**：用种子数据加真实 Yahoo 取数构造一个交易日的输入，跑通工具并做到零差异；真实库 dump 上连续 5 个交易日的影子运行在合并后由用户安排。
- **文档**：`backend/README.md`（采集、事实任务、`ia facts`、影子运行工具）、`backend/OWNERSHIP.md`、`contracts/README.md`（金样）、新增 `docs/operations/go-shadow-run.md`（影子运行怎么做、怎么读报告）、`docs/roadmap.md` 第 12 步状态。

## 第 0 期审查遗留（先修，各带测试）

第 0 期收尾时做了一次全量代码审查，下面几条归本运行，作为最先的任务修掉：

1. `backend/internal/marketdata/datasource/yahoo/yahoo.go:111-121`：Yahoo 的 adjclose 为 null 而 close 不为空时，go-yfinance（`pkg/ticker/history.go` 的 `chartBarAt`）把 `AdjClose` 填成 `Close`，封装就把这行收下了；Python 的 `normalize_history` 会把这天记进跳过日期。改为能分辨 adjclose 本身为空（`KeepNA` 或原始 chart 数据）并按 Python 规则跳过，加离线测试，写进 `docs/operations/go-yfinance-parity.md` 的已知差异。
2. `backend/internal/archtest/archtest.go:127-151`：只检查直接导入，spec §4.1 要求按 `go list -deps` 查传递依赖。对 `datasource` 与 `domain` 按传递依赖检查；`datasource` 只允许导入 `platform` 下不碰库的包，并禁止 `database/sql`、pgx、gorm。补反例测试（archtest 归本运行；第 1+2 期运行不改它）。
3. `backend/internal/marketdata/datasource/yahoo/source.go:37-56`：每次调用都 `ticker.New`，每个 Ticker 各建一个 AuthManager，每次多取一遍 cookie 与 crumb，并发时还会互相覆盖共享 client 的 cookie。按代码缓存复用 Ticker 或共用一个 AuthManager；批量采集前做一次低并发压测，结果写进对照文档。

## 文件归属（与第 1+2 期运行分开）

- **本运行负责**：`backend/internal/marketdata/**`、`backend/internal/platform/httpx/**`、`backend/internal/research/{model,repository}/**` 与 research 的事实任务 / 回测编排（放 `internal/research/facts/`、`internal/research/backtest/` 等，不放 `internal/research/view/`）、`backend/internal/clients/marketdata/**`、`backend/internal/domain/{calendar,indicators,signals,checkup,swings,regime,rules,backtest}/**`、`backend/cmd/ia/**`、`backend/cmd/marketdata/**`、`backend/internal/archtest/**`、`contracts/golden/**`、`scripts/contracts/export_golden.py` 里分析侧的部分、影子运行工具、`docs/operations/go-shadow-run.md`。
- **不要碰（第 1+2 期运行负责）**：`backend/internal/portfolio/**`、`backend/internal/research/view/**`、research 的 `server.go` / `handler/`、`backend/internal/clients/{portfolio,research}/**`、`backend/internal/domain/{account,plan,basis,targets,retrospect}/**`、`backend/internal/gateway/**`、`backend/scripts/dev.sh`、`frontend/**`、`contracts/http/**`、`scripts/contracts/export_http.py`。本期不给 research 加 HTTP 接口（事实任务经 `ia facts` 触发）。
- 两边都可能改的共享文件（`backend/go.mod`、`go.sum`、`internal/platform/config`（第 1+2 期运行在修它的两处遗留问题，本运行只追加新配置项）、`OWNERSHIP.md`、`backend/README.md`、文档）：只追加、不重排、不删别人的内容。

## 硬约束

- **不改任何 Python 业务代码与 `web/`。** 线上服务（8787）、LaunchAgent / systemd 定时任务、真实数据库一律不碰、不重启；Go 版不推送 Discord。
- 一次性库：**已有一个共用的 PostgreSQL 17 在 `127.0.0.1:55433` 运行（用户 `test`，免密），不要 initdb、不要停它**。本运行专用库 `workbench_test_p3`：`INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p3`；对照与影子运行需要更多库就 `createdb -h 127.0.0.1 -p 55433 -U test p3_<名字>`，用完删掉自己建的库。**永远不要把任何测试、脚本或命令指向真实库**（`INVESTMENT_ASSISTANT_DATABASE_URL` 只能显式赋成一次性库地址）。
- 端口：本运行起服务时用 gateway 8890、marketdata 8891、research 8892、临时 Python 服务 8898（经环境变量改）；第 1+2 期运行用 879x，别占。
- 联网只读：Yahoo、SEC、FRED、Nasdaq。本机代理 `127.0.0.1:1082` 偶尔掉线，表现为空数据或超时，先看错误再判断是不是真的对不上。保持低并发，别把 Yahoo 打到限流。SEC 要求带联系方式的 User-Agent、FRED 可能要 API key：worktree 里没有 `.env`，**不要复制主检出的 `.env`，也不要把任何个人联系方式写进代码或提交**；缺凭据的来源用录好的离线夹具测试，并在文档里写明哪些只做了离线验证。
- **运行目录（`docs/team/<id>/`）只放文档与小文件**：临时库数据、编译产物、日志、导出的大文件、临时脚本一律放 worktree 下的 `.local/`（已被 git 忽略）。运行结束时运行目录会被整体提交。
- worktree 里没有 `.venv`：可借用主检出 `/Users/chenjianrui/workspaces/investment-assistant/.venv` 的解释器（只执行、不安装）。
- 不加 gorm AutoMigrate，不改 `migrations/`；金额与价格用 `shopspring/decimal`；`archtest` 规则必须一直通过（服务之间不互相导入；只有 yahoo 封装能导入 go-yfinance；`domain` 不导入 gorm）。
- **对不上时不要自行放宽比对标准**（不加容差、不删用例、不把失败改成跳过）：把差异写清楚，结果文件填 `blocked` 交给用户裁决。
- 文案与文档用简体中文，图一律 mermaid。提交信息结尾带 `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`。

## 验收口径

- 金样全部一致；采集对照一致（按上面的口径）。
- `ia facts run --no-collect` 在同一份一次性库输入上与 Python 版产出的草稿简报、体检、信号、计划复查逐项相同；`ia facts run`（带采集）在一次性库上跑通；`backtest-fetch`、`backtest-run` 与 Python 结果一致。
- 影子运行工具在构造的一个交易日上零差异，文档写明合并后如何用真实库 dump 连续跑 5 个交易日。
- `cd backend && go vet ./... && go test ./...`（设了一次性库变量，数据库测试不跳过；联网测试用 build tag 隔开）、Python 离线全量 pytest 与一次性库全量 pytest 都通过，Python 通过数与基线一致。
