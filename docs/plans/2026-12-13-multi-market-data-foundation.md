# 三市场个股与指数日频数据底座 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 ia-marketdata 为美股、A 股、港股的个股与 13 只核心指数按需建档，首次同步历史日线，保存可追溯的未复权行情与公司行动，支持缺口重试及免费备源。

**Architecture:** 现有 Go 服务在同一 PostgreSQL 库内独占写三张 md_* 表。数据源负责读取原始证据，纯函数处理身份、日历、口径和复权，采集层决定请求、降级与记账。旧美股采集仅为已确认个股双写，回测只读。

**Tech Stack:** Go 1.23、Gin、GORM、pgx、shopspring/decimal、go-yfinance v1.8.0、PostgreSQL 17。沿用现有依赖。

**Spec:** [2026-12-13 多市场日频数据底座设计](../specs/2026-12-13-multi-market-data-foundation-design.md)（用户批准的版本为 97319784，含移除新增 ETF 支持的决定）。实施者同时阅读设计与本计划。

## Global Constraints

- 在 $W 即本仓库的 `.worktrees/2026-12-13-多市场数据底座` 内执行，分支 `feature/2026-12-13-多市场数据底座`。以下文件相对 $W，命令从 $W 开始，括号中切换工作目录。工作树共享本机生产环境，测试不得加载生产库连接。只使用本机 55433 的一次性库和临时配置、证据目录。
- 只做 US/CN/HK 的 stock、index，按需采集。无全市场导入，无新增 ETF、实时、新闻、财务、用户查询、CLI、调度或页面。保留旧美股 ETF 和现有工具契约，不动 research、portfolio、agent、scheduler、gateway、frontend 的业务代码。
- 遵循 [表归属](../../backend/OWNERSHIP.md) 和 `internal/archtest`。datasource 只使用同层包、允许的 platform 包、标准库和 decimal，go-yfinance 仅在 yahoo 内使用。domain 无网络、配置、数据库。repository 只引用本服务 model、repository、domain 及允许的数据库依赖。依赖方向由 collect 汇合。
- 金额、比例用 decimal，价格入库保留 6 位，成交额 4 位，比例 8 位。trade_date 和 ex_date 用当地日历日，fetched_at 用请求 now 的 UTC 时间。时间、HTTP、睡眠均可替换。先过滤 cutoff 再选最新修订。
- 只接免费接口。新注册仅涉及 Tiingo，密钥只由环境或本地 .env 加载。沪深个股在 Tiingo 的代码、权限及调整口径须实测。没有证据的覆盖标为未验证，不能用付费接口或填造行情代替。
- 每个 Task 按红灯、实现、绿灯、审查、提交执行。先写测试，运行该节聚焦命令确认预期失败。修复后重跑同一命令，要求 PASS 且无意外 SKIP。每个 Task 一轮独立审查，修复由编排者核对差异与相关测试，不派复审。实现用 sonnet，审查用 opus。任务进度记在执行记录中，已提交的计划只增不改。
- 前五项只跑各自相关测试。仅收尾跑一次 `go vet ./...`、带一次性库变量的 `go test ./...`、`go test -tags fakescript ./...` 以及 `cd frontend && npm test && npm run build`。全分支审查只在收尾进行一次，兼作收尾任务审查。修改冻结夹具的提交须含 `testdata:` 说明行，见 [夹具规则](../../backend/testdata/README.md)。
- 新增迁移 042，不改 001–041。合并、真实库迁移、生产回填和 PM2 重载均不在本次计划执行范围内。上线另按仓库流程备份、确认和验收。

## Review Focus

1. Yahoo 历史请求结束在拆股之前，仍要还原当时成交价，不能把窗口以后的数据作为当时记录入库。T1、T3、T5。
2. 第一次建档被限流截断，重启后较早响应又晚到，不能丢缺口、降级已有字段或产生重复版本。T2、T4。
3. 港股半日市、美国夏令时、长假或日历未公布时，不能把盘中记录标成收盘。T1、T4。
4. 备源只给价格、公司行动更换日期或 H 股以不同币种宣派时，不能撤销有效事件或混算现金。T1、T2、T3。
5. 旧请求携带 SPY、QQQ、名单外基金或未知代码且 Yahoo 故障时，不消耗新增备源额度，不误建股票档案。T4、T5。

## 执行顺序与依赖

| Task | 交付与文件边界 | 前置 | 可并行工作 |
| --- | --- | --- | --- |
| T1 | domain/security 纯函数及配置种子 | 无 | 与 T3 同时开始 |
| T2 | 迁移、model、repository、结构快照、归属 | T1 | 可与 T3 并行，layout_test.go 由 T2 持有 |
| T3 | datasource、凭据、厂商样本验证 | 无 | 独立于 T1、T2，独占 assistant.go 和上游 DTO |
| T4 | 统一采集、台账、内部 HTTP 与客户端 | T1、T2、T3 | 串行，持有新增接口和装配入口 |
| T5 | 旧美股适配与回测兼容 | T4 | 串行，接手 collect 与服务装配文件 |
| T6 | 跨层实测、运维文档、全套回归 | T5 | 串行 |

