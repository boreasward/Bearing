# backend（Go，迁移中）

v4 迁移的 Go 后端：gin + gorm，单仓单 module，**按领域拆成多个服务**（每个服务一个进程），逐期取代 `investment_assistant/` 下的各个 Python 入口。整体方案见 [迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md)（服务划分在 §11），第 0 期的实施步骤见 [plan](../docs/plans/2026-12-05-go-react-migration.md)。线上仍是 Python 版。

## 要求

- Go 1.23。`go.mod` 固定 `go 1.23`；加依赖时带 `GOTOOLCHAIN=local`，避免被依赖抬高版本。

## 目录

```text
cmd/gateway/                  对外唯一入口
cmd/marketdata/               外部数据采集服务（第 0 期只有健康检查）
cmd/ia/                       运维命令（不常驻）：migrate、yahoo-compare
internal/gateway/             鉴权、路由表、反向代理、静态文件
internal/marketdata/          marketdata 服务；datasource/yahoo/ 是 go-yfinance 的唯一入口，yahooparity/ 是它的对照
internal/archtest/            结构规则检查
internal/platform/config/     读进程环境与仓库根 .env
internal/platform/db/         gorm 连接、迁移执行器；dbtest/ 是测试用的临时 schema
internal/platform/httpserver/ 回环地址检查、信号与优雅退出
cmd/portfolio/ cmd/research/  账户与计划服务、研究读接口服务
internal/portfolio/           账本、计划、今日、复盘与 7 个写接口（handler / service / repository / model / analysis）
internal/research/            关注、信号统计、市场、回测与运行记录的读接口（handler / view）
internal/clients/             服务之间的内部 HTTP 客户端（portfolio、research）
internal/domain/              纯函数：basis（定点小数与时间）、account、plan、retrospect、targets
internal/platform/pyapi/      与 Python 一致的错误信封、参数解析与校验报错
scripts/dev.sh                一次起全部服务
OWNERSHIP.md                  表归属登记
```

之后的期次按 spec §11.2 增加 `cmd/<服务>`、`internal/<服务>/{handler,service,repository,model}`、`internal/clients/<服务>`、`internal/domain`。

库结构只由仓库根目录 `migrations/*.sql` 定义，只有 `ia migrate` 改库结构，不用 gorm 的自动建表。金额与价格一律用 `shopspring/decimal`。

## 配置

配置来自进程环境与仓库根目录 `.env`（进程环境优先；文件不写回进程环境）。

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `INVESTMENT_ASSISTANT_DATABASE_URL` | 无 | 数据库地址，`ia migrate` 必需 |
| `INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES` | 空 | 设为 `1` 才允许 033 删除有数据的 v2 表 |
| `IA_MIGRATIONS_DIR` | `<仓库根>/migrations` | 迁移目录 |
| `IA_STATIC_DIR` | `<仓库根>/frontend/dist` | 前端构建产物 |
| `IA_SERVER_PORT` | `8790` | 对外端口。**不读 `HERMES_DASHBOARD_PORT`**（那是 Python 服务的） |
| `HERMES_DASHBOARD_HOST` | `127.0.0.1` | 监听地址 |
| `HERMES_DASHBOARD_USER` | `jianjustin` | Basic Auth 用户名 |
| `SERVER_PWD` / `HERMES_DASHBOARD_PASSWORD` | 无 | Basic Auth 密码，前者优先 |
| `HERMES_DASHBOARD_ALLOW_PUBLIC` | 空 | `1` / `true` / `yes` 时允许绑定非回环地址（仍要求有密码） |
| `IA_PYTHON_UPSTREAM` | `http://127.0.0.1:8787` | 尚未迁移的接口转给它 |
| `IA_MARKETDATA_ADDR` | `127.0.0.1:8791` | `marketdata` 监听地址，只能是回环地址 |
| `IA_PORTFOLIO_ADDR` | `127.0.0.1:8793` | `portfolio` 监听地址，只能是回环地址；`gateway` 据此把计划、账户、账本、复盘与写接口转给它 |
| `IA_RESEARCH_ADDR` | `127.0.0.1:8792` | `research` 监听地址，只能是回环地址；`gateway` 据此把关注、信号统计、市场、回测、运行记录转给它 |
| `INVESTMENT_ASSISTANT_CONFIG` | `/opt/hermes-investment-assistant/config/investment-assistant.json` | 助手配置文件，与 Python 读同一个；`portfolio`、`research` 每个请求读一次，文件不存在按默认值 |

