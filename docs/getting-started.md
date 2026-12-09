# 上手指南

从零在本机跑起来：安装、配置、建库、运行、跑测试。日常运维见 [operations/](operations/)。

## 环境与安装

前置条件：

- macOS（本机服务用 LaunchAgent）
- Python 3.11+（`.venv` 现用 3.11）
- Node.js（构建 `web/` 前端并跑前端测试；Node 26 下不需要额外环境变量，只会打印 localStorage 的实验性警告）
- PostgreSQL（本机用 Homebrew `postgresql@17`）
- SEC EDGAR 用户标识（`名字 邮箱`）

```bash
python3 -m venv .venv
.venv/bin/pip install -r requirements.txt
cd web && npm install && npm run build && cd ..
```

`requirements.txt` 已含 `pytest`。`npm run build` 产出 `web/dist`，外壳服务托管的就是它；`web/dist` 不入库。

## 配置

### `.env`（仓库根目录，不入库）

`facts` 和外壳服务启动时会读取它；`toolsurface` 只在给了 `--env-file` 时读，否则用进程环境；`migrate` 不读 `.env`，连接串要在进程环境里给。代码实际读取的变量：

| 变量 | 必需 | 说明 |
| --- | --- | --- |
| `INVESTMENT_ASSISTANT_DATABASE_URL` | 是 | PostgreSQL 连接串；`facts`、`toolsurface` 和 `python -m investment_assistant.migrate` 都读它 |
| `SEC_USER_AGENT` | 是 | `名字 邮箱`；缺失或不含 `@` 时，走 EDGAR 的采集（申报列表、基本面、行业）会失败 |
| `INVESTMENT_ASSISTANT_CONFIG` | 否 | 配置文件路径，本机为 `config/local.json`；不设则读 `/opt/hermes-investment-assistant/config/investment-assistant.json`，文件不存在就全用默认值 |
| `INVESTMENT_ASSISTANT_RUNTIME_BASE` | 否 | 草稿目录的上级：草稿落在 `<此目录>/briefs/`；不设则落在仓库本地 `.local/v3/briefs/`；本机为 `~/Library/Application Support/investment-assistant` |
| `FRED_API_KEY` | 否 | FRED 利差；未配置时事实任务记「未配置」 |
| `INVESTMENT_ASSISTANT_DB_POOL_MAX` | 否 | 连接池上限，默认 8 |
| `HERMES_DASHBOARD_PORT` | 否 | 外壳服务端口，默认 `8787` |
| `HERMES_DASHBOARD_USER`、`SERVER_PWD` | 否 | 外壳服务的 HTTP Basic 认证；用户名默认 `jianjustin`，密码也可用 `HERMES_DASHBOARD_PASSWORD`（`SERVER_PWD` 优先）；密码为空即无认证 |
| `HERMES_DASHBOARD_HOST`、`HERMES_DASHBOARD_ALLOW_PUBLIC` | 否 | 绑定地址与公网绑定开关；经 `start.command` 启动时地址被强制为 `127.0.0.1` |

### 配置文件（`config/local.json`，示例见 `config/investment-assistant.example.json`）

配置文件里不认识的键一律忽略。当前被读取的段落：

