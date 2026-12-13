# 多市场（美股 / A 股 / 港股）日频数据底座设计

> 日期：2026-12-13
>
> 状态：待用户批准（写成并获批后只增不改）
>
> 范围：`ia-marketdata` 服务、跨市场证券身份与纯函数复权层、数据库迁移 `042`、预设核心指数清单及 `internal/clients/marketdata` 客户端契约；**不改动** `ia-research`、`ia-portfolio`、`ia-agent`、`ia-scheduler` 与 `frontend/` 的任何现有业务逻辑或页面。
>
> 约定：文中标注「用户决定」的内容来自 2026-12-13 需求讨论；标注「设计者判断」的内容为设计者替用户补齐的工程默认项，用户可在审阅时推翻。

---

## 1. 意图与背景

目前 `ia-marketdata` 仅服务美股单市场，存在两块明显短板：

1. **市场覆盖单一**：代码校验（`domain/identity`、`platform/universe`）、表结构（`price_bars` 以裸 `ticker` 为键）与数据源全部围绕美股构建，无法采集和沉淀 A 股与港股的大盘指数及个股/ETF 行情。
2. **美股日线依赖单一来源**：美股财报日已有 `Yahoo + Nasdaq` 主备源，但最核心的日线（`bars`）一直只有 `yfinance` 单源（早期评估过的免注册源 Stooq 因缺少拆股与分红复权数据未能启用）。一旦 Yahoo 接口限流、Crumb 失效或个别标的返回异常，日线采集没有同等级备源兜底。

**用户决定（2026-12-13）**：
- 本次目标聚焦在**把 `ia-marketdata` 数据底座做牢**，暂不设计下游如何查看或调用（不碰体检、交易计划、多币种账户、对话工具与前端页面）。
- 同时接入 **A 股、港股** 数据源，并**一并升级美股**数据源；数据源只使用**免费接口（允许免费注册取 API Key）**，已选定注册 **Tiingo**（免费 Starter 档），配合各市场免注册公开接口组建主备源。
- 第一期数据范围定在**日频（EOD）基础行情底座**三块内容：**标的与指数基础档案**、**三大市场核心大盘指数日线**、**个股与 ETF 日线 + 复权事件（拆股送转、现金分红）**；不做盘中实时报价，也不做 A 股/港股财报、公告与新闻。
- **按需建档，首次建档同步一段历史行情**。不做全市场名录同步。回填窗口和失败处理由设计者在 §5.6 提议。
- 存储架构选定**方案 1**，保留 `price_bars` 的列、索引及读写口径，新建统一多市场底座表，将「交易日原始未复权日线」与「除权分红公司行动事件」分离存储，美股个股/ETF 采集在过渡期同步双写回旧 `price_bars`。

---

## 2. 目标、非目标与反目标

### 目标

1. **统一多市场证券身份与档案表（`md_securities`）**：建立覆盖美股（`US`）、A 股（`CN`）、港股（`HK`）及三种资产类型（`stock` / `etf` / `index`）的规范化 `security_id`，保存中英文简称、交易所、计价币种、上市状态与厂商代码映射，彻底消除跨市场/跨品种同码冲突（如 `000001.SH` 上证指数 vs `000001.SZ` 平安银行，港股 `00700.HK` vs Yahoo `0700.HK`）。
2. **「未复权原始日线 + 独立公司行动事件」真值存储（`md_daily_bars` + `md_corporate_actions`）**：
   - 日线表只存交易日原始未复权（Raw）开高低收、成交量（个股/ETF 统一为「股」）与原币成交额，支持追加 `revision` 与 `fetched_at <= cutoff` 时点回溯；
   - 拆股/送转比例、每股现金分红（含分红币种）及配股参数独立存入 `md_corporate_actions`；
   - 提供纯函数复权引擎，按需确定性派生 `raw`（不复权）、`split_only`（仅拆股送转复权）、`qfq`（前复权/全收益前推）、`hfq`（后复权）序列。
3. **三市场全部配齐免费「主源 + 备源」**：
   - **美股**：升级接入 `Tiingo` 作为 `Yahoo Finance` 的正式日线与拆股分红备源；美股大盘指数配 `Yahoo`（主）+ `东方财富 / 腾讯全球指数`（备）。
   - **A 股**：接入 `东方财富`（主）+ `腾讯财经`（备），核心中证/上证指数辅以 `中证指数官网`，沪深个股对 `Tiingo` 的可选支持以 §5.1 实测为准。
   - **港股**：接入 `东方财富`（主，原生中文简称与港币成交额）+ `Yahoo Finance` / `腾讯财经`（备，独立拆股分红与日线兜底）。
4. **线上美股零回归升级**：现有 `POST /internal/collect` 的 `bars` 数据族与 `POST /internal/backtest/bars` 自动获得 `Tiingo` 备源能力；美股日常采集在写入新底座三张表的同时继续按原口径双写 `price_bars`，下游 `ia-research` 与 `ia-portfolio` 无需改一行代码。
5. **入库硬校验与跨源对账能力**：所有数据源响应在入库前经过统一的 OHLCV / 除权因子合法性闸门；底座内置主备源重叠区间对账能力（核对未复权收盘价与拆股比例偏差并记入 `data_fetch_runs.detail`），杜绝单位错位（手 vs 股）或残缺行静默入库。

### 非目标

- 不开发盘中实时/分钟级行情、盘口（Level 1/2）或 WebSocket 订阅。
- 不接入 A 股、港股的财务报表、财报预约日、行业分类、监管公告或新闻资讯。
- 不修改 `ia-research`（每日事实任务、体检、信号、回测逻辑、MCP 工具面）、`ia-portfolio`（账本与交易计划）、`ia-agent`、`ia-scheduler`（暂不为 A/港股新增 LaunchAgent 定时任务）及 `frontend/`。
- 不引入需要付费订阅或券商开户入金的数据源（不依赖 Tushare 2000 积分接口、Twelve Data 付费档、富途/长桥实盘权限等）。

