# 需求：迁移到 Go + React 第 1+2 期（只读页面、写操作与账户）

把投资助手从 Python + Svelte 渐进迁移到 Go + React。第 0 期（地基与闸门）已完成。本次运行做**第 1 期和第 2 期**：把页面要用的读接口和写接口移植到 Go 的 `portfolio`、`research` 服务，并用 React 做出全部页面。线上 Python 系统不变。

**另有一个运行在同时做第 3 期**（采集与事实任务），两边从同一个提交切出，之后由编排者合并。请严格守住下面"文件归属"一节，别碰对方的目录。

## 必读（都在本 worktree 里）

1. `docs/specs/2026-12-05-go-react-migration-design.md`：§7 第 1、2 期，§11 服务划分，**§12 第 1–3 期的切分与归属（最新，优先）**。
2. 第 0 期成果：`backend/README.md`、`backend/OWNERSHIP.md`、`contracts/README.md`、`frontend/README.md`、`docs/operations/go-yfinance-parity.md`。第 0 期的代码结构（`internal/platform/*`、`internal/gateway/*`、`archtest`、`frontend/src/*`）照着用，不要另起一套。
3. 项目约定 `CLAUDE.md`、`docs/README.md`、`docs/design-system.md`（前端令牌、组件清单与设计守护）。
4. Python 现状：路由在 `investment_assistant/api/routes/*.py`（注册见 `api/app.py`），写接口经 `deps.forward` 转到 `investment_assistant/toolsurface/` 的函数；视图组装在 `facts/view.py`、`facts/backtest_view.py`、`facts/retrospect.py`、`execution/`。Svelte 页面在 `web/src`（hash 路由 `web/src/lib/router.ts`，视图在 `web/src/lib/views/` 等）。

## 本次交付

### 第 1 期：只读

- 后端：`portfolio` 服务（`cmd/portfolio`，`127.0.0.1:8793`）与 `research` 服务（`cmd/research`，`127.0.0.1:8792`），gin + gorm，`internal/clients/<服务>` 给出各自的接口类型与 Go 客户端。
- 移植这些 GET（请求参数、状态码、JSON 结构与值都与 Python 一致）：`/api/today`、`/api/plans`（`group=holdings|pending|ended`、`limit`）、`/api/plans/{id}`、`/api/watchlist`、`/api/watchlist/{ticker}`、`/api/signals/stats`、`/api/market`、`/api/account`、`/api/ledger`、`/api/retrospect`（`limit`、`week`）、`/api/backtest`、`/api/backtest/reference`、`/api/backtest/history`、`/api/runs`。归属按 spec §12.2（计划、账户、账本、复盘归 `portfolio`；关注、信号、市场、回测、任务记录归 `research`；拼装接口按数据大头）。
- `/api/briefs*`、`/api/chats*`、`/api/settings*` **不移植**，仍经网关转给 Python（spec §12.2 第 1 条）。
- `gateway` 路由表把已移植的路由指向对应服务；其余照旧转 Python。
- 接口快照：补齐 `contracts/http/` 缺的 GET 快照（`/api/plans` 三个 group、`/api/retrospect?week=`、`/api/backtest/reference?plan_id=` 等带参数的情况，以及 `/api/briefs/{session}`、`/api/chats/{id}`、`/api/chats/{id}/calls`），Go 的 handler 测试对同一份种子数据请求，断言与快照 JSON 等价。
- 前端：壳与导航（hash 路由，与 `web/` 的路由地址一致）、今日、计划（列表与详情）、关注（列表与个股）、账户（只读部分）、市场、复盘、回测、任务、对话历史（只读，接口经网关到 Python）、设置（只读）、组件画廊（`#_ui`）。组件按 `docs/design-system.md` 的组件清单用 shadcn/ui 实现，令牌已在第 0 期搬好；设计守护测试必须一直通过。

### 第 2 期：写操作与账户

- 后端：`internal/domain/` 的执行侧子包（account、plan、basis、targets、retrospect 需要的部分），移植 `toolsurface/` 里写接口实际调用的函数；写接口：`POST /api/trades`、`/api/cash-flows`、`/api/reconcile`、`/api/voids`、`/api/plans/{id}/stop-order`、`/raise-stop`、`/cancel`。一个接口一个事务，与 Python 的事务边界、错误码与错误体一致。
- `PUT /api/settings` 仍归 Python（spec §12.2），前端设置面板照接口契约做。
- 金样：新增 `scripts/contracts/export_golden.py`，按 spec §6.1 为本期移植的执行侧纯函数导出 `contracts/golden/<模块>/<用例>.json`，Go 的 `domain` 测试读同一份断言相等（Decimal 按字符串逐字相等）。
- 写操作对照：在一次性库的同一份种子数据上，Python 与 Go 各做一遍同样的写操作序列（每个写接口至少一个成功用例和一个报错用例），比对写后相关表的内容（排除自增 id 与时间戳）完全一致。
- 前端：成交、出入金、对账、作废、止损单确认、上移止损、取消计划、设置面板，交互与 `web/` 一致（对话框、确认、错误提示、写后刷新）。

### 收尾

