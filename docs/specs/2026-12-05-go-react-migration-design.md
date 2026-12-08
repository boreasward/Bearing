# 迁移到 Go + React（v4）设计

2026-12-05。本文写把后端从 Python 迁到 Go（gin + gorm）、把前端从 Svelte 迁到 React（TypeScript）的整体方案：目标形态、并存方式、对齐手段、分期与每期的验收。第 0 期的实施 plan 见 [plans/2026-12-05-go-react-migration.md](../plans/2026-12-05-go-react-migration.md)；第 1 期起每期开工时另写 plan。

## 1. 意图

用户对 Go 比对 Python 熟，现在的 Python 后端（`investment_assistant/` 约 2.07 万行，测试 3.08 万行）越来越难持续迭代。用户决定（2026-12-05）：

1. 后端改用 **Go + gin + gorm**，按这套技术栈的常规做法组织代码。
2. 前端改用 **TypeScript + React**，**前后端分离**：前端单独构建、只通过 HTTP 接口与后端说话。
3. 仓库根目录新建 `backend/`、`frontend/` 两个目录放新代码。
4. Yahoo 数据（日线、拆股与分红、财报日、资讯）**直接用 [`github.com/wnjoon/go-yfinance`](https://github.com/wnjoon/go-yfinance)**，不换成需要注册 API key 的数据源。
5. **渐进式**改造，不一次重写：一期一期把功能搬过去，每期结束时系统都能照常每天出简报。

为什么渐进：系统已经在真实运行（每日任务、页面服务、真实账户数据），一次性重写意味着几周没有可用的系统，且无法逐块核对新旧结果是否一致。

## 2. 目标、非目标、反目标

**目标**

1. Go 后端承接现有全部后端职责：数据采集、事实任务（名单、体检、信号、计划、复查）、回测、每日任务与推送、MCP 工具面、Pi 运行时、页面接口（REST + SSE）。
2. React 前端承接现有全部页面：工作台壳、今日、计划、关注、账户、市场、复盘、回测、任务、对话、设置、组件画廊。
3. 迁移期间新旧并存：同一个 PostgreSQL、同一套表，未迁移的接口由 Go 反向代理给 Python。
4. 每块搬过去的逻辑都与 Python 版逐项对齐（金样、接口快照、工具结果），对齐了才切换。
5. 最后一期删除 `investment_assistant/`、Python 测试、`web/`、`requirements.txt`，仓库只剩 Go 与 React。

**非目标**

- 不借迁移改业务：信号定义、计划价位算法、止损纪律、回测口径、页面信息结构都不变。要改的业务需求等对应部分迁完、在 Go / React 上做。
- 不改库结构：迁移期间不为 Go 方便改表；新表与改表照常写成 `migrations/` 里的 SQL 文件。
- 不换数据源：Yahoo 仍是日线、财报日、资讯的主源；SEC、FRED、Nasdaq 照旧。
- 不换 agent：仍是 Pi CLI，经 MCP 调工具。
- 不做多用户、不做微服务拆分：Go 后端是一个可执行文件（多个子命令），不是一组网络服务。

**反目标**（出现任何一条都算失败）

- 某个交易日因为迁移没有出简报，或简报内容因为迁移而变（规则算出的数字与 Python 不一致）。
- 真实库被测试或对照运行写入。
- 账户数字（现金、持仓、盈亏）在 Go 与 Python 下读出来不同。
- Python 与 Go 同时跑 Pi 会话（运行时锁失效）。
- 迁移拖成两套都半残：某一期做到一半停下，且 Python 那一半已被删。

## 3. 现状（2026-12-05）

```mermaid
flowchart LR
  subgraph 本机
    LA[LaunchAgent / systemd timer] --> D[python -m investment_assistant.daily run]
    S[python -m investment_assistant.api.server :8787] --> W[web/dist Svelte]
    D --> PI[pi CLI]
    S --> PI
    PI -- stdio MCP --> T[python -m investment_assistant.toolsurface]
  end
  D --> DB[(PostgreSQL)]
  S --> DB
  T --> DB
  D --> Y[Yahoo / SEC / FRED / Nasdaq]
  D --> DC[Discord]
```

| 部分 | Python 位置 | 规模（行） | 说明 |
| --- | --- | --- | --- |
| 基础 | `core/`、`db.py`、`config.py`、`migrate.py` | ~1,900 | HTTP 抓取策略、事务、配置、迁移执行器（`schema_migrations`） |
| 数据 | `data/` | ~4,500 | 采集注册表与 9 个适配器；yfinance 只用于日线（`auto_adjust=False, actions=True`）、资讯（`Search`）、财报日（`calendar`，Nasdaq 备源） |
| 推导 | `derivation/` | ~800 | 指标、财务派生 |
| 执行 | `execution/` | ~1,400 | 账户、计划线、价位、目标位、口径换算（`basis.py`）、复盘 |
| 分析 | `analysis/` | ~1,750 | 信号、体检、波段、市场环境、规则、回测与统计 |
| 事实 | `facts/` | ~5,300 | 事实任务编排、仓储、简报渲染、各页面视图组装 |
| 工具面 | `toolsurface/` | ~2,400 | 32 个 MCP 工具（brief / chat 两种模式），stdio JSON-RPC |
| 运行时 | `runtime/` | ~790 | Pi 子进程、运行时设置、`pi.lock`（flock） |
| 每日任务 | `daily/`、`notify/` | ~700 | 五件事、错误日、周报、Discord |
| 页面接口 | `api/` | ~1,300 | FastAPI，30 个接口（含对话 SSE），Basic Auth，托管 `web/dist` |
| 前端 | `web/` | ~15,200 | Svelte 5 + Tailwind v4 + shadcn-svelte；161 个组件、75 个测试文件 |

分层规则由 `tests/test_layer_dependencies.py` 守护：`core < data < derivation < execution < analysis < facts < {api, notify, toolsurface, runtime, daily}`。

## 4. 目标形态

```mermaid
flowchart LR
  subgraph 本机
    LA[定时器] --> D[ia daily run]
    B[浏览器] --> S[ia server :8787 gin]
    S --> F[frontend/dist React]
    D --> PI[pi CLI]
    S --> PI
    PI -- stdio MCP --> M[ia mcp]
  end
  D --> DB[(PostgreSQL 同一套表)]
  S --> DB
  M --> DB
  D --> Y[go-yfinance / SEC / FRED / Nasdaq]
  D --> DC[Discord]
```

### 4.1 后端 `backend/`

一个 Go module（`github.com/boreasward/Bearing/backend`），一个可执行文件 `ia`，子命令对应现在的各个 Python 入口：

| 子命令 | 取代 |
| --- | --- |
| `ia server` | `python -m investment_assistant.api.server` |
| `ia migrate` | `python -m investment_assistant.migrate` |
| `ia facts run / show / backtest-fetch / backtest-run` | `python -m investment_assistant.facts …` |
| `ia daily run`、`ia daily settings show / options / set` | `python -m investment_assistant.daily …` |
| `ia mcp` | `python -m investment_assistant.toolsurface` |

目录按 gin + gorm 的常规分层（handler → service → repository → model），纯计算放 `domain/`，外部数据放 `datasource/`：

```text
backend/
  go.mod
  cmd/ia/                     main 与子命令（cobra）
  internal/
    config/                   读 .env 与 config/*.json，键名与环境变量名与 Python 一致
    platform/
      db/                     gorm 连接、事务、迁移执行器（与 schema_migrations 兼容）
      httpx/                  出站 HTTP：超时、重试、代理、抓取记录（对应 core/http.py、data/fetch_policy.py）
      lock/                   flock，与 Python 共用同一个 pi.lock 文件
    model/                    gorm 结构体，一张现有表一个类型，TableName() 指向现有表名
    repository/               gorm 查询，按聚合分文件（plans、ledger、bars、checkups、chats…）
    datasource/
      yahoo/                  go-yfinance 的薄封装：日线、拆股分红、财报日、资讯
      sec/ fred/ nasdaq/ universe/
    domain/                   纯函数：calendar、indicators、signals、checkup、swings、regime、rules、
                              plan、targets、account、basis、retrospect、backtest
    service/                  编排：collect、facts、view、backtest、daily、chat、settings
    handler/                  gin handler，一个资源一个文件
    router/                   路由表、中间件（Basic Auth、日志、恢复）、反向代理、静态文件
    mcp/                      MCP stdio 工具面
    runtime/                  Pi 子进程与运行时设置
    notify/                   Discord
    archtest/                 分层依赖测试
```

**分层规则**（`archtest` 用 `go list -deps` 检查，取代 `test_layer_dependencies.py`）：

```mermaid
flowchart BT
  P[config / platform] --> MO[model]
  P --> DS[datasource]
  DO[domain] --> DS
  MO --> R[repository]
  DO --> R
  R --> SV[service]
  DS --> SV
  RT[runtime / notify] --> SV
  SV --> H[handler / router]
  SV --> MC[mcp]
```

- `domain` 只依赖标准库、`shopspring/decimal` 与 `domain` 内部，不得导入 gorm、`repository`、`platform/db`。
- `datasource` 不碰库。
- `repository` 只导入 `model`、`domain`（取类型）与 `platform/db`。
- `handler`、`router`、`mcp` 不被任何包导入。

**技术选择**（括号里是理由）：

| 关注点 | 选择 |
| --- | --- |
| HTTP | gin（用户指定）；SSE 用 `c.Stream` |
| ORM | gorm + `gorm.io/driver/postgres`（pgx）（用户指定）；**不用 AutoMigrate**，库结构只由 SQL 迁移文件定义 |
| 金额与价格 | `shopspring/decimal`（库里是 `NUMERIC(18,6)` / `NUMERIC(18,2)`，Python 用 `Decimal`；用 float 会让金样对不上） |
| 命令行 | cobra |
| 配置 | `joho/godotenv` + 标准库 JSON（读现有 `.env` 与 `config/investment-assistant.json`，不引入 viper：键是固定的） |
| 日志 | `log/slog` |
| 时区 | `time.LoadLocation` + `import _ "time/tzdata"`（容器里没有系统时区库也能跑） |
| Yahoo | `github.com/wnjoon/go-yfinance` v1.8.0（用户指定），经 `datasource/yahoo` 封装，业务代码不直接导入它 |
| MCP | `github.com/modelcontextprotocol/go-sdk`（官方 Go SDK，stdio 传输） |
| 测试 | `go test`；数据库测试读 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL`，每个测试包建独立 schema、跑全部迁移、结束删除（与 Python 相同的做法） |

### 4.2 前端 `frontend/`

```text
frontend/
  package.json  vite.config.ts  tsconfig.json  vitest.config.ts  components.json
  src/
    main.tsx  App.tsx          hash 路由（与现在的 #today、#_ui 等地址一致）
    api/                       client.ts（fetch）、sse.ts、types.ts、每个资源一个 TanStack Query hook 文件
    components/ui/             shadcn/ui 生成的通用组件
    components/domain/         状态词汇、数据块五态、来源线等领域原语
    shell/                     三栏工作台：LeftRail、TopBar、Drawer、ChatList
    features/                  today、plans、watch、account、market、retrospect、backtest、jobs、chat、settings
    styles/                    tokens.css（从 web/ 原样搬）、app.css
    lib/                       format.ts、theme.ts
```

| 关注点 | 选择 |
| --- | --- |
| 构建 | Vite + React 19 + TypeScript |
| 样式 | Tailwind v4 + shadcn/ui（React 原版；现在的设计标准本来就沿用 shadcn 的令牌命名，令牌取值原样搬过来） |
| 数据 | TanStack Query（缓存、重取、乐观更新） |
| 路由 | react-router 的 hash 路由（保留现在的地址形式，书签不失效） |
| 图标 / 提示 | lucide-react、sonner（与现在一一对应） |
| 测试 | Vitest + Testing Library + jsdom |

**前后端分离的约定**：

- 开发时 Vite dev server 把 `/api` 代理到 Go（`ia server`）；生产时 `ia server` 托管 `frontend/dist`，同源，沿用 Basic Auth。
- 接口形状以 `contracts/http/` 下的 JSON 快照为准（见 §6.2）：后端测试断言输出等于快照，前端测试拿同一份快照当夹具。`frontend/src/api/types.ts` 手写并与快照对应。
- 设计守护（现在的 `tests/test_frontend_design_guards.py`）改写成 `frontend/` 里的 Vitest 测试，规则相同，把 `{@html}` 换成 `dangerouslySetInnerHTML`、裸 `<button>` 规则保留。
- [design-system.md](../design-system.md) 在 React 版页面取代 Svelte 版的那一期改成 React 的路径与组件 API。

## 5. 并存方式

迁移期间 Python 版一直是线上的那个，Go 版在旁边长起来，逐期接管：

```mermaid
flowchart LR
  B[浏览器] --> G[ia server gin]
  G -->|已迁移的 /api/*| H[Go handler]
  G -->|未迁移的 /api/*| P[Python FastAPI]
  G -->|/| F[frontend/dist React]
  H --> DB[(PostgreSQL)]
  P --> DB
```

1. **端口**：第 0–4 期 Python 页面服务留在 8787（线上照用 Svelte 页面）；`ia server` 在 8790 跑，代理未迁移的接口到 8787。第 5 期切换时 `ia server` 接管 8787，Python 页面服务下线。
2. **同一个库**：两边读写同一套表。单用户，不存在并发写冲突；事务边界与 Python 版保持一致（一个接口一个事务）。
3. **运行时锁**：Go 的 `platform/lock` 对同一个 `runtime_base/pi.lock` 做 flock，与 Python 互斥（反目标 4）。
4. **迁移文件**：`migrations/` 留在仓库根目录，两边共用；Go 的 `ia migrate` 与 Python 的 `migrate` 读写同一张 `schema_migrations`，谁先执行都行。第 6 期挪到 `backend/migrations/`。
5. **Agent 工具面**：第 4 期之前 Pi 仍调 Python 工具面；第 4 期把 Pi 的 MCP 配置指向 `ia mcp`。
6. **冻结规则**：某一块开始迁移后，Python 那一块只修 bug、不加功能；修的 bug 同步进 Go 版与金样。

## 6. 对齐手段

每块逻辑搬到 Go 后，用 Python 版的输出当标准答案逐项比对。Python 在第 6 期之前一直在，标准答案随时可以重新生成。

### 6.1 金样（纯函数）

`scripts/contracts/export_golden.py`（第 2 期起随移植的模块逐个添加）用 Python 的纯函数（`domain` 对应的 `derivation`、`execution`、`analysis` 各模块）对一组输入算出结果，写成 `contracts/golden/<模块>/<用例>.json`；Go 的 `domain` 测试读同一份文件断言相等。输入取自现有 Python 测试的夹具与真实日线的截取（不含账户数据）。

数值比较规则：`Decimal` 结果按字符串逐字相等；Python 里本来是 float 的结果（指标类）按相对误差 1e-9。舍入方式（`ROUND_HALF_EVEN` / `ROUND_HALF_UP`）以 Python 为准，金样能抓出不一致。

### 6.2 接口快照（HTTP）

`scripts/contracts/export_http.py` 在一次性库里用现有的 `tests/seed_support.py` 灌一份固定数据，逐个调用 Python 的 30 个接口，把响应写成 `contracts/http/<方法>_<路径>.json`（时间等易变字段按规则抹平）。Go 的 handler 测试对同一份种子数据请求同一个接口，断言 JSON 等价（键集合、类型、值都一样）。

### 6.3 工具结果（MCP）

`contracts/mcp/tool_defs.json` 由 Python 的 `toolsurface.dispatch.tool_defs` 导出（两种模式的工具名、说明、输入 schema）；`tests/fixtures/tool_results/` 已有的 32 份工具结果（每个工具一份）当作结果快照。Go 的 `mcp` 测试断言工具定义逐字相等、结果等价。

### 6.4 影子运行（编排）

事实任务与每日任务涉及外部数据和时间，金样覆盖不全。第 3、5 期各做一段影子运行：每个交易日把真实库 `pg_dump` 一份还原到一次性库，用 Go 版跑同一天，与 Python 版在真实库里的结果比对（草稿、体检、信号、计划价位、复查结论、简报正文）。Go 版不连真实库、不推送 Discord。

### 6.5 go-yfinance 对照（第 0 期闸门）

用户已决定用 go-yfinance，第 0 期先确认它取到的数据与现在 yfinance 取到的一致，再在它上面写采集：

| 项 | 比对 |
| --- | --- |
| 日线 | NVDA（2024-06-10 拆股）、AAPL（2020-08-31 拆股）、一只高分红股、一只近两年上市的股票，2016-01-01 至今；`HistoryParams{AutoAdjust: false, Actions: true, Repair: false}`；与现在 `bars.normalize_history` 的产出逐日比较：开高低收、复权收盘（含分红）按 6 位小数相等，成交量、拆股系数相等，跳过的日期相同 |
| 财报日 | 关注名单里 10 只的 `Calendar().EarningsDate` 与 yfinance `calendar['Earnings Date']` 相同 |
| 资讯 | 同 10 只的 `search` 新闻：数量量级、标题、链接、发布时间（UTC）可解析 |
| 异常 | 无效代码、空区间、429 时各返回什么错误，能否映射到现在的 `FetchError` 种类（empty / network / rate_limit） |
| 网络 | 经本机代理（`HTTPS_PROXY`，`client.WithProxy`）可用；单只、并发 4 时的耗时与是否被限流 |

结果写进 `docs/operations/go-yfinance-parity.md`。**有任何一项对不上**，先在 `datasource/yahoo` 里修正（例如自己补 crumb 或换参数），修不了就把差异和选项带回给用户，不往下写采集。

## 7. 分期

每期一份 plan，开工时写；每期结束时线上系统照常运行，并且可以停在这一期不往下走（反目标 5）。

```mermaid
flowchart LR
  P0[第 0 期 地基与闸门] --> P1[第 1 期 只读页面]
  P1 --> P2[第 2 期 写操作与账户]
  P0 --> P3[第 3 期 采集与事实任务]
  P2 --> P4[第 4 期 工具面、运行时与对话]
  P3 --> P4
  P4 --> P5[第 5 期 每日任务与切换]
  P5 --> P6[第 6 期 下线 Python 与 Svelte]
```

第 1–2 期（接口 + 页面）与第 3 期（采集与计算）文件不重叠，可以并行。

### 第 0 期：地基与闸门

- `backend/`：go.mod、`ia` 命令骨架、配置、gorm 连接、迁移执行器（与 Python 版行为一致，含 033 的有数据即拒绝）、`ia server`（gin、Basic Auth、`/healthz`、静态托管、对未迁移 `/api/*` 的反向代理）、`archtest`。
- `frontend/`：Vite + React + TS + Tailwind v4 + shadcn/ui 脚手架、令牌原样搬入、空的三栏壳、API 客户端与 SSE 读取（从 `web/src/lib/chat/sse.ts` 移植，带测试）、设计守护测试、dev 代理。
- `contracts/` 与 `scripts/contracts/`：库结构、接口快照（GET）、工具定义、Yahoo 参照四个导出脚本与第一批产物；金样脚本随第 2、3 期按模块添加（哪个模块开始移植就导出哪个模块的金样）。
- go-yfinance 对照（§6.5），结论写入运维文档。
- **验收**：`ia server` 在 8790 起来后，经它打开 React 空壳、经代理访问的所有 `/api/*` 与直连 8787 结果相同；`ia migrate` 在一次性库上从空库跑完 001–041 后的表结构与 Python 版跑完的 `pg_dump --schema-only` 相同；go-yfinance 对照全部通过或差异已经用户裁决。线上不变。

### 第 1 期：只读页面

- Go：`model` / `repository` 覆盖页面读到的表；`service/view` 移植 `facts/view.py`、`backtest_view.py`、`retrospect.py` 的读侧组装；GET 接口全部移植（today、briefs、plans、watchlist、signals/stats、market、account、ledger、retrospect、backtest 三个、runs、settings 与 options、chats 列表与详情）。
- React：壳、今日、计划、关注、账户（只读部分）、市场、复盘、回测、任务、对话历史（只读）、设置（只读）、组件画廊。
- 对齐：接口快照逐个通过。
- **验收**：经 `ia server :8790` 打开 React 页面，与线上 Svelte 页面逐页核对数字一致。

### 第 2 期：写操作与账户

- Go：`domain/account`、`plan`、`basis`、`targets` 的写侧逻辑；POST / PUT 接口（trades、cash-flows、reconcile、voids、plans 的 stop-order / raise-stop / cancel、settings PUT）。
- React：成交、出入金、对账、作废、止损单确认、上移止损、取消计划、设置面板。
- 对齐：金样 + 接口快照；写操作在一次性库上两边各做一遍，比对写后的表内容。
- **验收**：用户用 React 页面在 8790 上做一次真实操作（例如记一笔出入金后作废），线上 Svelte 页面读到同样的结果。

### 第 3 期：采集与事实任务

- Go：`platform/httpx`（抓取策略）、`datasource/*`（yahoo 用 go-yfinance）、采集注册表与 9 个适配器（含 Yahoo 拆股前一晚改口径的处理）、`domain` 的指标、信号、体检、波段、市场环境、规则、回测；`service/facts`、`service/backtest`；`ia facts run / show / backtest-fetch / backtest-run`。
- 对齐：金样（纯函数）；影子运行至少 5 个交易日（§6.4），草稿与体检逐项相同。
- **验收**：影子运行连续 5 个交易日无差异，或差异逐条经用户裁决。线上仍由 Python 采集。

### 第 4 期：工具面、运行时与对话

- Go：`mcp`（32 个工具，两种模式）、`runtime`（Pi 子进程、事件解析、设置、锁）、`service/chat` 与对话 SSE 接口。
- React：对话面板（流式、工具调用卡、取消）。
- 对齐：工具定义逐字相等、工具结果快照通过；Pi 事件夹具（`tests/fixtures/pi_events/`）解析结果相同。
- 切换：Pi 的 MCP 配置改指 `ia mcp`（线上的简报会话与对话都走 Go 工具面）。
- **验收**：真实 Pi 冒烟（简报模式与对话模式各一轮）通过；React 对话在 8790 上完成一轮带工具调用的追问。

### 第 5 期：每日任务与切换

- Go：`service/daily`（五件事、错误日、补查、周报）、`notify`（Discord）、`ia daily run / settings`；Dockerfile、compose、systemd / LaunchAgent 模板改为 Go 版。
- 影子运行至少 3 个定时交易日：Go 版在还原库上跑完整每日任务（不推送），简报正文与 Python 版一致。
- 切换（每一步需用户单独授权）：备份真实库 → 定时器改跑 `ia daily run` → `ia server` 接管 8787、Python 页面服务下线 → 连续 3 个定时交易日无人工干预出简报。
- **验收**：连续 3 个定时交易日由 Go 版产出并推送简报。

### 第 6 期：下线 Python 与 Svelte

- 删除 `investment_assistant/`、`tests/`（Python）、`web/`、`requirements.txt`、`pyproject.toml`、`scripts/` 里的 Python 脚本与 `contracts/` 的导出脚本（产物保留为 Go 测试夹具，挪进 `backend/testdata/`）；`migrations/` 挪到 `backend/migrations/`。
- 文档：README、getting-started、operations、design-system、roadmap 全部改成 Go / React 的命令与路径。
- **验收**：仓库里没有 `.py` 与 `.svelte`；`go test ./...` 与 `cd frontend && npm test && npm run build` 全过；线上照常。

## 8. 风险

| 风险 | 应对 |
| --- | --- |
| go-yfinance 是个人维护的移植库（作者用 Claude Code 写成），Yahoo 改接口时可能比 Python 版修得慢 | 只经 `datasource/yahoo` 使用，业务代码不直接依赖；第 6 期之前 Python 采集一直可用作后备；锁定版本，升级前重跑 §6.5 对照 |
| go-yfinance 依赖 CycleTLS 模拟 TLS 指纹，HTTP/2 指纹比 curl_cffi 粗，可能先被 Yahoo 限流 | 对照时测并发与限流；采集保持低并发（每日 ≤30 只）；回测补数据本来就是手动、可断点续跑 |
| 浮点与舍入差异导致数字不一致 | 价格与金额一律 `decimal`；金样按字符串比较 |
| 两套代码并存期间改业务，导致两边分叉 | §5 冻结规则；业务需求排到对应部分迁完之后 |
| 迁移周期长、中途停下 | 每期独立可停（反目标 5）；Python 在第 6 期前不删 |
| gorm 对复杂查询（窗口函数、CTE）不顺手 | 允许在 `repository` 里用 `db.Raw` 写原生 SQL，结果扫进结构体；gorm 的价值在连接、事务与简单 CRUD |

## 9. 替用户做的决定

起草时由设计者决定、用户可以推翻的：

1. 一个可执行文件 `ia` 加子命令，不拆成多个网络服务（单用户、本机运行，拆服务只增加运维成本）。
2. module 路径 `github.com/boreasward/Bearing/backend`（取自 `origin`）。
3. 金额与价格用 `shopspring/decimal`，不用 float。
4. 不用 gorm AutoMigrate，库结构只由 SQL 迁移定义；迁移文件在第 6 期前留在根目录共用。
5. 配置不引入 viper，直接读现有 `.env` 与 JSON，环境变量名不变（部署的 env 文件可以原样复用）。
6. 前端用 TanStack Query、react-router hash 路由、shadcn/ui React 版；令牌取值原样搬。
7. 接口契约用 JSON 快照（`contracts/http/`），不引入 OpenAPI 代码生成。
8. 分期顺序：先只读页面、再写操作、采集与计算可并行，最后才动工具面、每日任务和定时器。理由：页面最快让用户在 Go + React 上开始迭代、风险最低；每日任务是线上主路径，最后切。
9. 过渡期 `ia server` 用 8790，第 5 期才接管 8787。
10. 影子运行在真实库的还原副本上做，不碰真实库。

## 10. 留给实施者的

- 各期 plan 里的 Task 划分与具体文件。
- 接口快照里哪些字段算易变字段、怎么抹平。
- `datasource/yahoo` 对 go-yfinance 错误的映射细节。
- React 组件的拆分粒度（以设计标准的组件清单为参照）。

## 11. 修订（2026-12-06）：后端按领域拆成多个服务

用户审阅后改了一条：**后端可以拆成多个领域服务**。这条推翻 §9 第 1 条和 §2 非目标里的"不做微服务拆分"；§4.1 的分层规则仍然适用，但它约束的是每个服务内部。执行方式也改了：交给 herdr-team 流水线（pm → architect → coder → qa，关口由用户在面板里审批），不再按 §7 原定由子代理逐个 Task 做。

### 11.1 服务划分

一个 Go module（仍是 `github.com/boreasward/Bearing/backend`，单仓），每个领域服务是一个独立进程、一个可执行文件。服务边界按现有 Python 包的层次划，一张表只归一个服务写：

| 服务 | 管什么（对应 Python） | 写哪些表（大类） | 哪一期出现 |
| --- | --- | --- | --- |
| `gateway` | 对外唯一入口：Basic Auth、`/healthz`、托管 `frontend/dist`、按路由表把 `/api/*` 转给领域服务或 Python（`api/server.py` 的路由与鉴权部分） | 不碰库 | 第 0 期（取代原 `ia server`） |
| `marketdata` | 外部数据采集：Yahoo（go-yfinance）、SEC、FRED、Nasdaq、股票池（`data/`） | 日线、资讯、财报日、抓取记录等原料表 | 第 0 期骨架 + Yahoo 封装；第 3 期接管采集 |
| `research` | 指标、信号、体检、事实任务、回测、只读视图（`derivation/`、`analysis/`、`facts/`、回测） | 体检、事实、回测结果等派生表 | 第 1 期（只读接口）、第 3 期（事实任务） |
| `portfolio` | 计划、账户、成交、复盘（`execution/` 与账户相关接口） | 计划、账本、账户、复盘等 | 第 1 期（只读）、第 2 期（写操作） |
| `agent` | Pi 子进程、MCP 工具面（`agent mcp` 子命令走 stdio）、对话 SSE、简报（`runtime/`、`toolsurface/`、chat） | 对话、运行记录、简报 | 第 4 期 |
| `scheduler` | 每日任务编排与 Discord 通知（`daily/`、`notify/`）：按顺序调用各服务的接口 | 每日任务设置与运行记录 | 第 5 期 |

另有运维命令 `ia`（`ia migrate`、`ia yahoo-compare` 等），不常驻。

```mermaid
flowchart LR
  B[浏览器] --> GW[gateway :8790]
  GW -->|已迁移| MD[marketdata :8791]
  GW -->|已迁移| RS[research :8792]
  GW -->|已迁移| PF[portfolio :8793]
  GW -->|已迁移| AG[agent :8794]
  GW -->|未迁移| PY[Python FastAPI :8787]
  SC[scheduler :8795] --> MD
  SC --> RS
  SC --> AG
  AG --> RS
  AG --> PF
  RS --> MD
  MD --> DB[(PostgreSQL)]
  RS --> DB
  PF --> DB
  AG --> DB
  SC --> DB
  PY --> DB
  CLI[ia migrate] --> DB
```

### 11.2 规则

1. **目录**：`backend/cmd/<服务>/main.go` 一个服务一个入口，`backend/cmd/ia/` 是运维命令；`backend/internal/<服务>/` 下各自有 `handler/`、`service/`、`repository/`、`model/`（gin + gorm 的常规分层）。跨服务共用的放 `backend/internal/platform/`（config、db、httpx、lock、内部 HTTP 服务器与客户端的公共部分）和 `backend/internal/domain/`（纯函数，可被多个服务导入）。每个服务对外的接口类型与 Go 客户端放 `backend/internal/clients/<服务>/`。
2. **服务之间不互相导入**：`internal/<服务甲>` 不得导入 `internal/<服务乙>`，只能经 `internal/clients/<服务乙>` 走 HTTP。`archtest` 加这条检查。
3. **一个库，一套迁移**：仍是同一个 PostgreSQL、同一套根目录 `migrations/`，只有 `ia migrate` 改库结构；不按服务拆库或拆 schema。每张表只归一个服务写，归属登记在 `backend/OWNERSHIP.md`。跨领域读默认走归属服务的接口；确有必要直接读库的只读查询，同样登记在 `OWNERSHIP.md`。
4. **端口与地址**：`gateway` 读 `IA_SERVER_PORT`（默认 8790，第 5 期接管 8787）；领域服务只监听 `127.0.0.1`，地址由 `IA_<服务>_ADDR` 指定（默认 `127.0.0.1:8791`–`8795`，见上图）。内部接口不做鉴权（只监听回环地址），鉴权只在 `gateway`。
5. **网关路由表**：`gateway` 按显式的路由表把每个 `/api/...` 路由转给某个领域服务；不在表里的转给 Python（`IA_PYTHON_UPSTREAM`）。某个接口迁完，就把它在表里的去向从 Python 改成对应服务。§5 的新旧并存方式不变，只是 `ia server` 换成 `gateway` 加领域服务。
6. **运行时锁**：`pi.lock` 归 `agent`；其他服务不起 Pi。
7. **部署**：开发时用一个脚本（`backend/scripts/dev.sh` 或同类）一次起全部已有服务；LaunchAgent、systemd、Docker compose 的改动放到第 5 期。

### 11.3 对第 0 期的影响

- 原 `ia server` 改成 `gateway` 服务（`cmd/gateway`、`internal/gateway`），行为与原 plan 的 Task 2 相同：鉴权、`/healthz`、静态、代理、503/502 的错误体。第 0 期路由表只有"全部转 Python"这一种去向。
- 新增 `marketdata` 服务骨架：`cmd/marketdata`、`/internal/healthz`；Yahoo 封装放 `internal/marketdata/datasource/yahoo/`，对照闸门（§6.5）不变。
- `ia` 只保留 `migrate`、`yahoo-compare` 两个子命令。
- `archtest` 多一条"服务之间不互相导入"。
- 原 plan 的 Task 1、3、4、5 内容照用，路径按上面调整；Task 拆分由 herdr-team 的 architect 重新给出。

### 11.4 替用户做的决定（补充）

11. 拆成 `gateway`、`marketdata`、`research`、`portfolio`、`agent`、`scheduler` 六个服务，另加运维命令 `ia`。
12. 单仓、单 module、单库、单套迁移；不按服务拆库，表归属靠登记与审查守。
13. 服务间只用内部 HTTP（JSON），不引入消息队列或 gRPC。
14. 内部接口只监听回环地址、不鉴权。

## 12. 修订（2026-12-07）：第 1–3 期的切分与归属

第 0 期已完成（`56261fa`，go-yfinance 闸门按用户裁决的办法 A 通过）。用户要求第 1–3 期一起开工，仍由 herdr-team 执行。本节补充 §7 与 §11 没定的细节。

### 12.1 两个运行并行

| 运行 | 范围 | 主要目录 |
| --- | --- | --- |
| 运行一：第 1+2 期 | 只读接口与页面、写操作与账户 | `internal/portfolio/`、`internal/research/`（接口与视图）、`internal/domain/` 的执行侧子包、`internal/gateway/` 路由表、`frontend/` |
| 运行二：第 3 期 | 采集与事实任务、回测 | `internal/marketdata/`、`internal/research/` 的计算侧、`internal/domain/` 的分析侧子包、`cmd/ia` 的 `facts` 子命令 |

第 1、2 期放在同一个运行里依次做：都落在同一批接口与页面上，第 2 期直接接着第 1 期的代码写。第 3 期与它们文件基本不重叠（§7），并行做。两个运行都从 `go-react-migration` 切出，先合运行一、再合运行二，冲突由编排者解决。

### 12.2 归属细节

1. **简报、对话、设置这几个接口归 `agent`**：`/api/briefs*`、`/api/chats*`、`/api/settings*` 第 1–2 期仍经网关转给 Python，第 4 期随 `agent` 服务一起移植；React 的对话历史、设置页面在第 1–2 期按同样的接口契约做出来（请求经网关到 Python）。
2. **`/api/today`、`/api/runs` 这类拼装接口**归数据大头所在的服务，缺的部分优先经 `internal/clients/<服务>` 取；确需直接读库的，在 `OWNERSHIP.md` 登记。
3. **事实任务写别人的表**：Python 的事实任务会写计划与计划事件（`facts/review.py` 的复查结论），信号表另有 `daily/job.py` 与工具面写入。第 3 期 Go 版保留这些写入，在 `OWNERSHIP.md` 登记为临时例外；第 5 期 `scheduler` 编排时改成调 `portfolio` 的接口。
4. **`internal/domain/` 按子包分给两个运行**：执行侧（account、plan、basis、targets、retrospect）归运行一，分析侧（calendar、indicators、signals、checkup、swings、regime、rules、backtest）归运行二。运行一需要分析侧的函数时，先在自己的包里写一份并登记在运行文档里，合并时由编排者去重。
5. **`research` 的表模型与仓储归运行二**：运行一的只读视图在 `internal/research/view/` 里用自己的查询结构（可用 `db.Raw`），不建 `internal/research/model`、`repository` 下的文件。

### 12.3 验收调整

- 第 1 期"与线上 Svelte 页面逐页核对"：线上 8787 当时没在运行，与第 0 期一样改为对照一个临时 Python 页面服务（灌种子数据的一次性库，非 8787 端口），记录里写明。
- 第 2 期"用户在 8790 上做一次真实操作"：留给用户在合并后做；运行内只在一次性库上两边各做一遍写操作并比对写后的表。
- 第 3 期影子运行：运行内交付影子运行工具，并在种子数据 + 真实 Yahoo 取数上跑通一个交易日；连续 5 个交易日的影子运行需要真实库的 dump，合并后经用户同意再做。

## 13. 修订（2026-12-08）：第 4 期的范围、切换与验收

第 1+2 期与第 3 期已合并进 `go-react-migration`（`2694984`）。合并时只解决了冲突，两期各自写的重复纯函数（`backend/OWNERSHIP.md` 的「临时副本」）还没换成归属包。第 4 期只有一个 herdr-team 运行，不再并行切分。本节补充 §7 第 4 期与 §11 没定的细节。

### 13.1 范围

1. **先去重，再加新东西**：第 4 期的第一批任务把「临时副本」全部换成归属包（执行侧 → `domain/{account,plan,basis,targets,retrospect}`，分析侧 → `domain/{calendar,signals,checkup,swings,indicators,backtest}`），删掉副本，金样与接口快照照常通过；统一两期金样的文件格式（执行侧一函数一文件、分析侧一用例一文件，合成一种，读取方都走 `internal/platform/golden` 或 `contracttest` 之一）。第 1–3 期全量审查的遗留问题同批修掉。
2. **`agent` 服务**（`cmd/agent`，`127.0.0.1:8794`）：
   - 接口：`/api/briefs`、`/api/briefs/latest`、`/api/briefs/{session}`、`/api/chats`（GET、POST）、`/api/chats/{id}`、`/api/chats/{id}/calls`、`/api/chats/{id}/messages`（SSE）、`/api/chats/{id}/cancel`、`/api/settings`（GET、PUT）、`/api/settings/options`。网关路由表把它们从 Python 改指 `agent`。
   - 运行时：Pi 子进程（`runtime/pi.py`：可执行文件与专用目录的环境变量、环境变量白名单、`--no-session` 与固定会话、事件解析、超时与取消、以事件流而不是退出码判成败）、`fake` 运行时（测试用，与 Python 一样可在设置里选）、运行时设置（`runtime/settings.py`：选项从 Pi 专用目录读，保存前校验）。
   - **运行时锁与 Python 共用**：`pi.lock` 用同一个路径（`runtime_base/pi.lock`，`runtime_base` 的解析与 `runtime/lock.py` 一致）、同一种非阻塞 `flock`。切换前 Python 的简报会话与页面对话还在跑，两边靠这把锁互斥；409 的错误码按持有者区分，与 Python 相同。
   - 简报会话（`daily/session.py`：按待办逐项完成、总预算、指数退避、失败不覆盖已存结论）移植进 `agent`，以内部接口（供第 5 期 `scheduler` 调）和一个手动子命令暴露；第 4 期不接定时任务，Python 的每日任务照旧跑 Python 的会话。
3. **MCP 工具面**：`agent mcp` 子命令走 stdio（JSON-RPC，`toolsurface/jsonrpc.py`），参数与 Python 的 `python -m investment_assistant.toolsurface` 相同（`--session`、`--mode`、`--agent-session`、`--env-file`）。两种模式：简报 21 个工具、对话 32 个工具。工具定义与 `contracts/mcp/tool_defs.json` 逐字相等，工具结果与 `tests/fixtures/tool_results/` 等价，`call:N` 引用、截断与 `v3_tool_calls` 的写法与 Python 相同。
   - 工具里的**读**：优先经 `internal/clients/{portfolio,research,marketdata}`；确需直读的登记在 `OWNERSHIP.md`。
   - 工具里的**写**：归别的服务的表，经归属服务的内部接口写（成交、出入金、对账、作废、计划相关 → `portfolio`；关注名单、信号的 `outcome` → `research`）。缺的内部接口由本期在归属服务里补上，一个接口一个事务，事务边界与 Python 的工具函数一致。`OWNERSHIP.md` 里「`v3_signals` 的 `outcome` 由 Python 对话与简报流程改」这条临时例外，Go 这一侧随之改成调 `research`。
   - `agent` 写自己的表：`v3_chats`、`v3_chat_messages`、`v3_tool_calls`、`v3_briefs`、`v3_settings`。
4. **React**：对话面板（新建对话、流式文字、工具调用卡与展开、取消、只读的旧对话、忙时的 409 提示），交互与 `web/` 一致；设置面板改为经网关写到 `agent`。

### 13.2 切换挪到第 5 期

§7 第 4 期原定"Pi 的 MCP 配置改指 `ia mcp`，线上的简报会话与对话都走 Go 工具面"。这一步改到第 5 期，与 `scheduler` 接管每日任务、`gateway` 接管 8787 一起做：

- Pi 的 MCP 配置是每次运行时由发起方写的（`runtime/mcpconfig.py`）。线上的简报会话由 Python 的每日任务发起、页面对话由 Python 的 8787 发起，要让它们改用 Go 工具面，只能改 Python 代码；而 Go 工具面的写入要经 `portfolio`、`research` 的内部接口，线上还没有常驻的 Go 服务（部署改动排在第 5 期）。
- 所以第 4 期不改 Python，Go 工具面只由 Go 的 `agent`（页面对话与手动触发的简报会话）使用，在一次性库上验证。

### 13.3 验收调整

- 工具定义逐字相等、工具结果快照通过、Pi 事件夹具（`tests/fixtures/pi_events/`）解析结果相同。
- 对话与简报的端到端：在一次性库上用 `fake` 运行时跑通"经 8790 新建对话 → 发消息 → 流式返回 → 工具调用落库 → 取消"和"手动触发一次简报会话"，与 Python（同一份种子数据、同样的 `fake` 脚本，临时页面服务用非 8787 端口）比对落库的行与 SSE 事件序列。
- 对话面板与 `web/` 逐页对照（同样用 `fake` 运行时）。
- **真实 Pi 冒烟**（简报模式与对话模式各一轮）会用到用户的 Pi 专用目录与模型额度：运行内只交付冒烟脚本与说明，合并后经用户同意再跑，连的仍是一次性库。
- 网关：上面列出的接口经 8790 访问时到达 `agent`，不再到 Python。

### 13.4 替用户做的决定（补充）

15. 第 4 期先把第 1–3 期的临时副本换成归属包、统一金样格式，再做 `agent`。
16. `agent` 与 Python 共用 `pi.lock`（同路径、同 `flock`），切换前两边互斥。
17. Pi 的 MCP 配置改指 Go 工具面挪到第 5 期，第 4 期不改 Python 代码。
18. 工具面写别的服务的表一律经归属服务的内部接口，不加新的直写例外。
19. 真实 Pi 冒烟在合并后经用户同意再跑。

### 13.5 修订：跨服务写入的工具保持单事务（2026-12-08）

第 4 期 PRD 发现三个工具在 Python 里是一个事务写两个服务的表：`save_verdict`（结论、信号 `outcome`、作废待入场计划）、`save_plan`（计划与事件、信号 `outcome`）、`watchlist_remove`（作废计划、删关注项）。按 §13.4 第 18 条分别经内部接口写，会失去原子性，中途失败会留下半套数据。改为：

- 每个工具由主表的归属服务开一个内部写接口，在一个事务里写完全部表；顺带写的另一方的表登记为 `OWNERSHIP.md` 的临时例外。
- `save_verdict`、`watchlist_remove` 由 `research` 写，作废计划写到 `v3_plans`、`v3_plan_events`，沿用已登记的 research 写计划表例外；`save_plan` 由 `portfolio` 写，新登记 portfolio 写 `v3_signals.outcome` 的例外。
- §13.4 第 18 条相应改为：工具面写别的服务的表默认经归属服务的内部接口；Python 里同一事务跨两个服务的写入，由主表的归属服务在一个事务里完成并登记例外。

另外两处按 PRD 的默认做法：`get_concept` 的结果快照以当前 Python 重新导出的为准（仓库里的夹具少一张概念卡，`tests/` 不改）；`v3_holding_reviews` 归 `portfolio`，`v3_verdicts` 归 `research`。

## 14. 修订（2026-12-09）：第 5、6 期在分支内完成，切换留到用户验收之后

第 4 期已合并进 `go-react-migration`。用户 2026-12-08 决定：第 4、5、6 期的设计、实施与验收全部自动推进（herdr-team 关口自动审批，编排者在两期之间合并、跑全量测试、做全量审查），用户只验收迁移完成后的结果；**任何线上切换都等用户验收之后、逐步经用户同意再做**。本节据此调整 §7 第 5、6 期与 §6.4。

### 14.1 第 5 期范围（只在分支里）

1. **`scheduler` 服务**（`cmd/scheduler`，`127.0.0.1:8795`）：移植 `daily/job.py`、`daily/push.py`、`notify/`（错误日、无模型日、简报会话日、补查、周报、渲染终稿、推送），按顺序调 `marketdata` 采集 → `research` 事实任务 → `agent` 简报会话 → 渲染与推送；`ia daily run`（参数同 `python -m investment_assistant.daily run`）与 `ia daily settings show/options/set`。持 `pi.lock` 的方式与 Python 每日任务相同（同路径、同 `flock`），与 Python 互斥。
2. **§12.2 第 3 条的事实任务写计划表**：能拆成调 `portfolio` 内部接口而不破坏 Python 的单事务的就拆；会破坏的按 §13.5 的规则保留例外并在 `OWNERSHIP.md` 写明原因。
3. **Pi 的 MCP 配置**（§13.2）：Go 的简报会话与页面对话写的 `.pi/mcp.json` 指向 `agent mcp`。不改 Python；线上真正换成 Go 工具面，发生在按手册切换定时器与 8787 的那一步。
4. **部署模板**：LaunchAgent（各服务常驻、`gateway` 监听 8787、每日任务周二至周六 11:30）、systemd、Dockerfile、compose 改为 Go 版，放在仓库里，**不安装、不加载**。
5. **每日任务影子工具**：把同一份 dump 还原到两个一次性库，Python 与 Go 各跑一次完整每日任务（都不采集、推送改为写到文件、运行时用 `fake`）。`fake` 的脚本由 dump 里那一天真实的 `v3_tool_calls` 与简报正文生成，两边执行同一串工具调用、产出同一段正文。比对运行记录、简报行与终稿文件、推送内容、工具调用行，以及计划、信号等写入。
6. **切换手册** `docs/operations/go-cutover.md`：备份 → 装 Go 服务的 LaunchAgent → 定时器改跑 Go → `gateway` 接管 8787、Python 页面服务下线 → 观察 3 个定时交易日 → 合并进 `main`。每一步写清命令、核对项与回滚。
7. 第 4 期全量审查的遗留问题同批修掉。

### 14.2 影子运行（调整 §6.4 与 §12.3）

- 用户允许对真实库做**只读** `pg_dump`（`default_transaction_read_only=on`），还原到 55433 上的一次性库；真实库永不写入。dump 放在仓库之外（`~/.herdr/shadow-dumps/`，权限 600），只保留最近 7 份。
- 由编排者在每个线上定时任务跑完后取 dump，跑第 3 期的事实任务影子对照，第 5 期工具合并后同时跑每日任务影子对照，结果记在 worktree 的 `.local/`。**报告含真实持仓，不进 git、不进运行目录。**
- 第 3 期要求 5 个交易日、第 5 期要求 3 个定时交易日无差异，或差异逐条修掉、说明原因。一份 dump 也可以重放最近几个交易日作补充，但不代替逐日取的 dump。
- 第 6 期删掉 Python 后，分支上就没法再跑 Python 一侧。剩下的影子运行在第 5 期合并点上另开一个 worktree 继续跑。

### 14.3 第 6 期（只在分支里）

按 §7 第 6 期删除 Python 与 Svelte、挪迁移文件、改文档，全部在 `go-react-migration` 上完成。`main` 和线上的 Python 不受影响：线上按 §14.1 的手册先切到 Go、观察 3 天，再把分支合进 `main`。验收里的「线上照常」改为在切换手册执行后由用户核对。

### 14.4 替用户做的决定（补充）

20. 第 5、6 期都只在分支里完成，切换手册的每一步都留到用户验收后逐步授权。
21. 每日任务影子对照用 `fake` 运行时重放真实那天的工具调用与正文，不用真实 Pi。简报正文的「一致」指同一串工具调用下渲染与落库相同，模型本身的输出不在比较范围内。
22. 真实 Pi 冒烟（第 4 期交付的脚本）留到用户验收之后，经同意再跑。