### 反目标（出现任何一条即算失败）

- **破坏线上美股任务**：现有美股每日简报、体检、计划复查或回测因本次改动报错，或 `price_bars` 中混入非美股/指数行导致下游直读异常。
- **泄露密钥**：`TIINGO_API_KEY` 出现在 Git 仓库、错误返回、终端日志或 `data_fetch_runs` 的 `failures` / `detail` 字段中。
- **代理串路导致境内源失效**：本机配置海外 `HTTPS_PROXY`（供 Yahoo / Tiingo / SEC 使用）时，把东方财富、腾讯、中证指数的请求误送入海外代理节点引发封禁或超时。
- **把预复权价当成未复权真值入库**：尤其是 Yahoo 返回的是截至请求当日的拆股复权价，若拉取历史子区间时漏乘后续拆股因子就直接写入 `md_daily_bars`，会造成与 Tiingo / 真实成交价数量级错位。

---

## 3. 约束

1. **单库单套迁移，严格表写归属（[backend/OWNERSHIP.md](../../backend/OWNERSHIP.md)）**：
   - 同一个 PostgreSQL 库、同一套 `backend/migrations/`，由 `ia migrate` 执行；不拆独立数据库或独立 schema（吸取 v3.4 拆 `cn` schema 造成迁移与咨询锁复杂化的教训）。
   - 新建表全部归 `ia-marketdata` 独占写入，并在 `backend/OWNERSHIP.md` 登记。
2. **模块分层红线（`backend/internal/archtest`）**：
   - `internal/marketdata/datasource/*` 只能依赖标准库、`shopspring/decimal`、`internal/platform/*`（不含 `internal/platform/db`）及同服务的 `datasource` 包；严禁直接或间接引入数据库驱动、`internal/domain/*`、`internal/marketdata/model` 或 `repository`。
   - 只有 `internal/marketdata/datasource/yahoo` 允许 import `github.com/wnjoon/go-yfinance`。
   - `internal/domain/*` 保持纯函数，不接触数据库、网络或配置读取。
3. **本机生产与 Worktree 隔离（[AGENTS.md](../../AGENTS.md)）**：
   - 仓库主目录正由本机 PM2 运行 6 个线上服务，全部开发与测试必须在 `.worktrees/` 独立分支内完成；数据库迁移与 PM2 重载上线前必须先备份并经用户确认。
4. **免费配额约束**：
   - `Tiingo` Starter 免费档限制为 **50 次请求/小时、1,000 次请求/天、每月 500 只不同标的**。因此美股日常百余只标的批量扫描仍必须以 **Yahoo Finance 为主源** 并处理其限流，仅在单目标主源失败或抽样对账时调用 Tiingo，不可把 Tiingo 设为全池并发主源耗尽小时配额。

---

## 4. 方案比较与选定

在单库单 schema 约束下，评估了三种落地方案：

| 方案 | 核心做法 | 优势 | 代价与风险 | 结论 |
| --- | --- | --- | --- | --- |
| **方案 1：独立底座表 + 原始未复权日线与公司行动事件分离** | 保留旧 `price_bars` 的列和索引，新增 `md_securities`、`md_daily_bars`（存未复权 OHLCV/成交额）、`md_corporate_actions`（存拆股送转与现金分红）；复权按需纯函数计算；美股双写旧 `price_bars` | 各源可按未复权价格对账，事件修订与行情分开，旧读路径保持不变 | 过渡期美股多一次双写（开销需实测）；Yahoo 写入新表前需结合全区间拆股事件逆算还原未复权价 | **用户选定** |
| **方案 2：独立底座表 + 沿用预复权落库与历史修订追加** | 新建多市场表但不拆事件表，入库前把 A/港股折算成「仅拆股复权价 + 全复权 `adj_close`」，遇除权整段历史追加新 `revision` | 与现有美股指标层读取结构同构 | A/港股分红送转频繁，各厂商历史复权因子舍入精度不一，主备切换极易误触发数千根历史重取与冗余 `revision`，难以跨源对账 | 未选 |
| **方案 3：在现有 `price_bars` 原地扩列** | 给 `price_bars` 加 `market`、`asset_type`、`turnover` 等列，三市场个股与指数混存一表 | 表最少，无过渡期双写 | `research` 与 `portfolio` 多处裸 `WHERE ticker = ?` 直读 `price_bars`，改唯一键或混入非美股/指数行极易污染线上业务；同样难以跨源对账 | 未选 |

---

## 5. 详细设计

### 5.1 统一证券身份与厂商代码映射（`internal/domain/security`）

为保证现有 `domain/identity.StockID`（仅接受美股个股代码，拦截 `.SH/.SZ/.BJ/.HK`）继续保护下游 `research` / `portfolio` 不被非美股代码穿透，**不修改 `identity.StockID` 的既有行为**（设计者判断），新增纯函数包 `internal/domain/security` 定义多市场统一标识：

