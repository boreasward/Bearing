# 表归属登记

规则（[迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md) §11.2）：

- 同一个 PostgreSQL、同一套 `backend/migrations/`，只有 `ia migrate` 改库结构；不按服务拆库或拆 schema。
- **一张表只归一个服务写**。服务第一次写某张表时，在下面登记归属。
- 跨领域读默认走归属服务的内部接口（经 `internal/clients/<服务>`）；确有必要直接读库的只读查询，必须在「跨领域直读」里登记，写明原因。
- 表的写入全部在 Go 服务里；某个服务第一次写某张表时在这里登记。

各表由哪个服务写，见下面的登记；各服务遵守统一的去重规则与咨询锁。

## 写归属

| 表 | 归属服务 | 说明 |
| --- | --- | --- |
| `v3_trades` | portfolio | 成交账本 |
| `v3_cash_flows` | portfolio | 出入金；同上 |
| `v3_equity` | portfolio | 对账权益；同上 |
| `v3_voids` | portfolio | 作废记录；同上 |
| `v3_plans` | portfolio | 交易计划；复查与两个工具的作废由 research 写，见下面的临时例外 |
| `v3_plan_events` | portfolio | 计划事件；同上 |
| `v3_holding_reviews` | portfolio | 持仓复查，每个 (计划, 交易日) 一行；同上 |
| `price_bars` | marketdata | 只追加新 revision（值没变不写） |
| `news_items` | marketdata | 首次见到的 (source, url) 为准 |
| `news_item_tickers` | marketdata | 随 news_items 一起写 |
| `earnings_dates` | marketdata | 答案变化才追加 |
| `macro_observations` | marketdata | 值变化才追加 |
| `filings` | marketdata | 按 (accession_number, primary_document) 建一次；只补空的接受时间与 items |
| `sector_classifications` | marketdata | 答案变化才追加 |
| `us_research_observations` | marketdata | 经济内容变化才追加 revision |
| `us_research_collection_state` | marketdata | 每个 (证券, 数据集) 一行 |
| `md_securities` | marketdata | 多市场标的与指数档案，按 `security_id` 合并写入并记录首次回填进度 |
| `md_daily_bars` | marketdata | 多市场标准未复权日线，经济值变化才追加 `revision` |
| `md_corporate_actions` | marketdata | 多市场公司行动（拆股/分红/配股），参数变化或经核实撤回才追加 `revision` |
| `data_fetch_runs` | marketdata | 只追加 |
| `v3_runs` | research | 事实任务每次运行一行，只追加 |
| `v3_checkups` | research | 每个 (run_id, 股票) 一行，只追加 |
| `v3_signals` | research | 每个 (股票, 交易日, 种类) 插一次，之后只补空着的后续涨跌；工具 `save_verdict` 给当天还没结果的买入信号记 `vetoed` / `unknown` |
| `v3_verdicts` | research | 每个 (交易日, 股票) 一行复核结论 |
| `v3_backtest_bars` | research | 回测自己的日线，按股票整段替换 |
| `v3_backtest_runs` | research | 只有 `done` 的运行对外可见 |
| `v3_backtest_trades` | research | 随运行写入 |
| `watchlist_items` | research | 关注名单 |
| `v3_chats` | agent | 对话 |
| `v3_chat_messages` | agent | 对话消息；同上 |
| `v3_tool_calls` | agent | 每次工具调用一行，只追加 |
| `v3_briefs` | scheduler | 每个交易日一行简报，每日任务写全部列 |
| `v3_settings` | agent | 运行时设置三个键；页面与 `ia daily settings` 都经 agent 写 |

### 临时例外

归别的服务的表由本服务直接写（spec §12.2 第 3 条）。前两行第 5 期评估后保留：拆成调 `portfolio` 接口会破坏单事务（spec §13.5、§14.1 第 2 条）。

