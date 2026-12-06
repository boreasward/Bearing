# 迁移到 Go + React · 第 0 期（地基与闸门）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `backend/`、`frontend/` 立起 Go（gin + gorm）与 React（TypeScript）的地基，并完成 go-yfinance 对照这道闸门；线上 Python 系统不变。

**Architecture:** 一个 Go 可执行文件 `ia`（cobra 子命令 `migrate`、`server`、`yahoo-compare`），读现有 `.env` 与 `migrations/`，`ia server` 在 8790 端口托管 React 构建产物、对 `/api/*` 反向代理到线上 Python（8787）。Python 侧新增导出脚本，把库结构、GET 接口响应、工具定义、yfinance 取数写成 `contracts/` 下的 JSON，作为 Go 与 React 测试的标准答案。

**Tech Stack:** Go 1.23、gin、gorm + `gorm.io/driver/postgres`、cobra、`joho/godotenv`、`github.com/wnjoon/go-yfinance` v1.8.0；Vite、React 19、TypeScript 5、Tailwind v4、shadcn/ui、TanStack Query v5、react-router（hash）、Vitest + Testing Library。

**Spec:** [docs/specs/2026-12-05-go-react-migration-design.md](../specs/2026-12-05-go-react-migration-design.md)（§4 目标形态、§5 并存方式、§6 对齐手段、§7 第 0 期）

## Global Constraints

