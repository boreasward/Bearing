# 需求：迁移到 Go + React 第 4 期（去重、工具面、运行时与对话）

把投资助手从 Python + Svelte 渐进迁移到 Go + React。第 0–3 期已完成并合并进 `go-react-migration`。本次运行做**第 4 期**：

1. 先把第 1–3 期遗留的重复代码换成归属包，修掉全量审查发现的问题；
2. 新建 `agent` 服务：简报、对话、设置的接口，Pi 运行时，MCP 工具面（`agent mcp`），简报会话；
3. React 的对话面板。

线上 Python 系统不变，本期**不改任何 Python 代码**。

## 必读（都在本 worktree 里）

1. `docs/specs/2026-12-05-go-react-migration-design.md`：§6.3 工具结果对齐，§7 第 4 期，§11 服务划分，§12，**§13 第 4 期的范围、切换与验收（最新，优先）**。
2. 已有成果：`backend/README.md`、`backend/OWNERSHIP.md`（尤其「临时副本」「临时例外」「跨领域直读」三节）、`contracts/README.md`、`frontend/README.md`、`docs/operations/go-shadow-run.md`。代码结构（`internal/platform/*`、`internal/clients/*`、`internal/gateway/*`、`internal/{portfolio,research,marketdata}/*`、`internal/domain/*`、`archtest`、`frontend/src/*`）照着用，不要另起一套。
3. 上两期的运行文档：`docs/team/20261207-1049-go-react-1-2/`（尤其 `03-coding-1.md` 的「合并时待去重 / 待处理」）与 `docs/team/20261207-1049-go-react-3/`。
4. 项目约定 `CLAUDE.md`、`docs/README.md`、`docs/design-system.md`。
5. Python 现状：
   - 工具面 `investment_assistant/toolsurface/`（`dispatch.py` 的工具定义与两种模式，`jsonrpc.py`，`__main__.py` 的参数，`env.py`，各工具模块）；
   - 运行时 `investment_assistant/runtime/`（`pi.py`、`fake.py`、`chat.py`、`lock.py`、`settings.py`、`mcpconfig.py`、`base.py`）；
   - 简报会话 `investment_assistant/daily/session.py`（只移植会话本身；`daily/job.py` 等每日任务归第 5 期）；
   - 接口 `investment_assistant/api/routes/{briefs,chats,settings}.py`；
   - 对齐材料 `contracts/mcp/tool_defs.json`、`tests/fixtures/tool_results/`、`tests/fixtures/pi_events/`、`docs/operations/pi-unattended.md`；
   - Svelte 对话面板在 `web/src/lib/chat/` 与相关视图。

## 本次交付

### 一、去重与遗留（最先做）

- 把 `backend/OWNERSHIP.md`「临时副本」表里的每一项换成归属包，删掉副本，删掉那张表里对应的行：
  - 第 3 期的 `internal/domain/backtest/execport` 换成 `domain/{plan,account,basis,targets,retrospect}`；
  - 第 1+2 期的 `domain/plan/calendar.go`、信号文字表、`portfolio/analysis/*`、`research/view/texts.go`、`research/view/backtest_stats.go` 等换成 `domain/{calendar,signals,checkup,swings,indicators,backtest}`。
  - 两份实现行为不一致时，以金样（Python 的结果）为准，并在运行文档里逐条记下差异与取舍。
- 关注页遇到当天没有存好的体检时整个请求转给 Python（第 1+2 期 `03-coding-1.md`「合并时待处理」第 1 条）：改调 `domain/checkup`，删掉 `research` 里的这条转发。
- 统一金样格式：执行侧现在是一函数一文件（`scripts/contracts/export_golden_execution.py`，Go 用 `contracttest.Cases` 读），分析侧是一用例一文件（`scripts/contracts/export_golden.py` + `golden_cases/`，Go 用 `internal/platform/golden` 读）。合成一种格式、一个导出入口、一种读取方式，"每个金样文件都有测试读"的检查覆盖全部目录，"金样不含账户数据"的检查按新格式重写（执行侧的虚构账户输入如何处理写进 `contracts/README.md`）。
- 第 1–3 期全量审查的遗留问题，见文末「审查遗留」，每条带测试。