| 表 | 写入方 | 归属服务 | 写什么 | 结论 |
| --- | --- | --- | --- | --- |
| `v3_plans` | research（事实任务的计划复查；工具 `save_verdict` veto 作废待入场计划、`watchlist_remove` 作废待入场计划） | portfolio | 复查只更新复查得出的列；两个工具只把 `pending` 计划改成 `invalidated`（带结束交易日与原因），和自己的写入同一个库事务 | 保留：事实任务里计划复查、体检、信号在同一个事务里写；拆到两个服务会让一次事实任务半途失败时留下只写了一半的计划与信号，两个工具的作废也要和自己的写入一起成功或一起不写 |
| `v3_plan_events` | research（同上） | portfolio | 复查追加 `source = 'host'`；`save_verdict` 追加 `agent`、`watchlist_remove` 追加 `user` 的作废记录（带引用） | 同上 |
| `v3_signals` | portfolio（工具 `save_plan`） | research | 存成计划时记 `outcome = planned`（带 `plan_id`），被拒时记 `unknown`（原因是拒绝文字）；与计划同一个库事务（拒绝是另一个事务） | 保留：计划与信号结果要一起成功或一起不写 |
| `v3_briefs` | agent（工具 `save_summary`） | scheduler | 只写 `summary` 与 `updated_at`；当天还没有简报行时先插一个空的草稿行 | 保留：总结与工具调用记录在同一个事务里，拆开会让一次保存半途失败时留下有总结没记录（或反之） |

Go 侧对话与简报对 `v3_signals.outcome` 的写入经 research 的工具接口（`save_verdict`），上表里 portfolio 的 `save_plan` 是唯一例外。

每日任务的信号收尾（当天没人处理的买入信号记 `unprocessed`）由 `scheduler` 调 research 的 `POST /internal/signals/close-unprocessed`，是归属服务自己写自己的表，不是例外。

## 跨领域直读

| 表 | 读取方 | 归属服务 | 原因 |
| --- | --- | --- | --- |
| `price_bars` | portfolio | marketdata | 日线收盘与拆股事件；marketdata 还没有读接口 |
| `v3_runs` | portfolio | research | 定页面的交易日（最新一次成功运行），只取 `session` |
| `price_bars` | research | marketdata | 市场页观察行的最近两根收盘；marketdata 还没有读接口 |
| `v3_briefs` | research | scheduler | 任务记录页按交易日连简报结果，只读 |
| `sector_classifications` | research | marketdata | 回测历史参照按股票行业分组；marketdata 还没有读接口 |
| `v3_signals` | portfolio | research | 周复盘的信号计数与结果；`compute_plan_levels` / `save_plan` 认当天记录在案的买入信号 |
| `v3_candidates` | portfolio | research | 没有信号类型的旧计划按保存当天的筛选行分组 |
| `watchlist_items` | portfolio | research | 复盘按行业分组 |
| `v3_verdicts` | portfolio | research | `save_plan` 要当天的 `confirm` 结论 |
| `earnings_dates` | portfolio | marketdata | 计划有效期内有没有财报；marketdata 还没有读接口 |
| `price_bars` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；这套读法在影子运行里与 Python 版逐项对过 |
| `sector_classifications` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；这套读法在影子运行里与 Python 版逐项对过 |
| `macro_observations` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；这套读法在影子运行里与 Python 版逐项对过 |
| `earnings_dates` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；这套读法在影子运行里与 Python 版逐项对过 |
| `filings` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；这套读法在影子运行里与 Python 版逐项对过 |
| `us_research_observations` | research | marketdata | 事实任务要按 `cutoff_at` 读历史修订、一次读几百只股票，经接口代价过大；这套读法在影子运行里与 Python 版逐项对过 |
| `v3_trades` | research | portfolio | 事实任务与简报要读账户和计划，和事实任务的写入在同一个事务里（拆成调 `portfolio` 接口会读到别的快照），保留 |
| `v3_voids` | research | portfolio | 事实任务与简报要读账户和计划，和事实任务的写入在同一个事务里（拆成调 `portfolio` 接口会读到别的快照），保留 |
| `v3_cash_flows` | research | portfolio | 事实任务与简报要读账户和计划，和事实任务的写入在同一个事务里（拆成调 `portfolio` 接口会读到别的快照），保留 |
| `v3_equity` | research | portfolio | 事实任务与简报要读账户和计划，和事实任务的写入在同一个事务里（拆成调 `portfolio` 接口会读到别的快照），保留 |
| `v3_plans` | research | portfolio | 事实任务与简报要读账户和计划，和事实任务的写入在同一个事务里（拆成调 `portfolio` 接口会读到别的快照），保留 |
| `v3_plan_events` | research | portfolio | 事实任务与简报要读账户和计划，和事实任务的写入在同一个事务里（拆成调 `portfolio` 接口会读到别的快照），保留 |
| `v3_holding_reviews` | research | portfolio | 事实任务与简报要读账户和计划，和事实任务的写入在同一个事务里（拆成调 `portfolio` 接口会读到别的快照），保留 |
| `v3_briefs` | research | scheduler | 终稿渲染要读当天简报行（总结、用量、议程），只读 |
| `schema_migrations` | research | `ia migrate` | 事实任务先确认迁移 040 已执行 |
| `news_items` | research | marketdata | 工具 `get_news` 按 `cutoff_at` 读，按 `cutoff_at` 读，与每日流程的读法一致 |
| `news_item_tickers` | research | marketdata | 同上 |
| `v3_runs` | agent | research | 定对话的交易日（最新一次成功运行）与简报页的市场块，只读 `run_id`、`session`、`status`、`market` |
| `v3_settings` | scheduler | agent | agent 调不通时每日任务也要能判断今天有没有选定模型，只读三个键 |
| `v3_briefs` | agent | scheduler | 简报页与对话读简报行 |

