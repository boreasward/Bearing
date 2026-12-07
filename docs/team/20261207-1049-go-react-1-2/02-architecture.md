# 架构设计：Go + React 迁移第 1+2 期（只读页面、写操作与账户）

> 输入：`input.md`、`01-prd.md`（AC-1 至 AC-70）、spec `docs/specs/2026-12-05-go-react-migration-design.md` §4、§6、§7、§11、§12，第 0 期代码（`backend/`、`frontend/`、`contracts/`、`scripts/contracts/`），Python 现状（`investment_assistant/api/routes/*`、`facts/*`、`execution/*`、`toolsurface/*`），Svelte 现状（`web/src`）。
> 本文只写设计与拆分，不改仓库代码。任务清单见同目录 `tasks.json`。

## 1. 设计概述

本运行把 15 个页面读接口与 7 个写接口从 Python 搬到两个 Go 领域服务，把 `web/` 的全部页面用 React 重写，并用四种手段证明“和 Python 一样”。整体形态：

```mermaid
flowchart LR
  B[浏览器 / React] --> GW["gateway :8790<br/>鉴权 · 静态 · 路由表"]
  GW -->|计划 · 账户 · 账本 · 复盘 · today · 7 个写接口| PF["portfolio :8793"]
  GW -->|关注 · 信号统计 · 市场 · 回测 · runs| RS["research :8792"]
  GW -->|briefs · chats · settings · 其余全部| PY["Python :8787（对照时 8798）"]
  PF -- clients/research<br/>当天信号 --> RS
  RS -- clients/portfolio<br/>计划上下文 · 计划卡片 · 计划行 --> PF
  RS -. "关注页缺存量体检时<br/>整请求转交（过渡）" .-> PY
  PF --> DB[(PostgreSQL 同一套表)]
  RS --> DB
  PY --> DB
```

几条主线：

1. **先修第 0 期遗留**（AC-1–5），再动路由表：路由表要加两个去向，`gateway.New` 必须先能拒绝没登记代理的去向。
2. **网关路由表改成“精确模式 + 前缀”两类规则**：只有方法与路径都精确命中的请求进 Go，其余（含尾斜杠、`HEAD`、未登记方法）照旧进 Python，这样 Python 的所有边角行为自然保留（§3.1）。
3. **种子数据以 SQL 文件随快照一起导出**（`contracts/http/seed.sql`），Go 测试不需要 Python；导出脚本自检“从 seed.sql 还原的库上再导一次快照，结果与直接灌种子的结果相同”，保证这份 SQL 忠实（§3.4）。
4. **执行侧纯函数进 `internal/domain/{basis,targets,account,plan,retrospect}`**，用金样逐字比对；需要的分析侧函数（交易日历、信号、波段、ATR、体检价位）按 §12.2 第 4 条在本运行自己的包里写一份，登记“合并时待去重”（§5.3）。
5. **Python 兼容的数值与 JSON 规则集中在两处**：`domain/basis`（`str(Decimal)` 的写法、28 位有效数字除法、取分与文本格式）与 `platform/pyapi`（错误信封、参数校验、请求体键检查、时间序列化），所有 handler 只经它们出 JSON（§4.4）。
6. **写接口一个请求一个 gorm 事务**，错误一律以 `pyapi.Error` 返回并回滚；与 Python 的校验顺序、错误码、错误体逐字一致（§4.6）。
7. **写操作对照**：Python 侧在导出脚本里跑同一个写序列产出期望（响应 + 写后表内容），Go 测试在 seed.sql 库上重放比对；另有一个两库双跑的对照工具供收尾时出报告（§6.3）。
8. **前端**按 spec §4.2 目录落地：shadcn/ui 通用层 + 领域原语 → 壳与路由 → 各页面 → 写操作对话框 → 设置面板；所有接口类型与查询 hook 在一个任务里一次建好，页面任务之间文件不重叠，可并行（§7）。

## 2. 涉及的模块与文件

### 2.1 后端目录（新增为主）

```text
backend/
  cmd/portfolio/main.go               装配：config → db → clients/research → portfolio.New
  cmd/portfolio/contract_test.go      本服务全部 GET 的快照对照（同时起 research 引擎）
  cmd/research/main.go                装配：config → db → clients/portfolio → research.New
  cmd/research/contract_test.go       本服务全部 GET 的快照对照（同时起 portfolio 引擎）
  internal/portfolio/
    server.go                         New(Deps) *gin.Engine：/internal/healthz、/api/*、/internal/*
    handler/                          today.go plans.go account.go ledger.go retrospect.go writes.go internal.go
    service/                          env.go account.go exposure.go plancard.go actions.go today.go
                                      retrospect.go args.go ledgerwrite.go planwrite.go trade.go
    repository/                       plans.go ledger.go bars.go runs.go research_reads.go writes.go
    model/                            v3_plans、v3_plan_events、v3_trades、v3_cash_flows、v3_equity、v3_voids 的结构体
    analysis/                         分析侧副本（合并时待去重）：signals、swings、atr、体检价位
  internal/research/
    server.go                         New(Deps) *gin.Engine
    handler/                          watchlist.go signals.go market.go backtest.go runs.go internal.go fallback.go
    view/                             自己的查询结构（db.Raw）与读侧组装：session.go watchlist.go signals.go
                                      market.go backtest.go backtest_stats.go runs.go texts.go
  internal/clients/portfolio/         Client 接口、HTTP 实现、线上类型
  internal/clients/research/          同上
  internal/domain/basis/              拆股口径、Python 兼容 Decimal、取分与文本格式
  internal/domain/targets/            三个目标位、分批股数
  internal/domain/account/            FIFO 持仓、账本、资金快照、对账差额
  internal/domain/plan/               计划价位、计划线状态机、交易日历副本（合并时待去重）
  internal/domain/retrospect/         复盘纯函数
  internal/platform/pyapi/            Python 兼容的 HTTP 约定（错误信封、校验、请求体、时间）
  internal/platform/contracttest/     测试用：快照读取、种子库、JSON 等价比较、金样读取
  internal/platform/config/           config.go（修 .env 解析与仓库根）、dotenv.go、assistant.go（读 config JSON）
  internal/gateway/                   routes.go（精确模式）、gateway.go（去向校验）、proxy.go（Canceled 静默）
  scripts/dev.sh                      起四个服务
```

`internal/research/` 下**不建** `model/`、`repository/`（§12.2 第 5 条，归运行二）；`view/` 用自己的行结构与 `db.Raw`。archtest 对 `view/` 没有额外约束，`handler/` 只被 `internal/research` 与 `cmd/research` 导入，符合现有规则。