### 二、`agent` 服务

按 spec §13.1 第 2–3 条：

- `cmd/agent`（`127.0.0.1:8794`，`IA_AGENT_ADDR`）、`internal/agent/**`、`internal/clients/agent/**`。
- 接口：
  - 简报：`GET /api/briefs`、`/api/briefs/latest`、`/api/briefs/{session}`；
  - 对话：`GET`/`POST /api/chats`、`GET /api/chats/{id}`、`/api/chats/{id}/calls`、`POST /api/chats/{id}/messages`（SSE）、`/api/chats/{id}/cancel`；
  - 设置：`GET`/`PUT /api/settings`、`GET /api/settings/options`。
  - 请求参数、状态码、JSON、SSE 事件序列、错误码都与 Python 一致。`contracts/http/` 里已有这些 GET 的快照，Go 的 handler 测试对同一份种子数据断言等价；缺的（PUT、POST 与 SSE）补导出。
- `gateway` 路由表把这些路由从 Python 改指 `agent`。改完后路由表里应当没有转给 Python 的 `/api/*` 了；如果还有，在文档里列出。
- 运行时：
  - Pi 子进程、`fake` 运行时、运行时设置，行为对照 `runtime/*.py` 与 `docs/operations/pi-unattended.md`。
  - **`pi.lock` 与 Python 共用**：同路径、同一种非阻塞 `flock`。要有测试：Python 进程持锁时 Go 返回同样的 409 错误码，反之亦然。
- 简报会话：移植 `daily/session.py`，以内部接口和一个手动子命令（如 `agent brief run --session YYYY-MM-DD`）暴露，不接定时任务。
- MCP 工具面：`agent mcp`（stdio JSON-RPC）。
  - 参数与 Python 的 `python -m investment_assistant.toolsurface` 相同；Pi 会丢掉数据库地址，所以与 Python 一样读 `--env-file`，用 `internal/platform/config` 里那个不展开 `$` 的 `.env` 解析器。
  - 两种模式：简报 21 个、对话 32 个。工具定义与 `contracts/mcp/tool_defs.json` 逐字相等，结果与 `tests/fixtures/tool_results/` 等价，`call:N`、截断、`v3_tool_calls` 的写法相同。
  - 工具的读优先经 `internal/clients/*`，确需直读的登记 `OWNERSHIP.md`。
  - 工具的写一律经归属服务的内部接口（成交 / 出入金 / 对账 / 作废 / 计划 → `portfolio`；关注名单、信号 `outcome` → `research`）。缺的内部接口在归属服务里补，一个接口一个事务，与 Python 工具函数的事务边界一致，并更新 `OWNERSHIP.md`。
- `agent` 只写自己的表：`v3_chats`、`v3_chat_messages`、`v3_tool_calls`、`v3_briefs`、`v3_settings`。

### 三、React

- 对话面板：新建对话、流式文字、工具调用卡与展开、取消、只读的旧对话、忙时的 409 提示。交互与 `web/` 一致，复用第 0 期移植的 SSE 读取。
- 设置面板的写改为经网关到 `agent`（接口契约不变）。
- 组件按 `docs/design-system.md`，设计守护测试必须一直通过。

### 四、收尾

- 文档：
  - `backend/scripts/dev.sh` 起全部服务（含 `agent`）；
  - 更新 `backend/README.md`、`backend/OWNERSHIP.md`、`frontend/README.md`、`contracts/README.md`、`docs/getting-started.md`、`docs/roadmap.md` 第 12 步状态；
  - 新增 `docs/operations/go-agent.md`：`agent` 的运行、锁、Pi 目录、`agent mcp` 的用法，以及第 5 期切换时要改哪些地方。
