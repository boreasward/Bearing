# 架构设计：迁移到 Go + React 第 3 期——采集与事实任务

> 输入：`input.md`、`01-prd.md`（AC-1 ~ AC-43）、迁移设计 `docs/specs/2026-12-05-go-react-migration-design.md`（§4.1、§6、§7、§11、§12）、第 0 期成果（`backend/`、`contracts/`、`docs/operations/go-yfinance-parity.md`）与 Python 现状（`investment_assistant/data`、`derivation`、`analysis`、`execution`、`facts`）。
> 本文只写设计和拆分，不改代码。任务清单见同目录的 `tasks.json`。

## 1. 设计概述

第 3 期把**数据采集、分析计算、事实任务与回测**按 spec §11 的服务边界搬到 Go。整体思路是"Python 怎么分层，Go 就怎么分层"，每一层都有对照手段：

| 层 | Python | Go 位置 | 对照手段 |
| --- | --- | --- | --- |
| 抓取策略 | `core/http.py`、`data/fetch_policy.py`、`data/http.py` | `internal/platform/httpx` | 离线假服务器测试，预期值取自 Python 测试 |
| 数据源（只取数、不碰库） | `data/sources/*`、`data/sec/*`、各适配器的 fetch / normalize | `internal/marketdata/datasource/{yahoo,sec,fred,nasdaq,universe}` | 录好的夹具 + Python 导出的预期产出（`contracts/golden/adapters/`） |
| 写库 | `data/repo.py` | `internal/marketdata/{model,repository}` | 一次性库，逐表比对 |
| 采集编排 | `data/registry.py`、`data/tally.py`、`data/collect.py`、`facts/collect.py` | `internal/marketdata/collect` | 假适配器测试 + 采集对照工具 |
| 内部接口 | （Python 在进程内调用） | `internal/marketdata/handler` + `internal/clients/marketdata` | 假服务测试 + 起 8891 联调 |
| 纯计算 | `data/calendar.py`、`derivation/indicators`、`analysis/*` | `internal/domain/{calendar,indicators,signals,checkup,swings,regime,rules,backtest}` | 金样 `contracts/golden/<包>/` |
| 执行侧纯函数（临时副本） | `execution/*`（第 1+2 期正在移植） | `internal/domain/backtest/execport` | 移植 Python 单测 + 影子运行 |
| 事实与回测仓储 | `facts/repo.py`、`checkup_repo.py`、`plan_repo.py`、`backtest_repo.py` | `internal/research/{model,repository}` | 一次性库测试 |
| 事实任务与回测编排 | `facts/job.py` 及其调用的 `facts/*` | `internal/research/facts`、`internal/research/backtest` | 影子运行工具（逐项零差异） |
| 命令 | `python -m investment_assistant.facts` | `ia facts run / show / backtest-fetch / backtest-run` | 参数、输出、退出码测试 |
| 对照工具 | — | `ia collect-parity`、`ia shadow-run` + `scripts/shadow/*.py` | 自带反例 |

```mermaid
flowchart LR
  subgraph cmd
    IA["cmd/ia<br/>facts · collect-parity · shadow-run"]
    MDC["cmd/marketdata<br/>:8891"]
  end
  subgraph research["internal/research（计算侧）"]
    RF["facts/ 事实任务编排"]
    RB["backtest/ 回测编排"]
    RR["repository/ + model/"]
  end
  subgraph marketdata["internal/marketdata"]
    H["handler/ POST /internal/*"]
    C["collect/ 注册表·适配器·Tally·锁"]
    DS["datasource/ yahoo·sec·fred·nasdaq·universe"]
    MR["repository/ + model/"]
  end
  CL["internal/clients/marketdata"]
  D["internal/domain 分析侧<br/>+ backtest/execport"]
  P["internal/platform<br/>httpx · config · db"]
  IA --> RF & RB
  RF & RB --> CL
  CL -. "HTTP 127.0.0.1:8891" .-> H
  MDC --> H --> C --> DS & MR
  RF & RB --> RR & D
  C --> D
  DS --> P
  MR & RR --> PG[(PostgreSQL 一次性库)]
  DS --> NET["Yahoo · SEC · FRED · Nasdaq"]
```

### 1.1 关键数据流：`ia facts run`

与 `facts/job.py::run_facts` 一一对应，事务边界保持一致：

```mermaid
sequenceDiagram
  participant CLI as ia facts run
  participant J as research/facts.Run
  participant MD as marketdata（经 clients）
  participant DB as PostgreSQL
  CLI->>J: Run(now, trigger, collect)
  J->>DB: 只读事务：迁移 040 是否已记账
  alt 未执行 040
    J->>DB: 写错误运行 + 错误简报（退出码 1）
  end
  opt collect
    J->>DB: 只读：target facts（关注池 ∪ 持仓 ∪ 有效计划）
    J->>MD: POST /internal/collect（DAILY_FAMILIES, scope=daily）
    MD->>DB: 每族一次 run_adapter + 一行 data_fetch_runs
    MD-->>J: 每族的拉取记录行（用于覆盖率）
  end
  J->>DB: 只读：load_inputs（日线、行业、宏观，cutoff=now）
  J->>J: compute：SPY/QQQ 前置检查 → market_view、industry_strength
  alt 基准缺失
    J->>DB: 写错误运行 + 错误简报（退出码 1）
  end
  J->>DB: 写事务：review_plans → checkups.build → record_signals → fill_returns
  opt collect 且有未结的买入信号
    J->>MD: POST /internal/collect（EXTRA_FAMILIES, scope=screen_new_members, explicit）
  end
  J->>J: coverage → brief_view → render_brief(final=false)
  J->>DB: 写事务：v3_runs + v3_checkups
  J->>CLI: 写 briefs_dir/{session}.draft.md，打印结果 JSON
```

## 2. 涉及的模块与文件

### 2.1 第 0 期遗留（最先做）