- `v3`：事实任务与体检的参数，全部可选，缺省即 spec 冻结值；每个键的含义与默认值见 [operations/v3-facts.md](operations/v3-facts.md)（`collect_workers`、`sec_workers`、`min_group`、`sector_etfs`、`valid_sessions`、`briefs_dir` 等）。v3.5 新增 `watch_cap`（30，关注名单上限）、`signal_horizons`（`[5, 10, 20]`，信号计分的交易日期限）、`signal_min_sample`（10，样本不足的线）与可选的 `signals`（覆盖信号阈值）；**删除了十五个键**：`top_n`、`pending_cap`、`replay_sessions`、`hold_sessions`、`min_triggers`、`win_hi`、`win_lo`、`max_hold_default`、`trail_atr`、`research_sessions`、`research_entry_atr` 与四个 `rotation_*`，配置文件里还带着它们不会报错（载入时忽略）。
- `workbench`：`risk_pct`（默认 0.01）、`single_cap`（0.25）、`total_cap`（**0.8**，v3.5 起由 0.6 改为 0.8；v3.3 起曾由 1.0 改为 0.6：持仓总市值占总资产的上限；买入计划按风险与单只上限出股数，不再被它压低，超出时标「钱不够」；本机 `config/local.json` 没有设这个键，改默认值即生效，**设了的话上线时要一起改成 0.8**），计算计划股数时的仓位参数。
- `backtest`（v3.6）：回测的参数，全部可选，缺省即 spec 的固定取值（`start`、`fetch_start`、`hold_cap`、`slippage`、`min_sample`、`control_per_year`、`control_stop_atr`、`control_seed`、`max_fetch_failure`、`stale_days`）；每个键的含义与范围见 [operations/v3-facts.md](operations/v3-facts.md)。回测的股票池在 `config/universes/backtest.json`（标普 500 与纳指 100 的今日成分，手动维护）。
- `filings`：`forms`（默认 10-Q、10-K）、`output_dir`；`sec_monitor`、`notify`：库里保留的 SEC 监控与 Discord 发送通道读取，目前没有入口调用。

纳指 100 的成分在 `config/universes/nasdaq100.json`（相对运行目录，请在仓库根目录运行命令），v3.5 起只用来采集日线、算市场温度与行业强弱，不再产生候选；关注名单读数据库表 `watchlist_items`。

### 关注名单

v3.5 起关注名单是用户自己维护的选股范围：至多 30 只（`v3.watch_cap`），每只记代码、行业（`industry`，自由文字，如「半导体设备」）、在供应链上的位置（`chain_note`，一句话）与关注理由（`thesis`）。`facts` 每次运行读 `watchlist_items`，`status = 'active'` 且代码是合法美股的行组成「股票池」，股票池与持仓、有效计划的股票一起：

- **采集**：每日八族里，除指数成分与宏观两族（目标固定）外，其余六族的采集目标都包含它们；日线、财报日、行业归类三族另外并入 `nasdaq100.json` 的全部成分与基准、行业 ETF（只为市场温度与行业强弱）。
- **体检**：名单上每只股票和每只持仓每天各算一份体检与信号，见 [operations/daily-run.md](operations/daily-run.md)；页面「关注」页（`#watch`）显示一览与单只股票的体检。

`tags` 列（`core`、`sector:<ETF>`）是 v3.1 的遗留，仍然被读取并校验（核心池最多 15 只、股票池总数不超过 100），但不再决定任何结论；标签或数量超限时，`facts` 当作没有股票池继续运行，不报错。

**增删关注名单走对话工具**：对话里有 `watchlist_add` / `watchlist_remove` 两个工具（先复述、确认后才写；加入时带行业与供应链位置，第 31 只被拒绝；移出时有持仓不许移出、有待入场计划就一并作废），读名单与体检用 `get_watchlist`、`get_checkup`；除此之外没有别的命令能改它。加入的流程是：你在对话里说一个行业，agent 列出候选并说明各自的位置与理由（**候选来自模型自己的知识，可能过时**），你确认之后才写入。要直接写 SQL 时，表的必填列只有 `ticker`（唯一），`status` 默认 `active`，`tags` 默认空：

```sql
-- 加入关注
INSERT INTO watchlist_items (ticker) VALUES ('AAPL');

-- 归档（status 取 active / paused / archived；非 active 的行不进股票池）；表上没有触发器，updated_at 要自己写
UPDATE watchlist_items SET status = 'archived', updated_at = now() WHERE ticker = 'AAPL';

-- 彻底删除
DELETE FROM watchlist_items WHERE ticker = 'AAPL';
```

v2 的写入实现（`upsert_watchlist_item`、`delete_watchlist_item`）曾随旧系统删除，v3.1 用新的对话工具补回了这个写入口。

## 建库

迁移文件在 `migrations/`（001–041），`migrate` 入口按文件名顺序执行未执行过的迁移，并记入 `schema_migrations`，重复运行不做任何事：

```bash
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://... .venv/bin/python -m investment_assistant.migrate
```

