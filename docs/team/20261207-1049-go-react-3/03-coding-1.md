# 开发报告（第 1 轮）：Go+React 第 3 期 采集与事实

分支 `team/20261207-1049-go-react-3`，基线 `4658a65`，T1–T30 共 30 个任务、每个任务一次提交，已全部提交；未合并、未推送。编码模型是 Claude Sonnet 5.5（提交结尾按 `input.md` 的要求写 `Claude Opus 5.5`）。

## 需要用户看的几件事

1. **金样用例数是 24，不是 PRD 写的 26。** `numbers_snapshot.json` 的 59 个键实际分成：24 个重新导出为金样、8 个归第 1+2 期执行侧、**27 个**在 Python 里已没有对应函数（PRD §5.2 第 1 条写的是 26 + 8 + 25）。清单见 `contracts/README.md`，请确认。
2. **FRED 与 SEC 各来源只做了离线验证**（`sec_filings`、SEC 原文、`fundamentals`、`sector`、FRED）：本运行没有合规的 User-Agent 与 FRED key。
3. **合并后的对照验收还没做**：用真实库 dump 连续 5 个交易日影子运行，做法见 `docs/operations/go-shadow-run.md`。本期只在构造的输入（真实 Yahoo 日线、虚构账户）上跑过一天。
4. **发现一个 Python 现有问题（本期没改）**：`python -m investment_assistant.facts run` 在计划复查有变化时报 `TypeError: Object of type date is not JSON serializable`、退出 1，此时运行记录与草稿已经写好。实际执行确认过。定时任务（`daily/job.py`）直接调 `run_facts`，不受影响。
5. **T30 修掉了一处本期自己引入的回归**：`scripts/` 下新增的用例名与 JSON 键里出现了 v2 已删的表名，让 `tests/test_migration_033.py` 失败。之前各任务只跑了相关测试，到收尾全量才发现。已改名并重新导出，数值没有变化；所以这之前的部分提交单独检出时该用例是红的。
6. 本期没有派审查代理（本角色禁止派生 agent），代码没有经过独立审查。

## 完成项

| 任务 | 做了什么 | 提交 | 覆盖的 AC |
| --- | --- | --- | --- |
| T1 | Python 测试通过数基线 | `e08f20b` | 42 |
| T2 | Yahoo 复权收盘价为空的交易日按 Python 规则跳过 | `1dd14db` | 1、2 |
| T3 | archtest 按传递依赖检查 datasource 与 domain | `686bfb1` | 3、4 |
| T4 | Yahoo 请求共用一个鉴权，低并发压测 | `4e13cc9` | 5、6 |
| T5 | 抓取策略 `platform/httpx` | `4dcf138` | 7 |
| T6 | 助手配置与数据源凭据读取 | `db5a527` | 10、19 |
| T7 | `domain/calendar` | `5912dc6` | 14 |
| T8 | 金样框架与 calendar 金样 | `7a7ad55` | 15–18 |
| T9 | `domain/indicators` | `70937e9` | 14–16 |
| T10 | `domain/swings`、`domain/signals` | `b571ed7` | 14–16 |
| T11 | `domain/checkup` | `058b4a8` | 14–16 |
| T12 | `domain/regime`、`domain/rules` | `60650e4` | 14–16 |
| T13 | 执行侧临时副本（一） | `604afb1` | 14、21 |
| T14 | 执行侧临时副本（二） | `7e36a82` | 14、21 |
| T15 | `domain/backtest` 与金样清单 | `e788c1d` | 14–18、25 |
| T16 | marketdata 模型与仓储 | `3cef367` | 11 |
| T17 | 采集编排核心 | `972cccd` | 10、11 |
| T18 | bars / news / earnings / universe 适配器 | `017eb6d` | 8、9 |
| T19 | SEC 数据源与三个适配器 | `0e2a442` | 8、13 |
| T20 | SEC 原文与 FRED 适配器 | `7a216af` | 8、13 |
| T21 | marketdata 内部接口与客户端 | `ccaac34` | 12 |
| T22 | research 模型与仓储 | `cd2ad89` | 26 |
| T23 | 事实任务纯函数与简报渲染 | `d35d62f` | 21 |
| T24 | 体检、信号记录与后续涨跌 | `7385a4c` | 21 |
| T25 | 计划复查 | `9d4ff6b` | 21 |
| T26 | 简报视图装配 | `a2a80d1` | 21 |
| T27 | 事实任务编排与 `ia facts run/show` | `592d8b8` | 19–23、27 |
| T28 | 回测编排与 `ia facts backtest-*` | `3a2f1b0` | 24、25 |
| T29 | 采集对照 `ia collect-parity` | `95811a0` | 28–30 |
| T30 | 影子运行 `ia shadow-run`、文档与收尾 | `3ef4657` | 21、25、31–43 |