| 文件 | 改动 |
| --- | --- |
| `internal/marketdata/datasource/yahoo/yahoo.go`、`source.go`、新增测试 | ① 分辨 adjclose 本身为空：go-yfinance 的 `chartBarAt` 会把空 adjclose 填成 close，封装改为能拿到原始 adjclose 是否为 null（优先用 go-yfinance 现有能力，如 `KeepNA` 或原始 chart 响应；不改 vendor），为空就记进跳过日期；③ `liveSource` 按代码缓存 `*ticker.Ticker`（`sync.Map` + `singleflight` 式创建），或全进程共用一个 AuthManager，保证 cookie / crumb 只取一次、并发不互相覆盖；`Client.Close` 时统一关闭 |
| `internal/marketdata/datasource/yahoo/stress_test.go`（`//go:build live`） | 低并发压测：代码数、并发数、总耗时、成功 / 失败 / 429 次数，结果写入对照文档 |
| `internal/archtest/archtest.go`、`archtest_test.go` | ② 增加传递依赖检查：读 `go list -deps -json` 的 `Deps` 字段（`Package` 结构加 `Deps []string`），对 `internal/marketdata/datasource/**` 与 `internal/domain/**` 按传递依赖判定。`datasource`：模块内依赖只许 `internal/platform/**` 中不碰库的包（明确排除 `platform/db` 及其子包），传递依赖中不得有 `database/sql`、`github.com/jackc/pgx`、`gorm.io`；`domain`：传递依赖中不得有 `gorm.io`、`database/sql`、pgx。反例用合成 `Package`（经中间包间接导入）测试 |
| `docs/operations/go-yfinance-parity.md` | 「已知差异与处理」加 adjclose 为空一条；新增「批量采集前的低并发压测」小节 |

### 2.2 抓取策略 `internal/platform/httpx`（新包，本运行负责）

对齐 `core/http.py`：

- `Policy{ConnectTimeout, TotalTimeout, Backoff []time.Duration, RetryStatuses, RetryAfterCap}`，默认值逐个照抄 Python（`CONNECT_TIMEOUT_S=10`、`TOTAL_TIMEOUT_S=30`、`RETRY_BACKOFF_S=(2,8)`、`RETRY_STATUSES={429,500,502,503,504}`、`RETRY_AFTER_CAP_S`）；`Once` 对应 Python 的 `ONCE`（不重试）。
- `Kind` 取 Python 的 `ERROR_KINDS`：`timeout`、`network`、`http_5xx`、`http_429`、`http_4xx`、`empty`、`parse`、`other`；`RETRYABLE_KINDS` 同 Python。PRD 里说的"429 映射为 rate_limit 类错误"在 httpx 层就是 `http_429`（`data_fetch_runs` 里记的就是这个词）；Yahoo 封装对外仍是 `ErrRateLimited`，由适配器映射到 `http_429`。
- `FetchError{Kind, Status, Message, Attempts []Attempt, Target, ElapsedMS}`、`Fetched[T]{Value, Attempts, ElapsedMS}`。
- `Fetch[T](ctx, target, fn, policy, sleep)`：与 Python `fetch()` 相同的重试判定、`Retry-After` 解析与上限、消息格式（经 `Redact`），`sleep` 可注入（测试零等待）。
- `Client(policy)`：标准库 `http.Client`，连接超时与总超时、代理读 `HTTPS_PROXY` / `https_proxy` / `HTTP_PROXY`（`http.ProxyFromEnvironment`），响应体读取受总时限约束（对应 `_read_body`）。
- `GetJSON`：对应 `data/http.py::get_json`。
- `ClassifyError(err) (Kind, status)`：对应 `classify_exception`；`SanitizeReason`：对应 `core/redact.py::sanitize_reason`（`data_fetch_runs` 的错误文本要逐字一致）。
- 抓取记录（`Attempt`：序号、种类、状态、耗时）按 Python 的字典键序列化，供 `Tally` 写进 `data_fetch_runs.detail`。

### 2.3 配置（共享包，只追加）

新增文件 `internal/platform/config/assistant.go`（不改 `config.go` 的已有内容）：

- `LoadAssistant(path string) (Assistant, error)`：读 `config/investment-assistant.json`（路径解析与 Python `runtime_paths.DEFAULT_CONFIG_PATH` / `_resolve_config_path` 一致），结构 `V3`（`collect_workers`、`sec_workers`、`sector_etfs`、`briefs_dir`、`valid_sessions`、`signal_horizons`、`signal_min_sample`、`signals` 覆盖等）、`Backtest`、`Workbench`（`risk_pct`、`single_cap`、`total_cap`），校验规则照抄 `_validate_v3` / `_validate_backtest` / `_validate_workbench`；未知键忽略。
- `BriefsDir(a Assistant) string`：`v3.briefs_dir` → `$INVESTMENT_ASSISTANT_RUNTIME_BASE/briefs` → `.local/v3/briefs`。
- 追加环境变量：`FRED_API_KEY`、`SEC_USER_AGENT`（名字与 Python 相同，不提供默认值，不写进任何文件）。研究侧不新增监听地址（本期 research 不起 HTTP）。

### 2.4 `marketdata` 服务