共享接口由生产方定义，消费方只做转换。并行时各自按路径暂存，禁止 `git add .`。T1 与 T3 共享的市场、类型、日期按设计 §5.1、§5.6 的字符串语义交换，T4 负责转换两侧类型。没有新增前端任务。

实施时先设 `W=$(git rev-parse --show-toplevel)` 并核对分支。用 [一次性库说明](../../backend/testdata/README.md) 启动或复用测试集群。以下在同一 shell 运行，建库失败即停止使用该库名。并行执行时将成功创建后的测试库变量传给各执行者，每个测试仍通过 `dbtest.Schema(t)` 隔离。

~~~bash
unset MD_TEST_DB INVESTMENT_ASSISTANT_TEST_DATABASE_URL
createdb -h 127.0.0.1 -p 55433 -U test "p42_foundation_$$" &&
  export MD_TEST_DB="p42_foundation_$$" &&
  export INVESTMENT_ASSISTANT_TEST_DATABASE_URL="postgresql://test@127.0.0.1:55433/$MD_TEST_DB"
~~~

---

### Task 1: 证券身份、交易日历、回填区间与复权纯函数

**Files:** 新建 `backend/internal/domain/security/{identity,calendar,coverage,adjust,validate}.go` 和对应的 `_test.go`。新建 `config/universes/core_indices.json`、`config/calendars/{us,cn,hk}.json`。沿用 `backend/internal/domain/calendar/calendar.go` 的美股日期语义，保持 `identity.StockID` 及原美股日历不变。

**Interfaces:** domain/security 定义 `ID{Market, AssetType, Code string}`、`Span{Start, End time.Time}`、`Calendar`、`Bar`、`Action`、`Gap{Span Span, Kind, Reason string}`。Bar 和 Action 使用设计 §5.3 的经济字段，日期用 UTC 零点表示当地日期，金额为 decimal.Decimal，可空值用指针。导出 `ParseID(string) (ID,error)`、`(ID) String() string`、`LastClosed(Calendar,time.Time,time.Time) (time.Time,bool)`（end、now）、`InitialSpan(Span,time.Time,*time.Time) (Span,bool)`（请求、E、上市日）、`MergeSpans([]Span) []Span`、`Validate(ID,Bar,time.Time) error`、`Adjust([]Bar,[]Action,string,string) ([]Bar,[]string,error)`（模式、币种）、`RestoreRaw([]Bar,[]Action,Span) ([]Bar,error)`。配置文件读取放在 T4。

- [ ] **1.1 写失败测试。** 下列为独立具名用例的核心断言，表驱动输入同时覆盖设计 §5.1、§5.2 和 §6。测试在本包内构造值，禁用当前时钟。

~~~go
// TestParseID
id, err := ParseID("HK:stock:0700.HK")
if err != nil || id.String() != "HK:stock:00700.HK" { t.Fatal(id, err) }
// TestSplitAfterWindow，输入仅含 6 月 7 日收盘 120、量 1000，6 月 10 日因子 10
if !raw[0].Close.Equal(decimal.NewFromInt(1200)) || raw[0].Volume != 100 || len(raw) != 1 { t.Fatal(raw) }
// TestInitialSpan，只有一天的请求且无已知上市日
if !got.Start.Equal(e.AddDate(0, 0, -420)) || !got.End.Equal(e) { t.Fatal(got) }
~~~

- [ ] **1.2 补全边界并确认红灯。** `TestLocalClose` 固定纽约夏令时 19:59/20:00 UTC、冬令时 20:59/21:00 UTC，港股半日市用夹具公布的实际收市时刻前后一秒，长假回退，未知日历返回 false。`TestActionModes` 前收 100、派 2、拆 2 得 qfq 前价 49、split_only 前价 50、hfq 除权日 49 还原 100。`TestRightsAndCurrency` 10 配 3、价 10、前收 100 校验因子 103/130，异币或非正分子只用股本项并告警。`TestValidate` 拦截未来日、非法高低价、负量、100 倍量差。运行 `(cd backend && go test -count=1 ./internal/domain/security)`，预期缺少导出符号。
- [ ] **1.3 实现身份与种子。** BRK.B → BRK-B，沪深京须有后缀，港股补到五位。拒绝裸 A 股、未知市场和 etf。按 §5.2 固定 US 的 SPX、NDX、IXIC、DJI，CN 的 000001.SH、399001.SZ、000300.SH、399006.SZ、000688.SH、000905.SH，HK 的 HSI、HSCEI、HSTECH。每项含名称、币种、显式厂商映射。`TestCoreIndices` 断言 4/6/3、无重复和档案类型正确。
- [ ] **1.4 实现日历和窗口。** 日历文件记录交易所、来源链接、核对日期、有效起止、停市及特殊收盘时刻。核对 NYSE/Nasdaq、沪深京交易所和 HKEX 公告，覆盖 §6 样本及最近 420 天。按 America/New_York、Asia/Shanghai、Asia/Hong_Kong 处理。取不晚于 end 且在 now 已收盘的 E，起点为 max(已知上市日, min(请求起点, E−420 天))。空范围不造行，未知日期保留 calendar 缺口。合并同类相交或相邻区间。
- [ ] **1.5 实现校验与调整。** 遵循 §5.4.3 公式，先去撤回事件，再按除权日排序。前复权只用严格晚于该日的因子，后复权包含当日。使用真实前一交易日收盘，缺前收或缺配股价时明确返回不完整原因。raw 保持输入不变，split_only 反向调整股数，qfq/hfq 保留原成交量。逆算需完整拆股链，最后才舍入并检查 int64 越界。`TestInactiveAndIncomplete` 检查撤回、缺前收、同日送转和现金合并、逆拆股与舍入。
- [ ] **1.6 复跑 1.2 要求 PASS，审查后提交。** `git add backend/internal/domain/security config/universes/core_indices.json config/calendars && git commit -m "feat: 定义多市场个股与指数身份、收盘日历和复权计算"`