### 2.2 契约与脚本

```text
scripts/contracts/
  export_http.py        扩充：新快照、带参数与校验错误的快照、空库快照集、seed.sql 导出与自检
  seed_sql.py           新：把种子 schema 写成确定性的 INSERT 脚本（供 export_http 调用）
  export_golden.py      新：金样分发入口（只列模块，不放逻辑，方便与运行二合并）
  golden_execution.py   新：执行侧五个模块的金样用例
  write_parity.py       新：export 子命令导出写序列期望；compare 子命令两库双跑出报告
  test_*.py             对应测试
contracts/
  http/*.json           新增快照（已有 21 份内容不变）
  http/seed.sql         新：种子数据
  http/empty/*.json     新：空库（无运行记录）快照集
  golden/<模块>/<用例>.json  新
  writes/sequence.json  新：写操作序列（手写）
  writes/expected.json  新：Python 跑序列的期望（导出）
```

### 2.3 前端目录

```text
frontend/src/
  App.tsx                    HashRouter + 单一 * 路由 → parseHash → 页面
  api/client.ts sse.ts       已有（不改逻辑）
  api/types.ts               与快照对应的手写类型（全部 GET 与写接口）
  api/queries.ts             每个资源的 TanStack Query hook、查询键、写后失效表
  api/mutations.ts           写接口的两步提交（预览 → 确认）
  components/ui/             shadcn/ui：button(已有) badge card dialog sheet select popover tooltip tabs
                             collapsible alert skeleton separator input textarea label table sonner
  components/domain/         StatusPill VersionChip CutoffTime SampleSize CalcVersion MetricValue PlanLevels
                             RefLink SourceBadge DataBlock PageHeader Section Icon TonePill DataTable
                             ConfirmDialog TabNav Field
  shell/                     Shell LeftRail TopBar Drawer SegmentSwitch QuickEntries ChatList
  features/today plans watch account market retrospect backtest jobs chat settings
  routes/UiGallery.tsx       #_ui
  lib/router.ts format.ts status.ts markdown.ts theme.ts utils.ts
  test/fixtures.ts           读 contracts/http/*.json 的夹具工具
  scripts/page-parity.mjs    页面对照（系统 Chrome 无头 + jsdom 取文本）
```

## 3. 关键结构

### 3.1 网关路由表

`Route` 增加精确模式，旧的前缀规则保留（兜底 `/api/` → Python）：

```go
type Route struct {
    Method  string // "" 表示任意方法；精确模式规则必须写方法
    Pattern string // 精确模式：按 "/" 分段逐段相等，"{}" 匹配任意一个非空段；与 Prefix 二选一
    Prefix  string // 前缀规则（第 0 期的写法）
    Target  Target
}
const (TargetPython Target = "python"; TargetPortfolio Target = "portfolio"; TargetResearch Target = "research")
```

解析顺序：方法与模式都精确命中的规则优先；否则取最长的方法匹配前缀；都不中返回未命中。去向表：

| 方法 | 模式 | 去向 |
| --- | --- | --- |
| GET | `/api/today` `/api/plans` `/api/plans/{}` `/api/account` `/api/ledger` `/api/retrospect` | portfolio |
| POST | `/api/trades` `/api/cash-flows` `/api/reconcile` `/api/voids` `/api/plans/{}/stop-order` `/api/plans/{}/raise-stop` `/api/plans/{}/cancel` | portfolio |
| GET | `/api/watchlist` `/api/watchlist/{}` `/api/signals/stats` `/api/market` `/api/backtest` `/api/backtest/reference` `/api/backtest/history` `/api/runs` | research |
| 任意 | 前缀 `/api/` | python |

- `/api/plans/abc` 这类非整数段也进 Go，由 Go 复现 Python 的 400（§4.4 第 3 条）；`/api/plans/`（尾斜杠）、`HEAD /api/plans`、`DELETE /api/plans/1` 不命中，进 Python，行为与今天完全相同。
- `PUT /api/settings`、`/api/briefs*`、`/api/chats*` 没有规则，自然进 Python（AC-12、AC-42）。
- `gateway.New` 遍历 `Routes`，每个去向都要在 `proxies` 里有代理，缺了返回带去向名的错误（AC-4）。代理表由 `cfg.PythonUpstream`、`http://`+`cfg.PortfolioAddr`、`http://`+`cfg.ResearchAddr` 组成；Go 服务不可达时由该代理答 502 `{"error":"upstream_unavailable"}`，不回落 Python（AC-14）。
- `proxy.go` 的 `ErrorHandler`：`errors.Is(err, context.Canceled)`（或 `r.Context().Err() != nil`）时直接返回，不记日志、不写响应（AC-5）。

### 3.2 配置

`config.Config` 追加（只追加，不重排）：`PortfolioAddr`（`IA_PORTFOLIO_ADDR`，默认 `127.0.0.1:8793`）、`ResearchAddr`（`IA_RESEARCH_ADDR`，默认 `127.0.0.1:8792`）、`AssistantConfigPath`（`INVESTMENT_ASSISTANT_CONFIG`，默认 `<仓库根>/config/investment-assistant.json`）。

- **`.env` 解析**换成自写的 `dotenv.go`，按 python-dotenv 的规则：`export ` 前缀、单引号字面量、双引号内的转义、未加引号的值里只有“空白 + #”才开始注释；**不展开裸 `$VAR`**；`${VAR}` 与 `${VAR:-默认}` 按 python-dotenv 的 `interpolate=True` 展开（取值先看进程环境再看文件里更早的行）。去掉对 godotenv 的依赖（`go.mod` 只删本运行引入的东西时要谨慎：godotenv 是第 0 期引入的，第 3 期运行可能也用到，**保留在 go.mod 里**，只是 config 不再导入它；由 `go mod tidy` 决定是否移除，合并时编排者再看）。
- **仓库根只在需要时找**：`MigrationsDir`、`StaticDir`、`.env` 路径、`AssistantConfigPath` 有任一项要用默认值时才调 `RepoRoot()`；全部显式给出时不调用（AC-3）。`envFile` 为空且找不到仓库根时视为“没有 .env”，不报错；只有某个默认值确实依赖仓库根时才报错。
- **`assistant.go`**：`LoadAssistant(path string) (Assistant, error)` 读 config JSON，键名、默认值、校验与 `config.py` 一致，只覆盖本运行用到的段：`workbench`（`total_cap` 等）、`v3`（`valid_sessions`、`retro_min_sample`、`daily_weekdays/hour/minute`、`watch_cap`、`signal_horizons`、`signal_min_sample`、`signals`）、`backtest`（全部字段）。**每个请求读一次**（与 Python 每请求 `load_config()` 一致，改文件即生效）；文件不存在用默认值。
- AC-2 的文档：`backend/README.md` 配置一节写明 Python 的 `AUTH_PASSWORD` 在 `api/auth.py` 导入时读进程环境，早于 `server.py` 的 `load_dotenv()`，所以 Python 的鉴权变量实际不从 `.env` 取；Go 版从进程环境与 `.env` 都读（进程环境优先），差异与取值来源列表说明。