- **标准格式**：`<MARKET>:<ASSET_TYPE>:<CODE>`
  - `MARKET`：`US` | `CN` | `HK`
  - `ASSET_TYPE`：`stock` | `etf` | `index`
  - `CODE` 规范化规则：
    1. **美股 (`US`)**：
       - `stock` / `etf`：大写字母/数字代码，多股类统一用连字符 `-`（如 `US:stock:AAPL`、`US:stock:BRK-B`、`US:etf:SPY`；输入 `BRK.B` 时规范化为 `BRK-B`，与 Yahoo / Tiingo 一致，且对普通美股个股与 `identity.StockID` 输出完全相同）。
       - `index`：不带厂商前缀的大写标准指数码（如 `US:index:SPX`、`US:index:NDX`、`US:index:IXIC`、`US:index:DJI`）。
    2. **A 股 (`CN`)**：
       - `stock` / `etf` / `index`：统一为 `6位数字.<SH|SZ|BJ>`（如 `CN:stock:600519.SH`、`CN:stock:300750.SZ`、`CN:stock:835185.BJ`、`CN:etf:510300.SH`、`CN:index:000300.SH`、`CN:index:000001.SH`、`CN:index:399001.SZ`）。
       - 拒绝裸 6 位数字直接作为 `CODE`（因为 `000001` 在沪市是上证指数、在深市是平安银行；`000300.SH` 也必须靠 `asset_type=index` 与潜在证券代码明确区分）。
    3. **港股 (`HK`)**：
       - `stock` / `etf`：统一按港交所标准 **5 位前导零数字** + `.HK`（如 `HK:stock:00700.HK`、`HK:stock:00005.HK`、`HK:etf:02800.HK`、`HK:etf:82800.HK`；调用方传 `700.HK` 或 `0700.HK` 时自动左补零规范化为 `00700.HK`）。
       - `index`：标准指数码（如 `HK:index:HSI`、`HK:index:HSCEI`、`HK:index:HSTECH`）。

- **厂商代码转换规则**（优先读 `md_securities.vendor_symbols` 中的显式映射，未配置时按确定性规则推导）：

| 标准 `security_id` 示例 | Yahoo Finance | Tiingo | 东方财富 (`secid`) | 腾讯财经 | 中证指数 |
| --- | --- | --- | --- | --- | --- |
| `US:stock:AAPL` | `AAPL` | `AAPL` | `105.AAPL`（不用） | `usAAPL`（不用） | — |
| `US:stock:BRK-B` | `BRK-B` | `BRK-B` | — | — | — |
| `US:index:SPX` | `^GSPC` | —（不支持） | `100.SPX` | `us.INX` | — |
| `US:index:NDX` | `^NDX` | — | `100.NDX` | `us.NDX` | — |
| `US:index:IXIC` | `^IXIC` | — | `100.IXIC`（待核对） | `us.IXIC` | — |
| `US:index:DJI` | `^DJI` | — | `100.DJIA` | `us.DJI` | — |
| `CN:stock:600519.SH` | `600519.SS` | `600519` | `1.600519` | `sh600519` | — |
| `CN:stock:000001.SZ` | `000001.SZ` | `000001` | `0.000001` | `sz000001` | — |
| `CN:stock:835185.BJ` | — | — | `0.835185` | `bj835185` | — |
| `CN:etf:510300.SH` | `510300.SS` | — | `1.510300` | `sh510300` | — |
| `CN:index:000300.SH` | `000300.SS` | — | `1.000300` | `sh000300` | `000300` |
| `CN:index:399006.SZ` | `399006.SZ` | — | `0.399006` | `sz399006` | — |
| `HK:stock:00005.HK` | `0005.HK`（去首位 0 保 4 位） | — | `116.00005` | `hk00005` | — |
| `HK:stock:00700.HK` | `0700.HK`（去首位 0 保 4 位） | — | `116.00700` | `hk00700` | — |
| `HK:etf:82800.HK` | `82800.HK`（首位非 0 保 5 位） | — | `116.82800` | `hk82800` | — |
| `HK:index:HSI` | `^HSI` | — | `100.HSI` | `hkHSI` | — |
| `HK:index:HSCEI` | `^HSCE` | — | `100.HSCEI` | `hkHSCEI` | — |
| `HK:index:HSTECH` | `HSTECH.HK` | — | `124.HSTECH` | `hkHSTECH` | — |

> 厂商映射和免费档权限均需在实施时实测。表中 Tiingo 沪深数字代码仅为候选值。只有免费账号能核对证券身份、交易所、历史区间和事件口径时，才为相应沪深个股启用 Tiingo。A 股首期验收独立验证东方财富和腾讯。北交所、ETF 和指数不依赖 Tiingo 的 A 股覆盖。

---

### 5.2 核心指数预设清单（`config/universes/core_indices.json`）

设计者判断：随仓库维护一份版本化的核心指数种子清单 `config/universes/core_indices.json`（与 `nasdaq100.json` 同目录同风格），内置三市场 13 只核心基准指数及其名称、币种和显式 `vendor_symbols`：

- **美股 (`US`)**：`US:index:SPX`（标普 500）、`US:index:NDX`（纳斯达克 100）、`US:index:IXIC`（纳斯达克综指）、`US:index:DJI`（道琼斯工业）
- **A 股 (`CN`)**：`CN:index:000001.SH`（上证综指）、`CN:index:399001.SZ`（深证成指）、`CN:index:000300.SH`（沪深 300）、`CN:index:399006.SZ`（创业板指）、`CN:index:000688.SH`（科创 50）、`CN:index:000905.SH`（中证 500）
- **港股 (`HK`)**：`HK:index:HSI`（恒生指数）、`HK:index:HSCEI`（恒生中国企业指数）、`HK:index:HSTECH`（恒生科技指数）

清单仅用于解析指定指数或按请求展开集合。加载配置、迁移和服务启动都不自动建档。每只指数首次建档时同步历史点位，遵循 §5.6。

---

### 5.3 数据库模型与迁移 `042_multi_market_foundation.sql`

迁移保持幂等可重跑（`CREATE TABLE IF NOT EXISTS`、按约束定义查找再重建 `CHECK`），包含四部分：