仓库根目录是从当前工作目录向上第一个同时含 `migrations/` 与 `backend/` 的目录。**只有需要它时才去找**：读默认的 `.env`，或 `IA_MIGRATIONS_DIR`、`IA_STATIC_DIR` 里有哪一个没给而要用默认值。两个目录都显式给出时，可以在仓库之外启动（LaunchAgent、systemd）；此时找不到仓库根就当作没有 `.env`，所有取值只来自进程环境。要用默认值却找不到仓库根才报错。

### `.env` 的解析规则与 Python 的差异

`.env` 由 `internal/platform/config/dotenv.go` 按 python-dotenv 的规则解析（Python 服务用的就是它）：

- 不展开裸 `$VAR`：`B=p$W0RD#x` 读成字面 `p$W0RD#x`，`C="q$HOME"` 读成字面 `q$HOME`（早先用 godotenv 时会被展开成 `p#x`、`q`）。
- 未加引号的值里，只有「空白 + `#`」才开始注释；引号内的 `#` 与空白原样保留；支持 `export ` 前缀、单引号字面量、双引号内的转义与跨行的引号值。
- `${VAR}`、`${VAR:-默认}` 会展开，先看进程环境，再看文件里更早的行。

**鉴权变量的取值来源与 Python 不同。** Python 的 `api/auth.py` 在导入时就从进程环境读 `HERMES_DASHBOARD_USER`、`SERVER_PWD` / `HERMES_DASHBOARD_PASSWORD`、`HERMES_DASHBOARD_HOST`、`HERMES_DASHBOARD_ALLOW_PUBLIC`，而 `api/server.py` 的 `main()` 里的 `load_dotenv()` 在这之后才执行，所以 Python 实际**不从 `.env` 取**这些鉴权变量，只认进程环境。Go 版（`gateway`）两处都读：进程环境优先，其次是 `.env`。因此只在 `.env` 里写了密码时，Python 不鉴权而 Go 鉴权；部署时以进程环境为准，两边就一致。

## `ia migrate`

```bash
cd backend
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://... go run ./cmd/ia migrate
```

行为与 `python -m investment_assistant.migrate` 一致，两边共用账本表 `schema_migrations`，混着跑不会重复执行：

- 按文件名升序执行未记账的 `*.sql`；**每个文件与它的账本行在一个事务里**，某个文件出错时命令以非 0 退出、错误信息带文件名，该文件不留任何结果，之后的文件不执行。
- `033_drop_v2_tables.sql` 待执行且它要删的表里有数据时，一个文件都不执行；先按 [迁移与备份](../docs/operations/migrations-and-backup.md) 备份，再设 `INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES=1`。
- 成功时输出 `{"applied":[…],"count":N}`。
- 迁移目录不存在时报错（不会当作「没有待执行的迁移」）。

## `gateway`（默认 `127.0.0.1:8790`）

```bash
cd backend
go run ./cmd/gateway
```

对外唯一入口，不连数据库。启动时打印监听地址与代理上游；收到 SIGINT / SIGTERM 后 5 秒内退出（还开着的流会被掐断）。

```mermaid
flowchart TD
  R[请求] --> H{GET /healthz?}
  H -- 是 --> OK["200 {status:ok}（不鉴权）"]
  H -- 否 --> A{Basic Auth<br/>未设密码则放行}
  A -- 失败 --> U["401 {error:unauthorized}"]
  A -- 通过 --> T{路由表命中?}
  T -- 是 --> P["反向代理<br/>上游不通 → 502 {error:upstream_unavailable}"]
  T -- 否 --> S{"GET / 或 /assets/ ?"}
  S -- 是 --> ST["静态文件<br/>未构建 → 503 frontend_not_built；越界 → 403"]
  S -- 否 --> N["404 {error:not found}"]
```