### 3.3 服务装配与内部接口

```go
// internal/portfolio
type Deps struct {
    DB        *gorm.DB
    Now       func() time.Time                 // 测试固定为种子时刻
    Assistant func() (config.Assistant, error) // 每请求读一次
    Research  research.Client                  // internal/clients/research
}
func New(d Deps) *gin.Engine

// internal/research
type Deps struct {
    DB             *gorm.DB
    Now            func() time.Time
    Assistant      func() (config.Assistant, error)
    Portfolio      portfolio.Client // internal/clients/portfolio
    PythonUpstream *url.URL         // 关注页缺存量体检时整请求转交（过渡，§5.2）
}
```

两个 `cmd` 与 `marketdata` 同一套路：`RequireLoopback(addr)`、`httpserver.Run`、`/internal/healthz` → `{"status":"ok"}`；`INVESTMENT_ASSISTANT_DATABASE_URL` 为空时拒绝启动。

内部接口（只监听回环、不鉴权，线上 JSON 用与对外接口相同的序列化规则）：

| 服务 | 接口 | 返回 | 用途 |
| --- | --- | --- | --- |
| portfolio | `GET /internal/plan-context?session=YYYY-MM-DD&cutoff_at=RFC3339` | `{"plans":[{"id","ticker","status","thesis"}],"actions":{"<TICKER>":{kind,text,stop,reason,sell_quantity,stale_quantity}}}`；`plans` 是 `plans_by_status(("pending","open"))` 的原序，`actions` 是 `actions_by_ticker`（含 hold） | 关注页的角色、名单与操作；市场页的 watch 行 |
| portfolio | `GET /internal/plans/{id}/card?session&cutoff_at` | 计划卡片（与 `/api/plans` 列表项同一结构）；不存在 404 `{"error":"unknown_plan"}` | 个股页的 `plan` |
| portfolio | `GET /internal/plans/{id}` | 计划行（`plan_repo.plan` 的字段，按 jsonable 规则序列化）；不存在 404 | `/api/backtest/reference?plan_id=` |
| research | `GET /internal/signals/today?session=YYYY-MM-DD` | `{"signals":[…signals_today 行…]}` | `/api/today` 的 `signals` |

客户端：

```go
// internal/clients/portfolio
type Client interface {
    PlanContext(ctx context.Context, session civil.Date, cutoff time.Time) (PlanContext, error)
    PlanCard(ctx context.Context, id int64, session civil.Date, cutoff time.Time) (json.RawMessage, error) // ErrNotFound
    Plan(ctx context.Context, id int64) (Plan, error)                                                   // ErrNotFound
}
// internal/clients/research
type Client interface {
    SignalsToday(ctx context.Context, session civil.Date) (json.RawMessage, error)
}
func New(baseURL string, hc *http.Client) Client
```

日期类型不另引依赖：`civil.Date` 只是示意，实际用 `time.Time`（UTC 零点）或本运行在 `domain/basis` 里定义的 `Date` 小类型，由 T4 定。卡片与信号行用 `json.RawMessage` 透传，保证嵌入后序列化与源服务逐字一致。客户端出错（连接失败、5xx）时调用方返回 502 `{"error":"upstream_unavailable"}`。

### 3.4 种子与快照

`export_http.py` 的新流程：

```mermaid
flowchart TD
  A[temp schema A：v3_db 同款迁移] --> S[seed：与第 0 期相同] --> SA[快照集 A]
  S --> D["seed_sql.dump → seed.sql<br/>（库时钟产生的时间戳按先后映射为 NOW+1s, +2s…）"]
  D --> B[temp schema B：跑全部 migrations/*.sql 后执行 seed.sql] --> SB[快照集 B]
  SA --> C{A == B ?}
  SB --> C
  C -- 否 --> X[退出非 0，不写任何文件]
  C -- 是 --> W[写 contracts/http/*.json、seed.sql]
  E[temp schema E：全部迁移，不灌种子] --> SE[空库快照集 → contracts/http/empty/]
```

- **seed.sql**：按外键拓扑序、每表按主键排序的显式列 `INSERT`，值用 `psycopg.sql.Literal` 渲染；末尾对每个序列 `setval`；不含 schema 名（执行时靠 `search_path`）。默认值为 `now()` 的 `timestamptz` 列里晚于 `seed_support.NOW` 的值，按出现的先后映射成 `NOW + 1s`、`+2s`……，所以两次导出逐字相同（AC-24），先后顺序与“晚于截止时点”的关系都不变。B == A 的自检保证这份 SQL 忠实；Go 侧还原用的正是“全部迁移 + seed.sql”，与 B 同形。
- **新增快照**（AC-23）：`/api/plans` 的三个 group 与非法 group、非法 limit；`/api/retrospect?week=`（一个正常周、一个非法格式）与非法 limit；`/api/backtest/reference?plan_id=<存在>`、`plan_id=999999`、两个参数都不给；`/api/backtest/history` 缺 ticker；`/api/ledger` 与 `/api/runs` 的非法 limit；`/api/ledger?limit=` 的一组整数解析用例（`abc`、`1.5`、`5.0`、` 5`、`+5`、`05`、空串，以 Python 实际结果为准）；`/api/plans/abc`；`/api/watchlist/<不存在>`；`/api/briefs/{session}`、`/api/chats/{CHAT_ID}`、`/api/chats/{CHAT_ID}/calls`。已有 21 份文件名与内容不变；新快照用显式文件名 `GET_<路径>__<标签>.json`，例如 `GET_plans__group_pending.json`。
- **空库快照集** `contracts/http/empty/`：对全部本期 GET 各导一份（today 的 `session:null`、`no_run` 的 404、retrospect 与 backtest 退到最近一个已收盘交易日），覆盖 AC-19。导出时还要冻结 `data.calendar` 里读取当前日期的地方，否则结果随导出日期变化。
- **抹平规则**不变；400 校验错误的 `error` 串里带 Python 源文件绝对路径，快照照原样存，比较规则见 §4.4。

