# 表归属登记

规则（[迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md) §11.2）：

- 同一个 PostgreSQL、同一套根目录 `migrations/`，只有 `ia migrate` 改库结构；不按服务拆库或拆 schema。
- **一张表只归一个服务写**。服务第一次写某张表时，在下面登记归属。
- 跨领域读默认走归属服务的内部接口（经 `internal/clients/<服务>`）；确有必要直接读库的只读查询，必须在「跨领域直读」里登记，写明原因。
- 迁移期间 Python 仍在写的表照常由 Python 写；某张表的写入切到 Go 时才在这里登记。

第 0 期没有任何 Go 服务读写业务表。第 1+2 期起 portfolio 与 research 服务开始读业务表（portfolio 同时写账本与计划表）。第 3 期起 marketdata 写采集到的数据：切换前 Python 的定时任务仍在写同一批表，两边遵守同样的去重规则与咨询锁（Go 版只在一次性库上运行，直到切换）。

## 写归属

| 表 | 归属服务 | 说明 |
| --- | --- | --- |
| `v3_trades` | portfolio | 成交账本；迁移期 Python（聊天与页面工具）仍写 |
| `v3_cash_flows` | portfolio | 出入金；同上 |
| `v3_equity` | portfolio | 对账权益；同上 |
| `v3_voids` | portfolio | 作废记录；同上 |
| `v3_plans` | portfolio | 交易计划；迁移期 Python（每日事实任务、聊天工具）仍写 |
| `v3_plan_events` | portfolio | 计划事件；同上 |
| `price_bars` | marketdata | 只追加新 revision（值没变不写） |
| `news_items` | marketdata | 首次见到的 (source, url) 为准 |
| `news_item_tickers` | marketdata | 随 news_items 一起写 |
| `earnings_dates` | marketdata | 答案变化才追加 |
| `macro_observations` | marketdata | 值变化才追加 |
| `filings` | marketdata | 按 (accession_number, primary_document) 建一次；只补空的接受时间与 items |
| `sector_classifications` | marketdata | 答案变化才追加 |
| `us_research_observations` | marketdata | 经济内容变化才追加 revision |
| `us_research_collection_state` | marketdata | 每个 (证券, 数据集) 一行 |
| `data_fetch_runs` | marketdata | 只追加 |
| `v3_runs` | research | 事实任务每次运行一行，只追加 |
| `v3_checkups` | research | 每个 (run_id, 股票) 一行，只追加 |
| `v3_signals` | research | 每个 (股票, 交易日, 种类) 插一次，之后只补空着的后续涨跌 |
| `v3_backtest_bars` | research | 回测自己的日线，按股票整段替换 |
| `v3_backtest_runs` | research | 只有 `done` 的运行对外可见 |
| `v3_backtest_trades` | research | 随运行写入 |
| `watchlist_items` | research | 关注名单 |

### 临时例外

归别的服务的表，在目标服务建好之前由本服务直接写（spec §12.2 第 3 条）。

| 表 | 写入方 | 归属服务 | 写什么 | 何时改掉 |
| --- | --- | --- | --- | --- |
| `v3_plans` | research（事实任务的计划复查） | portfolio | 只更新复查得出的列 | 第 5 期改为调 `portfolio` 接口 |
| `v3_plan_events` | research（事实任务的计划复查） | portfolio | 只追加 `source = 'host'` 的记录 | 第 5 期改为调 `portfolio` 接口 |
| `v3_signals` | 目前还有 Python 的对话与简报流程在改 `outcome` | research | — | 那些写入迁到 Go 时（第 4、5 期）改为调 `research` 接口 |

## 跨领域直读