### Task 2: 迁移、版本化仓储与断点恢复

**Files:** 新建 `backend/migrations/042_multi_market_foundation.sql`、`backend/internal/marketdata/model/foundation.go`、`backend/internal/marketdata/repository/{foundation,actions,foundation_test,actions_test}.go`。修改 `backend/OWNERSHIP.md`、`backend/internal/platform/config/layout_test.go:122`、`backend/internal/platform/db/migrate_test.go:78-81,100-213`、`backend/testdata/schema/schema.json`。

**Interfaces:** 使用 T1 的 `security.ID/Bar/Action/Span/Gap`。model 定义 `Profile`（§5.3 档案字段，嵌入 Progress）、`Progress{InitialStart,InitialEnd *time.Time; InitialStatus string; InitialGaps []security.Gap}`、`Batch`（档案、行情、事件、覆盖范围、来源、主备标记、ActionsComplete、RunID、FetchedAt）、`Receipt{Profiles,Bars,Actions int; Progress Progress}`。repository 导出 `LoadProfile(*gorm.DB,security.ID) (*model.Profile,error)`、`LoadHistory(*gorm.DB,security.ID,security.Span,time.Time) ([]security.Bar,[]security.Action,error)`、`StoreFoundation(*gorm.DB,model.Batch) (model.Receipt,error)`。后者必须运行于调用方事务内，先锁再读。

- [ ] **2.1 写失败测试。** 用现有 `repository_test.open(t)` 和 `dbtest.Schema(t)`。`TestFoundationRevision` 对同一批写两次，改价再写一次，旧 cutoff 仍读到旧价。`TestFoundationRollback` 在档案写入后制造事件约束失败，三张表均无半成品。`TestConcurrentFirstFill` 用两个独立连接使旧响应后提交，确认版本唯一且状态不倒退。

~~~go
// TestFoundationRevision
if first.Bars != 1 || repeat.Bars != 0 || corrected.Bars != 1 { t.Fatal(first, repeat, corrected) }
if len(atOldCutoff) != 1 || !atOldCutoff[0].Close.Equal(decimal.NewFromInt(100)) { t.Fatal(atOldCutoff) }
// TestActionWithdrawal，备源缺失、一次主源缺失、同一 run 重放、第二次独立主源确认
if !afterBackup.Active || !afterFirst.Active || !afterReplay.Active || afterSecond.Active { t.Fatal("withdrawal") }
~~~

- [ ] **2.2 运行聚焦测试。** 先确认缺仓储符号或缺 042。数据库测试必须实际连接一次性库。

~~~bash
(cd backend && go test -count=1 -v ./internal/platform/config ./internal/platform/db ./internal/marketdata/repository -run 'Test(RepositoryLayout|MigrateAppliesAllInOrder|MigrateMatchesPythonSchema|Foundation|ConcurrentFirstFill|ActionWithdrawal|ActionCorrection)')
~~~