Go 侧 `contracttest`：

```go
func Snapshot(t *testing.T, name string) Snap              // 读 contracts/http/<name>
func SeededDB(t *testing.T) *gorm.DB                         // dbtest.Schema + db.Migrate(全部) + 执行 seed.sql
func EmptyDB(t *testing.T) *gorm.DB                          // 只迁移
func AssertEquivalent(t *testing.T, want Snap, status int, body []byte)
func Golden(t *testing.T, module string) []GoldenCase        // contracts/golden/<module>/*.json，目录为空即失败
var SeedNow = time.Date(2026, 11, 5, 3, 30, 0, 0, time.UTC)
```

`AssertEquivalent` 的规则（AC-21、AC-22）：先按导出脚本同样的抹平规则处理 Go 的响应；对象键集合必须相同；字符串逐字相等；数字按数值相等（JSONB 里的 `1.50` 与 Python 的 `1.5` 视为相等）；布尔、null、数组长度与顺序严格；**唯一例外**是 400 且 `error` 以 `invalid request:` 开头时，只比较到第一个 `"\n\n"` 之前（之后是 Python 源文件路径）。自检测试证明多键、少键、字符串对数字三种情形都判失败。

## 4. 接口与数据结构

### 4.1 读接口的 Go 实现对照

| 接口 | 服务 | Python 来源 | 说明 |
| --- | --- | --- | --- |
| `/api/today` | portfolio | `routes/today.py` | 归 portfolio：`today_actions`、counts、账户条都是 portfolio 数据；`signals` 经 `clients/research`。无运行记录时 `session:null`、`actions:[]`、`signals:[]`，不调 research |
| `/api/plans`、`/api/plans/{id}` | portfolio | `routes/plans.py` `plan_card` | 400 体是整句 `{"error":"invalid_argument: …"}` |
| `/api/account` | portfolio | `routes/ledger.py` `account_view` + `exposure_row` | |
| `/api/ledger` | portfolio | `routes/ledger.py` | 400 体是拆分格式 `{"error":"invalid_argument","detail":…}` |
| `/api/retrospect` | portfolio | `routes/retrospect.py` `facts/retrospect.py` | 无运行记录退到最近一个已收盘交易日 |
| `/api/watchlist`、`/{ticker}` | research | `routes/watchlist.py` `facts/watchlist.py` | 名单、计划、操作经 `PlanContext`；个股页 `plan` 经 `PlanCard` |
| `/api/signals/stats` | research | `facts/watchlist.signal_stats` | |
| `/api/market` | research | `routes/market.py` `facts/watch.py` | watch 行的计划来自 `PlanContext.plans`（先 open 后 pending，按原序去重） |
| `/api/backtest`、`/reference`、`/history` | research | `routes/backtest.py` `facts/backtest_view.py` | `plan_id` 经 `clients/portfolio.Plan`；无运行退到最近已收盘交易日 |
| `/api/runs` | research | `routes/runs.py` | `schedule.next_at` 按 `core/schedule.next_run_at` 移植；读 `v3_briefs`（登记直读） |

**交易日与截止时点（web_env）**：两服务各有一个 `Env{Session, CutoffAt, Cfg}`：`CutoffAt = Now()`，`Session` = `v3_runs` 里 `status='ok'` 按 `created_at DESC, id DESC` 的第一行；没有则 `no_run`（各接口按 Python 的分支处理）。注意 Python 是**先**取 env、**再**做键检查与参数校验（写接口里 `deps.web_env()` 在 `forward` 之前求值），Go 照这个顺序。

**日线读法**：`read_bars` 在 Python 里把 `NUMERIC` 转成 float 再 `Decimal(str(x))`；Go 读出 `decimal` 后**去尾零**得到同一个值（6 位小数、≤15 位有效数字时 `repr(float)` 与去尾零的十进制一致）。拆股事件 `split_events` 原样移植。

### 4.2 写接口

| 接口 | Python 宿主函数 | 事务里写的表 |
| --- | --- | --- |
| `POST /api/trades` | `toolsurface/chat.record_trade`（含 `_respond`、`_adopt`、`_partial_sell`、`_record_over_cap`） | v3_trades、v3_plans、v3_plan_events |
| `POST /api/cash-flows` | `toolsurface/ledger.record_cash_flow` | v3_cash_flows |
| `POST /api/reconcile` | `toolsurface/ledger.record_equity` | v3_equity |
| `POST /api/voids` | `toolsurface/ledger.void_record`（含 `_void_trade`） | v3_voids、v3_plans、v3_plan_events |
| `POST /api/plans/{id}/stop-order` | `toolsurface/plans.confirm_stop_order` | v3_plans、v3_plan_events |
| `POST /api/plans/{id}/raise-stop` | `toolsurface/plans.raise_stop` | v3_plans、v3_plan_events |
| `POST /api/plans/{id}/cancel` | `toolsurface/plans.cancel_plan` | v3_plans、v3_plan_events |

每个写接口的处理链（顺序就是契约）：

```mermaid
sequenceDiagram
  participant H as handler
  participant A as pyapi
  participant S as service
  participant DB as gorm 事务
  H->>A: DecodeObjectBody（非对象或缺体 → 400 invalid request）
  H->>S: Env()（无运行记录 → 404 no_run）
  H->>A: Forward(params, body)（先按体内键顺序找 unknown_argument，再按签名顺序找 missing_argument）
  H->>S: 参数校验（与宿主函数同顺序：text_arg / number_arg / confirmed_flag / datetime_arg …）
  alt confirmed 为假
    S-->>H: {"write":false,"preview":"…"}（不开事务）
  else confirmed 为真
    H->>DB: Transaction(func(tx) { 幂等重放检查 → 业务校验 → 写入 })
    DB-->>H: 结果或 pyapi.Error（回滚）
  end
  H->>A: Respond（NOT_FOUND_CODES → 404，其余 400）
```

- 路径里的 `plan_id` 覆盖体内同名键（`{**body, "plan_id": plan_id}`），并参与键检查。
- 类型判定照 Python 的 JSON 语义：用保留字面量的解码（`json.Number`），`1` 是整数、`1.0`/`1e2` 是浮点、`true` 不是数；`number_arg` 的 `Decimal(str(float))` 由 `basis.FromJSONNumber` 复现（`100.5`→`100.5`，`1e2`→`100.0`，整数原样）。
- `datetime_arg` 复现 Python 3.11 `datetime.fromisoformat` 接受的格式并要求带时区；`date_arg` 复现 `date.fromisoformat`（3.11 也接受 `20261104` 这类紧凑写法——以 Python 实测为准写进单测表）。
- 幂等：`record_trade` 用 `trade_by_request`；`void_record` 先查同 `request_id` 的作废；其余以 Python 仓储函数的 `ON CONFLICT`/查询行为为准，逐个移植。