#### 1. `md_securities`（标的与指数基础档案表）
- **写入语义**：按 `security_id` Upsert；非空的新名称/状态/上市日期补齐或更新旧值，但不把已有的非空 `name_zh` / `name_en` 覆盖为空（例如 Yahoo 备源没有中文名时，不会抹掉东财已写入的中文简称）。
- **核心列**：
  - `security_id TEXT PRIMARY KEY`
  - `market TEXT NOT NULL CHECK (market IN ('US', 'CN', 'HK'))`
  - `asset_type TEXT NOT NULL CHECK (asset_type IN ('stock', 'etf', 'index'))`
  - `code TEXT NOT NULL`
  - `exchange TEXT NOT NULL`（`US` / `NYSE` / `NASDAQ` / `AMEX` / `SSE` / `SZSE` / `BSE` / `HKEX` / `INDEX`）
  - `name_zh TEXT`、`name_en TEXT`
  - `currency TEXT NOT NULL CHECK (currency IN ('USD', 'CNY', 'HKD'))`（按该证券柜台**实际交易报价币种**填写：如普通港股 `HK:stock:00700.HK` 为 `HKD`，港交所人民币双柜台 `HK:etf:82800.HK` 为 `CNY`，不可简单按 `market = 'HK'` 硬编码为 `HKD`；指数填所在市场成交额计价币种，点位语义由 `asset_type = 'index'` 标识；设计者判断）
  - `lot_size INTEGER CHECK (lot_size IS NULL OR lot_size > 0)`
  - `status TEXT NOT NULL DEFAULT 'unknown' CHECK (status IN ('active', 'delisted', 'halted', 'unknown'))`
  - `listed_date DATE`、`delisted_date DATE`
  - `vendor_symbols JSONB NOT NULL DEFAULT '{}'`
  - `initial_start DATE`、`initial_end DATE` 记录首次请求的有效回填范围，`initial_status TEXT NOT NULL DEFAULT 'pending'` 取 `pending`、`partial` 或 `complete`。`initial_gaps JSONB NOT NULL DEFAULT '[]'` 记录未完成的日期区间、数据类别与原因。详见 §5.6。普通档案更新保留这些字段，禁止用上市状态推断回填完成。
  - `source TEXT NOT NULL`
  - `fetched_at TIMESTAMPTZ NOT NULL`
  - `created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()`
  - `updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()`
  - `UNIQUE (market, asset_type, code)`
  - 部分唯一索引 `CREATE UNIQUE INDEX IF NOT EXISTS idx_md_securities_tradable_code ON md_securities (market, code) WHERE asset_type IN ('stock', 'etf')`（设计者判断：美/A/港同一市场内股票与 ETF 共享交易所证券代码空间、互不重码，仅指数可能与证券同号如 `000300`；该约束从库层面杜绝同一标的被重复记成 `stock` 和 `etf` 两条 `security_id`）

#### 2. `md_daily_bars`（标准未复权日线表，只追加修订行）
- **写入语义**：仅当同一 `(security_id, trade_date)` 尚无记录，或最新 `revision` 的 `open / high / low / close / prev_close / volume / turnover` 有实质变化（价格比较到小数点后 6 位；若新抓到的可选列 `prev_close` 或 `turnover` 为 `NULL` 而库内最新行已有值且其余 OHLCV 完全一致，视为无变化不追加降级行）时，才插入 `revision + 1`。
- **核心列**：
  - `id BIGSERIAL PRIMARY KEY`
  - `security_id TEXT NOT NULL REFERENCES md_securities(security_id)`
  - `trade_date DATE NOT NULL`（标的所属交易所当地日历日：美股 `America/New_York`、A 股 `Asia/Shanghai`、港股 `Asia/Hong_Kong`）
  - `open NUMERIC(20,6) NOT NULL CHECK (open > 0)`
  - `high NUMERIC(20,6) NOT NULL CHECK (high > 0)`
  - `low NUMERIC(20,6) NOT NULL CHECK (low > 0)`
  - `close NUMERIC(20,6) NOT NULL CHECK (close > 0)`
  - `prev_close NUMERIC(20,6) CHECK (prev_close IS NULL OR prev_close > 0)`
  - `volume BIGINT NOT NULL CHECK (volume >= 0)`（个股/ETF 统一为**股**；指数按源返回存，无成交量指数存 `0`）
  - `turnover NUMERIC(24,4) CHECK (turnover IS NULL OR turnover >= 0)`（原币成交额，缺省为 `NULL`）
  - `revision INTEGER NOT NULL CHECK (revision >= 1)`
  - `source TEXT NOT NULL CHECK (source IN ('yfinance', 'tiingo', 'eastmoney', 'tencent', 'csindex'))`
  - `fetched_at TIMESTAMPTZ NOT NULL`
  - `created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()`
  - `CHECK (low <= open AND open <= high AND low <= close AND close <= high)`
  - `UNIQUE (security_id, trade_date, revision)`
  - 索引：`(security_id, trade_date DESC, revision DESC)`、`(security_id, fetched_at DESC)`

#### 3. `md_corporate_actions`（公司行动：拆股送转、现金分红与配股事件表，只追加修订行）
- **写入与主备降级语义（设计者判断）**：
  - 每个 `(security_id, ex_date)` 代表该除权除息日生效的全部股本与分红变动；无拆股、无分红且无配股的普通交易日**不写行**。
  - 数据源适配器输出显式标记 `ActionsComplete: bool`（按本次请求的标的、区间、事件类型及分页完整性判定，不能按厂商名称预设为真）。当切换到 `ActionsComplete = false` 的备源兜底时，只要未复权日线合法入库即算备源兜底成功，**保留库内已有 `md_corporate_actions` 不动**（在 `data_fetch_runs.detail` 记录 `actions_skipped_on_backup`），不因备源缺事件表判整目标失败。
  - 修订与撤回（`active = false`）规则：同一除权日参数与最新 `revision` 一致时不重复写；备源（`index > 0`）仅做增补，不把主源已有的非空配股/分红/摘要字段覆盖为空，也**永不触发撤回**；仅当原主源明确取消，或同一主源两次独立完整重查均确认原事件消失且未发生日期迁移时，才追加一条 `active = false` 的 `revision + 1`。
