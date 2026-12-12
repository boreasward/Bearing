# 上手指南

从零在本机跑起来：安装、配置、建库、运行、跑测试。系统是 Go 后端（`backend/`，按领域拆成几个服务）加 React 前端（`frontend/`）；日常运维见 [operations/](operations/)，部署模板见 [deploy](../deploy/README.md)。

## 环境与安装

前置条件：

- 开发机 macOS（本机测试/运行用 `dev.sh` 或 LaunchAgent）；生产环境为 Linux（GCP VM 原生二进制 + PM2 + `systemd` 每日定时器 + PostgreSQL 16，见 [deploy/pm2/README.md](../deploy/pm2/README.md) 与 [deploy/README.md](../deploy/README.md)）
- Go 1.23（`go.mod` 固定 `go 1.23`；命令带 `GOTOOLCHAIN=local`，不让工具链被自动抬高）
- Node.js 22 或更新版本（构建前端并跑前端测试）
- PostgreSQL 17（本机用 Homebrew `postgresql@17`）
- SEC EDGAR 用户标识（`名字 邮箱`）
- 简报会话与页面对话要用 [agy（Antigravity CLI）或 Pi](operations/go-agent.md)（只在真的要跑模型时才需要）

```bash
cd frontend && npm ci && npm run build && cd ..          # 产出 frontend/dist，gateway 托管的就是它；dist 不入库
cd backend && GOTOOLCHAIN=local go build -o bin/ ./cmd/gateway ./cmd/marketdata ./cmd/research ./cmd/portfolio ./cmd/agent ./cmd/scheduler ./cmd/ia && cd ..
```

`backend/bin/` 与 `frontend/dist/` 都不入库。下面的 `ia` 指 `backend/bin/ia`，也可以在 `backend/` 下用 `go run ./cmd/ia …`。

## 配置

### `.env`（仓库根目录，不入库）