- [ ] **2.3 写迁移。** 逐项采用 §5.3 列、精度、外键、唯一键、CHECK 和索引，类型限定 stock/index。原 price_bars.source 保留 yfinance、stooq 并增加 tiingo，data_fetch_runs.family 保留全部旧值并增加 md_securities、md_index_bars、md_daily_bars。实际迁到 041 后先查 pg_constraint，若旧 scope 仍仅限 family/ticker，精确放宽到兼容 daily、screen_new_members，保留 ticker 非空联动检查。`TestFoundationMigration` 对 041 数据执行升级、直接重复执行 042，验证旧行和索引未改、三个表无种子；检查无 ETF 类型、无按市场拆 schema。登记归属。
- [ ] **2.4 实现幂等仓储。** `pg_advisory_xact_lock(hashtext(?))` 键为 `md_security:<ID>`。锁内重读，按字段保留已知名称、币种、成交额及前收，旧批次可补空缺，不覆盖较新结果。按 §5.3 比较经济值，只有变化才追加。先按 fetched_at 过滤，再选每日期最大 revision，最后过滤 inactive。初始进度只合并已证实范围，服务重启从档案恢复。`TestFoundationOptionalFields` 校验空字段不抹值、仅来源变化不增版。
- [ ] **2.5 实现事件修订。** 备源事件不完整时跳过事件，完整备源只补缺。原主源明确取消或两次独立、完整、覆盖同一天的主源重查且排除日期迁移后才撤回。用档案 `initial_gaps` 中独立的 `action_review` 记录待核实日期、来源、首次缺失 run_id 和版本（由 model 层的 `ActionReview` 序列化为带类型的 JSON 项，读回时与 `Progress.InitialGaps` 分开，不能把审核项当成缺失交易日），重放不累计，事件重现即清除。日期迁移有歧义时保留证据并记待核实，禁止自动撤回。`TestActionCorrection` 覆盖分页不完整、日期迁移、同日修订与明确取消。
- [ ] **2.6 同步结构契约。** 两处文件共三个数量断言及对应消息更新为 42。通过一次性库按 `migrate_test.go` 中 `snapshot` 的现有 pg_catalog 查询、排序和 schema 占位规则导出 JSON，手工核对 diff 仅涉及三张新表及目标约束。临时导出入口不提交，不在常规测试中覆盖期望值。复跑 2.2，确认二次迁移执行零项及结构快照一致。
- [ ] **2.7 审查并提交。**

~~~bash
git add backend/OWNERSHIP.md backend/migrations/042_multi_market_foundation.sql backend/internal/marketdata/model/foundation.go backend/internal/marketdata/repository/{foundation,actions,foundation_test,actions_test}.go backend/internal/platform/config/layout_test.go backend/internal/platform/db/migrate_test.go backend/testdata/schema/schema.json
git commit -m 'feat: 保存多市场档案、原始日线和公司行动修订' -m 'testdata: 迁移 042 新增三张底座表并更新来源与采集约束的结构快照'
~~~

### Task 3: 免费上游、真实样本与凭据隔离

**Files:** 新建 `backend/internal/marketdata/datasource/feed/{types,transport,transport_test}.go`，`backend/internal/marketdata/datasource/{tiingo,eastmoney,tencent,csindex}/{client,client_test}.go`，`backend/internal/marketdata/datasource/{yahoo,sec}/{foundation,foundation_test}.go`，`backend/internal/marketdata/datasource/feed/live_test.go`（外部测试包），`backend/internal/platform/config/marketdata_test.go`。修改 `backend/internal/platform/config/assistant.go:185-196`、`backend/internal/marketdata/datasource/yahoo/{chart.go:48-125,source.go:48-59,yahoo.go:92-131}`。可提交的最小样本放在各适配器包内 `testdata/`。

**Interfaces:** 仅在 datasource 层共享 `feed.Request{Symbol,Market,AssetType,Zone string; Start,End,Basis time.Time}`，Basis 为取数时厂商实际调整基准日。`feed.Source` 提供 `Fetch(context.Context,feed.Request) (feed.Result,error)`，`feed.Directory` 提供 `Lookup(context.Context,feed.Request) (feed.Metadata,error)`。Result 含 `Metadata`、`[]feed.Bar`、`[]feed.Action`、`BarsComplete`、`ActionsComplete`、`[]feed.Gap`、`[]httpx.Attempt`。保留原始报价、价格口径、币种、单位、adjusted close、事件及原始说明，缺失和零值分开。`feed.Options` 注入 HTTP 客户端、时钟、节流器及凭据，每个新厂商包提供 `New(feed.Options) *Client`。Yahoo 和 SEC 扩展现有 Client、Edgar，保留原方法。config.Credentials 增加 `TiingoAPIKey` 和 `CNSourceProxy` 字符串。

- [ ] **3.1 写离线失败测试。** `TestFoundationFeed` 在各包使用 httptest 或 RoundTripper，断言代码、日期、分页、原始字段、空响应、错误分类、字段缺失与币种。`TestFoundationTransport` 检查请求头、代理和重定向，`TestFoundationCredentials` 检查缺键可启动、环境覆盖、热重读与错误脱敏。

~~~go
// TestFoundationTransport，用虚构值 fixture-key
if r.Header.Get("Authorization") != "Token fixture-key" || strings.Contains(r.URL.String(), "fixture-key") { t.Fatal("token placement") }
// TestFoundationFeed，港股人民币宣派、港币实际派发
if a.DividendCurrency != "HKD" || !a.CashDividend.Equal(decimal.RequireFromString("1.08")) { t.Fatal(a) }
~~~

- [ ] **3.2 先运行命令确认缺少 feed 实现。**