```text
internal/marketdata/
  server.go                    （已有）挂上 handler 路由；New(cfg, deps)
  handler/collect.go           POST /internal/collect、/internal/backtest/bars、/internal/backtest/sectors
  collect/                     采集编排（服务层）
    registry.go                Adapter、ADAPTERS 顺序、Get、RunAdapter（workers、主备源、整族失败）
    tally.go                   对应 data/tally.py：Tally.Record / Skip / Row
    locks.go                   pg_advisory_lock(hashtext('data_family:<id>'))，与 Python 互斥
    daily.go                   CollectDaily / CollectExtra、DAILY_FAMILIES、EXTRA_FAMILIES、worker 配置
    targets.go                 对应 adapter_support.targets：按 TargetFacts / explicit / universe 解析目标
    adapter_bars.go …          9 个适配器各一个文件：把 datasource 的取数与 repository 的写入接起来
  datasource/
    yahoo/                     （已有）DailyBars / NextEarnings / News
    sec/                       EDGAR：company_tickers、submissions（申报目录）、companyfacts（财务）、SIC、原文下载
    fred/                      FRED 观测值
    nasdaq/                    财报日备源
    universe/                  读 config/universes/*.json（无网络）
  model/                       price_bars、news_items、news_item_tickers、earnings_dates、filings、macro_observations、
                               sector_classifications、us_research_observations、us_research_collection_state、data_fetch_runs
  repository/                  对应 data/repo.py 的写入与适配器需要的读取
  collectparity/               采集对照：读两个一次性库按规则比对
```

要点：

1. **datasource 不碰库**（archtest 守护）。Python 适配器里 fetch + normalize 的部分放 `datasource/*`，store 放 `repository`，`collect/adapter_*.go` 负责把二者按 Python 的 `Adapter` 定义接起来（`id`、`table`、`sources`、`fallback_kinds`、`per_ticker`、`lock`、`lagging`、`latest`）。
2. **写入规则逐条照抄 `data/repo.py`**：`store_bars` 的 revision 追加与"值没变不写"（含 Python 已有的 `ADJ_CLOSE_TOLERANCE` 比较——这是 Python 自己的去重常量，原样移植，不是新容差）、`store_news` 的哈希去重、`store_earnings`、`store_macro`、`insert_sector_classification`（只在答案变化时追加）、`store_observation_rows`、`store_filing_texts`、`insert_fetch_run` 的全部列。价格一律 `decimal.Decimal`，`NUMERIC(18,6)` 量化方式同 Python。
3. **拆股前一晚改口径**：`adapter_bars.go` 移植 `bars.py` 的 `basis_change` 与 `_older_bars_in_the_new_basis`（发现口径变化时补取更早区间、按新口径写入），离线夹具覆盖。
4. **采集注册表**：`ADAPTERS` 顺序 = `bars, news, sec_filings, earnings, fred, universe, fundamentals, sec_text, sector`；`DAILY_FAMILIES = universe, bars, earnings, sector, fred, news, sec_filings, fundamentals`；`EXTRA_FAMILIES = news, sec_filings, fundamentals`；Yahoo 系列（bars、news、earnings）用 `v3.collect_workers`，SEC 系列（sec_filings、fundamentals、sector）用 `v3.sec_workers`，其余 1；`FEATURES = {backup_sources: true}`；sec_filings 的整族失败目标是 `COMPANY_TICKERS_TARGET`。`RunAdapter` 并发时**按输入顺序记账**（与 `executor.map` 相同），整族失败后已提交的结果不记。
5. **缺凭据**：`fred` 无 `FRED_API_KEY` 时与 Python 一样每个目标记 `FetchError('FRED_API_KEY 未配置', other)` 并 `skip`，不发请求；SEC 系列无 `SEC_USER_AGENT` 时按 Python 现有行为（`edgar.py` / `fundamentals.py` 读空串后的失败路径）返回同样的错误种类与文本，不写数据。
6. **family 锁**：与 Python 共用 `data_family:<id>` 键与 `hashtext`，所以同一个库上 Python 与 Go 的采集互斥；锁在一条专用连接上按序获取、逆序释放，释放失败就丢弃连接（照抄 `family_locks` 的 I01 规则）。

### 2.5 内部接口与客户端

`internal/clients/marketdata`（本运行负责）：

```go
type TargetFacts struct {
    Pool, Holdings, PaperHoldings, ActiveChains, SectorETFs []string
}
type CollectRequest struct {
    Families []string    `json:"families"`          // 按给定顺序执行
    Scope    string      `json:"scope"`             // daily | screen_new_members
    Trigger  string      `json:"trigger"`           // scheduled | manual_batch
    RunID    string      `json:"run_id"`
    Session  string      `json:"session"`           // YYYY-MM-DD
    Now      time.Time   `json:"now"`               // 采集的 cutoff 与 fetched_at
    Facts    *TargetFacts `json:"facts,omitempty"`  // daily 用
    Explicit []string    `json:"explicit,omitempty"` // screen_new_members 用
}
type FetchRun map[string]any // 一行 data_fetch_runs（与 Python tally.row 同键），含写库后的 id
type CollectResponse struct {
    Rows        []FetchRun     `json:"rows"`         // 每族一行，顺序同 Families
    WriteStatus map[string]any `json:"write_status"` // write_runs 的 {written, error}
}
type BarsRequest  struct{ Ticker, Start, End string }               // 回测补日线：只取数不写库
type BarsResponse struct{ Bars []Bar; Skipped []string }
type SectorsRequest  struct{ Tickers []string; Now time.Time }      // 回测补行业：marketdata 写 sector_classifications
type SectorsResponse struct{ Added []string; Failed map[string]string }

type Client interface {
    Collect(ctx context.Context, req CollectRequest) (CollectResponse, error)
    BacktestBars(ctx context.Context, req BarsRequest) (BarsResponse, error)
    BacktestSectors(ctx context.Context, req SectorsRequest) (SectorsResponse, error)
}
func New(baseURL string, httpClient *http.Client) Client
```

- 接口只监听回环地址（沿用第 0 期 `httpserver` 的检查），不鉴权；`cmd/marketdata` 打开数据库（`INVESTMENT_ASSISTANT_DATABASE_URL`）后注入 `collect` 依赖。
- 错误体统一 `{"error": "<种类>", "message": "…"}`；`503 database_unavailable` 对应 Python 的 `Unavailable`（客户端映射为 `ErrUnavailable`，`ia facts run` 退出码 2）。
- `research` 只经此客户端触发采集与回测取数，**不导入 `internal/marketdata`**（archtest 的 isolation 规则守护）。
- marketdata 不可达（连接被拒、超时）时，`research/facts` 按"整次采集失败"处理：为每个请求的系列合成一行失败记录（不写 `data_fetch_runs`，那是 marketdata 的表），覆盖率与简报照常体现失败，运行继续用库里已有数据计算。这是 Go 特有情形，Python 没有对应路径，写进 `backend/README.md`。