## 测试

收尾时的结果（数据库一律是一次性库 `postgresql://test@127.0.0.1:55433/workbench_test_p3`）：

| 命令 | 结果 | 对比 T1 基线 |
| --- | --- | --- |
| `cd backend && gofmt -l . && go vet ./...`（含 `-tags live`） | 无输出、通过 | — |
| `INVESTMENT_ASSISTANT_TEST_DATABASE_URL=… go test -count=1 -v ./...` | 40 个包通过；510 个 PASS、0 SKIP、0 FAIL | — |
| `go test -race ./internal/marketdata/... ./internal/research/... ./cmd/...` | 通过（在 T30 改名之前跑的） | — |
| 离线全量 `pytest -q` | 1093 passed、596 skipped | 一致 |
| 一次性库全量 `pytest -q` | 1652 passed、37 errors | 一致；37 个仍是只认固定库名的用例，本环境没执行到 |
| `pytest -q scripts/contracts scripts/shadow` | 49 passed | 新增（不在默认收集范围内，要单独跑） |

每个任务按先写失败测试、再写实现的顺序做。

### 联网与端到端对照

| 项 | 结果 |
| --- | --- |
| 采集对照（交易日 2026-12-04，AAPL/ARM/KO/NVDA + SPY + 13 只 ETF） | 0 差异：日线 5220/5220 行、财报日 4/4、Nasdaq 4/4、资讯 76/76（链接全同）、股票池文件 100/100、采集记录 5/5 |
| 影子运行（同一交易日，构造的输入，含回测） | 0 差异：草稿 2、运行记录 1、体检 8、信号 24、计划 5、计划事件 42、复查结论 1、回测 1、逐笔 8123；明细见 `go-shadow-run.md` |
| 影子运行 `--self-check` | 报出 1 处人为改动，退出 1 |
| `--collect-only` 补采后再影子运行 | 0 差异 |
| 回测小样本（SPY/AAPL/MSFT/NVDA） | 跑通；行业分类因没有 SEC User-Agent 失败 |

唯一的容差仍是 `adj_close` 相对 5e-6（办法 A）。另有两处规则不是本期新放宽的，列出备查：金样里 Python float 按相对 1e-9 比（设计规定）；写库去重沿用 Python 的 `ADJ_CLOSE_TOLERANCE`。

### 约束核对

- 相对基线没有改动 `investment_assistant/`、`web/`、`migrations/`、`tests/`，以及第 1+2 期归属的目录与文件；没有 `AutoMigrate`。
- 没有连过真实库；没有用 8787 或 879x；没有推送 Discord；自建的 `p3_*` 库已全部删除。
- 新增的跳过只有两类：没配测试库环境变量（或它不在共用的一次性服务器上）时跳过数据库测试；`live` 构建标签的联网测试。
- 共享文件以追加为主。**改写了几行已有内容**：`backend/README.md` 4 行与 `backend/OWNERSHIP.md` 1 行第 0 期的过时描述，`go.mod` 里 `golang.org/x/net` 从间接依赖变直接依赖，`docs/roadmap.md` 第 12 步那一行末尾追加了第 3 期状态。与第 1+2 期合并时这几处可能冲突。