~~~bash
(cd backend && go test -count=1 ./internal/marketdata/datasource/... ./internal/platform/config -run 'Test(Foundation|EveryRequestSharesOneAuthentication|CalendarAnswer|CalendarFailures)')
~~~

- [ ] **3.3 实现网络层。** 每次加载 `TIINGO_API_KEY` 并调用 `httpx.Secret`，只用 Authorization 头，禁止跨域转发。境外沿用代理，境内克隆 Transport 并设置 Proxy=nil，只有 `IA_CN_SOURCE_PROXY` 显式启用才走代理。单源并发 2、间隔 200ms 起步。进程共享 Tiingo 请求预算，按 50/小时、1000/天、每月 500 个不同代码及实际免费额度中更严者限制，429 立即记录并冷却。`TestFoundationQuota` 用假时钟验证并发第 51 次不出网、切换采集请求不重置、无密钥零调用。禁止在错误、URL、台账和样本中保存凭据。
- [ ] **3.4 先核对真实格式。** 创建 `TestFoundationLiveSources`，带 `//go:build live` 且要求 `IA_MD_LIVE=1`，只发少量只读请求，不写业务库。覆盖 §6.1 代表样本与全部 13 个指数。每个来源核实代码、市场、时区、历史起止、拆股和分红单位、分页末页、成交量与成交额。记录结果供 T4 选路、T6 复核。无权限或不可达的源明确报告，继续验证其余市场。原文仅存临时目录，仓库仅放许可允许的脱敏或合成样本。
- [ ] **3.5 实现美股及 Yahoo。** Yahoo Chart 在同一响应解析 instrumentType 和事件，保留旧 DailyBars 路径和认证复用。历史逆算所需事件取到 Basis，输出行情限目标窗口。Tiingo 使用 `/tiingo/daily/{symbol}` 与 `/tiingo/daily/{symbol}/prices`，区分原价、adjClose、splitFactor、divCash。SEC 复用 company_tickers 取目标元数据，缺失交易所或类型不编造。`TestFoundationYahooSplit` 核对窗口外拆股、无额外重复历史请求和旧解析结果。
- [ ] **3.6 实现境内及港股适配。** 东方财富取分市场元数据、`fqt=0` 日线与独立送配分红，腾讯取原始 day，禁止将 qfqday 当作原价。中证只选经实测映射的指数。港股按柜台实际币种，优先采用交易币种的实际派发额，保留宣派摘要。A 股每十股参数转每股，送转因子含原股。`TestFoundationPagination` 校验重复页、截断、无事件与不提供事件的差异。按品种、区间、分页和事件类别确定 ActionsComplete。无法确认时返回 false。
- [ ] **3.7 复跑 3.2，运行实测并分别列出已核实与受限项。** `(cd backend && IA_MD_LIVE=1 go test -tags live -count=1 -v ./internal/marketdata/datasource/feed -run '^TestFoundationLiveSources$')`。只使用已配置的凭据，严禁将密钥写进命令。无可用主备组合的品种保留失败证据，不能算作通过。
- [ ] **3.8 审查后提交。** `git add backend/internal/marketdata/datasource/{feed,tiingo,eastmoney,tencent,csindex,yahoo,sec} backend/internal/platform/config/{assistant,marketdata_test}.go`，核对暂存清单无原始响应，再执行 `git commit -m 'feat: 加入三市场免费行情源和隔离的凭据与限流策略' -m 'testdata: 为行情适配器增加可公开的最小回归样本'`。

### Task 4: 按需采集、恢复、对账与内部契约

**Files:** 新建 `backend/internal/marketdata/collect/{foundation,foundation_config,foundation_sources,foundation_tally}.go` 及同名 `_test.go`，`backend/internal/marketdata/handler/{foundation,foundation_test}.go`、`backend/internal/clients/marketdata/{foundation,foundation_test}.go`。修改 `backend/internal/marketdata/{service.go:61-122,server.go:16-26,collect/service.go:27-39,handler/collect.go:28-32}`。复用现有 `collect/deps.go` 事务、`repository/fetch_runs.go` 追加方法与 `clients/marketdata/client.go` 的 post。

**Interfaces:** 客户端包定义 `FoundationRequest`，字段 `Families,Targets,Markets []string`、`IncludeCoreIndices,VerifyBackup bool`、`Start,End,Session,RunID,Trigger string`、`Now time.Time`，JSON 键按 §5.5。独立 `FoundationClient` 暴露 `CollectFoundation(context.Context,FoundationRequest) (CollectResponse,error)`，用 `NewFoundation(string,*http.Client) FoundationClient` 构造，不扩展旧 Client。服务端 `collect.Service.CollectFoundation(context.Context,FoundationInput) ([]model.FetchRun,WriteStatus,error)`，FoundationInput 在 collect 内定义同字段，handler 转换。`collect.Foundation` 持有 T2 仓储依赖、按请求装配的 T3 源和 T1 配置。`Normalize(feed.Result,security.ID,security.Span,time.Time) (model.Batch,error)` 在 collect 内完成校验转换。T5 复用该方法。