### 2.6 分析侧纯函数 `internal/domain/*`

| Go 包 | Python 来源 | 数值类型 |
| --- | --- | --- |
| `calendar` | `data/calendar.py`（休市表、`is_trading_day`、`add_trading_days`、`trading_days_between`、`last_completed_trading_day`）、`bars.latest_closed_session` | 日期 |
| `indicators` | `derivation/indicators/_price_math.py`、`price.py`、`breadth.py`、`screen_metrics.py`、`registry.agent_tool_indicators`、`fiscal.py` | Python 是 float 的用 `float64`，是 Decimal 的用 `decimal.Decimal`，逐函数照抄 |
| `swings` | `analysis/swings.py` | Decimal |
| `signals` | `analysis/signals.py`（`SignalParams`、`signals_on`、`signals_at`、`trend_label`、`BUY_KINDS`、`HOLD_KINDS`、文案表） | Decimal |
| `checkup` | `analysis/checkup.py`、`analysis/background.py`（PE、同比增长） | Decimal |
| `regime` | `analysis/regime.py`（`label`、`snapshot`） | float / Decimal 照抄 |
| `rules` | `analysis/rules.py`（`precondition`、`evaluate`、`earnings_session`、`filing_session`） | float 照抄 |
| `backtest` | `analysis/backtest.py`、`analysis/backtest_stats.py` | Decimal |
| `backtest/execport` | 见 §2.7 | Decimal |

约定：

- 纯函数：不读库、不联网、不读时钟（时间一律参数传入），只依赖标准库、`shopspring/decimal` 与 `domain` 内部（archtest 守护，含传递依赖）。
- 输入的日线用统一结构 `indicators.Bar{ID int64; Date time.Time; Open, High, Low, Close, AdjClose decimal.Decimal; Volume int64; SplitFactor decimal.Decimal}`（放 `domain/calendar` 之外的最底层包 `indicators`，其余包导入它）。
- **舍入以 Python 为准**：`Decimal.quantize` 默认 `ROUND_HALF_EVEN`，`cent()` 等显式 `ROUND_HALF_UP` 的照抄；`decimal.Decimal` 的 `Round` 是半进位远离零，需要按场景写 `quantizeHalfEven` / `quantizeHalfUp` 两个辅助函数（放 `indicators/decimalx.go`，其他 domain 包导入），金样能抓出用错的情况。
- float 计算保持 Python 的运算顺序（`sum` 从左到右、先除后乘等），以便尽量逐位一致；比较按相对误差 1e-9。

### 2.7 执行侧纯函数的临时副本 `internal/domain/backtest/execport`

事实任务与回测会调用 `execution/` 的函数（`positions.build`、`plan_levels.{cent,validity,size,earnings_flags,rule_levels}`、`targets.{signal_levels,adopted_targets}`、`basis.{bars_as_of,factor_after,price_as_of}`、`plan_line.*`、`account.{ledger,reconcile,sizing_snapshot}`、`retrospect.hypothetical`）。这些归第 1+2 期的 `domain/{plan,account,basis,targets,retrospect}`，本运行不能碰。按 spec §12.2 第 4 条的对称做法：**本运行在自己的目录里写一份副本**。

- 放在 `internal/domain/backtest/execport`：严格落在本运行负责的 `domain/backtest/**` 之内；`domain/backtest` 自己要用它（纯函数只能导入 `domain`），`research/facts` 也导入它。
- 包注释写明"第 3 期临时副本，合并时由编排者换成第 1+2 期的 `domain/{plan,account,basis,targets,retrospect}`，换之前用本包的单测与影子运行确认两边一致"，并登记在 `backend/OWNERSHIP.md` 新增的「临时副本」小节。
- 只移植事实任务与回测实际调用到的函数，每个函数带从 Python 对应测试（`test_workbench_plans.py`、`test_targets.py`、`test_execution_basis.py`、`test_plan_line.py`、`test_account.py`、`test_workbench_positions.py`、`test_retrospect.py`）移植的用例。

### 2.8 `research` 计算侧

```text
internal/research/
  model/          v3_runs、v3_checkups、v3_signals、v3_backtest_bars、v3_backtest_runs、v3_backtest_trades、watchlist_items
                  + 临时例外：v3_plans、v3_plan_events（复查写入）
                  + 只读：v3_trades、v3_cash_flows、v3_equity、v3_holding_reviews、v3_verdicts 等 brief_view 读到的表
  repository/     runs.go（facts/repo.py）、checkups.go（checkup_repo.py）、plans.go（plan_repo.py 中事实任务用到的读写）、
                  backtest.go（backtest_repo.py）、market.go（跨领域直读：read_bars、latest_sectors、read_macro、split_events、
                  latest_earnings、read_filings、financial_quarters、read_news… 与 data/repo.py 的读取同 SQL）、migrations.go
  facts/          job.go（Run、load_inputs、compute、错误运行）、targets.go（target_facts）、pool.go（analysis/pool.py）、
                  collect.go（经 clients/marketdata 调 CollectDaily / CollectExtra）、market.go、factors.go、coverage.go、
                  checkups.go、review.go、view.go（brief_view 及 account / holdings / agenda / exposure / backtest 参考）、
                  brief/（render_brief、render_error_brief、core/texts.py 的格式化）
  backtest/       data.go（backtest_data.py：pool、fetch_targets、fetch_bars、fill_sectors）、run.go（facts/backtest.py）
  shadow/         影子运行：一次性库守卫、还原、抹平规则、比对、报告
```