- 端到端对照（spec §13.3）：
  - 用一次性库加同一份种子数据，两边都选 `fake` 运行时、用同样的脚本，Python 页面服务开在 8798。
  - 比对两条链路落库的行与 SSE 事件序列（排除自增 id 与时间戳）："新建对话 → 发消息 → 流式返回 → 工具调用落库 → 取消"，以及"手动触发一次简报会话"。
  - 对话面板与 `web/` 逐页对照，差异逐条列出并修掉。
- 真实 Pi 冒烟：只交付脚本（简报模式与对话模式各一轮，连一次性库）与说明，**运行内不执行**，合并后经用户同意再跑。

## 文件归属

本期只有这一个运行，`backend/`、`frontend/`、`contracts/`、`scripts/contracts/` 都可以改。不改的有：Python 业务代码、`tests/`（Python）、`web/`、`migrations/`。

## 硬约束

- **不改任何 Python 代码**（`investment_assistant/`、`tests/`）**与 `web/` 源码**。构建 `web/` 用于对照可以，产物不提交。`scripts/contracts/` 下的导出与对照脚本可以改。
- 线上服务（8787）、LaunchAgent / systemd 定时任务、真实数据库一律不碰、不重启。
- **不启动真实 Pi，不读写用户的 Pi 专用目录（`~/.pi-ia`）**。测试与对照只用 `fake` 运行时；Pi 子进程的测试用一个假的可执行文件（按 `tests/fixtures/pi_events/` 回放），通过 `INVESTMENT_ASSISTANT_PI_BIN` 与 `INVESTMENT_ASSISTANT_PI_DIR` 指到 `.local/` 下的临时目录。
- 一次性库：
  - **已有一个共用的 PostgreSQL 17 在 `127.0.0.1:55433` 运行（用户 `test`，免密），不要 initdb、不要停它。**
  - 本运行专用库 `workbench_test_p4`：`INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p4`。需要更多库就 `createdb -h 127.0.0.1 -p 55433 -U test p4_<名字>`，用完删掉自己建的库。
  - **永远不要把任何测试、导出脚本或服务指向真实库**（`INVESTMENT_ASSISTANT_DATABASE_URL` 只能显式赋成一次性库地址）。
- 端口：gateway 8790、marketdata 8791、research 8792、portfolio 8793、agent 8794、临时 Python 页面服务 8798、Vite 5173。
- **`pi.lock` 的测试只用临时目录**（`INVESTMENT_ASSISTANT_RUNTIME_BASE` 指到 `.local/` 下），不要碰默认的运行时目录。
- **运行目录（`docs/team/<id>/`）只放文档与小文件**：临时库数据、编译产物、日志、截图、临时脚本一律放 worktree 下的 `.local/`（已被 git 忽略）。运行结束时运行目录会被整体提交。
- worktree 里没有 `.env` 与 `.venv`：
  - 可借用主检出 `/Users/chenjianrui/workspaces/investment-assistant/.venv` 的解释器（只执行、不安装）；
  - 不要复制 `.env`；
  - 起临时 Python 页面服务时，把数据库地址等变量显式写在命令行上，并把运行时目录与 Pi 目录指到 `.local/`。
- 代码规则：不加 gorm AutoMigrate，不改 `migrations/`；金额与价格用 `shopspring/decimal`；`archtest` 规则（服务之间不互相导入、分层）必须一直通过。
- 文案与文档用简体中文，图一律 mermaid。提交信息结尾带 `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`。

## 验收口径

- 去重：`OWNERSHIP.md`「临时副本」表为空或删除；全仓没有重复实现（运行文档列出检索方法与结果）；金样一种格式，每个文件都有测试读。
- 上面列出的每个 `agent` 接口：handler 测试对快照通过；经 `gateway` 访问时到达 `agent`。
- 工具定义逐字相等，32 个工具的结果快照通过，Pi 事件夹具解析结果相同，`pi.lock` 与 Python 互斥的测试通过。
- 端到端对照与对话面板页面对照：差异为零，或逐条说明原因。
- 以下全部通过，Python 通过数与开工时的基线一致：
  - `cd backend && go vet ./... && go test ./...`（设了一次性库变量，数据库测试不跳过）；
  - `cd frontend && npm test && npm run build`；
  - Python 离线全量 pytest 与一次性库全量 pytest。