- 所有工作在 worktree `.claude/worktrees/go-react-migration`、分支 `go-react-migration` 上；完成后快进合并回 `main` 并删除分支与 worktree（项目 CLAUDE.md）。
- **不改任何 Python 业务代码与 `web/`**；Python 侧只新增 `scripts/contracts/` 下的导出脚本。线上服务、定时任务、真实库一律不碰。
- Go module 路径 `github.com/boreasward/Bearing/backend`，`go 1.23`；可执行文件名 `ia`。
- 库结构只由 `migrations/*.sql` 定义：**不用 gorm AutoMigrate**；迁移账本表 `schema_migrations(filename TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())` 与 Python 共用。
- 环境变量名沿用 Python：`INVESTMENT_ASSISTANT_DATABASE_URL`、`INVESTMENT_ASSISTANT_TEST_DATABASE_URL`、`INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES`、`HERMES_DASHBOARD_HOST`（默认 `127.0.0.1`）、`HERMES_DASHBOARD_USER`（默认 `jianjustin`）、`SERVER_PWD` 优先于 `HERMES_DASHBOARD_PASSWORD`、`HERMES_DASHBOARD_ALLOW_PUBLIC`。**Go 不读 `HERMES_DASHBOARD_PORT`**（与 Python 共用 env 文件时会抢 8787），改读 `IA_SERVER_PORT`，默认 `8790`。新增：`IA_PYTHON_UPSTREAM`（默认 `http://127.0.0.1:8787`）、`IA_STATIC_DIR`（默认 `<仓库根>/frontend/dist`）、`IA_MIGRATIONS_DIR`（默认 `<仓库根>/migrations`）。
- 数据库测试只连 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL`（一次性库，本机 55433 端口），每个测试建 `ia_test_<12 位随机十六进制>` schema、结束 `DROP SCHEMA … CASCADE`；变量未设时 `t.Skip`。**永远不指向真实库。**
- 导出脚本只接受 `127.0.0.1:55433` / `localhost:55433` 的测试库 URL，自建自删 schema，清掉继承的 `INVESTMENT_ASSISTANT_DATABASE_URL`（沿用 `scripts/dev/export_tool_fixtures` 的约束）。
- 测试分级：每个 Task 只跑本 Task 相关的测试；Python 离线全量 pytest、一次性库全量 pytest、前端 `npm test && npm run build`（`web/` 与 `frontend/` 各一次）、`go test ./...` 只在 Task 6 跑。
- 审查：每个 Task 一轮审查，修复后编排者看 diff 与相关测试确认，不派复审；全量 code review 只在 Task 6。实现子代理用 `sonnet`，审查用 `opus`。
- 文案与文档用简体中文；图一律 mermaid。
- 提交信息结尾带 `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`。

## Review Focus

1. **反向代理吞掉请求体或流式响应**：经 `ia server` 发 POST（带 JSON 体）和对话 SSE（`POST /api/chats/{id}/messages`）时，上游收到完整请求体、浏览器逐帧收到事件，而不是等流结束一次性收到。→ Task 2 的 `TestProxyStreamsSSE`、`TestProxyForwardsBody`。
2. **Basic Auth 两层叠加**：浏览器只对 `ia server` 认证一次；代理转发时带上同一个 `Authorization` 头，Python 不再弹第二次认证。→ Task 2 的 `TestProxyForwardsAuthorization`。
3. **迁移中途失败**：第 N 个文件 SQL 出错时，前 N-1 个已记账、第 N 个既没执行一半也没记账，错误信息带文件名；再次执行从第 N 个继续。→ Task 1 的 `TestMigrateStopsAtBrokenFile`。
4. **前端未构建就启动服务**：`frontend/dist/index.html` 不存在时，`GET /` 返回 503 与 `{"error":"frontend_not_built","expected":"<路径>"}`，而不是 404 或空白页；`/api/*` 仍可用。→ Task 2 的 `TestStaticNotBuilt`。
5. **Python 上游没起**：代理目标连不上时返回 502 与 `{"error":"upstream_unavailable"}`，`ia server` 不崩、`/healthz` 仍是 200。→ Task 2 的 `TestProxyUpstreamDown`。

---

## 文件结构

```text
backend/
  go.mod  go.sum  README.md
  cmd/ia/main.go                  根命令，挂子命令
  cmd/ia/migrate.go               ia migrate
  cmd/ia/server.go                ia server
  cmd/ia/yahoo_compare.go         ia yahoo-compare（Task 5）
  internal/config/config.go       Load、RepoRoot
  internal/config/config_test.go
  internal/platform/db/db.go      Open（gorm）
  internal/platform/db/migrate.go Migrate、ErrDropV2NotConfirmed
  internal/platform/db/migrate_test.go
  internal/platform/db/dbtest/dbtest.go   测试用 schema 夹具
  internal/router/router.go       New（gin.Engine）
  internal/router/auth.go         BasicAuth 中间件、ResolveBindHost
  internal/router/proxy.go        Python 反向代理
  internal/router/static.go       静态文件
  internal/router/router_test.go
  internal/datasource/yahoo/yahoo.go       go-yfinance 封装（Task 5）
  internal/datasource/yahoo/yahoo_test.go  离线单元测试
  internal/datasource/yahoo/parity_test.go 联网对照（build tag live）
  internal/archtest/archtest_test.go       分层依赖
frontend/
  package.json  vite.config.ts  vitest.config.ts  tsconfig*.json  components.json  index.html  README.md
  src/main.tsx  src/App.tsx  src/App.test.tsx
  src/api/client.ts  src/api/client.test.ts
  src/api/sse.ts  src/api/sse.test.ts
  src/shell/Shell.tsx  src/shell/Shell.test.tsx
  src/styles/tokens.css  src/styles/app.css
  src/lib/theme.ts  src/lib/theme.test.ts
  src/design-guards.test.ts
contracts/
  README.md
  schema/schema.json              Task 1
  http/*.json                     Task 4
  mcp/tool_defs.json              Task 4
  yahoo/*.json                    Task 5
scripts/contracts/
  __init__.py  common.py          导出脚本共用的库连接与守卫
  export_schema.py                Task 1
  export_http.py  export_mcp.py   Task 4
  export_yahoo.py                 Task 5
docs/operations/go-yfinance-parity.md     Task 5
```

## 执行顺序与依赖

```mermaid
flowchart LR
  T1[Task 1 后端：配置、数据库与迁移] --> T2[Task 2 后端：HTTP 服务与分层守护]
  T1 --> T5[Task 5 go-yfinance 对照]
  T3[Task 3 前端地基]
  T4[Task 4 契约导出：接口与工具]
  T2 --> T6[Task 6 收尾]
  T3 --> T6
  T4 --> T6
  T5 --> T6
```

- **可以并行**：Task 1、Task 3、Task 4 文件互不重叠（`backend/` / `frontend/` / `scripts/contracts/export_http.py`、`export_mcp.py` 与 `contracts/http/`、`contracts/mcp/`），可以同时开工。Task 2 与 Task 5 都依赖 Task 1 的 `go.mod` 与 `config`，二者之间文件不重叠，可以并行。
- **共享文件归属**：`scripts/contracts/common.py` 与 `contracts/README.md` 由 Task 1 创建；Task 4、Task 5 只往 `contracts/README.md` 追加自己那一节，不改 `common.py` 的已有函数（需要新函数就追加）。`backend/go.mod` 由 Task 1 创建，Task 2、Task 5 各自 `go get` 追加依赖；并行时后合并的一方重跑 `go mod tidy`。`backend/internal/archtest/archtest_test.go` 由 Task 2 创建，Task 5 只追加一条规则。
- 根目录 `README.md`、`docs/README.md`、`docs/roadmap.md`、`docs/getting-started.md` 只在 Task 6 改。

---

### Task 1: 后端——配置、数据库与迁移

**Files:**
- Create: `backend/go.mod`、`backend/cmd/ia/main.go`、`backend/cmd/ia/migrate.go`
- Create: `backend/internal/config/config.go`、`config_test.go`
- Create: `backend/internal/platform/db/db.go`、`migrate.go`、`migrate_test.go`、`dbtest/dbtest.go`
- Create: `scripts/contracts/__init__.py`、`scripts/contracts/common.py`、`scripts/contracts/export_schema.py`、`contracts/README.md`、`contracts/schema/schema.json`
- Modify: `backend/README.md`（写清目录与 `ia migrate` 用法）

**Interfaces:**
- Produces:
  - `config.Load(envFile string) (config.Config, error)`：`envFile` 为空时读 `<仓库根>/.env`（不存在不报错），环境变量优先于文件。
  - `config.RepoRoot() (string, error)`：从当前工作目录向上找，第一个同时含 `migrations/` 与 `backend/` 的目录。
  - `type Config struct { DatabaseURL, TestDatabaseURL, MigrationsDir, StaticDir, PythonUpstream string; AllowDropV2 bool; Server ServerConfig }`
  - `type ServerConfig struct { Host string; Port int; User, Password string; AllowPublic bool }`
  - `db.Open(url string) (*gorm.DB, error)`：gorm + postgres 驱动，`Logger` 设为 Silent。
  - `db.Migrate(g *gorm.DB, dir string, allowDropV2 bool) ([]string, error)`：返回本次执行的文件名（升序）。
  - `var db.ErrDropV2NotConfirmed`；返回的错误用 `errors.Is` 可判，消息含有数据的表名（逗号分隔，与 Python `DropV2NotConfirmed` 文案同义）。
  - `dbtest.Schema(t *testing.T) *gorm.DB`：建 `ia_test_xxxxxxxxxxxx` schema、`search_path` 指向它、`t.Cleanup` 删除；未设 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL` 时 `t.Skip`。
  - `contracts/schema/schema.json`：Python 迁移 001–041 在空 schema 上执行后的目录快照，结构 `{"tables": {<表名>: {"columns": [[列名, 数据类型, 可空, 默认值]...], "constraints": [[名, 类型, 定义]...], "indexes": [[名, 定义]...]}}}`，列按 `ordinal_position`、约束与索引按名字排序；定义里的 schema 名替换成 `{schema}`。

- [ ] **Step 1: 写 Python 侧的库结构导出脚本并生成快照**

`scripts/contracts/common.py` 提供 `disposable_url() -> str`（只认 55433 端口的本机 URL，否则 `SystemExit`）与 `temp_schema(url) -> ContextManager[tuple[psycopg.Connection, str]]`（建 `contract_<随机>` schema、设 `search_path`、退出时删除）。`export_schema.py` 在临时 schema 里调用 `investment_assistant.db.apply_pending_migrations(conn, "migrations")`，再查 `information_schema.columns`、`pg_constraint`（`pg_get_constraintdef`）、`pg_indexes`，按上面的结构写 `contracts/schema/schema.json`（`ensure_ascii=False, indent=2, sort_keys=True`）。

Run: `INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test env -u INVESTMENT_ASSISTANT_DATABASE_URL .venv/bin/python -m scripts.contracts.export_schema`
Expected: 打印表的数量，`contracts/schema/schema.json` 生成。

- [ ] **Step 2: 写失败的 Go 测试**

`config_test.go`：
- `TestLoadDefaults`：清空相关环境变量，`Server.Port == 8790`、`Server.Host == "127.0.0.1"`、`Server.User == "jianjustin"`、`PythonUpstream == "http://127.0.0.1:8787"`、`MigrationsDir` 以 `/migrations` 结尾。
- `TestLoadIgnoresDashboardPort`：设 `HERMES_DASHBOARD_PORT=8787`，`Server.Port` 仍为 `8790`；再设 `IA_SERVER_PORT=9000`，变成 `9000`。
- `TestPasswordPrecedence`：同时设 `SERVER_PWD=a`、`HERMES_DASHBOARD_PASSWORD=b`，`Password == "a"`。
- `TestEnvFileUnderEnv`：临时 `.env` 写 `INVESTMENT_ASSISTANT_DATABASE_URL=file`，进程环境设为 `env`，结果是 `env`。

`migrate_test.go`（都用 `dbtest.Schema`）：
- `TestMigrateAppliesAllInOrder`：对 `MigrationsDir` 执行，返回 41 个文件名且等于目录里 `*.sql` 的升序；`schema_migrations` 有 41 行；再执行一次返回空切片。
- `TestMigrateMatchesPythonSchema`：执行后按 Step 1 的同一组查询得到快照，与 `contracts/schema/schema.json` 深度相等（失败时打印第一张不同的表）。
- `TestMigrateStopsAtBrokenFile`：临时目录放 `001_ok.sql`（建表）、`002_bad.sql`（`SELECT * FROM nope;`）、`003_ok.sql`；返回错误且消息含 `002_bad.sql`；`schema_migrations` 只有 `001_ok.sql`；`003` 建的表不存在。
- `TestMigrateRefusesDropV2WithRows`：临时目录放 `001_make.sql`（`CREATE TABLE v2_thing(id int); INSERT INTO v2_thing VALUES (1);`）与 `033_drop_v2_tables.sql`（`DROP TABLE IF EXISTS v2_thing;`）；先只放 001 执行，再加 033 执行：`errors.Is(err, db.ErrDropV2NotConfirmed)`、消息含 `v2_thing`、033 未记账；`allowDropV2=true` 时执行成功。

- [ ] **Step 3: 运行，确认失败**

Run: `cd backend && go test ./internal/config/... ./internal/platform/db/...`
Expected: 编译失败（`config.Load`、`db.Migrate` 未定义）。

- [ ] **Step 4: 实现 `config`、`db.Open`、`db.Migrate`、`dbtest.Schema`**

`Migrate` 的做法与 Python `db.apply_pending_migrations` 一致：先 `CREATE TABLE IF NOT EXISTS schema_migrations …`，读已记账集合，按文件名升序逐个执行；**每个文件在一个事务里执行 SQL 与插入账本行**（`g.Transaction`），文件内容不带绑定参数整体交给 `tx.Exec`（多语句走简单协议）。033 的守卫：033 存在且未记账时，解析其中 `DROP TABLE IF EXISTS <名>;`（忽略 `--` 注释行），逐表查 `to_regclass` 与 `EXISTS (SELECT 1 FROM <名>)`，有数据且 `allowDropV2` 为假则返回 `ErrDropV2NotConfirmed`，一个文件都不执行。

- [ ] **Step 5: 实现 `ia migrate`**

`cmd/ia/main.go` 用 cobra 建根命令 `ia`；`migrate.go` 读 `config.Load("")`，`DatabaseURL` 为空时退出码 1、提示 `INVESTMENT_ASSISTANT_DATABASE_URL is required to run migrations`；成功时打印 `{"applied":[…],"count":N}`（与 Python 输出同形）。

- [ ] **Step 6: 运行测试，确认通过**

Run: `cd backend && INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test go test ./internal/config/... ./internal/platform/db/... -v`
Expected: 上面 8 个测试全部 PASS（不设变量时数据库测试 SKIP）。

- [ ] **Step 7: 提交**

```bash
git add backend scripts/contracts contracts
git commit -m "feat(backend): Go config, gorm connection and a migration runner that matches the Python ledger"
```

---

### Task 2: 后端——HTTP 服务与分层守护

**Files:**
- Create: `backend/cmd/ia/server.go`
- Create: `backend/internal/router/router.go`、`auth.go`、`proxy.go`、`static.go`、`router_test.go`
- Create: `backend/internal/archtest/archtest_test.go`
- Modify: `backend/README.md`（`ia server` 一节）

**Interfaces:**
- Consumes: `config.Load`、`config.Config`、`config.ServerConfig`（Task 1）。
- Produces:
  - `router.New(cfg config.Config) (*gin.Engine, error)`：后续各期在这里注册已迁移的 Go 路由，**注册在代理之前**。
  - `router.ResolveBindHost(s config.ServerConfig) (string, error)`：非回环地址且 `AllowPublic` 为假时报错 `Refusing to bind dashboard to public host …`；非回环且无密码时报错 `… without auth`（文案与 Python `auth.resolve_bind_host` 相同）。
  - 路由顺序：`GET /healthz`（不需认证）→ Basic Auth 中间件 →（后续期的 Go 路由）→ `/api/*any` 反向代理 → 静态文件 → 其余 `{"error":"not found"}` 404。

- [ ] **Step 1: 写失败的测试**

`router_test.go`，用 `httptest.NewServer` 当假的 Python 上游、`httptest.NewRecorder` 或真实 server 测路由：
- `TestHealthzNoAuth`：设了密码时 `GET /healthz` 无认证也是 200，体 `{"status":"ok"}`。
- `TestAuthRequired`：设密码 `pw`，`GET /api/today` 无认证 → 401、`WWW-Authenticate: Basic realm="Hermes Investment Assistant"`、体 `{"error":"unauthorized"}`；正确认证 → 透传上游的 200。未设密码时无认证也放行。
- `TestProxyForwardsAuthorization`：上游记录收到的 `Authorization` 头，与客户端发来的逐字相同。
- `TestProxyForwardsBody`：`POST /api/trades` 带 JSON 体，上游收到相同字节、相同 `Content-Type`，上游的 400 与体原样回到客户端。
- `TestProxyStreamsSSE`：上游写 `event: a\ndata: {}\n\n` 后 flush、阻塞直到测试放行再写第二帧；客户端在放行前就读到第一帧（证明没有缓冲到流结束）。
- `TestProxyUpstreamDown`：上游地址指向已关闭端口，`GET /api/today` → 502、`{"error":"upstream_unavailable"}`；随后 `/healthz` 仍 200。
- `TestStaticServesIndexAndAssets`：临时 `StaticDir` 放 `index.html` 与 `assets/app.js`，`GET /` 返回 index（`text/html; charset=utf-8`），`GET /assets/app.js` 返回文件；`GET /assets/../secret` → 403 或 404，不得读到 `StaticDir` 之外的文件。
- `TestStaticNotBuilt`：`StaticDir` 为空目录，`GET /` → 503、`{"error":"frontend_not_built","expected":"<StaticDir>/index.html"}`。
- `TestUnknownPath404`：`GET /nope`、`DELETE /nope` → 404、`{"error":"not found"}`。
- `TestResolveBindHost`：`127.0.0.1`、`localhost`、`::1` 通过；`0.0.0.0` 无 `AllowPublic` 报错；有 `AllowPublic` 无密码报错；都有则通过。

`archtest_test.go`：
- `TestLayering`：`go list -deps -json ./...` 解析 `internal/` 下各包的导入，按 spec §4.1 的规则断言：`internal/domain/...` 不导入 `gorm.io/...`、`internal/repository`、`internal/platform/db`；`internal/datasource/...` 不导入 `gorm.io/...`、`internal/repository`；`internal/repository/...` 只导入 `internal/model`、`internal/domain`、`internal/platform/db` 这几个内部包；任何包都不导入 `internal/handler`、`internal/router`、`internal/mcp`（`cmd/` 除外）。规则写成表驱动，现在不存在的包自然通过，后续期新增包时自动受约束。

- [ ] **Step 2: 运行，确认失败**

Run: `cd backend && go test ./internal/router/... ./internal/archtest/...`
Expected: 编译失败（`router.New` 未定义）。

- [ ] **Step 3: 实现 `router` 包**

代理用 `httputil.ReverseProxy`（`Rewrite` 指向 `PythonUpstream`，保留原始 `Authorization`，`FlushInterval: -1` 保证 SSE 逐帧刷出，`ErrorHandler` 写 502 JSON）。JSON 错误体用 `c.JSON`。静态文件只认 `/` 与 `/assets/` 前缀，路径解析后必须仍在 `StaticDir` 之内（与 Python `static_files.py` 相同）。认证比较用 `crypto/subtle.ConstantTimeCompare`。

- [ ] **Step 4: 实现 `ia server`**

`server.go`：`config.Load("")` → `ResolveBindHost` → `router.New` → `http.Server{Addr: host:port}`，`gin.SetMode(gin.ReleaseMode)`；收到 SIGINT / SIGTERM 时 `Shutdown`（5 秒超时）。启动时打印一行 `ia server listening on http://<host>:<port> (proxy → <upstream>)`。

- [ ] **Step 5: 运行测试，确认通过**

Run: `cd backend && go test ./internal/router/... ./internal/archtest/... -v`
Expected: 11 个测试 PASS。

- [ ] **Step 6: 手动核对代理与线上一致**

Run（线上 Python 服务在 8787 运行时）：`cd backend && go run ./cmd/ia server &`，然后对 `/api/today`、`/api/plans`、`/api/watchlist`、`/api/account`、`/api/runs` 各执行 `diff <(curl -s -u "$U:$P" localhost:8787/api/X) <(curl -s -u "$U:$P" localhost:8790/api/X)`。
Expected: 五个 diff 都为空。核对完结束进程。

- [ ] **Step 7: 提交**

```bash
git add backend
git commit -m "feat(backend): gin server with basic auth, Python reverse proxy, static hosting and a layering test"
```

---

### Task 3: 前端地基

**Files:**
- Create: `frontend/` 下 Vite + React + TS 脚手架（`package.json`、`vite.config.ts`、`vitest.config.ts`、`tsconfig*.json`、`index.html`、`components.json`）
- Create: `frontend/src/main.tsx`、`App.tsx`、`App.test.tsx`
- Create: `frontend/src/api/client.ts`、`client.test.ts`、`sse.ts`、`sse.test.ts`
- Create: `frontend/src/shell/Shell.tsx`、`Shell.test.tsx`
- Create: `frontend/src/styles/tokens.css`（从 `web/src/styles/tokens.css` 原样复制）、`frontend/src/styles/app.css`
- Create: `frontend/src/lib/theme.ts`、`theme.test.ts`
- Create: `frontend/src/design-guards.test.ts`
- Modify: `frontend/README.md`

**Interfaces:**
- Produces（第 1 期起的页面都依赖这些）：
  - `client.ts`：`get<T>(path: string, options?: { errorDetails?: boolean }): Promise<T>`、`post<T>(path, body)`、`put<T>(path, body)`、`patch<T>(path, body)`、`del<T>(path)`，行为与 `web/src/lib/api.ts` 一致（读请求 `cache: 'no-store'`；写请求错误信息为 `code: detail`，`detail` 非字符串时只有 `code`）。
  - `sse.ts`：`interface SseEvent { event: string; data: string }`、`readEvents(response: Response, onEvent: (e: SseEvent) => void, signal?: AbortSignal): Promise<void>`，行为与 `web/src/lib/chat/sse.ts` 一致。
  - `theme.ts`：`getTheme(): 'light' | 'dark'`、`setTheme(t)`，首次跟随 `prefers-color-scheme`、切换后写 `localStorage`（键名与 `web/src/lib/theme.ts` 相同），并设 `document.documentElement.dataset.theme`。
  - `App.tsx`：`createHashRouter`，第 0 期只有 `/` 一个路由渲染 `<Shell />`；`QueryClientProvider` 包在最外层。
  - `Shell.tsx`：三栏骨架（左栏、主区、右侧抽屉占位），每栏有 `data-testid`：`shell-rail`、`shell-main`、`shell-drawer`。

- [ ] **Step 1: 建脚手架**

`npm create vite@latest frontend -- --template react-ts`，再装 `tailwindcss @tailwindcss/vite @tanstack/react-query react-router lucide-react sonner` 与开发依赖 `vitest jsdom @testing-library/react @testing-library/jest-dom @testing-library/user-event`；`npx shadcn@latest init`（`components.json` 指向 `src/components/ui`、CSS 变量模式）。`app.css` 用 `@import "tailwindcss"` 与 `@theme inline` 把 `tokens.css` 的令牌映射成 Tailwind 类，映射表与 `web/src/styles/app.css` 一致。`vite.config.ts` 的 dev server 把 `/api` 与 `/healthz` 代理到 `http://127.0.0.1:8790`。

- [ ] **Step 2: 写失败的测试**

- `sse.test.ts`：把 `web/src/lib/chat/sse.test.ts` 的用例逐条搬过来（跨块拆分的帧、`\r\n`、多行 `data:`、缺 `event:` 时为 `message`、结尾无空行的最后一帧、abort 后不再回调），断言不变。
- `client.test.ts`：`get` 非 2xx 抛 `HTTP 500`；`errorDetails` 时取 `error`/`message`/`detail` 中第一个非空字符串；`post` 收到 `{"error":"bad","detail":"原因"}` 抛 `bad: 原因`，收到 `{"error":"bad","detail":{…}}` 抛 `bad`。
- `theme.test.ts`：无存储时跟随 `matchMedia('(prefers-color-scheme: dark)')`；`setTheme('dark')` 后 `dataset.theme === 'dark'` 且刷新后仍是 dark。
- `Shell.test.tsx`：渲染 `<App />`，三个 `data-testid` 都在。
- `design-guards.test.ts`：用 `import.meta.glob('./**/*.{ts,tsx}', { query: '?raw', eager: true })` 读源码（排除 `*.test.*` 与 `components/ui/`），规则从 `tests/test_frontend_design_guards.py` 搬过来：原色类名（`RAW_PALETTE_RE`）、`bg-white`/`text-black` 之类、十六进制颜色、`rgb()/hsl()/oklch()`、emoji、`<style`、裸 `<button`（只许在 `components/ui/button.tsx` 里）、`window.confirm/alert/prompt` 与裸 `alert(`、`prompt(`、`confirm('…')`，以及 `dangerouslySetInnerHTML`（取代 `{@html}`）。另写一个反例测试：把一段含 `text-red-600` 的字符串交给检查函数，断言能被抓到。