- `internal/research/view/`、`server.go`、`handler/` 不建、不改（第 1+2 期负责）。
- **写归属**：`v3_runs`、`v3_checkups`、`v3_signals`、`v3_backtest_*`、`watchlist_items` 归 `research`；事实任务写 `v3_plans` / `v3_plan_events`（复查结论）与信号表的另外写入方按 spec §12.2 第 3 条登记为**临时例外**（第 5 期改为调 `portfolio` 接口）。
- **跨领域直读**：`research` 直接读 marketdata 的原料表（日线、行业、宏观、财报日、申报、资讯、财务观测）与 portfolio 的账户表（成交、出入金、权益、计划、复查），原因是事实任务需要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大且 Python 本来就是直读。全部在 `OWNERSHIP.md`「跨领域直读」登记。
- `ia facts run` 新增**隐藏**参数 `--now <RFC3339>`（cobra `Hidden`），只给影子运行与测试用，让 Go 与 Python 用同一个 `now`（Python 侧经 `run_facts(now=…)`）。不带该参数时行为与 Python 完全一致；帮助文本里不出现。

### 2.9 命令 `cmd/ia`

| 文件 | 内容 |
| --- | --- |
| `facts.go` | `ia facts run [--no-collect] [--trigger scheduled|manual_batch]`、`show [--session]`、`backtest-fetch [--only-missing]`、`backtest-run`；输出、标准错误文案、退出码照抄 `facts/__main__.py`（0 / 1 / 2；`数据库不可用：…`、`还没有运行记录。`、`回测失败：…`、`股票池 N 只（名单日期 …）`）；JSON 用 `ensure_ascii=False` 等价的输出（不转义中文、键序与 Python dict 一致——用有序结构而非 `map`） |
| `collect_parity.go` | `ia collect-parity`（§2.10） |
| `shadow.go` | `ia shadow-run`（§2.11） |
| `disposable.go` | 一次性库守卫与生命周期：只接受 `127.0.0.1|localhost:55433` 上 `workbench_test_p3` 或 `p3_*`；`createdb` / `dropdb` 自建的 `p3_*` 库（`defer` 清理，含失败与 Ctrl-C）；子进程环境里删掉 `PG*` 覆盖变量，`INVESTMENT_ASSISTANT_DATABASE_URL` 只显式赋成一次性库地址 |

`main.go` 只追加 `AddCommand`。

### 2.10 采集对照 `ia collect-parity`

```bash
ia collect-parity --session 2026-12-04 --tickers NVDA,AAPL,KO,ARM \
  --python /Users/chenjianrui/workspaces/investment-assistant/.venv/bin/python --out .local/parity/
```

1. 建 `p3_cmp_py`、`p3_cmp_go`，各跑一遍迁移（Go `Migrate`），灌同一份关注名单。
2. Python 一侧：`scripts/shadow/py_collect.py --database-url … --now …` 调 `facts.collect.collect_daily`（不改 Python 业务代码）；Go 一侧：进程内调 `collect.CollectDaily`，同一个 `now`。
3. `collectparity.Compare` 逐表比对：`price_bars`（`adj_close` 按办法 A 的相对容差 5e-6，其余列逐位相等，跳过日期相同）、`earnings_dates`、`filings`、`macro_observations`、`sector_classifications`、`us_research_observations`、`news_items`（按第 0 期口径：数量量级、标题、链接、发布时间 UTC 可解析）、`data_fetch_runs`（除 id、时间戳、耗时外逐位相等）。易变列：自增 id、`fetched_at` / `*_at`、`elapsed_ms`、`run_id`。
4. 输出 Markdown 报告到 `.local/parity/`，每个来源一节，标明联网 / 离线与差异数；差异 > 0 退出 1。缺 `SEC_USER_AGENT` / `FRED_API_KEY` 时对应来源标"只做了离线验证"（离线结论来自 `contracts/golden/adapters/` 的夹具对照）。
5. 结束删掉两个库。结论写进 `docs/operations/go-yfinance-parity.md` 新增的「第 3 期采集对照」小节。

### 2.11 影子运行 `ia shadow-run`

```bash
ia shadow-run --dump .local/shadow/seed.dump --session 2026-12-04 \
  --python /Users/chenjianrui/workspaces/investment-assistant/.venv/bin/python \
  [--with-backtest] [--keep] --out .local/shadow/report.md
```

```mermaid
flowchart TD
  A[pg_dump 文件 + 交易日] --> G{目标都是一次性库?}
  G -- 否 --> X[拒绝，退出 2]
  G -- 是 --> R1[createdb p3_shadow_py ← pg_restore]
  G -- 是 --> R2[createdb p3_shadow_go ← pg_restore]
  R1 --> PY["scripts/shadow/py_facts.py<br/>run_facts(now, collect=False)"]
  R2 --> GO["research/facts.Run(now, collect=false)"]
  PY & GO --> C[按抹平规则比对]
  C --> REP[Markdown 报告：每类条数 / 差异数 / 字段级 diff]
  REP --> E{差异总数 = 0?}
  E -- 是 --> Z0[退出 0]
  E -- 否 --> Z1[退出 1]
  REP --> D[dropdb 两个库（--keep 时保留）]
```

