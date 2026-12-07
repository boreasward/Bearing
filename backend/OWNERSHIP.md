# 表归属登记

规则（[迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md) §11.2）：

- 同一个 PostgreSQL、同一套根目录 `migrations/`，只有 `ia migrate` 改库结构；不按服务拆库或拆 schema。
- **一张表只归一个服务写**。服务第一次写某张表时，在下面登记归属。
- 跨领域读默认走归属服务的内部接口（经 `internal/clients/<服务>`）；确有必要直接读库的只读查询，必须在「跨领域直读」里登记，写明原因。
- 迁移期间 Python 仍在写的表照常由 Python 写；某张表的写入切到 Go 时才在这里登记。

第 0 期没有任何 Go 服务读写业务表。第 3 期起 marketdata 写采集到的数据：切换前 Python 的定时任务仍在写同一批表，两边遵守同样的去重规则与咨询锁（Go 版只在一次性库上运行，直到切换）。

## 写归属

| 表 | 归属服务 | 说明 |
| --- | --- | --- |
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

## 跨领域直读

| 表 | 读取方 | 归属服务 | 原因 |
| --- | --- | --- | --- |

## 临时副本

两个迁移分期并行时，后一期需要、但归另一期移植的代码，先在自己目录里写副本，在这里登记；合并时换回归属包。

| 副本 | 归属包 | 内容 | 合并时的处理 |
| --- | --- | --- | --- |
| `internal/domain/backtest/execport`（第 3 期） | 第 1+2 期的 `internal/domain/{plan,account,basis,targets,retrospect}` | `execution/` 里事实任务与回测调用到的纯函数 | 换成归属包；换之前用本包单测与影子运行确认两边一致 |