- [ ] **4.1 写契约和编排测试。** `TestFoundationRequest` 测空列表、未知类型、仅市场、非法日期、无效组合全部 400 且出站计数为零。`TestFoundationExpansion` 测仅请求 HK 核心指数时 3 个目标，首次档案自动加入指数族，重复代码合并。`TestFoundationClient` 检查路径、JSON、503 和传输失败。`TestFoundationRecovery` 在一次性库重建 Service 实例，截断后仅补原窗口缺口。

~~~go
// TestFoundationRecovery，首次只取到部分价格，第二次补全，第三次仅刷新档案
if first.InitialStatus != "partial" || second.InitialStatus != "complete" || thirdHistoryCalls != 0 { t.Fatal(first, second, thirdHistoryCalls) }
// TestFoundationExpansion
if len(rows) != 2 || rows[1].Family != "md_index_bars" || rows[1].TargetCount != 3 || actions != 0 { t.Fatal(rows, actions) }
~~~

- [ ] **4.2 确认红灯。**

~~~bash
(cd backend && go test -count=1 -v ./internal/clients/marketdata ./internal/marketdata/handler ./internal/marketdata/collect ./internal/marketdata -run 'Test(Foundation|Healthz|WithoutADatabase|RefusedRequests|ErrorBodies)')
~~~

- [ ] **4.3 规划请求。** 从 RepoRoot 读取 T1 文件，校验身份后按 §5.6 展开、筛选、规范化、去重。每个目标先只读 Profile。首次缺档自动补档和行情，已完整仅刷新档案时跳过行情，单日首次请求仍向前补 420 个自然日。后续日线按请求窗口合并初始缺口，按 E 截断，明确上市前和已确认停牌不计缺口。未覆盖日历、异常缺日、截断或事件不可用分别保留原因。`TestFoundationIntervals` 检查新上市、长假、历史截止、更长区间及完整重放。保留固定初始窗口，不能因后续 now 改写初始范围。
- [ ] **4.4 接源与校验。** 严格按设计 §5.4.2 各行顺序选择已验证映射，按现有 fetch-1 策略处理主源，只有 timeout/network/http_5xx/http_429/empty 允许尝试后续可用源，每个备源一次，合计真实 attempts，parse、其他 4xx 与落库失败不切源。禁止在事务里联网。通过 T1 逆算、日历、OHLCV 与单位校验，拒绝类型冲突。`TestFoundationFallback` 覆盖 429、403、畸形响应、空页、备源无事件、两源失败和失败目标不影响其他目标。
- [ ] **4.5 落库和记账。** 每个标的一笔 T2 事务，已确认身份但无有效日线保留 pending，部分日线或缺事件为 partial，只有覆盖完整才 complete。指数无需事件。实际执行各族独立记 `job=foundation`、`scope=family`，档案先于自动补出的族，同一族仅一行。按 §5.6 记录来源、实际窗口、触发原因、缺口、行数、失败、`actions_skipped_on_backup` 和进度。可用但覆盖不足记 partial，全部无可用行情记 failed，不改旧 Tally 成功语义。`TestFoundationLedger` 校验目标明细截断不影响状态恢复，台账失败体现在 write_status.error，数据库不可用转 503。
- [ ] **4.6 实现主动对账。** `verify_backup=false` 时主源成功不额外访问。为 true 时仅对主源成功的日线目标请求首个可用备源，按共同交易日比较原始 close 相对误差和 split_factor 差异，阈值均为 1e-4。记录 `detail.parity` 中样本数、缺失日、差异及最大误差，零重叠、事件覆盖不完整、备源失败标为不可核验，不覆盖主源。`TestFoundationParity` 断言等于阈值通过、超过阈值记录、无重叠不报成功、对账失败不撤销主源写入。
- [ ] **4.7 装配并复跑 4.2。** 增加独立 handler.FoundationService 与注册函数，由 server.New 对实现新接口的真实服务注册 `POST /internal/foundation/collect`，保持旧测试替身可用。沿用 detached、错误 JSON 和客户端超时语义。`TestFoundationHTTP` 通过真实 Gin 路由和独立客户端访问 httptest 服务，检查新接口只写 md_* 与台账，旧 price_bars 行数不变。
- [ ] **4.8 审查并提交。** `git add backend/internal/clients/marketdata/foundation*.go backend/internal/marketdata/{service,server}.go backend/internal/marketdata/collect/{foundation*,service}.go backend/internal/marketdata/handler/{foundation,foundation_test,collect}.go && git commit -m 'feat: 支持按需建档、历史补采和多市场行情对账'`

### Task 5: 美股旧入口兼容、双写和回测备源

