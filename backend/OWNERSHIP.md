# 表归属登记

规则（[迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md) §11.2）：

- 同一个 PostgreSQL、同一套根目录 `migrations/`，只有 `ia migrate` 改库结构；不按服务拆库或拆 schema。
- **一张表只归一个服务写**。服务第一次写某张表时，在下面登记归属。
- 跨领域读默认走归属服务的内部接口（经 `internal/clients/<服务>`）；确有必要直接读库的只读查询，必须在「跨领域直读」里登记，写明原因。
- 迁移期间 Python 仍在写的表照常由 Python 写；某张表的写入切到 Go 时才在这里登记。

第 0 期没有任何 Go 服务读写业务表。第 1+2 期起 portfolio 与 research 服务开始读业务表（portfolio 同时写账本与计划表）。

## 写归属

| 表 | 归属服务 | 说明 |
| --- | --- | --- |
| `v3_trades` | portfolio | 成交账本；迁移期 Python（聊天与页面工具）仍写 |
| `v3_cash_flows` | portfolio | 出入金；同上 |
| `v3_equity` | portfolio | 对账权益；同上 |
| `v3_voids` | portfolio | 作废记录；同上 |
| `v3_plans` | portfolio | 交易计划；迁移期 Python（每日事实任务、聊天工具）仍写 |
| `v3_plan_events` | portfolio | 计划事件；同上 |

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

## 页面接口归属

`/api/today` 归 portfolio（操作、账户条与计数都是账本侧的数据），当天买入信号经 `internal/clients/research` 取。

页面的写接口（成交、出入金、对账、作废、挂单确认、上调止损、取消计划）都在 portfolio，只写自己的六张表，每个请求一个事务。