各服务与 `ia` 启动时读它（进程环境优先；文件不写回进程环境）。完整的变量表与解析规则见 [backend/README.md](../backend/README.md#配置)，常用的是：

| 变量 | 必需 | 说明 |
| --- | --- | --- |
| `INVESTMENT_ASSISTANT_DATABASE_URL` | 是 | PostgreSQL 连接串；`ia`、`portfolio`、`research`、`agent`、`scheduler` 都读它 |
| `SEC_USER_AGENT` | 是 | `名字 邮箱`；`marketdata` 读它，缺失或不含 `@` 时，走 EDGAR 的采集（申报列表、基本面、行业）会失败 |
| `INVESTMENT_ASSISTANT_CONFIG` | 否 | 配置文件路径，本机为 `config/local.json`，生产 GCP VM 为 `/var/lib/investment-assistant/config/local.json`；不设则读 `/opt/hermes-investment-assistant/config/investment-assistant.json`，文件不存在就全用默认值 |
| `INVESTMENT_ASSISTANT_RUNTIME_BASE` | 否 | 运行时目录：`pi.lock`、简报与草稿在它下面（`briefs/`）、对话工作目录；不设则落在仓库本地 `.local/v3/`；生产 GCP VM 为 `/var/lib/investment-assistant`，macOS 本机为 `~/Library/Application Support/investment-assistant` |
| `INVESTMENT_ASSISTANT_PI_DIR` | 否 | Pi 专用配置目录，生产 GCP VM 为 `/opt/pi-agent`，缺省 `~/.pi-ia` |
| `INVESTMENT_ASSISTANT_AGY_BIN` / `INVESTMENT_ASSISTANT_AGY_HOME` | 否 | Antigravity CLI（`agy`）可执行文件与凭证 `HOME`（缺省 `~/.local/bin/agy` 与进程 `HOME`） |
| `FRED_API_KEY` | 否 | FRED 利差；未配置时事实任务记「未配置」 |
| `DISCORD_WEBHOOK_SIGNALS` | 否 | 每日任务的推送地址；配置文件 `notify.webhooks` 优先 |
| `IA_SERVER_PORT`、`IA_MARKETDATA_ADDR`、`IA_RESEARCH_ADDR`、`IA_PORTFOLIO_ADDR`、`IA_AGENT_ADDR`、`IA_SCHEDULER_ADDR` | 否 | 各服务的端口与回环地址，缺省 8790、8791、8792、8793、8794、8795 |
| `HERMES_DASHBOARD_USER`、`SERVER_PWD` | 否 | `gateway` 的 HTTP Basic 认证；用户名默认 `jianjustin`，密码也可用 `HERMES_DASHBOARD_PASSWORD`（`SERVER_PWD` 优先）；密码为空即无认证 |
| `HERMES_DASHBOARD_HOST`、`HERMES_DASHBOARD_ALLOW_PUBLIC` | 否 | 绑定地址与公网绑定开关；缺省只听 `127.0.0.1` |

### 配置文件（`config/local.json`，示例见 `config/investment-assistant.example.json`）

配置文件里不认识的键一律忽略。当前被读取的段落：

- `v3`：事实任务与体检的参数，全部可选，缺省即 spec 冻结值；每个键的含义与默认值见 [operations/v3-facts.md](operations/v3-facts.md)（`collect_workers`、`sec_workers`、`min_group`、`sector_etfs`、`valid_sessions`、`briefs_dir` 等）。v3.5 新增 `watch_cap`（30，关注名单上限）、`signal_horizons`（`[5, 10, 20]`，信号计分的交易日期限）、`signal_min_sample`（10，样本不足的线）与可选的 `signals`（覆盖信号阈值）；**删除了十五个键**：`top_n`、`pending_cap`、`replay_sessions`、`hold_sessions`、`min_triggers`、`win_hi`、`win_lo`、`max_hold_default`、`trail_atr`、`research_sessions`、`research_entry_atr` 与四个 `rotation_*`，配置文件里还带着它们不会报错（载入时忽略）。
- `workbench`：`risk_pct`（默认 0.01）、`single_cap`（0.25）、`total_cap`（**0.8**，v3.5 起由 0.6 改为 0.8；v3.3 起曾由 1.0 改为 0.6：持仓总市值占总资产的上限；买入计划按风险与单只上限出股数，不再被它压低，超出时标「钱不够」；本机 `config/local.json` 没有设这个键，改默认值即生效，**设了的话上线时要一起改成 0.8**），计算计划股数时的仓位参数。
- `backtest`（v3.6）：回测的参数，全部可选，缺省即 spec 的固定取值（`start`、`fetch_start`、`hold_cap`、`slippage`、`min_sample`、`control_per_year`、`control_stop_atr`、`control_seed`、`max_fetch_failure`、`stale_days`）；每个键的含义与范围见 [operations/v3-facts.md](operations/v3-facts.md)。回测的股票池在 `config/universes/backtest.json`（标普 500 与纳指 100 的今日成分，手动维护）。
- `filings`：`forms`（默认 10-Q、10-K）、`output_dir`；`sec_monitor`、`notify`：库里保留的 SEC 监控与 Discord 发送通道读取，目前没有入口调用。

纳指 100 的成分在 `config/universes/nasdaq100.json`（按仓库根解析，在哪个目录运行都行），v3.5 起只用来采集日线、算市场温度与行业强弱，不再产生候选；关注名单读数据库表 `watchlist_items`。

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

## 建库

迁移文件在 `backend/migrations/`（001–041）。`ia migrate` 按文件名顺序执行未记账的迁移并记入 `schema_migrations`，重复运行不做任何事；它不接受任何参数（没有状态或预演选项）：

```bash
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://... backend/bin/ia migrate
```

输出一行 JSON：`{"applied": […], "count": N}`。新建的空库直接运行即可，一路应用到 041。要看哪些迁移待执行，只读查询 `SELECT filename FROM schema_migrations`，与 `backend/migrations/` 里的文件名对一遍。

**`ia migrate` 在已有 v2 数据的库上会拒绝执行**：033 待执行、且它要删的表里有任何一张存在并且有行时，整个命令退出、一条迁移都不应用，需要设置 `INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES=1` 确认。**033 会删除 v2 的全部业务表**（57 张表，外加 LangGraph 的四张检查点表，有就删），事实表与 `v3_` 表保留；新库跑完整条链没有影响，**已有数据的库在执行前先按 [operations/migrations-and-backup.md](operations/migrations-and-backup.md) 备份**。真实库已执行到 041（记录在[归档](archive/v3/operations/migrations-and-backup.md)）。数据库测试用的一次性库的搭建方法也在那份文档里。

## 运行

先建一个一次性库试用：Go 的写操作直接改 `INVESTMENT_ASSISTANT_DATABASE_URL` 指向的库，`backend/scripts/dev.sh` 因此只认进程环境里显式给出的本机 55433 一次性库地址。

```bash
createdb -h 127.0.0.1 -p 55433 -U test workbench_dev
export INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_dev
backend/bin/ia migrate
psql "$INVESTMENT_ASSISTANT_DATABASE_URL" -f backend/testdata/http/seed.sql      # 可选：灌一份示例数据
backend/scripts/dev.sh        # 编译并一次起 gateway :8790、marketdata :8791、research :8792、portfolio :8793、agent :8794、scheduler :8795，Ctrl-C 全部停下
cd frontend && npm run dev    # 可选：Vite 开发服务器（:5173，/api 代理到 :8790）
```

打开 `http://127.0.0.1:8790`（构建产物）或 `http://127.0.0.1:5173`（开发服务器）。`dev.sh` 只起服务，不跑每日任务，也不推送；**用 `agent` 发对话会启动真实 Pi**。

命令行（都在仓库任意目录运行，`ia` 读仓库根 `.env`）：

```bash
# 事实任务：采集八族数据（经 marketdata），给关注名单与持仓算体检与信号，落一条运行记录和一份草稿；不调模型
ia facts run
ia facts show

# 回测（手动，不进每日任务）：补日线与行业分类（联网、耗时长），再重放信号并汇总
ia facts backtest-fetch [--only-missing]
ia facts backtest-run

# 每日任务：采集、体检与信号、计划复查、简报会话与推送（五件事见 operations/daily-run.md）
ia daily run
ia daily settings show        # 运行时与模型设置（show / options / set）
```

- `facts run` 的参数、退出码、草稿位置见 [operations/v3-facts.md](operations/v3-facts.md)，工具面（`agent mcp`）的运维要求也在那里。
- 回测的两条命令、耗时、退出码、运行报告的读法与什么时候要重跑见 [operations/backtest.md](operations/backtest.md)。
- `daily run` 的退出码、同日重跑与补查、预算与重试、定时安装见 [operations/daily-run.md](operations/daily-run.md)；进程怎么协作见 [go-daily](operations/go-daily.md)。
- 页面（今日操作与简报、账户、行情、计划与持仓、关注、复盘、回测、定时任务、对话，另有设置面板与只读的工具面板）及其 `/api/...` 接口由 `gateway` 托管与转发，接口清单与认证见 [backend/README.md](../backend/README.md)。
- 对话的运行、锁、Pi 目录与真实 Pi 冒烟见 [go-agent](operations/go-agent.md)；生产 GCP VM + PM2 部署见 [deploy/pm2/README.md](../deploy/pm2/README.md)。
- 组件画廊只在开发模式可用：`cd frontend && npm run dev`，再打开 `#_ui`。

## 测试

四套，只在改动收尾时各跑一次，日常只跑与改动相关的测试：

```bash
# 数据库测试读 INVESTMENT_ASSISTANT_TEST_DATABASE_URL（必须是本机 55433 的一次性库，永远不要指向真实库）；未设时跳过
export INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/<一次性库>
cd backend
go vet ./...
go test ./...
go test -tags fakescript ./...      # 带测试用开关的构建（只在这个标签下才有的钩子）
cd ../frontend && npm test && npm run build
```

默认的 `go test ./...` 不访问外网；联网用例带 `live` 构建标签。一次性库怎么起见 [operations/migrations-and-backup.md](operations/migrations-and-backup.md#一次性测试库)。

## 常见问题

- **`ia facts run` 退出码 2「数据库不可用」**：没有设置 `INVESTMENT_ASSISTANT_DATABASE_URL`、数据库连不上，或事实表缺失（`price_bars`、`news_items`、`news_item_tickers`、`filings`、`earnings_dates`、`watchlist_items`、`macro_observations` 缺一张就判不可用）。迁移不会自动执行。
- **`ia facts run` 采集失败**：采集经 `marketdata`，要先起它（`dev.sh` 会起）；连不上时命令会说明。
- **yfinance 偶发空数据**（如 `^VIX`）：记为非致命错误，下一次运行通常恢复；本机走代理访问 Yahoo 时代理掉线也会表现成空数据，先查代理。
- **首页返回 `frontend_not_built`**：没有 `frontend/dist`，先 `cd frontend && npm run build`。