| 表 | 读取方 | 归属服务 | 原因 |
| --- | --- | --- | --- |
| `price_bars` | portfolio | marketdata | 日线收盘与拆股事件；marketdata 还没有读接口 |
| `v3_runs` | portfolio | research | 定页面的交易日（最新一次成功运行），只取 `session` |
| `price_bars` | research | marketdata | 市场页观察行的最近两根收盘；marketdata 还没有读接口 |
| `v3_briefs` | research | 简报任务（仍在 Python） | 任务记录页按交易日连简报结果，只读 |
| `sector_classifications` | research | marketdata | 回测历史参照按股票行业分组；marketdata 还没有读接口 |
| `v3_signals` | portfolio | research | 周复盘的信号计数与结果 |
| `v3_candidates` | portfolio | research | 没有信号类型的旧计划按保存当天的筛选行分组 |
| `watchlist_items` | portfolio | research | 复盘按行业分组 |
| `price_bars` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；Python 本来就直读，SQL 一致 |
| `sector_classifications` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；Python 本来就直读，SQL 一致 |
| `macro_observations` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；Python 本来就直读，SQL 一致 |
| `earnings_dates` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；Python 本来就直读，SQL 一致 |
| `filings` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；Python 本来就直读，SQL 一致 |
| `us_research_observations` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；Python 本来就直读，SQL 一致 |
| `v3_trades` | research | portfolio | 事实任务与简报要读账户和计划；第 5 期改为调 `portfolio` 接口 |
| `v3_voids` | research | portfolio | 事实任务与简报要读账户和计划；第 5 期改为调 `portfolio` 接口 |
| `v3_cash_flows` | research | portfolio | 事实任务与简报要读账户和计划；第 5 期改为调 `portfolio` 接口 |
| `v3_equity` | research | portfolio | 事实任务与简报要读账户和计划；第 5 期改为调 `portfolio` 接口 |
| `v3_plans` | research | portfolio | 事实任务与简报要读账户和计划；第 5 期改为调 `portfolio` 接口 |
| `v3_plan_events` | research | portfolio | 事实任务与简报要读账户和计划；第 5 期改为调 `portfolio` 接口 |
| `v3_holding_reviews` | research | portfolio | 事实任务与简报要读账户和计划；第 5 期改为调 `portfolio` 接口 |
| `v3_briefs` | research | agent | 简报里要引用当天已存的议程与状态 |
| `schema_migrations` | research | `ia migrate` | 事实任务先确认迁移 040 已执行 |

## 页面接口归属

`/api/today` 归 portfolio（操作、账户条与计数都是账本侧的数据），当天买入信号经 `internal/clients/research` 取。

页面的写接口（成交、出入金、对账、作废、挂单确认、上调止损、取消计划）都在 portfolio，只写自己的六张表，每个请求一个事务。

## 临时副本

两个迁移分期并行时，后一期需要、但归另一期移植的代码，先在自己目录里写副本，在这里登记；合并时换回归属包。

| 副本 | 归属包 | 内容 | 合并时的处理 |
| --- | --- | --- | --- |
| `internal/domain/backtest/execport`（第 3 期） | 第 1+2 期的 `internal/domain/{plan,account,basis,targets,retrospect}` | `execution/` 里事实任务与回测调用到的纯函数 | 换成归属包；换之前用本包单测与影子运行确认两边一致 |
| `internal/domain/plan/calendar.go`（第 1+2 期） | `internal/domain/calendar` | 交易日历 | 换成归属包 |
| `internal/domain/retrospect` 的信号类型文字表、`internal/portfolio/service/plancard.go` 的 `signalText`（第 1+2 期） | `internal/domain/signals` | 信号类型的中文名 | 换成归属包 |
| `internal/portfolio/analysis/{signals,swings,atr,levels}.go`（第 1+2 期） | `internal/domain/{signals,checkup,swings,indicators}` | 页面算计划价位用到的分析侧函数 | 换成归属包 |
| `internal/research/view/texts.go`（第 1+2 期） | `internal/domain/{signals,checkup}` | 页面文字表 | 换成归属包 |
| `internal/research/view/backtest_stats.go` 与 `backtest.go` 里的环境文字（第 1+2 期） | `internal/domain/{backtest,signals}` | 历史参照的取样、对照、市场环境、信号参数默认值 | 换成归属包 |

两期在 2026-12-08 合并进 `go-react-migration` 时只解决了冲突，上面的副本还没换掉，排在第 4 期最先做。