## 偏离设计与未完成

### 未完成

- 上面第 2、3 项（SEC / FRED 联网验证、真实库 5 个交易日影子运行）。
- AC-42 里那 37 个只认固定库名的 Python 用例没有执行到。

### 偏离或设计没写到的取舍

采集侧

- Yahoo 封装不再用 go-yfinance 的 `Ticker/History`；新增 `ErrTimeout`。
- `httpx` 没有做 `retry_post`；网络失败的文字固定为 `network error: ConnectionError`。
- 股票代码正则在 `universe` 里另有一份；companyfacts 归一化放在 `collect`。
- `fundamentals` 与 Python 一样每个目标重取 `company_tickers`；没有 SEC User-Agent 时报的是 Python 那句「SEC JSON 无效」。
- 资讯的 fetched / skipped 计数不记录；空的出版方存 NULL；`latest` 时间戳按 UTC 格式化。
- 公告分析的移植只在夹具上验证过。
- 为 T21 加了 `marketdata/service.go`、`SectorsResponse.Groups`、`CollectFamilies`；marketdata 没有数据库也能启动；请求取消不中断已开始的采集；`golang.org/x/net` 成为直接依赖。

纯函数与研究侧

- 没有移植 `registry.compute` / `INDICATORS`、`_rolling_mean`、ATR14 里永远走不到的 Wilder 循环、`checkups.signal_plan`、`render_weekly` / `discord_lines` / `split_brief`。
- `rules` 的 `position_drawdown` 在 Python 会抛异常的输入上返回「无候选」；`plans.atr14.flat_zero` 的输入在导出脚本里现造。
- 执行侧临时副本 `execport` 不含 `close_outcome` / `deviations`。
- `signals.Series` 增加了 `Window`，`indicators.Date` 增加了 `UnmarshalJSON`；Go 版的目标事实由 research 算好随请求传给 marketdata。
- 关注名单写入与 `read_filings` 已移植但本期没有调用方。
- 「体检出错：…」与复查错误的文字是 Go 自己的；观察记录的 id 两边算法不同。
- 股票池加载移到 `platform/universe`；`BriefsDir` 相对仓库根；marketdata 返回的非「连不上」错误向上抛。
- `ia` 里除 `--trigger` 外的参数错误退出 1（Python argparse 是 2）。
- 回测：行业进度在整批完成后打印；marketdata 连不上时 `backtest-fetch` 直接中止，其它行业错误记为「行业分类失败：…」。

对照工具

- 采集对照把股票范围限制在样本内，并在脚本里改 `collect.DAILY_FAMILIES`（业务代码没改）；没有 User-Agent 时跳过 SEC 族；同一时刻不同时区写法算相同；资讯族的采集记录不比 rows / latest。
- 影子运行：一次性库地址守卫放在 `cmd/ia/disposable.go`，`research/shadow` 只做 dump 检查、还原与比对；只接受 `-Fc` dump。
- 两边共用的时刻是下一交易日纽约 09:00（设计写的是当天 17:30 ET 之后）；增加了 `--config`、`--now`；数值按大小比（只抹平写法）。
- `build_input.py` 需要先 `ia migrate` 过的空库；行业、宏观、账户是虚构的，回测用 9 只的历史复制到股票池其它代码名下；增加了 `--collect-only`。

设计清单之外新增的文件

- `scripts/contracts/`：`yahoo_chart.py`、`golden_inputs.py`、`golden_cases/{collect,facts}.py`、适配器 / 简报 / 场景三个导出脚本及其测试。
- `contracts/brief/`、`contracts/scenarios/`；`golden.LoadContract`。
- `backend/internal/` 下的 `domain/pyjson`、`domain/identity`、`platform/db/dbtest/rows.go`、`research/repository/schema.go`、`marketdata/collectparity/report.go`。
- `scripts/shadow/guard.py` 及其测试。