- **港股跨币种分红提取优先级（设计者判断）**：
  - 内地 H 股常以人民币宣派、港币折算派发：当标的交易币种为 `HKD` 且上游（如东方财富港股分红表）同时提供或已公布折合港币的实际派发额时，**优先按交易币种 `HKD` 提取 `cash_dividend` 并设 `dividend_currency = 'HKD'`**（原始宣派描述保留在 `raw_note`），使 H 股能正常完成 `qfq` 前复权并与 Yahoo 备源口径一致；仅当港币折算额尚未公布、只有人民币/美元宣派额时，才按原宣派币种落库。
- **核心列**：
  - `id BIGSERIAL PRIMARY KEY`
  - `security_id TEXT NOT NULL REFERENCES md_securities(security_id)`
  - `ex_date DATE NOT NULL`（除权除息生效交易日）
  - `split_factor NUMERIC(20,8) NOT NULL DEFAULT 1 CHECK (split_factor > 0)`（除权前 1 股在除权后变为多少股：美股 1 拆 10 为 `10`，10 合 1 为 `0.1`；A 股「10 送 8 转 12」为 `1 + (8+12)/10 = 3`）
  - `cash_dividend NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (cash_dividend >= 0)`（除权前每股税前派现金额：A 股「10 派 30 元」存 `3.000000`）
  - `dividend_currency TEXT CHECK (dividend_currency IS NULL OR dividend_currency IN ('USD', 'CNY', 'HKD'))`（当 `cash_dividend > 0` 时必填；港股存在人民币宣派、港币派发情形，显式保存币种）
  - `rights_ratio NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (rights_ratio >= 0)`（每股配股比例，如「10 配 3」存 `0.3`）
  - `rights_price NUMERIC(20,6) CHECK (rights_price IS NULL OR rights_price >= 0)`（每股配股价）
  - `active BOOLEAN NOT NULL DEFAULT true`
  - `raw_note TEXT`（可选，保留上游原始摘要文本如 `"10送4转4派2.5元"` 便于人工核查）
  - `revision INTEGER NOT NULL CHECK (revision >= 1)`
  - `source TEXT NOT NULL CHECK (source IN ('yfinance', 'tiingo', 'eastmoney', 'tencent'))`
  - `fetched_at TIMESTAMPTZ NOT NULL`
  - `created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()`
  - `CHECK (active = false OR split_factor <> 1 OR cash_dividend > 0 OR rights_ratio > 0)`
  - `UNIQUE (security_id, ex_date, revision)`
  - 索引：`(security_id, ex_date DESC, revision DESC)`

#### 4. 现有表的最小兼容放宽与库结构快照同步
- `price_bars`：不动任何列与索引，仅把 `price_bars_source_check` 放宽为 `CHECK (source IN ('yfinance', 'stooq', 'tiingo'))`，使美股日线在 `Tiingo` 备源兜底成功时能合法双写入旧 `price_bars`。
- `data_fetch_runs`：迁移 024 对 `scope` 的限制与当前旧采集传入的 `daily`、`screen_new_members` 不一致。先在一次性库核对实际约束，若仍限制为 `family` 和 `ticker`，仅扩展该枚举以兼容旧调用，保留 `ticker` 非空联动检查。把 `data_fetch_runs_family_check` 放宽增加三个底座数据族 `'md_securities'`、`'md_index_bars'`、`'md_daily_bars'`（原有 9 个族原封不动）。
- 库结构契约快照：新增迁移 `042` 后同步更新 `backend/testdata/schema/schema.json`（保证 `TestMigrateMatchesPythonSchema` 通过，并按 [backend/testdata/README.md](../../backend/testdata/README.md) 规范在提交信息中附 `testdata:` 说明行）。
- `backend/OWNERSHIP.md`：登记 `md_securities`、`md_daily_bars`、`md_corporate_actions` 三张表归 `marketdata` 独占写。

---

### 5.4 数据源接入、口径还原与网络策略

#### 1. 代理路由与限流隔离（设计者判断）
- **境外/全球源（`yahoo`、`tiingo`、`sec`、`fred`、`nasdaq`）**：沿用现有环境变量（`HTTPS_PROXY` / `HTTP_PROXY` 及 `.env` 中的 `adoptProxy`）。
  - `Tiingo` 客户端（`internal/marketdata/datasource/tiingo`）：读取 `TIINGO_API_KEY`（通过 `Authorization: Token <key>` 请求头发送，**绝不拼在 URL query 里**，同时在 `LoadCredentials` 中调用 `httpx.Secret` 注册全局脱敏）；内置进程级速率保护，遇到 HTTP 429 或配额耗尽明确归类为 `httpx.HTTP429`。
- **中国大陆境内源（`eastmoney`、`tencent`、`csindex`）**：默认构造 `Proxy = nil` 的直连 `http.Transport`（仅当显式设置环境变量 `IA_CN_SOURCE_PROXY` 时才走指定代理），附带常规浏览器 `User-Agent` 与连接池节流（单源默认并发上限与最小间隔保护），避免本机开启海外代理时把境内财经接口绕去海外引发 403/断流。

#### 2. 主备源编排与回退矩阵

沿用现有的 `fetch-1` 回退纪律：主源遇到 `timeout`、`network`、`http_5xx`、`http_429`、`empty` 最终失败时，单次切换备源；`http_4xx`（除 429）、`parse` 或数据库事务失败不切备源，真实请求次数合并记入 `data_fetch_runs`。