## 审查遗留（第 1–3 期全量审查，先修，各带测试）

下面是第 1–3 期合并后做的全量审查（三份，只读核对过代码与 Python 对应处）里需要修的问题，编号供运行文档引用。每条带测试；"与 Python 一致"指照 Python 的行为改，除非条目另有说明。

### 后端：portfolio / research 视图 / 网关 / 配置

- **B1 时间戳的时区**：`domain/basis/sql.go:52-75` 把 timestamptz 一律转 UTC 输出 `+00:00`；Python（psycopg）按数据库会话的 `TimeZone` 输出偏移（生产库可能不是 UTC）。改成与 psycopg 一致：按会话时区格式化，所有 `*_at` 与由它推出的日期都要对。测试：在一个把 `TimeZone` 设为 `Asia/Shanghai` 的一次性库连接上，Go 与 Python 输出相同（契约比对目前把 `*_at` 抹平了，这条要单独比原值）。
- **B2 配置文件损坏时的错误码**（`platform/config/assistant.go:151-163`、`portfolio/service/env.go:31`、`research/view/session.go:34`）：JSON 语法错误按 Python 的 `JSONDecodeError` 给出 400 的 `error`/`detail`；读文件失败（无权限、是目录）走 500；顶层是数组时用默认值，是 `null` 时 500。对照 `investment_assistant/config.py:110-116`。
- **B3 `plan_id` 超出 int64**（`portfolio/service/trade.go:110-114`）：先查重放，再报"不存在"，与 `toolsurface/chat.py:78-95` 的顺序一致。
- **B4 股票代码去空白与大写**（`portfolio/service/trade.go:73`、`research/handler/backtest.go:39`、`research/handler/watchlist.go:55`、`pyapi/pyapi.go:94`）：做与 Python `str.strip()` / `str.upper()` 一致的函数（`\x1c`–`\x1f` 算空白、`ß` → `SS` 这类一变多），放在 `platform` 或 `domain` 里，三处与新的工具面一起用。
- **B5 `.env` 重复键的展开顺序**（`platform/config/dotenv.go:47-70`）：按行顺序逐条展开，与 python-dotenv 一致。
- **B6 `dev.sh` 可能连上真实库**（`backend/scripts/dev.sh:4-5` + `config.go` 自动读仓库根 `.env`）：dev.sh 只认显式给出的开发库地址，地址端口是 5432、或不是本机 55433 的一次性库时拒绝启动；在主检出里运行也不能误连真实库。
- **B7 连接池无上限**：每个服务的 `db.Open` 设 `SetMaxOpenConns`（与 Python 连接池上限 8 对齐），写进配置文档。
- **B8 内部接口的 4xx 被翻成 502**（`research/handler/watchlist.go`、`portfolio/handler/today.go` 调对方服务处）：对方返回的 4xx 按原状态码与错误体透传，只有连不上或 5xx 才是 502。跨服务读不在同一快照里（审查 P4）这一点不改，在 `backend/README.md` 的已知差异里写明。
- **B9 `NaN` / `Infinity` / `1e400` 请求体**（`pyapi/body.go:153-210`、`basis/decimal.go:336-338`）：保留 Go 现在的 400（比 Python 合理），作为有意偏差写进 `backend/README.md` 的已知差异，不改代码。

### 后端：marketdata / 事实任务 / 分析侧