- [ ] **Step 3: 运行，确认失败**

Run: `cd frontend && npx vitest run`
Expected: 失败（模块不存在）。

- [ ] **Step 4: 实现 `client.ts`、`sse.ts`、`theme.ts`、`App.tsx`、`Shell.tsx`、`main.tsx`**

`client.ts` 与 `sse.ts` 从 `web/` 对应文件移植，逻辑不改。

- [ ] **Step 5: 运行测试与构建，确认通过**

Run: `cd frontend && npx vitest run && npm run build`
Expected: 测试全过；`frontend/dist/index.html` 与 `frontend/dist/assets/` 生成。

- [ ] **Step 6: 提交**

```bash
git add frontend
git commit -m "feat(frontend): React + TypeScript scaffold with tokens, API client, SSE reader, shell and design guards"
```

---

### Task 4: 契约导出——GET 接口快照与工具定义

**Files:**
- Create: `scripts/contracts/export_http.py`、`scripts/contracts/export_mcp.py`
- Create: `contracts/http/*.json`、`contracts/mcp/tool_defs.json`
- Modify: `contracts/README.md`（追加「接口快照」「工具定义」两节；Task 1 未合并时先建文件）

**Interfaces:**
- Consumes: `scripts/contracts/common.py` 的 `disposable_url()`、`temp_schema()`（Task 1；若并行先行，按 Task 1 的签名建这两个函数，合并时以 Task 1 为准）。
- Produces:
  - `contracts/http/<方法>_<路径>.json`：路径里 `/` 换成 `_`、去掉开头的 `api`，路径参数写成实际值（例如 `GET_plans_1.json`）。内容 `{"request": {"method","path","query"}, "status": int, "body": <JSON>}`。
  - 易变字段抹平规则（写进 `contracts/README.md`，Go 与前端测试用同一规则）：键名以 `_at` 结尾、或等于 `generated_at`、`now` 的字符串值替换为 `"<ts>"`；UUID 形状的值替换为 `"<uuid>"`。
  - `contracts/mcp/tool_defs.json`：`{"brief": [...], "chat": [...]}`，每项 `{"name","description","input_schema"}`，顺序与 `toolsurface.dispatch.tool_defs(mode)` 相同。