### 4.3 执行侧纯函数（`internal/domain/*`）

| Go 包 | 移植自 | 主要函数 |
| --- | --- | --- |
| `basis` | `execution/basis.py`、`core/texts.py` 的数值格式、`plan_levels._cent/cent` | `FactorAfter`、`PriceAsOf`、`BarsAsOf`、`Cent`、`MoneyValue`、`PriceValue`、`QuantityValue`、`PriceText`、`PyString`（`str(Decimal)`）、`Quo`（28 位有效数字、ROUND_HALF_EVEN）、`FromJSONNumber`、`Dec`（JSON 序列化为 `PyString` 的包装类型） |
| `targets` | `execution/targets.py` | `TrancheShares`、`SignalLevels`、`AdoptedTargets` |
| `account` | `execution/positions.py`、`execution/account.py` | `Build`（FIFO + 拆股，`PositionError`）、`Ledger`、`SizingSnapshot`、`Reconcile` |
| `plan` | `execution/plan_levels.py`、`execution/plan_line.py`、交易日历副本 | `RuleLevels`、`Validity`、`EarningsFlags`、`Size`、`PendingCheck`、`HoldingCheck`、`NextAction`、`CloseOutcome`、`SplitAdjust`、`HeldSessions`、`Deviations`；日历 `TradingDaysBetween`、`AddTradingDays`、`IsTradingDay`、`LastCompletedTradingDay` |
| `retrospect` | `execution/retrospect.py` | `ValidityWindow`、`TouchedZone`、`DeviationTags`、`Hypothetical`（context 以函数参数传入）、`PlanRecord`、`IsWeekEnd`、`WeekBounds`、`WeeklySummary`、`RuleStats` |

依赖方向（无环）：`basis` ← `targets` ← `plan` ← `retrospect`；`account` ← `basis`；`retrospect` 还用 `account` 与 `basis`。`domain` 只依赖标准库、`shopspring/decimal` 与 `domain`（archtest 规则）。

### 4.4 Python 兼容规则（全局，所有 handler 必须遵守）

1. **Decimal 序列化**：一律 `basis.PyString`——按系数与指数复现 Python `str(Decimal)`（保留库里 `NUMERIC(18,6)` 的尾零，如 `98.000000`；指数 > 0 或调整指数 < -6 时用科学计数法）。禁止对外输出 shopspring 的 `String()`（它会去尾零）。加减乘用 shopspring 的精确运算（与 Python 一致，只要不超过 28 位有效数字）；除法一律 `basis.Quo`；`quantize` 对应 `Round`/`RoundBank` 时显式选 `ROUND_HALF_UP`/`ROUND_HALF_EVEN`，与 Python 源码逐处对应。
2. **float**：Python 本来是 float 的值（如部分比率）在 Go 用 float64，按同一计算顺序；比较按数值。
3. **整数参数**：`pyapi.QueryInt` / `PathInt` 解析失败返回 400 `{"error":"invalid request: 1 validation error:\n  {'type': 'int_parsing', 'loc': ('query', 'limit'), 'msg': 'Input should be a valid integer, unable to parse string as an integer', 'input': 'abc'}"}`（缺必填参数用 `'type': 'missing'`、`'msg': 'Field required'`、`'input': None`）。Python 原串之后还有 `\n\n  File "<绝对路径>"…`，与机器相关，**Go 不输出这一段**，快照比较只比到 `\n\n`（§3.4）。哪些输入算整数以 T3 导出的解析用例为准。
4. **错误信封**：`pyapi.Error{Code, Detail}` 由 `"code: text"` 形式构造（等同 `ok_or_error` 的 `partition(":")`）；`NotFoundCodes = {no_run, no_brief, no_chat, unknown_plan, unknown_target, unknown_ticker, unknown_call}` → 404，其余 400；plans 与 retrospect 的 `_bad` 是整句格式，单独用 `pyapi.BadArgument`。未预期的错误 → 500，正文 `Internal Server Error`（Starlette 默认）。
5. **时间**：`date` → `YYYY-MM-DD`；`timestamptz` → Python `isoformat` 写法（`2026-11-05T03:30:00+00:00`，微秒非零时 6 位），统一用 UTC 偏移。Python 的偏移取决于库会话时区，两边是同一时刻；所有时间戳键都以 `_at` 结尾，快照里已抹平，页面按北京时间格式化后一致。记为已知差异。
6. **JSONB 列**原样透传（`json.RawMessage`）；`TEXT[]` 用 `array_to_json` 读或本服务 model 里的小类型，不引新依赖。

### 4.5 关注页的存量体检与过渡转交

`facts/watchlist._body` 在当天最新运行里没有某只股票的存量体检时，会现场调用 `checkup_for`（分析侧的整套体检：指标、波段、估值、财报、行业）。这套计算归第 3 期运行（`domain/checkup` 等），本运行不重写。

取舍：research 的 `/api/watchlist` 与 `/api/watchlist/{ticker}` 先算出名单；**只要名单里有任一只股票缺存量体检**，handler 把原始请求（方法、路径、查询串、请求头）用反向代理转交 `PythonUpstream`，原样返回 Python 的响应。这样结果永远与 Python 一致；种子数据与正常日子（每日任务给名单里每只都存了体检）走 Go 自己的路径。合并第 3 期后改成调用 `domain/checkup`，删掉转交——列入“合并时待处理”。测试用假 Python 上游断言转交发生与不发生两种情形。

### 4.6 事务与回滚测试

- handler 里 `db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {…})`，service 函数只接收 `tx`，不自己开事务；预览分支不开事务。
- AC-37 的回滚测试不在生产代码里留钩子：测试在自己的 schema 上建一个触发器（例如 `v3_plan_events` 插入时 `RAISE EXCEPTION`），发一个“先写 v3_trades、后写事件”的成交请求，断言响应是 500 且 `v3_trades`、`v3_plans` 与请求前逐行相同。

### 4.7 表归属登记（OWNERSHIP.md 追加）

写归属：`v3_trades`、`v3_cash_flows`、`v3_equity`、`v3_voids`、`v3_plans`、`v3_plan_events` → portfolio（迁移期 Python 仍写；事实任务写 `v3_plans`/`v3_plan_events` 的例外由第 3 期登记）。