| 数据族 | 市场范围 | 主源 | 备源 | 采集与事务行为 |
| --- | --- | --- | --- | --- |
| `md_securities` | `US` / `CN` / `HK` | `US`: SEC `company_tickers` + 内置 ETF/指数种子<br>`CN` / `HK`: 东方财富证券元数据 + 核心指数种子 | `US`: Tiingo Meta（配了 Key 时）<br>`CN` / `HK`: 腾讯行情头元数据 | 仅补齐目标标的可核实的档案字段，首次建档及未完成时自动执行 §5.6 |
| `md_index_bars` | `US` / `CN` / `HK` 核心指数 | `US`: Yahoo Finance<br>`CN`: 东方财富 K 线 (`fqt=0`)<br>`HK`: 东方财富 K 线 (`fqt=0`) | `US`: 东方财富全球指数 / 腾讯<br>`CN`: 中证指数（中证/上证系）/ 腾讯<br>`HK`: 腾讯 / Yahoo Finance | 单事务确保 `md_securities` 存在后写入 `md_daily_bars`（指数无 `md_corporate_actions`） |
| `md_daily_bars` | `US` / `CN` / `HK` 个股与 ETF | `US`: Yahoo Finance<br>`CN`: 东方财富 (`fqt=0` + 分红送配)<br>`HK`: 东方财富 (`116.*` `fqt=0` + 分红拆股) | `US`: **Tiingo EOD**<br>`CN`: 腾讯 (`day` + `qfq` 除权事件)；沪深个股可选 `Tiingo` 第三备源<br>`HK`: **Yahoo Finance** / 腾讯 (`hk*`) | **单标的原子事务**：同时更新 `md_securities`（若带回简称）、追加 `md_daily_bars` 未复权日线与 `md_corporate_actions` 事件 |
| `bars`（现有美股每日族，原位升级） | `US` 个股与 ETF | Yahoo Finance | **Tiingo EOD**（未配 `TIINGO_API_KEY` 时自动仅跑主源） | 保持现有 `POST /internal/collect` 契约完全不变：同一事务内既按旧拆股复权口径写 `price_bars`（含 `olderBarsInTheNewBasis` 逻辑），又同步双写 `md_securities` + `md_daily_bars` + `md_corporate_actions`。裸美股代码的 `stock` vs `etf` 消歧顺序（设计者判断）：① 优先复用 `md_securities` 中已存在的 `(market='US', code)` 记录；② 未登记时读同次 Yahoo Chart 响应自带的 `meta.instrumentType`（`ETF` → `etf`，零额外请求）及内置美股 ETF 集合（`SPY` + `V3.SectorETFs`）；③ 首次走 Tiingo 时优先使用已核实的映射或元数据。类型无法确认时保留旧美股写入，在台账标记 `identity_pending`，下一次采集重试建档，禁止猜作股票 |

#### 3. 四个关键口径与脏数据防御规则

1. **Yahoo 未复权真值逆算规则（防止子区间漏拆股）**：
   - Yahoo `/v8/finance/chart` 返回的 `open/high/low/close/volume` 已被 Yahoo 按「截至请求当天的全部拆股」除权。
   - 因此凡通过 Yahoo 拉取日线写入 `md_daily_bars` 时，若请求的 `end` 早于该市场当前本地日期 `today`，适配器必须将拆股事件查询上界延伸到 `today`（即取满 `[start, today]` 的 `events.splits`），对每一天 $d$ 乘回所有 $t > d$ 的拆股因子 $\prod_{t > d} S_t$ 还原出当日真实未复权成交价（成交量除以同一累积因子并四舍五入为 `int64`），仅将目标区间内的事件按除权前每股口径保存。区间外事件仅用于还原，不入库。若还原所需拆股链不全，禁止写入推测的未复权价。
   - 相反，`Tiingo` 原生同时提供未复权 `open..close, volume` 与全复权 `adjClose`、`splitFactor`、`divCash`：写入 `md_daily_bars` 直接用原生未复权列；当 `Tiingo` 作为备源双写回旧 `price_bars` 时，用截至同一价格基准日的全部后续 `splitFactor` 折算成与 Yahoo 一致的「仅拆股复权 OHLC + 全复权 `adjClose`」。
2. **A 股与港股成交量单位归一**：
   - `md_daily_bars.volume` 对所有 `stock` 与 `etf` 统一定义为**股（shares）**。
   - 东方财富与腾讯的 A 股个股/ETF K 线成交量单位为「手」（1 手 = 100 股），适配器层入库前统一 `× 100`（科创板、北交所及 ETF 在东财/腾讯 K 线接口中的返回单位须在真实响应核对门禁中用当日成交额 `turnover / close` 比值自动验算：若 `turnover / (volume_in_shares * close)` 偏离 `[0.5, 2.0]` 区间则立刻告警拦截，从根本上杜绝乘错 100 倍！）。
   - 港股在东方财富与 Yahoo 中返回单位本身为「股」，结合 `turnover / (volume * close)` 比值同样自动护航。
3. **停牌与残缺行处理**：
   - 停牌日若上游不返回 K 线，或返回 `volume = 0` 且开高低收全空/为 0，一律跳过不伪造日线行（与现有美股 `skipped` 规则一致）。若停牌日上游返回有效前收盘且 `volume = 0`、OHLC 均为正数，仅在真实交易日发生零成交时才保留；A 股全天停牌默认不写 `md_daily_bars` 行。
   - 任何单日记录若违反 `0 < low <= open, close <= high` 或 `volume < 0` 或 `trade_date` 晚于对应市场当前本地日期，整标的按 `httpx.Parse` 失败处理并记入 `data_fetch_runs.failures`。
4. **确定性纯函数复权引擎（`internal/domain/security` 或 `internal/domain/bars`）**：
   - 输入：按 `trade_date` 升序的未复权日线序列 + 按 `ex_date` 升序的有效 `CorporateAction` 序列 + 目标模式（`raw` | `split_only` | `qfq` | `hfq`）+ 标的币种。
   - `split_only`（仅拆股送转前复权）：对每条日线 $d$，取 $\Lambda(d) = \prod_{e > d} S_e$，价格除以 $\Lambda(d)$，成交量乘以 $\Lambda(d)$。
   - `qfq`（标准除权除息前复权）：在每个除权日 $e$，利用前一日未复权收盘价 $C_{\text{prev}}$ 计算单次除权参考价比率：
     $$f_e = \frac{C_{\text{prev}} - D_e + P_{\text{rights},e} \cdot R_e}{C_{\text{prev}} \cdot (S_e + R_e)}$$
     （当 $D_e > 0$ 但 `dividend_currency` 与标的交易币种不同、或分子 $\le 0$ 时，现金分红项置 0 仅算股本项 $1 / (S_e + R_e)$，并在返回元数据中附带 `warnings` 说明，绝不算出负数或零价格）。历史日 $d$ 的前复权价格乘以 $\prod_{e > d} f_e$。
   - `hfq`（后复权）：历史日 $d$ 的价格除以 $\prod_{e \le d} f_e$。