- **路由表**在 `internal/gateway/routes.go` 的 `Routes`，分两类规则：**精确模式**（必须写方法，路径按 `/` 分段逐段相等，`{}` 匹配任意一个非空段）与**前缀**（兜底 `/api/` → Python 上游 `IA_PYTHON_UPSTREAM`）。精确模式优先，所以尾斜杠、`HEAD`、没登记的方法、多出的路径段都照旧进 Python，Python 的边角行为不变。`gateway` 自己不写业务接口。启动时校验每个去向都有代理，缺了启动失败并写明去向名。Go 服务不可达时由它自己的代理答 `502 {error:upstream_unavailable}`，不会回落 Python。

  | 方法 | 路径 | 去向 |
  | --- | --- | --- |
  | GET | `/api/today`、`/api/plans`、`/api/plans/{}`、`/api/account`、`/api/ledger`、`/api/retrospect` | portfolio（`IA_PORTFOLIO_ADDR`） |
  | POST | `/api/trades`、`/api/cash-flows`、`/api/reconcile`、`/api/voids`、`/api/plans/{}/stop-order`、`/api/plans/{}/raise-stop`、`/api/plans/{}/cancel` | portfolio |
  | GET | `/api/watchlist`、`/api/watchlist/{}`、`/api/signals/stats`、`/api/market`、`/api/backtest`、`/api/backtest/reference`、`/api/backtest/history`、`/api/runs` | research（`IA_RESEARCH_ADDR`） |
  | 其余 | `/api/briefs*`、`/api/chats*`、`/api/settings*`（含 `PUT /api/settings`）与任何未登记路径 | Python |

  `/api/plans/abc` 这类非整数段也进 Go，由 Go 复现 Python 的 400。
- **代理**原样转发方法、路径、查询串、请求头（含 `Authorization`，所以浏览器只认证一次）与请求体，响应逐段刷出（SSE）；上游中途断开时客户端连接也被掐断，不会看起来像正常结束。
- **鉴权与绑定地址**的规则与 Python 版相同：非回环地址要同时设 `HERMES_DASHBOARD_ALLOW_PUBLIC` 与密码。
- **静态文件**来自 `IA_STATIC_DIR`（先在 `frontend/` 执行 `npm run build`）；只提供 `/` 与 `/assets/`。

## `marketdata`（默认 `127.0.0.1:8791`）

```bash
cd backend
go run ./cmd/marketdata
```

第 0 期只有 `GET /internal/healthz` → `{"status":"ok"}`。内部接口不鉴权，所以 `IA_MARKETDATA_ADDR` 只能是回环地址，否则拒绝启动。

## `portfolio`（默认 `127.0.0.1:8793`）与 `research`（默认 `127.0.0.1:8792`）

```bash
cd backend
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://... go run ./cmd/portfolio
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://... go run ./cmd/research
```

页面接口从 Python 移植而来，响应的字段、数值写法与报错和 Python 一致（契约快照与金样见 [contracts](../contracts/README.md)）。两个服务都只能绑回环地址、不鉴权（鉴权在 `gateway`），启动要求数据库地址；`GET /internal/healthz` 供自检。

```mermaid
flowchart LR
  G[gateway] -->|"计划 · 账户 · 账本 · 今日 · 复盘 · 写接口"| PF[portfolio]
  G -->|"关注 · 信号统计 · 市场 · 回测 · 运行记录"| RS[research]
  PF -->|"/internal/signals/today"| RS
  RS -->|"/internal/plan-context · /internal/plans/{id}"| PF
  RS -->|需要现场体检的关注请求| PY[Python]
  PF --> DB[(PostgreSQL)]
  RS --> DB
```

- `portfolio` 是唯一写库的服务，只写 [OWNERSHIP.md](OWNERSHIP.md) 里归它的六张表；每个写请求一个事务，重复的 `request_id` 回放第一次的结果。写接口先收 `confirmed: false` 返回复述，`confirmed: true` 才写。请求体必须声明为 JSON（`Content-Type: application/json`），否则 400，与 Python 相同；浏览器免预检的跨站请求因此写不进来。
- `research` 只读。关注列表与个股页里需要现场计算体检的情形（当天没有存好的体检行）暂时整个转给 Python（`IA_PYTHON_UPSTREAM`），体检函数移植后改为本地计算。