跨领域直读：

| 表 | 读取方 | 归属 | 原因 |
| --- | --- | --- | --- |
| `price_bars` | portfolio、research | marketdata | 日线与拆股事件；marketdata 目前没有读接口，且第 3 期才接管 |
| `v3_runs` | portfolio | research | 定交易日（web_env）与 market 快照之外只取 session |
| `v3_signals`、`v3_candidates`、`watchlist_items` | portfolio | research | 复盘逐计划循环读原样行（周内信号、候选行、行业），无业务逻辑 |
| `v3_briefs` | research | agent（现由 Python 写） | `/api/runs` 的简报列 |

research 读 `v3_plans` 一律经 `clients/portfolio`，不直读。

## 5. 关键取舍与风险

### 5.1 PRD 缺口与我的取舍

| # | 问题 | 取舍 |
| --- | --- | --- |
| 1 | `/api/today` 归属（PRD 假设 1） | 归 **portfolio**：操作、计数、账户条都是 portfolio 数据；`signals` 经 `clients/research`。登记在 OWNERSHIP.md |
| 2 | FastAPI 校验错误串带 Python 源文件绝对路径 | Go 输出到 `\n\n` 为止；快照比较只比到这里（§4.4 第 3 条）。AC-18“错误体一致”按此口径 |
| 3 | 关注页现场体检属于分析侧 | 过渡转交 Python（§4.5），合并第 3 期后替换 |
| 4 | Go 测试怎么拿到“同一份种子” | `contracts/http/seed.sql` + 导出自检（§3.4） |
| 5 | AC-48 指定“`workbench_test_p12` 与 `p12_<名字>` 两库” | `seed_disposable` 只接受空库，而 `workbench_test_p12` 会被 Go 测试临时建 schema。对照工具自建 `p12_parity_py`、`p12_parity_go` 两个库、用完删除；Go 的回归测试在 `workbench_test_p12` 的临时 schema 上跑（§6.3）。两个库都是本运行自建的一次性库，满足 AC-48 的本意 |
| 6 | 时间戳偏移 | 统一 UTC 偏移，同一时刻（§4.4 第 5 条） |
| 7 | U-3 `workbench_test_p12` 是否保留 | 保留（PRD 默认） |
| 8 | 写操作对照时的时钟 | 回归测试两边都固定在种子时刻；两库双跑工具两边都用真实时钟，序列里的 `executed_at`/`effective_at`/`as_of` 一律显式给出，比较时排除 `id` 与默认 `now()` 的时间戳列 |
| 9 | `godotenv` 依赖 | config 不再导入，`go.mod` 是否删由 `go mod tidy` 决定；第 3 期若用到会留在 go.mod |

### 5.2 风险

| 风险 | 应对 |
| --- | --- |
| Decimal 的写法与舍入出现细小差异（尾零、28 位除法、HALF_UP/HALF_EVEN） | `basis` 先行并有金样；快照对每个金额字段逐字比较；`Quo` 与 `PyString` 有覆盖科学计数法与长除法的单测 |
| 种子还原后与 Python 现场灌的数据不同（时间戳、序列） | 导出自检 A == B，不等就不写文件 |
| 两个运行都动 `go.mod`、`platform/config`、`OWNERSHIP.md`、`backend/README.md`、`scripts/contracts/export_golden.py` | 只追加；config 的新内容放新文件 `assistant.go`、`dotenv.go`；`export_golden.py` 只做分发，执行侧用例在 `golden_execution.py`；冲突点列入运行文档的“合并时待处理” |
| 本运行写了分析侧副本（日历、信号、波段、ATR、体检价位、回测统计 `pick`） | 每个副本文件头注明来源与“合并时待去重”；集中列在 `03-coding-*.md` 的去重清单（§5.3） |
| 服务互相调用（portfolio ↔ research）导致测试复杂 | 快照测试放在 `cmd/<服务>/contract_test.go`，同时起两个引擎、用真实客户端（cmd 可导入任何包，archtest 不限）；服务包内的单测用假客户端 |
| `dev.sh` 与服务默认读仓库根 `.env`（指向真实库） | 本运行任何手动起服务、对照工具、页面对照都显式设 `INVESTMENT_ASSISTANT_DATABASE_URL` 为一次性库；对照工具启动前校验地址必须是 `127.0.0.1/localhost:55433`，否则拒绝执行 |
| shadcn/ui 需要 Radix 依赖 | 只加组件实际需要的 `@radix-ui/react-*` 包（dialog、select、popover、tooltip、tabs、collapsible、separator、label）；不加表格库、表单库 |
| 页面对照的两套 UI 文案布局不同 | 比较“数字多重集合严格相等 + 文字片段多重集合差异清单”，差异逐条列出（§6.4） |
| 共用的 55433 实例被第 3 期占用 | 只重试，不动对方的库（PRD U-4 默认） |

### 5.3 合并时待去重 / 待处理（本运行写进 `03-coding-*.md`）

| 本运行的副本或过渡做法 | 合并后归宿 |
| --- | --- |
| `internal/domain/plan/calendar.go`（交易日历） | `internal/domain/calendar`（运行二） |
| `internal/portfolio/analysis/`：`signals_on`、`signal_reason`、`swing_low_since`/`swing_points`、`atr14`、体检价位（`checkup(...)["levels"]`）、`LEVEL_TEXT`/`TREND_TEXT`/`SIGNAL_TEXT` | `domain/signals`、`domain/swings`、`domain/indicators`、`domain/checkup` |
| `internal/research/view/backtest_stats.go`（`pick`）与信号文字表 | `domain/backtest`、`domain/signals` |
| 关注页缺存量体检时转交 Python（§4.5） | 改调 `domain/checkup`，删掉转交 |
| `scripts/contracts/export_golden.py` 两边都可能新建 | 保留分发入口，各自的用例文件并列 |
| `internal/platform/config/assistant.go` 可能与运行二读 config JSON 的代码重叠 | 合成一份 |

## 6. 测试策略

### 6.1 分级（写进每个任务）