---

### 5.5 `ia-marketdata` 内部接口与跨源对账契约

保持 `ia-marketdata` 仅监听本地回环（`127.0.0.1:8791`，无外网暴露），现有接口签名与行为 100% 保留：
- `POST /internal/collect`（现有，内部 `bars` 族自动获得 `Tiingo` 备源与新旧表双写）
- `POST /internal/backtest/bars`（现有，升级支持 `Yahoo + Tiingo` 主备源拉取美股回测历史）
- `POST /internal/backtest/sectors`、`GET /internal/healthz`、`GET /internal/dbid`（现有不变）

为底座采集与核验新增一个内部接口。在 `internal/clients/marketdata` 采用独立的客户端接口，避免扩展现有 `Client` 使下游测试替身失效。此项为设计者判断。

- **`POST /internal/foundation/collect`**
  - **请求体**：
    - `families`: `[]string` — 非空，允许组合 `["md_securities", "md_index_bars", "md_daily_bars"]`
    - `targets`: `[]string` — 规范化 `security_id` 列表（如 `["CN:stock:600519.SH", "HK:stock:00700.HK", "US:stock:AAPL"]`）；支持传入预设集合开关 `include_core_indices: true` 自动展开 `config/universes/core_indices.json` 中的三市场 13 只核心指数（也可按 `markets: ["US", "CN", "HK"]` 过滤）
    - `start`, `end` 为 `YYYY-MM-DD`。首次建档自动扩展到 §5.6 的历史窗口，后续按请求范围采集并补未完成部分。
    - `session`: `YYYY-MM-DD`，`now`: `RFC3339`（入库 `fetched_at` 与截止时刻）
    - `run_id`, `trigger`: 与 `data_fetch_runs` 台账对齐
    - `verify_backup`: `bool`（可选，默认 `false`；设为 `true` 时对成功取回主源的目标额外拉取一次第一备源，在内存中比对重叠日期的未复权 `close` 相对误差（阈值 `1e-4`）与 `split_factor`（阈值 `1e-4`），对账摘要写入 `data_fetch_runs.detail.parity`，主源入库不受备源限流失败阻断）
  - **响应体**：与 `POST /internal/collect` 同构的 `{ "rows": [...], "write_status": {"written": N, "error": null} }`。

---

### 5.6 按需建档与首次回填

**用户决定**　仅对实际请求的标的建档，首次建档时同步一段历史数据。以下窗口、覆盖判定与重试策略为设计者判断。

#### 范围与触发

- 新接口仅接受显式 `targets` 或主动启用的核心指数集合。先校验身份，再展开、过滤、去重。`markets` 只做筛选，单独传市场不会列举证券。无有效目标、未知数据族、请求的日线类型与目标不匹配且未请求档案时，返回 400，不发起上游请求。即便上游以名录形式返回证券资料，也只保存被请求的记录。
- 首次请求 `md_securities` 自动为股票、ETF 补 `md_daily_bars` 和同期公司行动，为指数补 `md_index_bars`。直接请求日线也自动建档。显式与自动任务合并，同一标的同一区间只拉一遍，正常分页、重试和主动对账除外。已有完整档案单独刷新名称等信息时无需再次拉日线。
- 旧美股 `bars` 日常采集和按需补采复用同一次行情响应完成首轮双写。旧回测接口保持只返回区间数据，绝不通过回测触发建档。新接口独立采集只写底座和台账，避免手工历史回填反向改动线上美股数据。

#### 回填区间

- 以标的交易所当地日期计算。`end` 默认取 `session`，要求 `start ≤ end ≤ session`。截至 `now`，窗口最晚取不超过 `end` 的最近已收盘交易日 E。使用可核验的交易所日历与实际收盘时间，覆盖节假日、港股半日市和美股夏令时。缺少日历依据时保留待确认状态，不把盘中价格写成收盘值。
- 首次回看 **420 个自然日**，沿用美股 `collect.historyDays`，通常可供 200 日均线使用。请求范围默认从 `end - 420 天` 开始。首次起点取请求起点与 `E - 420 天` 中较早的日期，若有确证的上市日或指数起算日，再把起点限制到该日及以后。起止日均含。显式更早的起点允许加深历史，首次只请求一天也会自动向前补。上市时间短的标的只保存实际可得历史，不能把源截断误判为刚上市。
- 后续日线请求按给定区间执行，缺省沿用 420 天滚动窗口以发现修订。对同一标的，合并本次区间与首次未完成部分，仅补当前截止时刻允许获取的历史。原首次窗口固定，已完成的部分不会因时间推移被反复初始化。以交易所日历、上市日期、已证实的停牌及接口分页结束标记核对覆盖，跳过已确认的非交易日，未知缺日留缺口。禁止用上一日价格补齐。指数无需公司行动。

#### 事务、补跑与记录