## Yahoo 取数与 `ia yahoo-compare`

`internal/marketdata/datasource/yahoo` 提供 `DailyBars`、`NextEarnings`、`News`，区间、时区、舍入与过滤规则和 Python 适配器一致；失败可用 `errors.Is` 判为 `ErrEmpty`、`ErrRateLimited`、`ErrNetwork`。第 0 期只有这层封装，还没有任何采集。

```bash
cd backend
HTTPS_PROXY=http://127.0.0.1:1082 go run ./cmd/ia yahoo-compare              # 联网，对照 contracts/yahoo
HTTPS_PROXY=http://127.0.0.1:1082 go run ./cmd/ia yahoo-compare --diffs d.csv  # 另存全部差异
HTTPS_PROXY=http://127.0.0.1:1082 go test -tags live ./internal/marketdata/datasource/yahoo/... -v
```

向标准输出打印 Markdown 报告；日线、财报日、资讯、异常任一项不过时退出码非 0。参照目录默认 `<仓库根>/contracts/yahoo`，可用 `--contracts` 覆盖。代理取 `HTTPS_PROXY` / `https_proxy`。日线里 Yahoo 的复权收盘价自身会抖动，所以只有 `adj_close` 按相对容差 5e-6 比较，其余字段逐位相等（用户 2026-12-07 裁决）；**当前闸门结论是通过**，见 [go-yfinance 对照](../docs/operations/go-yfinance-parity.md)。升级 go-yfinance 前必须重跑。

## 一键启动（开发用）

```bash
backend/scripts/dev.sh
```

编译到 `backend/bin/` 后同时起 `gateway`、`marketdata`、`research`、`portfolio`（8790–8793；端口只认进程环境，不读 `.env`）。起完做自检：四个健康检查、经 `gateway` 取两个已移植接口（`/api/account`、`/api/runs`）与一个转给 Python 的接口（`/api/settings`；Python 没在运行时提示并继续）。端口被占用、服务起不来或自检失败时返回非零并停掉已起的服务；Ctrl-C 一起退出。`portfolio` 会写库，注意 `INVESTMENT_ASSISTANT_DATABASE_URL` 指向哪里。定时任务、系统服务与容器的改动放在第 5 期。

## 服务规则

```mermaid
flowchart LR
  CMD["cmd/<服务>"] --> SVC["internal/<服务>"]
  SVC --> CL["internal/clients/<其他服务>"]
  CL -. 内部 HTTP .-> OTHER["其他服务进程"]
  SVC --> SH["internal/platform · internal/domain"]
```

`internal/archtest` 随 `go test ./...` 检查：

- `internal/` 下只能是服务目录（gateway、marketdata、research、portfolio、agent、scheduler）与 platform、domain、clients、archtest。
- **服务之间不互相导入**，只能经 `internal/clients/<对方>`（第 0 期还没有服务间调用，该目录尚未建立）；clients、platform、domain 不导入任何服务。`cmd/` 是装配处，不受此限。
- 服务内部分层（spec §4.1）：`domain` 只依赖标准库、`shopspring/decimal` 与 `domain`；`datasource` 不碰库；`repository` 的内部导入只有本服务 `model`、`domain`、`platform/db`；`handler`、`router`、`mcp` 只被本服务装配包与 `cmd/<服务>` 导入。
- 只有 `internal/marketdata/datasource/yahoo` 能导入 go-yfinance（测试文件与 `cmd/` 也不行）。

表归属见 [OWNERSHIP.md](OWNERSHIP.md)：一张表只归一个服务写，跨领域直读须登记。

## 测试

```bash
cd backend
go vet ./... && go test ./...
```

数据库测试只读 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL`（必须是本机 55433 端口的一次性库，起法见 [contracts](../contracts/README.md)），每个测试建一个 `ia_test_<随机>` schema、结束删除；未设该变量时跳过。测试从不使用 `INVESTMENT_ASSISTANT_DATABASE_URL`。默认的 `go test ./...` 不访问外网；联网对照带 `live` 构建标签。