- [ ] **Step 1: 写 `export_mcp.py` 并生成**

直接导入 `investment_assistant.toolsurface.dispatch.tool_defs`，两种模式各导出一次，不连库。

Run: `.venv/bin/python -m scripts.contracts.export_mcp`
Expected: `contracts/mcp/tool_defs.json` 生成，`chat` 里 32 个工具。

- [ ] **Step 2: 写 `export_http.py`**

在 `temp_schema()` 里按 `tests/conftest.py` 的 `v3_db` 清单（`014_us_research.sql` + `WORKBENCH_MIGRATIONS`）建表，用 `tests/seed_support.py` 灌数据：`seed_opening`、`seed_run`、`seed_c4`（含持仓与计划）、`holding_review`；把 `investment_assistant.core.tx` 的连接换到该 schema（做法同 `tests/conftest.py` 的 `_swap_connection`），用 `fastapi.testclient.TestClient(create_app())` 依次请求下面这些 GET，按上面的规则抹平后写文件：

`/api/today`、`/api/briefs`、`/api/briefs/latest`、`/api/plans`、`/api/plans/{种子计划 id}`、`/api/watchlist`、`/api/watchlist/{种子关注股票}`、`/api/signals/stats`、`/api/market`、`/api/account`、`/api/ledger`、`/api/retrospect`、`/api/backtest`、`/api/backtest/reference`、`/api/backtest/history`、`/api/runs`、`/api/settings`、`/api/settings/options`、`/api/chats`。