**Files:** 新建 `backend/internal/marketdata/collect/{legacy_bars,legacy_bars_test}.go`。修改同目录 `adapter_bars.go:22-39,85-199`、`registry.go:82-110,261-342`、`service.go:79-96`、`tally.go:29-54,107-130`、`adapters_yahoo_test.go`、`service_test.go`、`writes_test.go`，以及 `backend/internal/marketdata/service.go:61-122` 和 `reload_test.go`。

**Interfaces:** 保留 `BarSource.DailyBars` 与旧 `Service.BacktestBars` 的签名。在 `collect.Datasources` 注入可选 `LegacyBars`，其 `Fetch(context.Context,Request,bool) (BarRows,error)` 以 bool 表示只读回测。`BarRows` 增加可空 `Foundation *model.Batch`、来源、身份待确认标记和请求记录。旧测试源未实现新能力时仍走原逻辑。沿用 `storeBars` 的事务，消费 T4 Normalize 和 T2 StoreFoundation。

- [ ] **5.1 写回归与故障测试。** `TestLegacyETFIsolation` 覆盖 SPY、QQQ、自定义行业基金、上游标为基金及未知类型，含 Yahoo 失败。`TestLegacyStockFallback` 预置已核实的 NVDA，Yahoo 503 后 Tiingo 返回原价及完整事件，核对 OHLC、量、adj_close、split_factor、来源、合计请求数。`TestLegacyAtomic` 强制第二张表写失败，检查新旧写入一起回滚。

~~~go
// TestLegacyETFIsolation
if tiingoCalls != 0 || foundationRows != 0 || oldBars != wantOldBars { t.Fatal(tiingoCalls, foundationRows, oldBars) }
// TestLegacyStockFallback，拆股前原价 1200、量 100，后续拆股因子 10
if !old.Close.Equal(decimal.NewFromInt(120)) || old.Volume != 1000 || !raw.Close.Equal(decimal.NewFromInt(1200)) { t.Fatal(old, raw) }
~~~

- [ ] **5.2 确认新增用例红灯并记下原金样结果。**

~~~bash
(cd backend && go test -count=1 -v ./internal/marketdata/collect ./internal/marketdata -run 'Test(Legacy|BarsAdapterMatchesPython|AdapterSources|YahooAdaptersStore|CollectionWritesLikePython|ServiceBacktestBars|CollectDailyWritesFetchRuns|CollectReloadsConfigEachRun)')
~~~

- [ ] **5.3 复用一次响应。** 裸代码先匹配 SPY 和实际 V3.SectorETFs，再核实已存档案或 Yahoo metadata，旧 ticker 按原值落库。仅确认的美国个股可启用主备与双写。未知或冲突按 §5.4.2 记录 identity_pending。沿用旧最后一日重取和 olderBarsInTheNewBasis 的整段校验，旧表只使用兼容口径。T4 额外需要的窗口与原有查询合并，截取旧请求区间后返回。不能证明价格基准时禁止将预复权值当成原价。
- [ ] **5.4 接好事务及策略。** 只在一层实施重试与回退。将真实 source、attempts、fallback 传给原台账，额外字段默认省略，保留旧族数、顺序、统计与金样。StoreFoundation 先取得统一锁，再在同一事务调用 StoreBars。无密钥保留 Yahoo，错误密钥不泄漏、不制造成功。`TestLegacyNoKeyAndReload` 覆盖请求间密钥变更和未配置分支。
- [ ] **5.5 验证回测不写。** `TestLegacyBacktestReadOnly` 保证 Yahoo 成功时不要求数据库，失败时仅已确认股票可选用 Tiingo，历史区间结束早于拆股仍转换正确。成功、失败、空结果、缺行均不写任何业务表、档案或台账。复跑 5.2，旧金样必须保持原样。
- [ ] **5.6 审查并提交。** `git add backend/internal/marketdata/collect/{legacy_bars,legacy_bars_test,adapter_bars,registry,service,tally,adapters_yahoo_test,service_test,writes_test}.go backend/internal/marketdata/{service,reload_test}.go && git commit -m 'feat: 为已核实美股个股双写行情并启用 Tiingo 备源'`

### Task 6: 跨层验收、运行说明与全量回归

**Files:** 新建 `backend/internal/marketdata/foundation_integration_test.go`、`backend/internal/marketdata/foundation_live_test.go`、`docs/operations/marketdata-foundation.md`。修改 `backend/README.md`、`docs/README.md`、`docs/roadmap.md`、`CHANGELOG.md`。不修改获批设计和归档。

**Interfaces:** 用真实 Gin 路由、独立 FoundationClient、一次性迁移库、固定上游响应与可选 live 源复用 T1–T5 契约。交付可复跑的核验命令、数据源覆盖记录和故障恢复步骤。

- [ ] **6.1 先写端到端断言。** `TestFoundationEndToEnd` 按以下请求先使用分页中断的测试源，再重建 Service、换 run_id 复跑，最后只刷新档案。`TestFoundationMarketParity` 放在 live 文件，读取实际来源并在内存或一次性库核对。先对缺失第二页运行测试，确认不会错误转 complete，再接入恢复响应。

