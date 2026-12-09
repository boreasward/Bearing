# backend（Go，迁移中）

v4 迁移的 Go 后端：gin + gorm，单仓单 module，**按领域拆成多个服务**（每个服务一个进程），逐期取代 `investment_assistant/` 下的各个 Python 入口。整体方案见 [迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md)（服务划分在 §11），第 0 期的实施步骤见 [plan](../docs/plans/2026-12-05-go-react-migration.md)。线上仍是 Python 版。

## 要求

- Go 1.23。`go.mod` 固定 `go 1.23`；加依赖时带 `GOTOOLCHAIN=local`，避免被依赖抬高版本。

## 目录

```text
cmd/gateway/                  对外唯一入口
cmd/marketdata/               外部数据采集服务（第 3 期起可采集写库）
cmd/ia/                       运维命令（不常驻）：migrate、facts、daily、shadow-run、yahoo-compare 等
internal/gateway/             鉴权、路由表、反向代理、静态文件
internal/marketdata/          marketdata 服务；datasource/yahoo/ 是 go-yfinance 的唯一入口，yahooparity/ 是它的对照
internal/archtest/            结构规则检查
internal/platform/config/     读进程环境与仓库根 .env
internal/platform/universe/   读股票范围文件 config/universes/
internal/platform/db/         gorm 连接、迁移执行器；dbtest/ 是测试用的临时 schema
internal/platform/httpserver/ 回环地址检查、信号与优雅退出
cmd/portfolio/ cmd/research/  账户与计划服务、研究读接口服务
cmd/agent/                    对话服务；子命令 mcp（工具面）与 brief run（简报会话）
cmd/scheduler/                每日任务的内部触发接口
internal/scheduler/           每日任务流程（service.RunDaily，`ia daily run` 与触发接口共用）
internal/agent/               简报、对话与设置（handler / service / repository / model / runtime / mcp）
internal/portfolio/           账本、计划、今日、复盘与 7 个写接口（handler / service / repository / model / analysis）
internal/research/            读接口与工具（handler / view / tools）、事实任务（facts/）、回测（backtest/）、
                              影子运行比对（shadow/）与研究侧的表（model、repository）
internal/clients/             服务之间的内部 HTTP 客户端（portfolio、research、marketdata、agent）
internal/platform/runlock/    pi.lock 与调用方持锁凭据（agent、scheduler 共用）
internal/platform/notify/     Discord 推送
internal/domain/              纯函数：basis（定点小数与时间）、account、plan、retrospect、targets
internal/platform/pyapi/      与 Python 一致的错误信封、参数解析与校验报错
internal/platform/toolapi/    工具内部接口的协议（agent → portfolio / research）
scripts/dev.sh                一次起全部服务
scripts/pi-smoke.sh           真实 Pi 冒烟（先征得同意再跑，见 docs/operations/go-agent.md）
OWNERSHIP.md                  表归属登记
```

之后的期次按 spec §11.2 增加 `cmd/<服务>`、`internal/<服务>/{handler,service,repository,model}`、`internal/clients/<服务>`、`internal/domain`。

库结构只由 `backend/migrations/*.sql` 定义，只有 `ia migrate` 改库结构，不用 gorm 的自动建表。金额与价格一律用 `shopspring/decimal`。

## 配置