需要查询参数的接口（例如 `/api/backtest/reference`、`/api/backtest/history`）按路由的必填参数填种子里的值，查询串写进快照的 `request.query`。另外导出两个错误形状：`/api/plans/999999`（404）与一个不存在的路径 `/api/nope`（404）。导出过程中设置一个 socket 守卫，拒绝非回环地址的出站连接（同 `export_tool_fixtures`）。

- [ ] **Step 3: 生成并检查**

Run: `INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test env -u INVESTMENT_ASSISTANT_DATABASE_URL .venv/bin/python -m scripts.contracts.export_http`
Expected: `contracts/http/` 下 21 个文件；连续执行两次，`git diff --stat contracts/http` 为空（抹平规则让结果稳定）。

- [ ] **Step 4: 提交**

```bash
git add scripts/contracts contracts
git commit -m "feat(contracts): export GET endpoint snapshots and MCP tool definitions from the Python service"
```

---

### Task 5: go-yfinance 对照（闸门）

**Files:**
- Create: `scripts/contracts/export_yahoo.py`、`contracts/yahoo/*.json`
- Create: `backend/internal/datasource/yahoo/yahoo.go`、`yahoo_test.go`、`parity_test.go`
- Create: `backend/cmd/ia/yahoo_compare.go`
- Create: `docs/operations/go-yfinance-parity.md`
- Modify: `contracts/README.md`（追加「Yahoo 参照」一节）
- Modify: `backend/internal/archtest/archtest_test.go`（加一条规则：只有 `internal/datasource/yahoo` 可以导入 `github.com/wnjoon/go-yfinance`；若 Task 2 尚未合并，等它合并后再加）