- 每个任务只跑与本任务相关的测试：Go 跑 `go test ./internal/<相关包>/... ./cmd/<相关服务>/...`；Python 跑 `scripts/contracts` 下相关文件；前端跑相关 `*.test.ts(x)`。
- **三套全量只在收尾任务跑一次**：`cd backend && go vet ./... && go test ./...`（设 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p12`，输出里不得有 DB 测试 skip）、`cd frontend && npm test && npm run build`、Python 离线全量与一次性库全量 pytest（借用主检出 `.venv` 解释器，只执行不安装，通过数与基线比对，基线在收尾任务开头先跑一遍记下）。
- 数据库测试一律经 `dbtest`/`contracttest`，只接受 55433；Python 脚本经 `common.disposable_url()`。

### 6.2 各层测试

| 层 | 手段 | 断言 |
| --- | --- | --- |
| config / gateway | 单测 + 假上游 | AC-1–5、AC-9–14、AC-42；每条路由“到 Go 不到 Python”，同路径异方法，Go 下线 502 不回落 |
| domain | 金样 `contracts/golden/<模块>/*.json` | Decimal 按字符串逐字相等，float 相对误差 1e-9；目录为空或用例没被读到即失败 |
| platform/pyapi、contracttest | 单测 | 错误信封、整数解析、键检查顺序、isoformat；等价比较的三种失败自检 |
| 服务 GET | `cmd/<服务>/contract_test.go` 在 seed.sql 库上请求每个接口 | 与快照等价；`empty/` 快照集在空库上等价（no_run） |
| 服务内部接口与客户端 | 客户端对 httptest 上的真实引擎调用 | AC-7 |
| 写接口 | 服务包内 handler 测试（每接口成功 + 报错，含触发器回滚测试）；`TestWriteSequenceMatchesPython` 重放 `contracts/writes/sequence.json`，响应与写后表内容对 `expected.json` | AC-35–41、AC-48–50 |
| 前端 | Vitest + Testing Library，夹具直接读 `contracts/http/*.json`；写操作用 mock fetch 断言两步请求、失效与重取 | AC-27–34、AC-52–57；设计守护一直通过 |
| 端到端 | 两库双跑写对照工具；页面对照脚本 | AC-48–51、AC-58–59，结果写进运行文档 |

### 6.3 写操作对照

```mermaid
flowchart LR
  SEQ[contracts/writes/sequence.json] --> EXP["write_parity.py export<br/>Python TestClient · 临时 schema · 时钟固定"]
  EXP --> EXPJ[contracts/writes/expected.json]
  SEQ --> GOT["go test TestWriteSequenceMatchesPython<br/>seed.sql 库 · 时钟固定"]
  EXPJ --> GOT
  SEQ --> CMP["write_parity.py compare<br/>p12_parity_py ← Python<br/>p12_parity_go ← portfolio 进程"]
  CMP --> REP[逐表一致或差异清单 → 运行文档]
```

- `sequence.json` 每步 `{name, method, path, body, expect_status}`；覆盖 7 个接口各至少一个成功与一个报错（≥14 步）、一次相同 `request_id` 重放、一次未 `confirmed` 预览、一次“买入后卖出推进到平仓”、一次“记出入金后作废”。
- 每步记录：状态码、抹平后的响应体、写后相关表（六张写入表）的内容——按 `id` 排序、去掉 `id` 列与默认 `now()` 的时间戳列；报错步与预览步额外断言表内容与上一步相同。
- `compare` 先校验两个库地址都是本机 55433，否则拒绝；自建库用 `createdb`，结束（含失败）`dropdb`；Go 侧用本运行编译的 `portfolio` 二进制、`IA_PORTFOLIO_ADDR` 用 8793、research 地址给 8792（序列里不涉及 today，可不启 research）。

### 6.4 页面对照

`frontend/scripts/page-parity.mjs`：在自建 `p12_pages` 库（`seed_disposable` 灌种子）上，起 Python 页面服务 8798（托管 `web/dist`），起 portfolio 8793、research 8792（`IA_PYTHON_UPSTREAM=http://127.0.0.1:8798`）、gateway 8790（`IA_STATIC_DIR=frontend/dist`，未设密码）；用系统 Chrome `--headless --dump-dom --virtual-time-budget` 取两边每个页面渲染后的 DOM，jsdom 取可见文本，抽出数字（含正负号、千分位、百分号、货币符号）与中文片段，按页比较：数字多重集合必须相等，文字片段列差异。覆盖 `#today`、`#account`、`#market`、`#plans`、`#plans/<id>`、`#watch`、`#watch/MSFT`、`#retrospect`、`#backtest`、`#jobs`、`#chat/<CHAT_ID>`、设置面板（只读）。运行前后各数一次全部表行数，写进记录；结束后删除 `p12_pages`。产物（DOM、截图、日志）放 `.local/`。

## 7. 前端设计要点

- **路由**：`lib/router.ts` 逐字移植 `web/src/lib/router.ts` 的 `parseHash`/`hrefOf`，测试用例照搬 `web/src/lib/router.test.ts` 的输入与期望；`App.tsx` 用 react-router 的 `HashRouter` 加一个 `*` 路由，把 `location` 交给 `parseHash`，保证与 `web/` 同一套解析（首页 `#` 是对话页，`#chat/{id}` 是对话历史）。
- **格式与词表**：`lib/format.ts`（`fmtBeijing` 等）、`lib/status.ts`（`TONES`/`LABELS`）、`lib/markdown.ts` 从 `web/` 移植，逻辑不改，页面对照才对得上。
- **数据**：`api/queries.ts` 为每个 GET 定义查询键与 hook（`useToday`、`usePlans(group)`、`usePlan(id)`、`useWatchlist`、`useWatch(ticker)`、`useSignalStats`、`useMarket`、`useAccount`、`useLedger`、`useRetrospect(week)`、`useBacktest`、`useBacktestReference`、`useBacktestHistory`、`useRuns`、`useChats`、`useChat`、`useChatCalls`、`useBriefs`、`useSettings`、`useSettingsOptions`）；写后失效表（AC-55）：成交、作废 → today、plans、account、ledger；出入金、对账 → account、ledger；止损单、上移止损、取消 → plans（列表与详情）；设置 → settings。
- **写操作两步提交**（AC-52）：`mutations.ts` 的 `useTwoStepWrite(path)`：首次提交生成 `request_id`（`crypto.randomUUID`），发不带 `confirmed` 的请求取预览 → `ConfirmDialog` 展示 → 确认后同一 `request_id` 带 `confirmed:true` 再发；提交中按钮 `busy`、双击只发一次（AC-57）；错误码中文映射沿用 `web/src/lib/home/types.ts` 的 `errorText`，表单保留已填内容（AC-54）。
- **五态**：每个取数块用 `DataBlock`，状态由 hook 的 `isPending`/`error`/数据内容推出，`empty`/`not_computed` 的文案照 `web/` 写（AC-29）。
- **画廊**：`routes/UiGallery.tsx` 展示令牌、全部通用层与领域组件、状态词汇、五态、图标；测试从 `docs/design-system.md` 的组件清单表抽出名字，与画廊里出现的组件一一对应（AC-32）。
- **守护**：不改 `src/test/designGuards.ts` 的规则；新加 shadcn 组件时颜色改用现有令牌，不出现裸 `<button>`（Radix 的 `Close`/`Trigger` 用 `asChild` + `Button`）。
- **不直连服务端口**：所有请求经 `api/client.ts` 的相对路径 `/api/*`；测试扫描 `src/` 断言没有 `8792`、`8793`（AC-34）。

## 8. 执行顺序与依赖

```mermaid
flowchart LR
  subgraph 网关
    T1[T1 第0期遗留] --> T2[T2 路由表与地址]
  end
  subgraph 契约
    T3[T3 快照与种子]
  end
  subgraph 后端领域与服务
    T4[T4 pyapi·contracttest·assistant] --> T5[T5 basis·targets·account] --> T6[T6 plan] --> T7[T7 retrospect]
    T5 --> T8[T8 portfolio 骨架·账户·账本]
    T6 --> T9[T9 计划读·内部接口·clients/portfolio]
    T8 --> T9 --> T10[T10 research 关注·信号·市场·runs]
    T10 --> T11[T11 research 回测]
    T7 --> T12[T12 portfolio 复盘]
    T11 --> T12 --> T13[T13 portfolio today]
    T13 --> T14[T14 写接口一] --> T15[T15 成交] --> T16[T16 写操作对照]
  end
  subgraph 前端
    T17[T17 通用层·领域原语·画廊] --> T18[T18 壳·路由·API]
    T18 --> T19[T19 今日·计划·账户]
    T18 --> T20[T20 关注·市场·复盘·回测·任务]
    T18 --> T21[T21 对话历史·设置只读]
    T19 --> T22[T22 写操作对话框]
    T21 --> T23[T23 设置面板]
  end
  T1 --> T4
  T3 --> T4
  T3 --> T19
  T3 --> T20
  T3 --> T21
  T2 --> T24[T24 dev.sh 与文档]
  T16 --> T24
  T22 --> T24
  T23 --> T24
  T20 --> T24
  T24 --> T25[T25 页面对照] --> T26[T26 收尾]
```

**可以同时做的（文件互不重叠）**：

- **前端整条线（T17–T23）与全部后端任务并行**：前端只动 `frontend/**`；它依赖的只有 T3 产出的快照（T19–T21 开始前 T3 要完成）。
- **T1 与 T3 并行**：T1 只动 `backend/internal/platform/config`、`backend/internal/gateway`、`backend/README.md`；T3 只动 `scripts/contracts`、`contracts/`。
- **T2 与 T4–T16 并行**：T2 只动 `internal/gateway/**`、`config.go`、`cmd/gateway`；T4 动 config 包时只新建 `assistant.go`，不碰 `config.go`。
- **T19、T20、T21 三者并行**：各自只动 `features/<自己的页面>/`；共享的 `api/types.ts`、`api/queries.ts`、`components/**`、`shell/**` 由 T17/T18 一次建好，页面任务**不改**这些文件（缺什么在任务报告里提，由编排者决定是否补一个小任务）。
- **T5/T6/T7 与 T8/T9 可以错开并行**：T8 只需要 T5；T9 需要 T6；T12 需要 T7。它们分别在 `internal/domain/*` 与 `internal/portfolio/**`，文件不重叠。

**共享文件由谁负责**：

| 文件 | 负责任务（按顺序） | 规则 |
| --- | --- | --- |
| `backend/internal/platform/config/config.go` | T1 → T2 | T4 不改它，只新建 `assistant.go` |
| `backend/OWNERSHIP.md` | T8（price_bars、v3_runs 直读）→ T10（v3_briefs）→ T12（v3_signals、v3_candidates、watchlist_items）→ T13（today 归属）→ T14（写归属） | 只追加行 |
| `backend/README.md` | T1（AC-2）→ T2（路由表、新变量）→ T24（服务、端口、dev.sh） | 只追加/改本运行写的段 |
| `contracts/README.md` | T3 → T5（金样一节）→ T16（写操作对照一节） | 同上 |
| `internal/portfolio/server.go`、`handler/handler.go` | T8 建 → T9、T12、T13、T14、T15 依次加路由 | 这几个任务本来就是顺序的 |
| `frontend/src/App.tsx`、`api/*`、`shell/*` | T18 | 页面任务不改 |
| `frontend/package.json`、`package-lock.json` | T17（Radix 依赖）；T18 若需再加由 T18 改 | 页面任务不加依赖 |

## 9. 任务与验收标准对照

| 任务 | 覆盖 AC |
| --- | --- |
| T1 | AC-1、AC-2、AC-3、AC-4、AC-5 |
| T2 | AC-9、AC-10、AC-11（路由部分）、AC-12、AC-13、AC-14、AC-42 |
| T3 | AC-19（快照）、AC-23、AC-24、AC-25、AC-26 |
| T4 | AC-20（序列化基础）、AC-21（测试基础）、AC-22 |
| T5 | AC-20、AC-43、AC-44、AC-45、AC-46、AC-47 |
| T6、T7 | AC-44、AC-45、AC-47 |
| T8 | AC-6、AC-8、AC-17、AC-18（account）、AC-19、AC-20、AC-21 |
| T9 | AC-7、AC-15、AC-16、AC-21 |
| T10 | AC-6、AC-7、AC-8、AC-18、AC-19、AC-21 |
| T11 | AC-18（backtest 三个）、AC-19、AC-21 |
| T12 | AC-18（retrospect）、AC-19、AC-21、AC-47 |
| T13 | AC-11、AC-18（today）、AC-19、AC-21 |
| T14 | AC-35、AC-36、AC-37、AC-39、AC-40、AC-41 |
| T15 | AC-35、AC-36、AC-37、AC-38 |
| T16 | AC-48、AC-49、AC-50、AC-51 |
| T17 | AC-32、AC-33 |
| T18 | AC-27、AC-28、AC-33、AC-34 |
| T19、T20 | AC-29、AC-30、AC-33 |
| T21 | AC-29、AC-31、AC-33 |
| T22 | AC-52、AC-53、AC-54、AC-55、AC-57 |
| T23 | AC-56 |
| T24 | AC-64、AC-65 |
| T25 | AC-58、AC-59 |
| T26 | AC-60、AC-61、AC-62、AC-63、AC-66、AC-67、AC-68、AC-69、AC-70 |