- 每个标的先完成网络获取和校验，再按统一证券标识加事务锁并重读状态。档案、有效日线、已核实事件和进度在同一事务提交。旧美股双写也使用这把锁。重复或并发请求合并已覆盖区间，数据相同不追加修订，较早的响应不得覆盖较新的结果。
- 档案身份已核实但没有可用历史时保留 `pending`，有部分行情或缺事件覆盖时为 `partial`。仅当有效范围内日线和适用的事件查询均可确认完整时才记 `complete`。完整查询返回零事件也算已核实。源明确截断、分页中断、未知缺日或事件接口不可用均要留痕。失败结果不得清除以前的有效事件。数据库事务失败整体回滚，未提交的新标的下次仍走首次建档。其他标的继续按原有数据库可用性规则处理。
- 不设额外定时任务。下次对该标的发起档案或行情采集时重试缺口，重跑使用新 `run_id`，行级去重与运行编号无关。状态与进度从档案恢复，不能依赖可能被截断的台账明细。
- 新接口按实际执行的数据族各返回一行，自动增加的日线族也计入 `rows`。台账用 `job=foundation`、`scope=family`，在 `detail` 记录自动触发原因、每个标的请求和实际区间、首末有效日、缺口、事件覆盖、来源及新增行数。仅档案成功时不能宣称回填成功。日线可用但覆盖不足的族返回 `partial`，全部目标无可用行情时返回 `failed`。旧美股请求保留原族数、口径和成功判定，底座不完整的情况由档案记录。台账写入失败经 `write_status.error` 单独报告。

---

## 6. 真实响应核对门禁与验收标准

吸取之前 v3.4「只靠手写夹具假设厂商字段与单位」的教训，本次实施包含一道**实网响应核对与回归夹具固化门禁**（在独立测试库/内存校验中执行，不污染线上真实库）：

1. **代表性标的实测矩阵与回归样本**
   - 实测须遵守各平台免费许可。可提交的夹具仅保留允许存储与分享的脱敏内容，受限数据在本地核对，仓库用合成样本覆盖同一规则。
   - **美股**：`US:stock:AAPL`（含历史拆股与分红，核对 Yahoo 逆算未复权价 vs Tiingo 原生未复权价逐日一致）、`US:stock:NVDA`（2024-06-10 10 拆 1 大比例拆股，重点验证 `end < 2024-06-10` 子区间逆算）、`US:etf:SPY`、`US:index:SPX`、`US:index:NDX`。
   - **A 股**：`CN:stock:600519.SH`（沪市主板高价股+高派现）、`CN:stock:002594.SZ`（比亚迪，2025-07-29 高送转除权样例）、`CN:stock:688981.SH`（科创板，核对成交量手/股单位）、`CN:stock:300750.SZ`（创业板）、`CN:stock:835185.BJ`（北交所，核对东财/腾讯支持度）、`CN:etf:510300.SH`、`CN:index:000300.SH`、`CN:index:000001.SH`。
   - **港股**：`HK:stock:00700.HK`（腾讯控股，核对 5 位码转 Yahoo `0700.HK` 及港币分红）、`HK:stock:00005.HK`（汇丰控股，4 位前导零转换 `0005.HK`）、`HK:etf:02800.HK`、`HK:etf:82800.HK`（人民币柜台 5 位码保留）、`HK:index:HSI`、`HK:index:HSTECH`。
2. **跨源对账通过标准**：
   - 美股 `Yahoo`（逆算未复权）与 `Tiingo`（原生未复权）在上述股票和 ETF 样本近 2 年重叠交易日的 `open/high/low/close` 相对误差 $\le 10^{-4}$，拆股日与比例 100% 一致；
   - A 股 `东方财富` 与 `腾讯财经`（Tiingo 仅在实测支持时参与）在样本近 1 年重叠交易日的未复权 `close` 完全一致（误差 $\le 0.01$ 元），`turnover / (volume * close)` 均落在合理均价区间 `[0.85, 1.15]`（证明手/股换算零错误）；
   - 港股 `东方财富`、`腾讯财经` 与 `Yahoo Finance` 在样本近 1 年重叠交易日的未复权 `close` 误差 $\le 0.01$ 港元。
3. **兼容与架构红线验收**：
   - `internal/archtest` 全部通过；
   - 现有 `marketdata`、`research`、`portfolio`、`agent`、`scheduler`、`gateway` 全套测试（含 `TestCollectionWritesLikePython` 金样测试）零回归通过；
   - 未配置 `TIINGO_API_KEY` 时服务正常启动、美股照常跑 Yahoo、无未捕获报错；模拟 Yahoo 503 且 Tiingo 有效时正确双写 `price_bars` 与 `md_*`。若 Tiingo 密钥无效，明确报告备源失败，保留既有数据。日志和台账不得出现密钥。

---

### 按需建档验收

1. 空目标或只传市场返回 400，启动、迁移均不导入名录。指定腾讯控股 `0700.HK` 和 `00700.HK` 的完整标识后只建一档。单独请求档案也自动回填，只请求日线可同时建档。选择港股核心指数时只处理该市场的三只指数，零公司行动行。
2. 固定各市场时钟，覆盖当日盘中、半日市、长假、新上市、停牌、历史截止日和显式更长区间。首轮验证实际请求边界、返回行数与事件，不能只断言有一行历史。相同请求重放和两次并发首次采集均不增加重复版本。
3. 模拟分页截断、备源仅有价格、数据库回滚与进程重启。检查进度可恢复，补全后才转 `complete`。确认单独刷新已完成档案不拉历史，旧美股双写不重复取同段行情，回测请求对三张底座表零写入。

## 7. 留给实施者的空间

以下实现细节由实施者在不违背上述契约的前提下自行决定：

- `internal/marketdata/datasource/{tiingo,eastmoney,tencent,csindex}` 各包内部的具体 HTTP DTO 结构、JSON 解析辅助函数与单源节流参数（建议境内源默认单源并发 2–4、间隔 100–200ms）。
- 东方财富与腾讯除权分红接口的具体分页/过滤参数写法（以第 6 节实测响应最稳、字段最全的端点为准；若 `US:index:IXIC` 在东财全球指数代码与预期不同，可在实测后更新 `core_indices.json` 的 `vendor_symbols` 并以腾讯 `us.IXIC` 为备源）。
- `internal/domain/security` 与纯函数复权引擎的具体文件名与函数签名拆分。
- `config.Assistant` 中是否暴露可选的多市场采集并发数配置键（缺省可直接复用 `CollectWorkers` 并提供安全默认值）。