**Interfaces:**
- Consumes: `config.Load`（Task 1）。
- Produces（第 3 期的采集直接用这些）：
  - `type yahoo.Bar struct { Date time.Time; Open, High, Low, Close, AdjClose decimal.Decimal; Volume int64; SplitFactor decimal.Decimal }`，字段与 Python `bars.normalize_history` 产出的行一一对应：`Date` 是纽约交易日（取当天 00:00 UTC 表示），`SplitFactor` 无拆股时为 `1.000000`、1 拆 10 那天为 `10.000000`；分红不单独存（已体现在 `AdjClose` 里）。
  - `type yahoo.NewsItem struct { Title, URL, Publisher string; PublishedAt time.Time; RelatedTickers []string }`
  - `type yahoo.Client struct`，`yahoo.New(opts yahoo.Options) (*yahoo.Client, error)`，`Options{ Proxy string; TimeoutSeconds int }`（`Proxy` 为空时取 `HTTPS_PROXY` / `https_proxy`），`(*Client) Close()`。
  - `(*Client) DailyBars(ctx context.Context, ticker string, start, end time.Time) (bars []yahoo.Bar, skipped []time.Time, err error)`：`end` 含当天；内部 `HistoryParams{Interval: "1d", AutoAdjust: false, Actions: true, Repair: false}`，结束日传 `end+1 天`。价格换算与 Python `_decimal` 相同：`decimal.NewFromFloat(f).RoundBank(6)`（Python 是 `Decimal(str(float)).quantize(Decimal('0.000001'))`，默认舍入 ROUND_HALF_EVEN）。开高低收或复权收盘任一 ≤ 0 的行不返回、日期进 `skipped`（Python：不完整的行跳过，不拿相邻行补）。
  - `(*Client) NextEarnings(ctx, ticker string, today time.Time) (*time.Time, error)`：`Calendar().EarningsDate` 中不早于 `today` 的最早一个，没有时返回 `nil, nil`。
  - `(*Client) News(ctx, ticker string, count int) ([]yahoo.NewsItem, error)`：用 search 包的 `SearchWithParams{Query: ticker, NewsCount: count, MaxResults: 0, EnableFuzzyQuery: false}`（与 Python `yf.Search` 的参数一致）。
  - 错误种类：`yahoo.ErrEmpty`（无数据、无效代码）、`yahoo.ErrRateLimited`（429）、`yahoo.ErrNetwork`（超时、连不上），由 go-yfinance 的 `client.IsNoDataError` / `IsInvalidSymbolError` / `IsNotFoundError` / `IsRateLimitError` / `IsTimeoutError` 映射，可用 `errors.Is` 判断。
  - 业务代码只导入 `internal/datasource/yahoo`，**不直接导入 `github.com/wnjoon/go-yfinance`**（由本 Task 在 archtest 里加规则守护）。