- `now` 取该交易日美东 17:30 之后的固定时刻（`latest_closed_session(now) == session`），两边一致；两边的 `INVESTMENT_ASSISTANT_RUNTIME_BASE` 指向 `.local/shadow/{py,go}/`，草稿各写各的。
- 比对项（AC-32）：草稿简报正文（文件内容与 `v3_runs.draft_md`）、`v3_checkups`（按 ticker + role，比 status、trend、body JSON）、`v3_signals`（按 ticker + kind + session，比全部业务列）、计划复查（`v3_plans` 被更新的列与新增 `v3_plan_events`，以及命令输出 JSON 的 `review`）、`v3_runs`（status、error、market、factors、coverage、holdings）。`--with-backtest` 另跑两边的 `backtest-run`，比 `v3_backtest_runs` 汇总与 `v3_backtest_trades` 逐笔。
- **抹平规则（白名单，只这些）**：`run_id`（形如 `v3-YYYYMMDDHHMMSS-<8 hex>`，在正文与 JSON 中都替换为 `<run_id>`）、`started_at` / `finished_at` / `created_at` / `fetched_at` 等时间戳列、自增主键与引用它们的外键值（按业务键对齐后不比 id）。规则同时写进报告头部与 `go-shadow-run.md`。
- 守卫（AC-35）：只接受显式传入的一次性库地址或自建的 `p3_*` 库；地址不在范围内（主机不是回环、端口不是 55433、库名不是 `workbench_test_p3` / `p3_*`）直接拒绝，有单测；进程环境里的 `INVESTMENT_ASSISTANT_DATABASE_URL` 不被读取。
- 反例（AC-34）：`--self-check` 在 Go 库上改一条信号的价格后再比，必须报出差异、退出码非 0；同一逻辑有 Go 单测（不需要 Python，直接在两个测试 schema 上造数据）。
- 构造输入（AC-33）：`scripts/shadow/build_input.py --database-url <p3_seed>` 用 `tests/seed_support.py`、`tests/checkup_support.py` 的种子函数灌关注、持仓、计划，再用 Python 采集（真实 Yahoo）取这些股票、SPY 与行业 ETF 的日线，最后由 `ia` 或脚本 `pg_dump -Fc` 到 `.local/shadow/seed.dump`。脚本只接受一次性库地址。

### 2.12 金样

- `scripts/contracts/export_golden.py`：调度器 + 通用部分（`normalize`：Decimal → 字符串、float → JSON 数字、日期 → ISO、dataclass → dict；写文件时键排序、两空格缩进、结尾换行，保证重复导出无 diff），每个模块的用例放 `scripts/contracts/golden_cases/<包>.py`（每个 domain 任务各加自己的文件，互不冲突）。命令：`.venv/bin/python -m scripts.contracts.export_golden [--module <包>]`。
- 文件格式 `contracts/golden/<Go 包>/<用例>.json`：

```json
{"source": "investment_assistant.analysis.rules.evaluate",
 "case": "rules.evaluate.plan_stop",
 "input": {"ticker": "NVDA", "signal_date": "2026-10-22", "bars": [...], "filings": [], "position": {...}, "plan_state": {...}},
 "output": {...}}
```

  snapshot 用例的文件名就是 snapshot 键（如 `contracts/golden/rules/rules.evaluate.plan_stop.json`）。
- **比较规则**（Go 侧 `internal/platform/golden`，新建的测试辅助包）：JSON 字符串逐字相等（Decimal 都是字符串）、JSON 数字按相对误差 1e-9（绝对值都 < 1e-12 时视为相等）、null / bool / 键集合 / 数组长度严格相等。辅助包自带测试，演示改一个字符串值或一个数字超过 1e-9 时比较失败（AC-16 的"故意改动必须失败"）。domain 的测试文件导入它（archtest 的分层规则只看非测试导入，所以合法）。
- **输入来源**：snapshot 用例的输入按已删除的 `tests/_numbers_cases.py`（提交 `3a8a51e^`）里的构造方式，调用现存的 `tests/test_workbench_rules.py`、`test_workbench_regime.py`、`test_workbench_agent_tools.py`、`test_workbench_plans.py` 里的构造函数；其余代表性用例取 `tests/bars_support.py`、`checkup_support.py`、`backtest_support.py`、`test_signals.py`、`test_swings.py`、`test_checkup.py`、`test_backtest_*.py` 的夹具，以及 `contracts/yahoo/bars_*.json` 的真实日线截取。不含账户数据。
- 导出时同时把重新算出的值与 `tests/fixtures/numbers_snapshot.json` 里的旧值比一遍，不一致就在导出输出里列出（不改 snapshot、不放宽），交给 QA 与用户看。

#### 2.12.1 对 PRD 金样范围的一处更正（需用户确认）

PRD §5.1 假设 1 认为 `screen.evaluate.*`（2 个）仍可重新导出。查证：`screen.evaluate` 来自 `tests/test_workbench_screen.py` 及其背后的 screen 模块，均已在 `3a8a51e`（删除 v2 后端）中删除，现存代码里只剩 `screen_metrics` 的几个指标函数，没有 `evaluate`。因此：

| 去向 | 键 | 数量 |
| --- | --- | --- |
| 本期重新导出为金样 | `agent.tools.indicators.*` 2、`plans.atr14.*` 3、`rules.*` 12、`regime.*` 7 | **24** |
| 归第 1+2 期执行侧（`execution/plan_levels.py`） | `plans.rule_levels.*` 2、`plans.size.*` 4、`plans.validity.*` 2 | 8 |
| Python 已无对应函数，无法重新导出 | `monthly.*` 9、`tracks.*` 5、`discipline.*` 2、`paper_fill.*` 9、`screen.evaluate.*` 2 | **27** |

合计 59。AC-15 的"26 个"按 24 个执行，AC-17 的清单按上表写进 `contracts/README.md`；这一更正与 PRD 待确认 1 一并请用户在审批时确认。四个模块（signals、checkup、swings、backtest）的代表性用例各 ≥ 3（正常、边界、空 / 数据不足各一类）不变；另给 calendar、indicators、regime 也补代表性用例（不计入 24）。

## 3. 接口与数据结构

### 3.1 domain（节选，签名以实现为准，名字与 Python 一一对应）