## 页面接口归属

`/api/today` 归 portfolio（操作、账户条与计数都是账本侧的数据），当天买入信号经 `internal/clients/research` 取。

页面的写接口（成交、出入金、对账、作废、挂单确认、上调止损、取消计划）都在 portfolio，只写自己的六张表，每个请求一个事务。

## 每日任务内部接口

`scheduler` 调用的接口，只在回环上，不鉴权。

| 接口 | 服务 | 做什么 | 写表 |
| --- | --- | --- | --- |
| `POST /internal/facts/run` | research | 与 `ia facts run` 同一个事实任务，另返回草稿正文 | `v3_runs`、`v3_checkups`、`v3_signals`，及上面的两个例外 |
| `POST /internal/brief/render` | research | 按当天最新一次运行渲染终稿与 Discord 摘要行 | 无 |
| `POST /internal/signals/close-unprocessed` | research | 当天没有结果的买入信号记 `unprocessed` | `v3_signals.outcome` |
| `POST /internal/weekly` | portfolio | 渲染周报 | 无 |
| `GET /internal/dbid` | research、portfolio、agent、marketdata | 库指纹，开跑前核对各服务连的是同一个库 | 无 |

## 工具内部接口归属

`POST /internal/tools/{name}`（协议见 `internal/platform/toolapi`）由 agent 调用。`get_concept`（读仓库里的概念卡）与 `save_summary`（写 `v3_briefs`）在 agent 本地做，不经接口；agent 直接写的只有它自己的四张表，加上面那个 `v3_briefs.summary` 的例外。归 portfolio 的工具：`get_plans`、`get_account`、`compute_plan_levels`、`save_plan`、`save_holding_review`、`record_trade`、`record_cash_flow`、`record_equity`、`confirm_stop_order`、`raise_stop`、`cancel_plan`、`void_record`。归 research 的工具：`get_market`、`get_watchlist`、`get_checkup`、`get_signal_stats`、`get_backtest_reference`、`get_coverage`、`get_price_bars`、`get_indicators`、`get_news`、`get_filings`、`get_earnings`、`get_fundamentals`、`get_positions`、`get_agenda`，`ensure_data`（经 marketdata 的 `POST /internal/collect` 采集，research 不写数据），以及写工具 `save_verdict`、`watchlist_add`、`watchlist_remove`。一次工具调用一个库事务；`save_plan` 被拒时给信号记结果是第二个事务（与 Python 一致）。