~~~json
{"families":["md_securities"],"targets":["CN:stock:600519.SH","HK:stock:0700.HK","HK:stock:00700.HK","US:stock:AAPL"],"include_core_indices":true,"session":"2026-12-11","now":"2026-12-12T01:00:00Z","run_id":"foundation-1","trigger":"manual_batch","verify_backup":true}
~~~

~~~go
// TestFoundationEndToEnd，3 只个股 + 13 只指数，首次仅港股个股缺页
if profiles != 16 || indices != 13 || partial != 1 || legacyWrites != 0 { t.Fatal(profiles, indices, partial, legacyWrites) }
if completeAfterRetry != 16 || duplicateRevisions != 0 || thirdHistoryCalls != 0 { t.Fatal("resume") }
~~~

- [ ] **6.2 运行独立验收。** 离线用例必须 PASS。联网用例按实际权限输出每一组已验证、失败或未验证的结论。仅加载公开接口所需凭据，不通过本机生产服务发起写请求。

~~~bash
(cd backend && go test -count=1 -v ./internal/marketdata -run '^TestFoundationEndToEnd$')
(cd backend && IA_MD_LIVE=1 go test -count=1 -tags live -timeout 30m -v ./internal/marketdata -run '^TestFoundationMarketParity$')
~~~

- [ ] **6.3 核对实测结果。** 对设计 §6 的 AAPL、NVDA 核对近 2 年 OHLC 相对误差 ≤1e-4、拆股日期和比例完全一致，另取 2024-06-10 前结束的历史子区间。A 股 600519.SH、002594.SZ、688981.SH、300750.SZ、835185.BJ 及港股 00700.HK、00005.HK 核对近 1 年原始收盘差 ≤0.01 报价币单位，A 股有效量额比须在 [0.85,1.15]。单列比亚迪 2025-07-29 送转与北交所历史代码有效性。13 只指数逐只记录实际厂商映射和重叠日，检查无公司行动。样本日期、覆盖范围、异常日期、单位与缺口写入运维说明。单源、无重叠、缺密钥、受限项不得宣称完成主备验收。仅可选 Tiingo 沪深校验不作为 A 股双源通过前提。
- [ ] **6.4 同步文档。** 记录接口、必填字段和示例，表归属及迁移 042，交易日历有效期与更新来源，密钥名和代理，配额、缺口、修订、降级与重跑说明，区分纯档案刷新、未完成补采、回测和美股双写。README 建立链接，roadmap 与 CHANGELOG 只写已实测的结果。不得提交 .env、私有行情原文或真实库内容。
- [ ] **6.5 仅此处执行全量检查。** 确认一次性库变量非空且指向本次新建的库。若前端缺依赖，在独立工作树 frontend 下先执行 npm ci。五项命令逐项检查退出码，保留失败记录，仅对需要修复的相关测试做聚焦重跑。

~~~bash
(cd backend && go vet ./...)
(cd backend && INVESTMENT_ASSISTANT_TEST_DATABASE_URL="${INVESTMENT_ASSISTANT_TEST_DATABASE_URL:?}" go test ./...)
(cd backend && go test -tags fakescript ./...)
(cd frontend && npm test && npm run build)
git diff --check
~~~

- [ ] **6.6 单轮全分支审查与提交。** 审查 `git diff 9308bd19` 及所有新增文件，核对 §6、旧金样、台账、权限和未验证项。编排者修复并复查差异。仅清理本次成功创建的一次性库。保留特性分支等待验收。

~~~bash
git add backend/internal/marketdata/{foundation_integration_test,foundation_live_test}.go backend/README.md docs/operations/marketdata-foundation.md docs/README.md docs/roadmap.md CHANGELOG.md
git diff --cached --check && git commit -m 'test: 核验三市场行情底座与美股兼容性并补充运维说明'
git diff --check 9308bd19...HEAD && git status --short --branch
dropdb -h 127.0.0.1 -p 55433 -U test "${MD_TEST_DB:?}"
~~~

## 交付核对

| 设计 | 任务与可检查结果 |
| --- | --- |
| §§1–4 范围与约束 | T1、T4、T5、T6，两个资产类型、旧任务兼容、无新增用户入口 |
| §§5.1–5.2 身份与指数 | T1、T3，代码归一、13 个标识、厂商映射和交易日历 |
| §5.3 数据 | T2，042 迁移、快照、可恢复的进度、事件撤回与按时间读取 |
| §5.4 上游与口径 | T1、T3、T4、T5，真实样本、合法性、限额、复权和降级 |
| §§5.5–5.6 采集 | T4、T5、T6，仅按需、420 天、补跑、旧接口行为和对账记录 |
| §§6–7 验收与实现选择 | T3、T6，脱敏实测记录、限制、测试结果及提交清单 |