```go
// domain/calendar
func IsTradingDay(d time.Time) bool
func AddTradingDays(d time.Time, n int) time.Time
func TradingDaysBetween(start, end time.Time) []time.Time
func LatestClosedSession(now time.Time) time.Time      // bars.latest_closed_session

// domain/indicators
func ATR14(bars []Bar) *decimal.Decimal                 // nil = Python None
func Indicators(bars, spy []Bar) AgentIndicators         // price.indicators：float 字段用 *float64
func Breadth(byTicker map[string][]Bar, session time.Time) BreadthView
func SectorStrength(etf, spy []Bar, session time.Time) *SectorView

// domain/signals
type Params struct{ /* SignalParams 的全部字段与默认值 */ }
func SignalsOn(bars []Bar, p Params, repeatSince *time.Time) []Signal

// domain/checkup
func Checkup(bars []Bar, p signals.Params) Result

// domain/rules
func Precondition(bars []Bar, signalDate time.Time) *string
func Evaluate(ticker string, signalDate time.Time, bars []Bar, filings []Filing, position *Position, planState *PlanState) Result

// domain/backtest
func TickerTrades(bars []Bar, ticker string, sp signals.Params, bp Params, ...) []Trade
func Summarize(trades, controls []Trade, minSample int) Summary
```

Python 返回 dict 的地方，Go 用带 `json` 标签的结构体，**JSON 键名与键序与 Python 一致**（金样与 `v3_checkups.body`、`v3_runs.market` 等 JSONB 列都要逐项比）。Python 里可能为 None 的数值用指针。

### 3.2 research 结果 JSON（`ia facts run` 标准输出）

键序同 Python：`run_id, session, status, error, checkups, signals, review{changes, unchecked, errors}, draft_path`。

### 3.3 data_fetch_runs 行

由 `collect.Tally.Row` 产出，列与 `data/tally.py::Tally.row` 同名同义（`family, scope, trigger, run_id, session, status, target_count, ok_count, …, detail`），`detail` 的 JSON 键序同 Python。

## 4. 关键取舍与风险

| # | 取舍 / 风险 | 处理 |
| --- | --- | --- |
| 1 | 事实任务大量依赖执行侧函数，而执行侧归第 1+2 期 | 在 `domain/backtest/execport` 写临时副本（§2.7），登记，合并时编排者去重；副本带移植的单测 |
| 2 | research 需要大量读 marketdata / portfolio 的表 | 跨领域直读，全部登记在 `OWNERSHIP.md`；写入只有 research 自己的表和登记的临时例外 |
| 3 | 回测补数据要取 Yahoo，research 不能导入 yahoo 封装 | marketdata 增加 `/internal/backtest/bars`（只取数）与 `/internal/backtest/sectors`（写 `sector_classifications`）；研究侧写 `v3_backtest_bars` |
| 4 | `ia facts run`（带采集）需要 marketdata 进程在跑 | 文档写明先起 `marketdata`；不可达时按 §2.5 合成失败行，运行不崩溃（AC-23）。不改 `backend/scripts/dev.sh`（第 1+2 期的文件） |
| 5 | 影子运行需要两边同一个 `now`，Python CLI 不接受 `--now` | Python 侧用 `scripts/shadow/py_facts.py` 调 `run_facts(now=…)`（不改业务代码）；Go 侧加隐藏的 `--now` |
| 6 | float 结果可能因运算顺序不同差最后一位 | 按 Python 的运算顺序写；比较规则用相对误差 1e-9（spec 规定），不额外放宽 |
| 7 | Decimal 舍入方式（`ROUND_HALF_EVEN` vs 半进位） | 统一用 `indicators/decimalx.go` 的辅助函数；金样覆盖到每个量化点 |
| 8 | JSON 键序（Python dict 保序，Go map 无序）会让 JSONB / 草稿 / stdout 对不上 | 输出与入库一律用结构体或有序键值列表；`v3_*` 的 JSONB 列 PostgreSQL 会规范化键序，比对时按 JSON 值比，stdout 与金样按 Python 键序 |
| 9 | SEC 要带联系方式的 User-Agent、FRED 要 key，运行里没有 | 缺凭据路径有离线测试；有凭据路径用录好的夹具；联网对照只在编排者注入环境变量时做，否则文档标"只做了离线验证"。代码、夹具、提交里不出现任何邮箱或 key（夹具里的 UA 用占位 `example-ua`） |
| 10 | go-yfinance 的 adjclose 空值被填成 close | T2 修掉，离线测试 + 对照文档 |
| 11 | 本机代理 `127.0.0.1:1082` 掉线表现为空数据 | 联网测试与对照先看错误种类；报告里区分 `network` / `empty`；低并发（Yahoo 并发 ≤ 4） |
| 12 | PRD 的"26 个金样"实际只有 24 个可导出 | §2.12.1 写明，请用户确认；不是阻塞项 |
| 13 | 采集对照两次取数有时间差 | 用已收盘的过去交易日；`now` 两边相同；资讯按第 0 期口径而非逐条相等 |
| 14 | 事实任务量大，coder 一次做不完 | 按 §6 拆成 30 个任务，每个任务一次提交、带测试；共享文件只追加 |
| 15 | 对不上 | 不加容差、不删用例、不改成跳过；写清差异，结果文件 `blocked` 交用户裁决 |

## 5. 测试策略

### 5.1 分级