配置来自进程环境与仓库根目录 `.env`（进程环境优先；文件不写回进程环境）。

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `INVESTMENT_ASSISTANT_DATABASE_URL` | 无 | 数据库地址，`ia migrate` 必需 |
| `INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES` | 空 | 设为 `1` 才允许 033 删除有数据的 v2 表 |
| `IA_MIGRATIONS_DIR` | `<仓库根>/backend/migrations` | 迁移目录 |
| `IA_STATIC_DIR` | `<仓库根>/frontend/dist` | 前端构建产物 |
| `IA_SERVER_PORT` | `8790` | 对外端口。**不读 `HERMES_DASHBOARD_PORT`**（那是 Python 服务的） |
| `HERMES_DASHBOARD_HOST` | `127.0.0.1` | 监听地址 |
| `HERMES_DASHBOARD_USER` | `jianjustin` | Basic Auth 用户名 |
| `SERVER_PWD` / `HERMES_DASHBOARD_PASSWORD` | 无 | Basic Auth 密码，前者优先 |
| `HERMES_DASHBOARD_ALLOW_PUBLIC` | 空 | `1` / `true` / `yes` 时允许绑定非回环地址（仍要求有密码） |
| `IA_PYTHON_UPSTREAM` | 空（没有上游） | 设了才把路由表没点名的 `/api/` 请求转给它；空时这类请求回 404 `{"error":"not found"}` |
| `IA_MARKETDATA_ADDR` | `127.0.0.1:8791` | `marketdata` 监听地址，只能是回环地址 |
| `IA_PORTFOLIO_ADDR` | `127.0.0.1:8793` | `portfolio` 监听地址，只能是回环地址；`gateway` 据此把计划、账户、账本、复盘与写接口转给它 |
| `IA_RESEARCH_ADDR` | `127.0.0.1:8792` | `research` 监听地址，只能是回环地址；`gateway` 据此把关注、信号统计、市场、回测、运行记录转给它 |
| `IA_AGENT_ADDR` | `127.0.0.1:8794` | `agent` 监听地址，只能是回环地址；`gateway` 据此把简报、对话、设置转给它 |
| `IA_SCHEDULER_ADDR` | `127.0.0.1:8795` | `scheduler` 监听地址，只能是回环地址；`gateway` 不转发给它 |
| `DISCORD_WEBHOOK_SIGNALS`、`DISCORD_WEBHOOK_EARNINGS` | 无 | 每日任务的推送地址；配置文件 `notify.webhooks` 优先，见 [go-daily](../docs/operations/go-daily.md#推送) |
| `INVESTMENT_ASSISTANT_RUNTIME_BASE` | `.local/v3` | 运行时目录（`pi.lock`、简报与对话工作目录），见 [go-agent](../docs/operations/go-agent.md) |
| `INVESTMENT_ASSISTANT_PI_DIR` | `~/.pi-ia` | Pi 专用配置目录；`agent` 从它的 `models.json`、`auth.json` 列提供方与模型 |
| `INVESTMENT_ASSISTANT_CONFIG` | `/opt/hermes-investment-assistant/config/investment-assistant.json` | 助手配置文件，与 Python 读同一个；`portfolio`、`research` 每个请求读一次，文件不存在按默认值；JSON 语法错返回 400（`error` / `detail` 与 Python 相同），无权限或是目录返回 500 |

每个连库的服务进程连接池上限为 **8**（`platform/db.Open`）。时间字段按数据库会话的 `TimeZone` 输出（与 Python 的 psycopg 一致），启动时读一次；改了库的时区要重启服务。

仓库根目录是从当前工作目录向上第一个含 `backend/migrations/` 的目录（仓库里、`backend/` 下跑测试、容器 `/app` 三种布局都成立，不依赖 `go.mod`）。**只有需要它时才去找**：读默认的 `.env`，或 `IA_MIGRATIONS_DIR`、`IA_STATIC_DIR` 里有哪一个没给而要用默认值。两个目录都显式给出时，可以在仓库之外启动（LaunchAgent、systemd）；此时找不到仓库根就当作没有 `.env`，所有取值只来自进程环境。要用默认值却找不到仓库根才报错。

### `.env` 的解析规则与 Python 的差异

`.env` 由 `internal/platform/config/dotenv.go` 按 python-dotenv 的规则解析（Python 服务用的就是它）：

- 不展开裸 `$VAR`：`B=p$W0RD#x` 读成字面 `p$W0RD#x`，`C="q$HOME"` 读成字面 `q$HOME`（早先用 godotenv 时会被展开成 `p#x`、`q`）。
- 未加引号的值里，只有「空白 + `#`」才开始注释；引号内的 `#` 与空白原样保留；支持 `export ` 前缀、单引号字面量、双引号内的转义与跨行的引号值。
- `${VAR}`、`${VAR:-默认}` 会展开，先看进程环境，再看文件里更早的行；同一个键写了多次时按行顺序求值（引用拿到的是那一行时的值）。

**鉴权变量的取值来源与 Python 不同。** Python 的 `api/auth.py` 在导入时就从进程环境读 `HERMES_DASHBOARD_USER`、`SERVER_PWD` / `HERMES_DASHBOARD_PASSWORD`、`HERMES_DASHBOARD_HOST`、`HERMES_DASHBOARD_ALLOW_PUBLIC`，而 `api/server.py` 的 `main()` 里的 `load_dotenv()` 在这之后才执行，所以 Python 实际**不从 `.env` 取**这些鉴权变量，只认进程环境。Go 版（`gateway`）两处都读：进程环境优先，其次是 `.env`。因此只在 `.env` 里写了密码时，Python 不鉴权而 Go 鉴权；部署时以进程环境为准，两边就一致。

### 与 Python 的已知差异

| 场景 | Python | Go | 说明 |
| --- | --- | --- | --- |
| 写接口请求体里有 `NaN`、`Infinity`、`1e400` | `json.loads` 接受，按无穷大或非数继续处理 | 400 `json_invalid` | **有意偏离**：非有限数没有任何合法含义，在入口拒绝 |
| 写接口请求体用 UTF-16 / UTF-32 编码 | `json.loads` 认得这两种编码 | 400（不是 UTF-8 的按读不了或语法错误拒绝） | 浏览器与前端只发 UTF-8；UTF-8（含 BOM）下的接受与拒绝、错误文字与位置两边相同 |
| 请求或工具参数里有孤立代理项（`\ud800`），而且拒绝信息要引用它（工具的未知参数名、`get_concept` 的未知 id） | 拒绝信息编码失败，异常抛出 `dispatch.call`，`agent mcp` 进程退出 | 照常回拒绝，代理项写成 U+FFFD | 不照搬崩溃。其余情形两边一致：写库参数与返回结果编码失败时回 `'utf-8' codec can't encode …`，什么都不写 |
| 一个页面要读两个服务 | 一个进程、一个事务快照 | 两次内部 HTTP 调用各读各的快照 | **跨服务读不在同一快照**：两次读之间恰好有写入时，同一页面的两部分可能相差这一次写入 |

| `/api/briefs/{session}` 里写得很怪的日期 | pydantic 的完整日期解析 | 常见写法与报错文字一致；个别畸形串的报错原因可能不同 | 状态码都是 400，页面只发 `YYYY-MM-DD` |

内部接口返回 4xx 时调用方原样返回其状态码与错误体；只有连不上或 5xx 才答 502 `upstream_unavailable`。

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

- **路由表**在 `internal/gateway/routes.go` 的 `Routes`，分两类规则：**精确模式**（必须写方法，路径按 `/` 分段逐段相等，`{}` 匹配任意一个非空段）与**前缀**（兜底 `/api/` → Python 上游 `IA_PYTHON_UPSTREAM`）。精确模式优先；尾斜杠、`HEAD`、没登记的方法、多出的路径段走兜底：设了上游就照旧进 Python，没设（默认，切换后的状态）就回 404，不向任何地址转发。`gateway` 自己不写业务接口。启动时校验每个去向都有代理，缺了启动失败并写明去向名。Go 服务不可达时由它自己的代理答 `502 {error:upstream_unavailable}`，不会回落 Python。

  | 方法 | 路径 | 去向 |
  | --- | --- | --- |
  | GET | `/api/today`、`/api/plans`、`/api/plans/{}`、`/api/account`、`/api/ledger`、`/api/retrospect` | portfolio（`IA_PORTFOLIO_ADDR`） |
  | POST | `/api/trades`、`/api/cash-flows`、`/api/reconcile`、`/api/voids`、`/api/plans/{}/stop-order`、`/api/plans/{}/raise-stop`、`/api/plans/{}/cancel` | portfolio |
  | GET | `/api/watchlist`、`/api/watchlist/{}`、`/api/signals/stats`、`/api/market`、`/api/backtest`、`/api/backtest/reference`、`/api/backtest/history`、`/api/runs` | research（`IA_RESEARCH_ADDR`） |
  | GET | `/api/briefs`、`/api/briefs/latest`、`/api/briefs/{}`、`/api/chats`、`/api/chats/{}`、`/api/chats/{}/calls`、`/api/settings`、`/api/settings/options` | agent（`IA_AGENT_ADDR`） |
  | POST、PUT | `POST /api/chats`、`/api/chats/{}/messages`、`/api/chats/{}/cancel`，`PUT /api/settings` | agent |
  | 其余 | 没有业务接口；任何未登记的方法或路径 | Python |

  落到 Python 兜底的只有这些情形：尾斜杠（`/api/briefs/`）、`HEAD` / `OPTIONS` / `DELETE` 等没登记的方法、登记路径上多出的段、完全未知的 `/api/` 路径。Python 没在运行时它们返回 502 `upstream_unavailable`，页面不会发出这些请求。

  `/api/plans/abc` 这类非整数段也进 Go，由 Go 复现 Python 的 400。
- **代理**原样转发方法、路径、查询串、请求头（含 `Authorization`，所以浏览器只认证一次）与请求体，响应逐段刷出（SSE）；上游中途断开时客户端连接也被掐断，不会看起来像正常结束。
- **鉴权与绑定地址**的规则与 Python 版相同：非回环地址要同时设 `HERMES_DASHBOARD_ALLOW_PUBLIC` 与密码。
- **静态文件**来自 `IA_STATIC_DIR`（先在 `frontend/` 执行 `npm run build`）；只提供 `/` 与 `/assets/`。

## `marketdata`（默认 `127.0.0.1:8791`）

```bash
cd backend
go run ./cmd/marketdata
```

内部接口不鉴权，所以 `IA_MARKETDATA_ADDR` 只能是回环地址，否则拒绝启动。调用方用 `internal/clients/marketdata`，不直接导入 `internal/marketdata`。

| 接口 | 作用 |
| --- | --- |
| `GET /internal/healthz` | `{"status":"ok"}` |
| `POST /internal/collect` | 按给定顺序跑若干数据族并写库，每族一条 `data_fetch_runs`；`scope` 是 `daily`（带 `facts`）或 `screen_new_members`（带 `explicit`） |
| `POST /internal/backtest/bars` | 取一只股票一整段日线，只返回、不写库 |
| `POST /internal/backtest/sectors` | 给还没有行业分类的股票向 SEC 取一次并写 `sector_classifications` |

失败时返回 `{"error": 种类, "message": 说明}`：`400 invalid_request`、`502 fetch_failed`、`500 internal`，数据库没配置或连不上是 `503 database_unavailable`（此时服务照常启动、健康检查照常）。

采集用到的配置：`INVESTMENT_ASSISTANT_DATABASE_URL`、`INVESTMENT_ASSISTANT_CONFIG`（`v3.collect_workers`、`v3.sec_workers`、`filings.output_dir`、`sec_monitor.state_dir`）、`SEC_USER_AGENT`、`FRED_API_KEY`、`HTTPS_PROXY`（一个代理变量都没有时 Nasdaq、SEC、FRED 走 macOS 系统代理，Yahoo 直连，同 Python）。缺 `SEC_USER_AGENT` 时 SEC 数据族记失败，缺 `FRED_API_KEY` 时 FRED 记跳过，都不发请求、不写数据。

配置文件与凭据（进程环境之外的 `.env`）**每次采集请求现读**，改了不用重启服务。`filings.output_dir`、`sec_monitor.state_dir` 按写法使用：相对路径从服务的工作目录解析（与 Python 一致，写进库里的也是这个相对路径），所以**部署时用绝对路径**。

## 事实任务（`ia facts run / show`）

```bash
cd backend
go run ./cmd/marketdata &                       # 带采集时需要它在跑
go run ./cmd/ia facts run                       # 采集 → 市场与行业 → 复查与体检 → 草稿
go run ./cmd/ia facts run --no-collect          # 只用库里已有的数据
go run ./cmd/ia facts show --session 2026-12-04 # 打印那天最新一条运行的草稿
```

输出、提示文案和退出码与 `python -m investment_assistant.facts` 相同：`run` 向标准输出打印一行 JSON，结果 `ok` 退出 0、否则 1；`show` 没有运行记录时打印「还没有运行记录。」退出 1；数据库不可用时两者都向标准错误写「数据库不可用：…」退出 2。Go 版不推送 Discord、不启动 Pi。

```mermaid
flowchart TD
  M{迁移 040 已执行?} -- 否 --> E[错误运行 + 错误简报]
  M -- 是 --> C["经 marketdata 采集（--no-collect 跳过）"]
  C --> B{SPY 与 QQQ 当天日线可用?}
  B -- 否 --> E
  B -- 是 --> T["一个事务：计划复查 → 体检 → 信号 → 后续涨跌"]
  T --> X["给有买入信号的股票补采资讯、公告、基本面"]
  X --> W["草稿 → v3_runs、v3_checkups、briefs_dir/{session}.draft.md"]
```

- research 不直接取数，只经 `internal/clients/marketdata` 请 `marketdata` 采集（`IA_MARKETDATA_ADDR`）。
- **`marketdata` 连不上时**：这次要采的每一族记一条合成的失败记录（原因「marketdata 不可达」），只进覆盖率与草稿、不写 `data_fetch_runs`（那是 `marketdata` 的表）；运行继续用库里已有的数据，退出码仍按结果走。Python 版没有这种情形。
- `marketdata` 回答说它的数据库没就绪时，按「数据库不可用」处理（退出 2）。
- 简报目录：`v3.briefs_dir`，否则 `$INVESTMENT_ASSISTANT_RUNTIME_BASE/briefs`，否则 `.local/v3/briefs`；相对路径按仓库根算。

带采集的联网测试需要一个迁移好的一次性库和一个指向它的 `marketdata`（示例用 8891，避开默认端口）：

```bash
createdb -h 127.0.0.1 -p 55433 -U test p3_live
export DB=postgresql://test@127.0.0.1:55433/p3_live
INVESTMENT_ASSISTANT_DATABASE_URL=$DB go run ./cmd/ia migrate
INVESTMENT_ASSISTANT_DATABASE_URL=$DB IA_MARKETDATA_ADDR=127.0.0.1:8891 HTTPS_PROXY=http://127.0.0.1:1082 go run ./cmd/marketdata &
IA_LIVE_MARKETDATA_URL=http://127.0.0.1:8891 IA_LIVE_DATABASE_URL=$DB go test -tags live -run Live -v ./internal/research/facts/
```

跑完停掉 `marketdata` 并 `dropdb -h 127.0.0.1 -p 55433 -U test p3_live`。

## 回测（`ia facts backtest-fetch / backtest-run`）

```bash
cd backend
go run ./cmd/marketdata &                             # 补数据时需要它在跑
go run ./cmd/ia facts backtest-fetch                  # 补日线与行业分类（联网、耗时长）
go run ./cmd/ia facts backtest-fetch --only-missing   # 中断后接着跑
go run ./cmd/ia facts backtest-run                    # 用已补的日线重放，不联网
```

- 输出与 `python -m investment_assistant.facts` 相同：股票池一行、逐只进度、最后一行 JSON；跑不出结果时向标准错误写「回测失败：…」退出 1，数据库不可用退出 2。
- 日线经 `marketdata` 取回后由 research 写 `v3_backtest_bars`（按股票整段替换）；行业分类由 `marketdata` 写。
- 与 Python 版的差别：行业分类一次请求发给 `marketdata`（SEC 代码表只读一次），所以这部分的进度行在它答复后一起打印；`marketdata` 连不上时整条命令以「回测失败：marketdata 不可达」结束，不逐只记失败。
- 小样本联网测试同样需要一次性库与指向它的 `marketdata`：`go test -tags live -run Live -v ./internal/research/backtest/`。

## 采集对照（`ia collect-parity`）

```bash
cd backend
go run ./cmd/ia collect-parity --python <装好依赖的 python> --out ../.local/parity
```

同一组股票用 Python 与 Go 各采集到一个一次性库再逐表比对；规则、退出码与最近一次结果见 [`docs/operations/go-yfinance-parity.md`](../docs/operations/go-yfinance-parity.md) 的「第 3 期采集对照」。

## 影子运行（`ia shadow-run`）

```bash
cd backend
go run ./cmd/ia shadow-run --dump <pg_dump -Fc 文件> --session <交易日> --python <装好依赖的 python>
```

同一份 dump 还原到两个一次性库，Python 与 Go 各跑一次事实任务（可加回测）再比对。构造输入、读报告、抹平规则，以及合并后用真实库 dump 的做法见 [`docs/operations/go-shadow-run.md`](../docs/operations/go-shadow-run.md)。

整个每日任务的对照（`--daily`，含离线种子 `--seed`）见 [`docs/operations/go-daily.md`](../docs/operations/go-daily.md#影子运行)。

## 每日任务：`scheduler`（默认 `127.0.0.1:8795`）与 `ia daily`

同一个流程两个入口：定时器跑 `ia daily run`（参数、stdout 与退出码同 `python -m investment_assistant.daily`），手工触发用 `scheduler` 的 `POST /internal/daily/run`。步骤、锁、开跑前检查、推送与影子运行见 [go-daily](../docs/operations/go-daily.md)；部署模板见 [deploy](../deploy/README.md)，从 Python 版切换见 [go-cutover](../docs/operations/go-cutover.md)。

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
  RS -->|"/internal/plan-context · /internal/active-plans · /internal/plans/{id}"| PF
  PF --> DB[(PostgreSQL)]
  RS --> DB
```

- `portfolio` 写 [OWNERSHIP.md](OWNERSHIP.md) 里归它的账本与计划表；页面的每个写请求一个事务，重复的 `request_id` 回放第一次的结果。写接口先收 `confirmed: false` 返回复述，`confirmed: true` 才写。请求体必须声明为 JSON（`Content-Type: application/json`），否则 400，与 Python 相同；浏览器免预检的跨站请求因此写不进来。
- `research` 的页面接口只读。关注列表与个股页里当天没有存好体检的股票（每日任务之后才加的）现场计算、不入库。

### 工具内部接口（`POST /internal/tools/{name}`）

agent 的工具由拥有数据的服务执行。请求体 `{ctx: {session, cutoff_at, mode, origin, agent_session, known_refs}, args}`；业务拒绝也回 200（`{"error": "代码[: 说明]", "detail"?}`），成功回 `{"data": …}`，数据库不可用回 503，不认识的工具回 404。调用方用 `internal/platform/toolapi`：连不上、超时与非 200 都是 `ErrUnavailable`。工具名、参数名与类型、可用模式由调用方（agent）检查。读工具在只读事务里跑；`research` 的 `ensure_data` 经 marketdata 采集（要几分钟，调用方不设超时），marketdata 不可达按不可用回 503。`save_verdict` 与 `watchlist_remove` 要改几张表（含归 portfolio 的计划表），由 research 一个库事务写完（登记在 `OWNERSHIP.md` 的临时例外）。

## `agent`（默认 `127.0.0.1:8794`）

```bash
cd backend
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://... go run ./cmd/agent
```

对话页、简报页与设置页的后端，外加模型用的工具面，移植自 `api/routes/{briefs,chats,settings}.py`。运行、锁与运行时目录、Pi 目录、冒烟脚本和切换时要改的地方见 [go-agent](../docs/operations/go-agent.md)。与其他服务一样只能绑回环地址、不鉴权、启动要求数据库地址，`GET /internal/healthz` 供自检。

| 接口 | 说明 |
| --- | --- |
| `GET /api/briefs`、`/api/briefs/latest`、`/api/briefs/{session}` | 简报列表与单份简报；正文按固定标题分节 |
| `GET /api/chats`、`/api/chats/{id}`、`/api/chats/{id}/calls` | 对话列表、详情、某次工具调用的参数与结果 |
| `GET /api/settings`、`/api/settings/options` | 当前运行时设置与可选项 |
| `POST /api/chats` | 按当前设置开一个对话；三项设置不全时 `no_runtime_selected` |
| `POST /api/chats/{id}/messages` | 发一条消息，回答以 SSE 返回；前置检查依次是 `no_chat`、`chat_read_only`、`no_run`、`text` 非空、锁（`brief_running` / `chat_running`） |
| `POST /api/chats/{id}/cancel` | 停掉该对话正在跑的一轮 |
| `PUT /api/settings` | 校验后保存三项设置，并把其他运行时的对话置为只读 |

一轮对话全程持有 `pi.lock`：先存提问，边跑边推事件，最后按结束方式（`ok` / `error` / `timeout` / `cancelled`）存回答。点停止、客户端断开、服务收到 SIGINT / SIGTERM 都按取消处理，回答照样入库，Pi 进程组被杀掉。

与 Python 的差别：消息序号与 `.pi/mcp.json` 在拿到锁之后才读写（Python 在之前），同一对话几乎同时发两次时不会互相覆盖。

### 运行时（`internal/agent/runtime`）

移植自 `investment_assistant/runtime/`。

- **同一时刻只有一个会话。** `<运行时目录>/pi.lock` 上的非阻塞 `flock`，与 Python 用同一个文件：运行时目录是 `v3.briefs_dir`（缺省 `$INVESTMENT_ASSISTANT_RUNTIME_BASE/briefs`，再缺省 `.local/v3/briefs`）的父目录，相对路径按仓库根算。
- **Pi**：命令行与环境变量白名单同 `runtime/pi.py`；子进程自成进程组，超时、取消、结束和服务退出时整组杀掉。`INVESTMENT_ASSISTANT_PI_BIN`（默认 `~/.local/bin/pi`）、`INVESTMENT_ASSISTANT_PI_DIR` 与代理变量可以写在仓库根 `.env`。
- **工具面配置**：每轮写 `<workdir>/.pi/mcp.json`（启动 `agent mcp`）和 `<workdir>/.pi/ia.env`（权限 0600，`agent` 自己正在用的数据库地址、助手配置路径和三个服务地址）。取值含单引号、换行或 `${` 时拒绝启动会话（`env_file_unsafe: <变量名>`）。
- **fake**：默认构建里选 `fake` 只有 `done`。要按脚本回放，用 `go build -tags fakescript` 并设 `IA_AGENT_FAKE_SCRIPT=<脚本>`（只用于测试与对照）。

测试用 `testdata/fakepi` 编出的假可执行文件，从不启动真实 Pi。设 `IA_TEST_PYTHON=<解释器>` 时另跑与 Python 的锁互通和运行时目录对照。

与 Python 的差别：Python 把仓库根 `.env` 交给工具面进程，库地址可能与页面服务实际用的不同；Go 传的是自己解析出的值。

### 工具面（`internal/agent/mcp`，`agent mcp`）

```bash
agent mcp --session 2026-11-04 --mode chat --agent-session <编号> --env-file <workdir>/.pi/ia.env
```

stdio 上的换行分隔 JSON-RPC（MCP），移植自 `toolsurface/`：brief 模式 21 个工具、chat 模式 32 个。配置只来自进程环境与 `--env-file`，不读仓库根 `.env`；参数错退出码 2。交易日与数据截止时点在进程启动时固定。`fake` 运行时在 `agent` 进程内走同一个分发器。

```mermaid
flowchart LR
  pi[Pi] -- stdio JSON-RPC --> mcp[agent mcp]
  mcp -- POST /internal/tools --> portfolio
  mcp -- POST /internal/tools --> research
  research -- POST /internal/collect --> marketdata
  mcp -- v3_tool_calls、v3_briefs --> db[(PostgreSQL)]
```

- 先查参数（对象、工具名、模式、多余、缺失、类型，顺序与文字同 `dispatch.py`），再交给拥有数据的服务；`get_concept`（读 `docs/knowledge/concepts/`）与 `save_summary` 在 `agent` 本地做。agent 只写自己的表。
- 每次调用记一行 `v3_tool_calls`（含被拒的），结果按 Python 的 `json.dumps(sort_keys=True, ensure_ascii=False)` 序列化后取 sha256，超过 `tool_result_max_bytes` 只存字节数；记不进去时 `ref` 是 `call:0`，结果照常返回。
- 服务不可达、超时或 503 时信封是 `unavailable`。

与 Python 的差别：返回给模型的 `data` 键按字典序（Python 按构造顺序），值相同；数据库连不上时 `agent mcp` 启动即退出（Python 能启动、每次调用报 `unavailable`）；概念卡的完整校验仍由 Python 的 `knowledge check` 做，Go 只要求展示用到的字段。

### 简报会话（`POST /internal/brief/run`，`agent brief run`）

```
POST /internal/brief/run {"session": "2026-11-04"}
agent brief run --session 2026-11-04
```

移植自 `daily/session.py`：按 research 的 `get_agenda` 逐次起新会话（编号 `brief-{session}-{n}`，工作目录 `<运行时目录>/briefs/{session}/attempt-{n}`），直到议程完成或总预算（`v3.brief_budget_minutes`）用完；重试之间退避 0.5 秒起翻倍、封顶 30 秒；运行时起不来立即停。整个会话持 `brief` 锁。返回 `{attempts, complete, usage, elapsed_seconds, error, agenda}`。

- 接口同步返回；调用方断开即取消会话。锁被占 409 `{"error":"chat_running"}` / `{"error":"brief_running"}`，设置页没选运行时 400 `{"error":"no_runtime_selected"}`。
- 命令行在自己的进程里跑（只要求 `research`、`portfolio` 在运行），打印一行 JSON；议程完成退出 0、未完成 1、参数错 2。
- 草稿、定稿、推送仍由 Python 每日任务做，本期没有调用方。

## Yahoo 取数与 `ia yahoo-compare`

`internal/marketdata/datasource/yahoo` 提供 `DailyBars`、`NextEarnings`、`News`，区间、时区、舍入与过滤规则和 Python 适配器一致；失败可用 `errors.Is` 判为 `ErrEmpty`、`ErrRateLimited`、`ErrNetwork`（超时另是 `ErrTimeout`）。采集经 `internal/marketdata/collect` 调用它。

```bash
cd backend
HTTPS_PROXY=http://127.0.0.1:1082 go run ./cmd/ia yahoo-compare              # 联网，对照 contracts/yahoo
HTTPS_PROXY=http://127.0.0.1:1082 go run ./cmd/ia yahoo-compare --diffs d.csv  # 另存全部差异
HTTPS_PROXY=http://127.0.0.1:1082 go test -tags live ./internal/marketdata/datasource/yahoo/... -v
```

向标准输出打印 Markdown 报告；日线、财报日、资讯、异常任一项不过时退出码非 0。参照目录默认 `<仓库根>/contracts/yahoo`，可用 `--contracts` 覆盖。代理取 `HTTPS_PROXY` / `https_proxy`。日线里 Yahoo 的复权收盘价自身会抖动，所以只有 `adj_close` 按相对容差 5e-6 比较，其余字段逐位相等（用户 2026-12-07 裁决）；**当前闸门结论是通过**，见 [go-yfinance 对照](../docs/operations/go-yfinance-parity.md)。升级 go-yfinance 前必须重跑。

## 一键启动（开发用）

```bash
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/<一次性库> backend/scripts/dev.sh
```

这些服务会写库，所以脚本只认**进程环境里显式给出**的本机 55433 一次性库地址（仓库根 `.env` 里的不算；端口 5432 或别的主机一律拒绝），在编译和启动任何服务之前非零退出。

编译到 `backend/bin/` 后同时起 `gateway`、`marketdata`、`research`、`portfolio`、`agent`、`scheduler`（8790–8795；端口只认进程环境，不读 `.env`）。只起服务，不跑每日任务、不推送。起完做自检：六个健康检查、经 `gateway` 各取 portfolio、research、agent 的一个接口（`/api/account`、`/api/runs`、`/api/settings`）。不需要 Python 在运行。端口被占用、服务起不来或自检失败时返回非零并停掉已起的服务；Ctrl-C 一起退出。定时任务、系统服务与容器的模板见 [deploy](../deploy/README.md)。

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
- **服务之间不互相导入**，只能经 `internal/clients/<对方>`；clients、platform、domain 不导入任何服务。`cmd/` 是装配处，不受此限。
- 服务内部分层（spec §4.1）：`domain` 只依赖标准库、`shopspring/decimal` 与 `domain`；`datasource` 不碰库；`repository` 的内部导入只有本服务 `model`、`domain`、`platform/db`；`handler`、`router`、`mcp` 只被本服务装配包与 `cmd/<服务>` 导入。
- 只有 `internal/marketdata/datasource/yahoo` 能导入 go-yfinance（测试文件与 `cmd/` 也不行）。
- `datasource` 与 `domain` 另按**传递依赖**（`go list -json` 的 `Deps`）检查：经任何中间包到达 `database/sql`、pgx、gorm 都算违规；`datasource` 在模块内只能到达 `platform` 下不碰库的包（不含 `platform/db`）和本服务的 `datasource`。

表归属见 [OWNERSHIP.md](OWNERSHIP.md)：一张表只归一个服务写，跨领域直读须登记。

## 测试

```bash
cd backend
go vet ./... && go test ./...
```

数据库测试只读 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL`（必须是本机 55433 端口的一次性库，起法见 [contracts](../contracts/README.md)），每个测试建一个 `ia_test_<随机>` schema、结束删除；未设该变量时跳过。测试从不使用 `INVESTMENT_ASSISTANT_DATABASE_URL`。默认的 `go test ./...` 不访问外网；联网对照带 `live` 构建标签。