- [ ] **Step 1: 写 Python 侧的参照导出**

`export_yahoo.py` 用项目现有的 `investment_assistant.data.adapters.bars.fetch_history` + `normalize_history`（即线上的取数与归一化）取 NVDA、AAPL、KO、ARM 自 2016-01-01（ARM 自上市日）至最近一个已收盘交易日的日线；用 `earnings.fetch_next` 与 `news.fetch_yfinance` + `normalize_yfinance` 取关注名单示例 10 只（`AAPL MSFT NVDA AMZN GOOGL META TSLA AVGO KO ARM`）的财报日与资讯。写 `contracts/yahoo/bars_<TICKER>.json`、`earnings.json`、`news.json`，文件里记下导出时间与截止交易日。需要联网，经本机代理。

Run: `.venv/bin/python -m scripts.contracts.export_yahoo`
Expected: 6 个文件生成；`bars_NVDA.json` 里 2024-06-10 一行的 `split_factor` 为 `10.000000`。每只股票的文件同时记录 `normalize_history` 返回的跳过日期。

- [ ] **Step 2: 写失败的离线单元测试**

`yahoo_test.go`，用一个假的取数接口（把 go-yfinance 调用放在包内的小接口 `historySource` 后面，测试注入假实现）：
- `TestDailyBarsRoundsLikePython`：假数据收盘 `123.4567894` → `123.456789`；`123.4567895` → `123.456790`；`123.4567885` → `123.456788`（银行家舍入，与 Python `Decimal.quantize` 默认一致）。
- `TestDailyBarsEndIsInclusive`：请求 `[2024-06-03, 2024-06-07]`，传给底层的结束日是 2024-06-08。
- `TestDailyBarsSplitFactor`：底层 `Splits: 10` 的那一行 `SplitFactor` 为 `10.000000`，其余行为 `1.000000`。
- `TestDailyBarsSkipsIncompleteRows`：某行 `Close == 0`（go-yfinance 把空值返回成 0）时该行不在 `bars` 里、日期在 `skipped` 里。
- `TestErrorMapping`：底层返回 rate limit 错误时 `errors.Is(err, yahoo.ErrRateLimited)`，no data 与 invalid symbol 时为 `ErrEmpty`，timeout 时为 `ErrNetwork`。
- `TestNextEarningsPicksEarliestNotPast`：`[2026-11-01, 2027-01-28, 2027-01-30]`，today 2026-12-05 → 2027-01-28；全部已过 → `nil`。

- [ ] **Step 3: 运行，确认失败**

Run: `cd backend && go test ./internal/datasource/yahoo/...`
Expected: 编译失败。

- [ ] **Step 4: 实现 `yahoo` 包**

`go get github.com/wnjoon/go-yfinance@v1.8.0 github.com/shopspring/decimal`。一个 `Client` 内共用一个 go-yfinance `client.Client`（`client.WithProxy`、`client.WithTimeout`），每次请求用 `ticker.New(sym, ticker.WithClient(c))` 并在用完后 `Close()`。

- [ ] **Step 5: 运行离线测试，确认通过**

Run: `cd backend && go test ./internal/datasource/yahoo/... -v`
Expected: 6 个测试 PASS。

- [ ] **Step 6: 写联网对照测试与 `ia yahoo-compare`**

`parity_test.go` 带 `//go:build live`：
- `TestParityBars`：对 `contracts/yahoo/bars_*.json` 的每只股票，用 `DailyBars` 取同一区间，逐日比较开高低收与复权收盘（6 位小数字符串相等）、成交量、拆股系数；交易日集合与跳过的日期集合都相同。失败时列出前 20 个不同的日期与字段。已知风险：go-yfinance 把空的成交量也返回成 0，Python 只跳过空值、保留真实的 0，这一项若有差异要在运维文档里逐条记下。
- `TestParityEarnings`：10 只的 `NextEarnings` 与 `earnings.json` 相同（以导出日为 today）。
- `TestParityNews`：10 只各自 `News(ticker, 10)` 不报错；每只至少 1 条与 `news.json` 同一 URL 的条目，或在报告里列出两边的标题（资讯随时间变化，这一项只记录、不判失败）。
- `TestErrorsLive`：`ZZZZNOTREAL` → `ErrEmpty`。