| 级别 | 何时跑 | 内容 |
| --- | --- | --- |
| 任务内 | 每个任务 | 只跑本任务相关的包：`go test ./internal/<相关包>/...`（设 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p3`，数据库测试不跳过）、`go vet` 相关包、`go test ./internal/archtest/...`；涉及金样的任务另跑 `.venv/bin/python -m scripts.contracts.export_golden --module <包>` 两遍确认无 diff |
| 联网（build tag `live`） | 相关任务手动跑一次 | Yahoo 压测、带采集的 `ia facts run`、`backtest-fetch` 小样本、采集对照 |
| 收尾 | 最后一个任务 | `cd backend && go vet ./... && go test ./...`（数据库测试跳过数为 0）；Python 离线全量 pytest 与一次性库全量 pytest，通过数与 T1 记录的基线一致；影子运行零差异；`psql -l` 无残留 `p3_*` |

### 5.2 各类测试

- **离线单测**：httpx（`httptest` 假服务器：超时、可重试状态码到上限、不可重试立即失败、经代理、429 → `http_429`、Retry-After）；datasource（录好的响应夹具）；collect（假适配器：顺序、workers、主备源、整族失败、按输入顺序记账、锁）；clients（假 marketdata 的成功 / 失败 / 503 / 不可达）；archtest（反例）；shadow 守卫与比对（两个测试 schema 上造数据）。
- **金样**：`go test ./internal/domain/...` 读 `contracts/golden/**`；`internal/platform/golden` 自带"改一个值必须失败"的测试。
- **适配器对照**：`contracts/golden/adapters/<family>/<case>.json` = 录好的原始响应 + Python 适配器 normalize / store 后的行（由 `scripts/contracts/export_adapter_cases.py` 导出，离线可跑）；Go 适配器测试读同一份文件断言一致。
- **一次性库测试**：仓储（marketdata、research）、写库行为（同一批行写两遍的去重 / 覆盖）、`ia facts run / show` 三种退出码、错误路径（缺 040、缺基准）。每个测试用 `dbtest.Schema` 建独立 schema。
- **端到端对照**：`ia collect-parity`（联网，AC-28 ~ 30）、`ia shadow-run`（AC-21、AC-25、AC-31 ~ 35）。

### 5.3 Python 侧

不改 `investment_assistant/`、`tests/`、`web/`、`migrations/`。新增的 Python 文件只在 `scripts/contracts/`（`export_golden.py`、`golden_cases/`、`export_adapter_cases.py`、对应测试）和 `scripts/shadow/`（`py_facts.py`、`py_collect.py`、`build_input.py`），都不在默认 pytest 路径里，用主检出的 `.venv` 解释器执行。T1 先记录 Python 离线 / 一次性库全量 pytest 的通过数作为基线。

## 6. 任务拆分与执行顺序

共 30 个任务（详见 `tasks.json`），分七层。同一层内标"可并行"的任务文件互不重叠。

```mermaid
flowchart TD
  T1[T1 基线] --> T2[T2 adjclose] --> T3[T3 archtest] --> T4[T4 Ticker 复用+压测]
  T4 --> T5[T5 httpx] & T6[T6 配置] & T7[T7 calendar]
  T7 --> T8[T8 金样框架]
  T8 --> T9[T9 indicators] --> T10[T10 swings+signals] --> T11[T11 checkup] --> T12[T12 regime+rules]
  T9 --> T13[T13 execport 一] --> T14[T14 execport 二]
  T12 & T14 --> T15[T15 backtest + 金样清单]
  T5 & T6 --> T16[T16 marketdata 仓储] --> T17[T17 采集编排] --> T18[T18 Yahoo 系适配器]
  T17 --> T19[T19 SEC 申报/财务/行业] --> T20[T20 SEC 原文+FRED]
  T18 & T20 --> T21[T21 内部接口与客户端]
  T6 --> T22[T22 research 仓储]
  T15 & T22 --> T23[T23 事实纯函数与简报渲染] --> T24[T24 体检与信号] --> T25[T25 计划复查] --> T26[T26 brief_view]
  T21 & T26 --> T27[T27 事实任务与 ia facts run/show]
  T21 & T15 & T22 --> T28[T28 回测编排与命令]
  T21 --> T29[T29 采集对照]
  T27 & T28 --> T30[T30 影子运行 + 文档 + 收尾]
  T29 --> T30
```

| 层 | 任务 | 可并行关系 |
| --- | --- | --- |
| 0 遗留 | T1 – T4 | 串行（T2、T4 都改 yahoo 包；T3 改 archtest） |
| 1 基础 | T5 httpx、T6 配置、T7 calendar | 三者文件互不重叠，可并行 |
| 2 金样与纯函数 | T8 – T15 | T8 之后，T9→T10→T11→T12 一条线；T13→T14 另一条线（只碰 `domain/backtest/execport`），两条线可并行；T15 汇合 |
| 3 采集 | T16 – T21 | 与第 2 层可并行（不碰 `domain`，除了只读导入 `domain/calendar`）；T18 与 T19→T20 在 T17 之后可并行（各自的 datasource 子包与 `collect/adapter_*.go` 不重叠，`collect/registry.go` 的适配器登记由 T17 预留好全部 9 个桩位，后续任务只填自己的文件） |
| 4 research 基础 | T22 | 可与第 2、3 层并行 |
| 5 事实与回测 | T23 – T28 | T23→T24→T25→T26→T27 串行（同在 `research/facts`）；T28（`research/backtest`、`cmd/ia/facts.go` 中回测子命令）在 T27 之后做，避免同改 `cmd/ia/facts.go` |
| 6 对照与收尾 | T29、T30 | T29 可在 T21 之后与第 5 层并行；T30 最后 |

共享文件的负责人：

- `cmd/ia/main.go`：T27 加 `facts`，T29 加 `collect-parity`，T30 加 `shadow-run`，各自只追加一行 `AddCommand`。
- `internal/marketdata/server.go`：只由 T21 改。
- `internal/marketdata/collect/registry.go`：T17 建立并预留 9 个适配器桩位，T18 – T20 只新增各自的 `adapter_*.go`。
- `backend/OWNERSHIP.md`：T22 登记 research 的表、临时例外与跨领域直读，T16 登记 marketdata 的表，T13 登记 execport 临时副本；只追加行。
- `backend/README.md`、`contracts/README.md`、`docs/operations/go-yfinance-parity.md`、`docs/roadmap.md`：各任务只追加与本任务相关的段落，T30 统一收尾。
- `backend/go.mod` / `go.sum`：本期预计不加新依赖（httpx 用标准库，SEC / FRED / Nasdaq 用 httpx）；若确需新增，`GOTOOLCHAIN=local go get`，只追加。
