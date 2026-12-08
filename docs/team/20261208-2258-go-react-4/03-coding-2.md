# 开发记录（第 2 轮）：Go+React 第 4 期 工具面与对话

分支 `team/20261208-2258-go-react-4`，本轮起点 `7f5ffb84`。QA 第 1 轮的 5 个失败项（AC-7、AC-8、AC-38、AC-39、AC-60）全部修复，每项都先看到测试按 QA 描述的现象失败，再改实现。

## 完成项

| 任务 | 内容 | 提交 | 覆盖 AC |
| --- | --- | --- | --- |
| R2-1 | 请求体：只有零字节算没给；去 UTF-8 BOM；语法错误的文字与位置同 Python；非 UTF-8 回 `There was an error parsing the body` | `4834081a`、`d5f4a488`、`edb23fa3` | 39 |
| R2-2 | `call:N` 超过 int32 回 404 `unknown_call` | `bcdc1f17` | 38 |
| R2-3 | `/api/today` 的 `cutoff_at` 固定 `+00:00` | `c3362df7` | 7 |
| R2-4 | 配置损坏时 `/api/today` 整句放 `error`；`/api/market` 不再依赖配置 | `e03628cf` | 8 |
| R2-5 | 数据库错误的工具信封按 psycopg 的文字；`watchlist_add` / `watchlist_remove` 补 `invalid_argument: ` 前缀 | `f8049ce4` | 60 |

### 说明

- **R2-1** 复用了 `platform/config` 里对齐 `json.decoder` 的扫描器。它原来是无深度上限的递归，直接用在请求体上，超深嵌套会让进程栈溢出，所以加了 1000 层上限（请求体回 400，配置文件回 500，与 Python 的 `RecursionError` 同状态码）。
- **R2-1** 另修了 QA 清单之外的几处：可选请求体配非 JSON `Content-Type` 发 `null` 或空白时，原来会建出对话；以及 12000 例随机请求体对照发现的两处（文末的 `\uXXXX`、请求体 `-0`），修后 0 差异。
- **R2-4** 超出原设计：`portfolio` 新增内部接口 `GET /internal/active-plans`（只读进行中的计划，不读配置），`research` 的 `/api/market` 改调它。QA 建议“修或写进已知差异”，这里选了修；表归属与跨领域直读没有变化。
- **R2-5** 归属服务与 `agent` 本地工具共用 `toolapi.Failure`；`save_summary` 含 NUL 时的文字（QA 3.2）也一并对齐。原来的 `TestAnswer` 把 pgx 原文固定成了期望值，已改成 Python 的写法。

### 新增的对照材料

- `contracts/http/`：9 个写接口快照（空白、残缺 JSON、BOM）与 2 个读接口快照（超大 `call:N`），均由 Python 导出；已有快照零变化。
- `contracts/mcp/refusals.json`：新增一条数值溢出拒绝用例。

## 测试

| 命令 | 结果 |
| --- | --- |
| `gofmt -l .`、`go vet ./...`（默认与 `-tags fakescript`） | 干净 |
| `go test -count=1 -v ./...`（一次性库、`IA_TEST_PYTHON`） | 65 个包通过，951 PASS，0 失败，1 SKIP（`TestScriptedFakeFromTheEnvironment`） |
| 同上 `-tags fakescript` | 65 个包通过，951 PASS，0 失败，1 SKIP（`TestFakeWithoutScriptOnlyStartAndDone`） |
| `cd frontend && npm test && npm run build` | 433 项通过，构建成功 |
| `pytest -q`（离线） | 1093 passed、596 skipped，与基线相同 |
| `pytest -q`（一次性库） | 1652 passed、37 errors，数量与文件分布同基线 |
| `pytest -q scripts/contracts` | 67 passed |
| `agent_parity chat` / `brief` | 均 0 处差异 |

最后一个提交 `edb23fa3` 只折行一段注释，之后只重跑了 `platform/pyapi`。没有重跑 `agent_parity pages` 与浏览器检查（本轮没改前端）。

## 未完成或偏离设计的地方

- **新增已知差异**（`backend/README.md`）：UTF-16 / UTF-32 编码的请求体 Python 能解析，Go 拒绝。
- **QA 3.2 其余观察没有改**，都不阻塞：JSON-RPC 行里的 `NaN` / `1e400`；`backtest/data.go` 读股票池文件的大写写法；服务连不同库时没有一致性检查（第 5 期部署时处理）；计划卡的非字符串 `signal_kinds`；其他页面的“带进对话”。
- **AC-17 的 PRD 文字**与实现（跟随 Python）仍有出入，QA 建议改文字，开发阶段没有改 PRD。
- 提交信息结尾按 AC-81 写 `Claude Opus 5.5`，实际执行模型是 Claude Sonnet 5.5。
- 临时脚本放在 `.local/round2/`，跑完已删；Go 构建缓存、`t.TempDir()` 等由工具链写到 worktree 之外。
- 本文件与结果文件没有提交。
