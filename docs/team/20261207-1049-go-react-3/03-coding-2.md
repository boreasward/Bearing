# 开发报告（第 2 轮）：Go+React 第 3 期 采集与事实

分支 `team/20261207-1049-go-react-3`，在第 1 轮 HEAD `3ef4657` 之上新增 2 个提交（`33d40b8`、`8eb71b0`）；未合并、未推送。本轮只处理 `04-qa-1.md` 的失败项（AC-11、AC-29），没有改 Python 业务代码、`web/`、`migrations/`、`tests/` 与第 1+2 期归属的文件。

## 完成项

| QA 返工项 | 做了什么 | 提交 | 覆盖的 AC |
| --- | --- | --- | --- |
| 1 修哈希 | 公告原文的披露时间改按 Python 的 ISO 写法（带 `T`）求 `content_hash`（`repository/filings.go`，用现成的 `pyjson.Isoformat`） | `33d40b8` | 11、29 |
| 2 补回归测试 | 由 Python 导出写库结果，Go 在一次性库上写入后逐表比较：`collect.filing_texts`（`33d40b8`）与 `collect.writes`（场景数据在 `33d40b8`，Go 测试在 `8eb71b0`） | 两个提交 | 11 |
| 3 `sec_text` 尝试次数 | 选 QA 的第一个办法（对齐 Python，不放宽比对）：`NoRetry()` 等价于 Python 的 `copy(source)`——带走当前源已有的代码表或失败记录，自己取到的不回写；限速仍全源共享 | `8eb71b0` | 11 |
| 4 文档 | `go-yfinance-parity.md` 写明写库一侧怎么验的；`contracts/README.md` 登记两个场景 | 两个提交 | 29、36 |

关于第 3 项：QA 写的是「每个目标重取一次 `company_tickers.json`」。实际规则要多一层：同一次采集里前面已经跑过 `sec_filings` 时，副本带着代码表，**不会**重取；只有单独采 `sec_text` 时才每个目标取一次。取目录失败时同理。新增的 `contracts/golden/adapters/sec_directory/`（5 个用例，Python 导出）覆盖这些顺序。

### 新增的对照怎么比

| 场景 | 内容 |
| --- | --- |
| `contracts/scenarios/collect.writes.json` | 九个数据族三轮（第二轮改 `adj_close`、拆股、资讯、财报日、宏观、行业、财务，第三轮原样重复），比 `data_fetch_runs` 与 8 张数据表的整行文本 |
| `contracts/scenarios/collect.filing_texts.json` | 固定路径的公告原文写三次（新写、原样重写、改分析结果），比整行文本，含 `content_hash` 与 `revision` |

请 QA 看一下这几处不比的列：

- 自增 id、数据库自己填的时间、`data_fetch_runs` 的起止时间与 `elapsed_ms`。
- `collect.writes` 里 `filings` 观察值的 `content_hash` 与 `revision`：原文的本地绝对路径计入哈希，导出与测试的临时目录不同，值天然不同。行数与其余各列照比（多出一个修订会表现为行数不符），这两列由 `collect.filing_texts` 逐位比。
- 两边都在 UTC 会话里读写，所以 QA 记为「同一时刻不同写法」的 `latest`（Python +08:00、Go +00:00）在这里写法相同。
- Go 一侧的假上游接在数据源接口上（Yahoo 与 Nasdaq 给的是封装后的结构），与现有适配器测试一致；Yahoo 封装本身另有测试。

## 测试

先写对照测试并确认失败，失败内容正是 QA 的两处（公告原文哈希、`sec_text` 尝试次数），再改实现。

收尾结果（数据库一律是一次性库）：

| 命令 | 结果 | 对比 |
| --- | --- | --- |
| `gofmt -l .`、`go vet ./...`、`go vet -tags live ./...` | 无输出、通过 | — |
| `INVESTMENT_ASSISTANT_TEST_DATABASE_URL=…/workbench_test_p3 go test -count=1 -v ./...` | 40 个包通过；518 PASS、0 SKIP、0 FAIL | 第 1 轮 510，多的 8 个是本轮新增 |
| `go test -race ./internal/marketdata/... ./internal/research/... ./cmd/...` | 通过，无 data race | — |
| 离线全量 `pytest -q` | 1093 passed、596 skipped | 与基线一致 |
| 一次性库全量 `pytest -q` | 1652 passed、37 errors | 与基线一致（37 个只认固定库名的用例仍没执行到） |
| `pytest -q scripts/contracts scripts/shadow`（带测试库） | 49 passed（含「重复导出无 diff」） | — |
| QA 的写库差分 `.local/qa/cdiff/drive.py` | `TOTAL DIFFERENCES 0`（上一轮 30） | 日志 `.local/p3/r2/cdiff.log` |
| QA 的复现：Python 写好的库复制一份，Go 用同样的应答再采一轮 | 公告原文的修订数不变 | — |

结束时没有残留的 `p3*` 库，889x 无监听。

## 未完成或偏离

- 本轮没有重跑联网用例、`ia shadow-run` 与 `ia collect-parity`：改动只涉及公告原文的哈希与 `sec_text` 的代码表缓存，没有凭据时联网对照本来就不含 SEC 数据族。
- 没有做数据修复：旧写法的哈希只可能出现在一次性库里（Go 版没有写过真实库）。
- 本角色禁止派生 agent，本轮改动没有经过独立审查。
- 提交结尾沿用第 1 轮做法，按 `input.md` 写 `Claude Opus 5.5`；实际编码模型是 Claude Sonnet 5.5。

## 仍待用户或编排者处理（本轮没有变化）

1. 与第 1+2 期分支合并有冲突（明细见 `04-qa-1.md` 末尾，其中 `config/assistant.go` 两边结构不同，不能直接拼）。
2. FRED 与 SEC 各来源没有凭据，没有做过联网对照。
3. 合并后用真实库 dump 连续 5 个交易日影子运行。
4. 金样键数 24（PRD 写 26），需确认。