- `backend/scripts/dev.sh` 起全部已有服务；`backend/README.md`、`backend/OWNERSHIP.md`（本期各表的写归属与登记的直读）、`frontend/README.md`、`contracts/README.md`、`docs/getting-started.md`、`docs/roadmap.md` 第 12 步状态。
- 页面对照：构建 `web/` 与 `frontend/`，各起一套服务连同一个灌了种子数据的一次性库（Python 页面服务用非 8787 端口），逐页比对两边页面上显示的数字与文字一致（无头浏览器取文本或截图），差异逐条列出并修掉。

## 第 0 期审查遗留（先修，各带测试）

第 0 期收尾时做了一次全量代码审查，下面几条归本运行，作为最先的任务修掉：

1. `backend/internal/platform/config/config.go:56`：godotenv 会展开 `$VAR`，`B=p$W0RD#x` 读成 `p#x`、`C="q$HOME"` 读成 `q`，python-dotenv 不展开。改成不展开变量的解析，测试覆盖带 `$大写字母` 与 `#` 的值；文档写明 Python 的鉴权变量在 `load_dotenv` 之前就读了、并不从 `.env` 取这一差异。
2. `config.go:47-50`：`Load` 无条件先找仓库根，不在仓库目录启动时（LaunchAgent / systemd）即使给了 `IA_MIGRATIONS_DIR`、`IA_STATIC_DIR` 也会失败。只在需要默认值时才找仓库根。
3. `backend/internal/gateway/gateway.go:35`：路由表的去向在 `proxies` 里没有登记时会 nil panic。`New` 里校验每个去向都有代理，缺了就启动失败（本期要加多个去向，务必先修）。
4. `backend/internal/gateway/proxy.go:22-26`：客户端在上游响应头之前断开也被记成 `upstream unavailable` 并写 502。遇到 `context.Canceled` 时静默返回。

## 文件归属（与第 3 期运行分开）

- **本运行负责**：`backend/cmd/portfolio`、`backend/cmd/research`、`backend/internal/portfolio/**`、`backend/internal/research/view/**` 与 `research` 的 `server.go` / `handler/`、`backend/internal/clients/{portfolio,research}/**`、`backend/internal/domain/{account,plan,basis,targets,retrospect}/**`、`backend/internal/gateway/**`、`backend/internal/platform/config/**`、`backend/scripts/dev.sh`、`frontend/**`、`contracts/http/**`、`scripts/contracts/export_http.py`、`scripts/contracts/export_golden.py` 里执行侧的部分。
- **不要碰（第 3 期运行负责）**：`backend/internal/marketdata/**`、`backend/internal/research/{model,repository}/**` 及 research 的计算侧、`backend/internal/domain/{calendar,indicators,signals,checkup,swings,regime,rules,backtest}/**`、`backend/cmd/ia/**`、`backend/internal/archtest/**`。需要分析侧函数时，在自己的包里写一份，并在 `03-coding-*.md` 里列出"合并时待去重"；读 research 的表时在 `internal/research/view/` 用自己的查询结构。
- 两边都可能改的共享文件（`backend/go.mod`、`go.sum`、`internal/platform/config`、`OWNERSHIP.md`、`backend/README.md`、文档）：只追加、不重排、不删别人的内容。

## 硬约束

- **不改任何 Python 业务代码与 `web/` 源码**（构建 `web/` 用于对照可以，产物不提交）。线上服务（8787）、LaunchAgent / systemd 定时任务、真实数据库一律不碰、不重启。所有写操作只对一次性库做。
- 一次性库：**已有一个共用的 PostgreSQL 17 在 `127.0.0.1:55433` 运行（用户 `test`，免密），不要 initdb、不要停它**。本运行专用库 `workbench_test_p12`：`INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p12`；需要更多库就 `createdb -h 127.0.0.1 -p 55433 -U test p12_<名字>`，用完删掉自己建的库。**永远不要把任何测试、导出脚本或服务指向真实库**（`INVESTMENT_ASSISTANT_DATABASE_URL` 只能显式赋成一次性库地址）。
- 端口：本运行用 gateway 8790、marketdata 8791、research 8792、portfolio 8793、临时 Python 页面服务 8798、Vite 5173；第 3 期运行用 88xx，别占。
- **运行目录（`docs/team/<id>/`）只放文档与小文件**：临时库数据、编译产物、日志、截图、临时脚本一律放 worktree 下的 `.local/`（已被 git 忽略）。运行结束时运行目录会被整体提交。
- worktree 里没有 `.env` 与 `.venv`：可借用主检出 `/Users/chenjianrui/workspaces/investment-assistant/.venv` 的解释器（只执行、不安装），不要复制 `.env`。
- 不加 gorm AutoMigrate，不改 `migrations/`；金额与价格用 `shopspring/decimal`；`archtest` 规则（服务之间不互相导入、分层）必须一直通过。
- 文案与文档用简体中文，图一律 mermaid。提交信息结尾带 `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`。

## 验收口径

- 上面列出的每个 GET 与写接口：Go handler 测试对快照通过；经 `gateway` 访问时请求到达 Go 服务（不是 Python）。
- 金样测试与写操作对照全部一致。
- 页面对照：每个页面两边显示一致，差异为零或逐条说明原因。
- `cd backend && go vet ./... && go test ./...`（设了一次性库变量，数据库测试不跳过）、`cd frontend && npm test && npm run build`、Python 离线全量 pytest 与一次性库全量 pytest 都通过，Python 通过数与基线一致。