- **M1 `collect-parity --families` 不含 `universe` 时 Go 多采纳指 100**（`marketdata/collect/daily.go:160-167`、`cmd/ia/collect_parity.go:218-220`）：与 `facts/collect.py:141-158` 一致，只有 universe 族跑过才兜底。
- **M2 fundamentals 结构异常时部分入库**（`marketdata/collect/adapter_fundamentals.go:173-195`）：`form` 非字符串、`accn` 为 null、`units` 非列表时整只失败（structure invalid），与 `data/fundamentals.py:118` 一致。
- **M3 `Ready` 不查 `filings.accepted_at` 列**（`marketdata/collect/deps.go:52`）：复用 research 侧的 `MissingWorkbenchTables`，与 `core/schema.py:11` 一致。
- **M4 复查结果 `Unchecked` 去重**（`research/facts/review.go:68`）：与 `facts/review.py:184-186` 一致，不去重。
- **M5 非法 UTF-8 的替换字符个数**（`marketdata/filinganalysis/analysis.go:673-686`）：按 Python `errors="replace"` 的规则，每个非法序列一个 U+FFFD。
- **M6 HTML 定位与 libxml2 不一致**（`platform/htmltree/htmltree.go:125-146`、`:209-216`）：内联标签里遇到 `<p>`、`<center>` 时先关掉内联标签，`</body>` 之后的内容放法与 libxml2 一致。用 lxml 构造用例生成对照样本。
- **M7 FRED 密钥脱敏只看进程环境**（`platform/httpx/redact.go:16`）：把 `Credentials.FREDAPIKey` 显式传给脱敏，测试覆盖"密钥只在 `.env` 里"的情况。
- **M8 marketdata 只在启动时读配置**（`marketdata/service.go:109`）：每次运行重新读配置与凭据，与 `facts/job.py:173` 一致；相对路径的 `filings.output_dir` 按 Python 的规则解析（以工作目录为准），并在运维文档写明部署时用绝对路径。
- **M9 companyfacts 快照不核对哈希**（`marketdata/datasource/sec/fundamentals.go:97`）：已存在的文件重新算哈希，不一致报错，与 `data/research_rows.py:21-23` 一致。
- **M10 取消的请求被当成网络错误重试**（`platform/httpx/policy.go:87`）：`context.Canceled` 直接返回、不重试，退避等待响应 `ctx.Done()`。
- **M11 一行坏的财报观测丢掉整个 PE 背景**（`research/facts/observations.go:14`）：单行解不开就跳过，与 `derivation/indicators/fiscal.py:120-131` 一致。
- **M12 pending 计划的 `signal_kinds` 含非字符串**（`research/facts/view.go:441-444`）：先解成 `[]any`，只留字符串，草稿照常出。

### 前端

- **F1 取消计划后复盘不刷新**（`frontend/src/api/queries.ts:110`）：`planAction` 的失效列表加 `['retrospect']`。
- **F2 今日页手动选过简报后地址里的 `session` 不再起作用**（`features/today/TodayPage.tsx:32-33`）：`session` 变化时清掉手动选择，与 `web/src/lib/views/TodayView.svelte:17` 一致。
- **F3 设置面板当前值不在选项里时下拉框空白**（`features/settings/SettingsView.tsx:35,70`）：触发器显示 `draft[key] || 占位`，换提供方时清掉不在新列表里的模型。设置面板本期改写到 `agent`，一并修。
- **F4 今日页简报下拉框空白**（`TodayPage.tsx:88`）：照 `WeeklySection.tsx` 的写法显示当前期次。
- **F5 没有 ErrorBoundary**（`App.tsx`）：路由内容外与每张工具结果卡（`ResultCards.tsx`，本期对话面板会大量用到）外各包一层带重试的错误边界。
- **F6 没有 `crypto.randomUUID` 时报成网络失败**（`api/mutations.ts:44`）：不可用时退回 `crypto.getRandomValues` 生成 id。
- **F7 复盘切周时显示旧一周数据**（`api/queries.ts:64`）：`isPlaceholderData` 时显示加载态。
- **F8 保存设置让所有对话的工具调用重新请求**（`api/queries.ts:111`）：只失效对话列表（`exact`）与当前对话。
- **F9 找不到计划时显示英文错误码**（`PlansPage.tsx:54`、`PlanDetail.tsx:8`）：读取错误补上 `unknown_plan` 的中文。