`ia yahoo-compare` 子命令跑同样的比较，另外测并发 4 时 10 只日线（近一年）的总耗时与是否出现 429，输出 Markdown 表格到标准输出。

- [ ] **Step 7: 联网运行对照**

Run: `cd backend && go test -tags live ./internal/datasource/yahoo/... -run Parity -v` 与 `go run ./cmd/ia yahoo-compare`
Expected: `TestParityBars`、`TestParityEarnings`、`TestErrorsLive` PASS。**任何一项 FAIL：先在 `yahoo` 包里修（参数、舍入、时区、日期边界）；修不了就停下，把差异写进运维文档并带回给用户裁决，不进入 Task 6。** 网络失败先查本机代理（127.0.0.1:1082）是否在线，再判断是不是库的问题。

- [ ] **Step 8: 写 `docs/operations/go-yfinance-parity.md`**

内容：比对了什么（spec §6.5 的表）、怎么重跑（Step 1 与 Step 7 的命令）、结果（每只股票的交易日数、差异数；财报日与资讯的对照表；并发耗时与限流情况；导出与对照的时间）、已知差异与处理、升级 go-yfinance 前必须重跑。

- [ ] **Step 9: 提交**

```bash
git add backend scripts/contracts contracts docs/operations/go-yfinance-parity.md
git commit -m "feat(backend): go-yfinance wrapper and a parity check against the current yfinance data"
```

---

### Task 6: 收尾

**Files:**
- Modify: `README.md`（「现在能做什么」之后加一节「v4 迁移（进行中）」：两个新目录、`ia server` 在 8790、线上仍是 Python）
- Modify: `docs/getting-started.md`（新增「Go 后端与 React 前端（迁移中）」：装 Go 1.23、`cd backend && go build ./cmd/ia`、`ia migrate`、`ia server`、`cd frontend && npm install && npm run dev`；测试一节加 `go test ./...` 与 `cd frontend && npm test && npm run build`）
- Modify: `docs/README.md`（运维表加 `operations/go-yfinance-parity.md` 一行；本 spec 与本 plan 两行已在写 plan 时加上，更新其状态）
- Modify: `docs/roadmap.md`（第 12 步的状态改成第 0 期的实际结果）
- Modify: `backend/README.md`、`frontend/README.md`（以实际实现为准核对一遍）

- [ ] **Step 1: 更新文档**

按上面的清单改；`tests/test_docs_links.py` 会检查链接。

- [ ] **Step 2: 跑全部测试**

```bash
env -u INVESTMENT_ASSISTANT_DATABASE_URL -u INVESTMENT_ASSISTANT_TEST_DATABASE_URL .venv/bin/python -m pytest -q
INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test env -u INVESTMENT_ASSISTANT_DATABASE_URL .venv/bin/python -m pytest -q
cd web && npm test && npm run build && cd ..
cd frontend && npm test && npm run build && cd ..
cd backend && go vet ./... && INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test go test ./... && cd ..
```

Expected: 五套全部通过（Python 两套的通过数与 `main` 上一致，证明没动 Python 行为）。

- [ ] **Step 3: 第 0 期验收（spec §7）**

1. `ia server` 在 8790 起来，浏览器打开 `http://127.0.0.1:8790/` 看到 React 三栏空壳。
2. Task 2 Step 6 的五个接口 diff 为空。
3. `TestMigrateMatchesPythonSchema` 通过。
4. go-yfinance 对照全部通过，或差异已写进运维文档并由用户裁决。
5. 线上 8787 的 Python 服务与定时任务未被改动（`git diff main --stat -- investment_assistant web migrations deploy` 为空）。

- [ ] **Step 4: 全量 code review**

派一个 `opus` 审查子代理，审 `git diff main...go-react-migration` 全部改动，对照 spec §4–§7 与本 plan 的 Review Focus。修复后由编排者看 diff 确认。

- [ ] **Step 5: 提交并合并**

```bash
git add -A && git commit -m "docs(v4): phase 0 of the Go + React migration: getting started, roadmap and index"
```

经用户确认后快进合并回 `main`，删除分支 `go-react-migration` 与 worktree。

---

## 第 1–6 期的 plan

每期开工时以 spec §7 为准另写一份 plan（`docs/plans/YYYY-MM-DD-go-react-migration-phase-N.md`），沿用本 plan 的 Global Constraints，并按项目约定按层合并 Task（迁移与仓储、纯函数层、编排与 API、前端、收尾）。第 1–2 期（接口 + 页面）与第 3 期（采集与计算）文件不重叠，可以并行开工。

## 修订（2026-12-06）

用户审阅后决定：后端按领域拆成多个服务（spec §11），并改由 herdr-team 流水线执行第 0 期。本 plan 的 Task 1、3、4、5 内容照用，按 spec §11.3 调整路径：

- Task 2 的 `ia server` 改为 `gateway` 服务（`backend/cmd/gateway`、`backend/internal/gateway/`），测试与 Review Focus 第 1、2、4、5 条不变；`ia` 只留 `migrate`、`yahoo-compare`。
- Task 5 的 Yahoo 封装放 `backend/internal/marketdata/datasource/yahoo/`，并新增 `marketdata` 服务骨架（`backend/cmd/marketdata`，`GET /internal/healthz`，默认监听 `127.0.0.1:8791`）。
- `archtest` 加"`internal/<服务甲>` 不得导入 `internal/<服务乙>`"；新增 `backend/OWNERSHIP.md`（第 0 期只有表头和说明）。
- Task 划分以 herdr-team 运行里 architect 写的 `tasks.json` 为准。