输出一行 JSON：`{"applied": [...], "count": N}`。新建的空库直接运行上面这条即可，一路应用到 041。**`migrate` 没有状态或预演（dry-run）选项，也不解析命令行参数：任何调用（包括 `--status`）都会应用待执行的迁移。要看哪些迁移待执行，只读查询 `SELECT filename FROM schema_migrations`，与 `migrations/` 里的文件名对一遍。** **真实库已执行到 041（039 于 2026-11-19、040 与 041 于 2026-11-20 经用户授权执行，记录见 [039](archive/v3/operations/migrations-and-backup.md#039-与-v332-上线五步前四步已执行第五步观察中)、[040](archive/v3/operations/migrations-and-backup.md#040-与-v35-上线第-1-3-步已执行第-4-步待定时任务完成) 与 [041](archive/v3/operations/migrations-and-backup.md#041-与-v36-上线第-1-5-步已执行第-6-步待观察)；041 是误用 `--status` 时先于备份执行的，记录里写明）。今后对真实库的迁移仍须先备份、并取得用户单独授权，不要直接执行上面这条。**

**`migrate` 在已有 v2 数据的库上会拒绝执行**：033 待执行、且它要删的表里有任何一张存在并且有行时，整个 `migrate` 退出、一条迁移都不应用，需要设置 `INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES=1` 确认；见 [operations/migrations-and-backup.md](operations/migrations-and-backup.md)。

**033 会删除 v2 的全部业务表**（账户、成交、计划、复盘、Agent 连接等 57 张表，外加 LangGraph 的四张检查点表，有就删），事实表与 `v3_` 表保留。新库跑完整条链没有影响；**已有数据的库在执行前先读 [operations/migrations-and-backup.md](operations/migrations-and-backup.md)**，按其中的步骤先备份。数据库测试用的一次性库的搭建方法也在那里。

## 运行

在仓库根目录：

```bash
# 事实任务：采集八族数据，给关注名单与持仓算体检与信号，落一条运行记录和一份草稿；不调模型
.venv/bin/python -m investment_assistant.facts run
.venv/bin/python -m investment_assistant.facts show

# MCP 工具面：一个进程服务一个交易日、一种模式（brief / chat），stdio JSON-RPC
.venv/bin/python -m investment_assistant.toolsurface --session 2026-11-05 --mode brief --agent-session <会话编号> --env-file .env

# 回测（v3.6，手动，不进每日任务；要先执行迁移 041，真实库已执行）：补日线与行业分类，再重放信号并汇总
# 输出重定向到文件时进度行是块缓冲的，要看进度用 `.venv/bin/python -u -m ...` 运行
.venv/bin/python -m investment_assistant.facts backtest-fetch [--only-missing]
.venv/bin/python -m investment_assistant.facts backtest-run

# 每日任务：采集、体检与信号、计划复查、简报会话与推送（五件事见 operations/daily-run.md）
.venv/bin/python -m investment_assistant.daily run
.venv/bin/python -m investment_assistant.daily settings show    # 运行时与模型设置（show / options / set）

# 外壳服务：托管前端页面与页面接口
./start.command
```

- `facts run` 的参数、退出码、草稿位置与实测耗时见 [operations/v3-facts.md](operations/v3-facts.md)；`toolsurface` 的两条运维要求也在那里，Pi 客户端的接法见 [operations/pi-unattended.md](archive/v3/operations/pi-unattended.md)。
- 回测的两条命令、耗时、退出码、运行报告的读法与什么时候要重跑见 [operations/backtest.md](operations/backtest.md)。
- `daily run` 的退出码、同日重跑与补查、预算与重试、LaunchAgent 的安装见 [operations/daily-run.md](operations/daily-run.md)。
- `start.command` 启动的服务托管页面（今日操作与简报、账户、行情、计划与持仓、关注、复盘、回测、定时任务、对话，另有设置面板与只读的工具面板）及其 `/api/...` 接口；接口清单与认证见 [operations/local-service.md](archive/v3/operations/local-service.md)。打开 `http://127.0.0.1:8787`。
- 组件画廊只在开发模式可用：`cd web && npm run dev`，再打开 `#_ui`。

## 测试

三套，只在改动收尾时各跑一次，日常只跑与改动相关的测试文件：

```bash
# 1. 后端离线回归：去掉数据库环境变量，数据库测试自动跳过
env -u INVESTMENT_ASSISTANT_DATABASE_URL -u INVESTMENT_ASSISTANT_TEST_DATABASE_URL .venv/bin/python -m pytest -q

# 2. 后端一次性库回归：数据库测试在独立 schema 里建表、结束后删除
INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test \
  env -u INVESTMENT_ASSISTANT_DATABASE_URL .venv/bin/python -m pytest -q

# 3. 前端
cd web && npm test && npm run build
```

`INVESTMENT_ASSISTANT_TEST_DATABASE_URL` **必须指向一次性库，永远不要指向真实库**；搭建方法见 [operations/migrations-and-backup.md](archive/v3/operations/migrations-and-backup.md#一次性测试库)。

## Go 与 React（v4 迁移中）

只在开发 v4 时需要；日常使用仍是上面的 Python 与 `web/`。细节见 [backend](../backend/README.md) 与 [frontend](../frontend/README.md)。

安装：

- Go 1.23（`go.mod` 固定 `go 1.23`；命令带 `GOTOOLCHAIN=local`，不让工具链被自动抬高）
- Node.js 22 或更新版本

```bash
cd frontend && npm ci && npm run build && cd ..
cd backend && GOTOOLCHAIN=local go build ./... && cd ..
```

运行（在仓库内任意目录读仓库根的 `.env`，变量表见 backend 的说明）：

```bash
cd backend && go run ./cmd/ia migrate        # 与 python -m investment_assistant.migrate 共用账本
backend/scripts/dev.sh                       # gateway :8790、marketdata :8791、research :8792、portfolio :8793、agent :8794、scheduler :8795
cd frontend && npm run dev                   # 可选：Vite 开发服务器（:5173，/api 代理到 :8790）
```

打开 `http://127.0.0.1:8790`（构建产物）或 `http://127.0.0.1:5173`（开发服务器）。页面的接口全部走 Go（简报、对话与设置在 `agent`），不需要 Python 在运行。`dev.sh` 要求进程环境里显式给出本机 55433 的一次性库地址（见下）。对话的运行、锁、Pi 目录与真实 Pi 冒烟见 [go-agent](operations/go-agent.md)；**用 `agent` 发对话会启动真实 Pi**。每日任务的 Go 版（`ia daily run`、`scheduler`）见 [go-daily](operations/go-daily.md)，**`dev.sh` 只起服务，不会跑它**；部署模板见 [deploy](../deploy/README.md)，从 Python 版切换的步骤见 [go-cutover](operations/go-cutover.md)。

**Go 的写操作直接改 `INVESTMENT_ASSISTANT_DATABASE_URL` 指向的库**，试用时请指向一次性库：

```bash
createdb -h 127.0.0.1 -p 55433 -U test workbench_dev
python -m scripts.contracts.seed_disposable --database-url postgresql://test@127.0.0.1:55433/workbench_dev
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_dev backend/scripts/dev.sh
```

测试：

```bash
cd backend && go vet ./... && go test ./...  # 数据库测试读 INVESTMENT_ASSISTANT_TEST_DATABASE_URL，未设时跳过
cd frontend && npm test && npm run build
.venv/bin/python -m pytest -q scripts/contracts   # 导出脚本自带的测试，不在默认测试路径里
```

联网的 go-yfinance 对照不在 `go test ./...` 里，怎么跑见 [对照记录](operations/go-yfinance-parity.md)。

## 常见问题

- **`facts` 退出码 2「数据库不可用」**：没有设置 `INVESTMENT_ASSISTANT_DATABASE_URL`、数据库连不上，或事实表缺失（`price_bars`、`news_items`、`news_item_tickers`、`filings`、`earnings_dates`、`watchlist_items`、`macro_observations` 缺一张就判不可用）。迁移不会自动执行。
- **yfinance 偶发空数据**（如 `^VIX`）：记为非致命错误，下一次运行通常恢复。
- **首页返回 `frontend_not_built`**：没有 `web/dist`，先 `cd web && npm run build`。
