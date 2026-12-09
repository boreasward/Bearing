# T7 依赖 Python 的 Go 测试清单（AC-29 – AC-31、AC-36）

2026-12-09，运行 `20261209-1357-go-react-6`，T7。「本期之前」指第 5 期合并点 `68e8a440`（本分支基线）。

## 先在 Python 还在时把原有对照跑一次

删改之前，用 `IA_TEST_PYTHON=/Users/chenjianrui/workspaces/investment-assistant/.venv/bin/python`（主检出的解释器，只借来执行）、一次性库 `workbench_test_p6`，把用到 Python 的用例原样跑了一遍（命令：`go test ./internal/platform/runlock ./internal/platform/httpx ./internal/agent/runtime -run 'Python|Interop|Busy|Briefs' -v`，以及 `go test [-tags fakescript] ./cmd/ia -run 'Python|Lock|DailyShadow|Shadow|TestGoDailyBlocksEveryone|TestSchedulerRunBlocksChats|TestInitiatorKilled' -v`）。结果全部通过：

| 包 | 用例 | 结果 |
| --- | --- | --- |
| `internal/platform/runlock` | `TestLockInteropWithPython`（0.95s）、`TestRuntimeBaseMatchesPython`（0.53s，含 Python 对照分支）、`TestAcquireBusy` | 通过 |
| `internal/platform/httpx` | `TestProxyChoiceMatchesPython`（0.12s）、`TestSystemSettingsMatchPython`（0.05s） | 通过 |
| `internal/agent/runtime` | `TestMCPConfigMatchesPython`（0.03s） | 通过 |
| `cmd/ia`（有无 `fakescript` 各跑一遍） | `TestGoDailyBlocksEveryone`（8.4s）、`TestSchedulerRunBlocksChats`（5.0s）、`TestPythonHoldsGoRefused`（5.6s / 7.0s）、`TestInitiatorKilled`（6.0s） | 通过 |
| `cmd/ia` | `TestDailyShadowSeed`（12.0s）、`TestDailyShadowSelfCheck`（5.8s）、`TestShadowRunRestoresComparesAndCleansUp`、`TestShadowRunCleansUpAfterAFailureAndKeepsOnRequest`、`TestShadowRunRefusesUnsafeInput`、`TestShadowMoment…` | 通过 |

同时用 Python 现场取了一次 `mcpconfig.write` 的输出，冻结为 `backend/internal/agent/runtime/testdata/mcpconfig_python.json`（机器相关的三个值写成 `<command>`、`<env-file>`、`<root>`）。`briefs_dir`/`runtime_base` 的对照表（`TestRuntimeBaseMatchesPython` 里的 14 例）上面这次运行已经让 Python 与表逐例一致，表原样保留为断言。

## 逐文件处理

`git grep -ln 'IA_TEST_PYTHON\|python3\|"python"\|scripts/shadow\|scripts/contracts' -- backend` 在 T7 之前列出 22 个文件；加上 AC-31 点名的文件（有的不含这些字样），共如下。**「起 Python」**指测试代码真的启动解释器；**「只在注释里」**指读冻结夹具、注释里写着夹具由哪个脚本导出，不启动任何东西。

| 文件 | 本期之前怎样依赖 Python | 处理 | 现在验证什么 / 删除理由 |
| --- | --- | --- | --- |
| `internal/platform/runlock/runlock_test.go` | 起 Python 持锁、取 `_busy_code`、取 `runtime_base`/`briefs_dir` | **改写** | 新增 `locktest`（按 `lock.py` 第 34–49 行语义持锁的 Go 子进程）。`TestPythonStyleHolderBlocksGo`：它持 `brief`/`chat` 时 `Holder`、`Acquire`、`AcquireLease` 都见忙，退出后能取；`TestGoHolderBlocksPythonStyle`：Go 持租约时它找锁得 `busy`、退出 3，且没动文件内容（`brief`）。`TestRuntimeBaseResolution`：14 例表格去掉 Python 分支。`_busy_code` 见下一行 |
| `internal/agent/service/busycode_test.go`（新） | 原在 runlock 的互通用例里问 Python | **改写为表格断言** | `TestBusyCodeMatchesFrozenPython`：`brief → brief_running`，其余（含 Python 的 `None`）→ `chat_running`，对应 `chats.py:42-44` |
| `cmd/ia/daily_lock_test.go` | 起 Python 页面服务（uvicorn）、Python 每日任务、Python 持锁进程 | **改写 + 删部分用例** | `TestDailyRunBusyUnderLegacyHolder`：`locktest.Hold(brief)`、`Hold(chat)` 各一次，`ia daily run --no-collect` 退出 3、输出同原 busy 行、库与运行时目录里什么都没写、研究/组合服务没被问；放手后能跑到定稿并推两条。`TestGoDailyBlocksEveryone`、`TestSchedulerRunBlocksChats`、`TestInitiatorKilled` 保留，只去掉 Python 参与的断言。**删除**：「Python 页面服务发对话得 409」「Python `daily run` 遇 Go 持锁得 busy」两处断言。理由：它们证明 Python 代码遇到 Go 持有的锁怎么反应；Python 随本期删除，Go 持锁时的行为（锁文件内容 `brief`、互斥）已由 `TestGoHolderBlocksPythonStyle` 与 `TestGoDailyBlocksEveryone` 的 gateway 409 覆盖；第 5 期 QA 已用真实 Python 证明过（`docs/team/20261209-0502-go-react-5/04-qa-4.md` 的 AC-28 – AC-31） |
| `internal/platform/httpx/proxy_test.go` | 起 Python 比 `requests` 读 macOS 系统代理的结果 | **删两个对照用例** | `TestProxyChoiceMatchesPython`、`TestSystemSettingsMatchPython`。理由：结果依赖这台机器当时的系统代理设置，无法冻结成固定答案；Go 自己的用例（`TestProxyFromTheSystemWhenNoVariableIsSet`、`TestProxyNeverForTheLoopback`、`TestProxyVariablesLeaveTheSystemOut`、`TestNewClientTakesTheSystemProxy`、`TestParseScutil`）保留，它们用假的 `scutil` 输出，验证同一套选择规则。这组对照在 T7 之前的全量里一直通过（本文件开头那次运行是最后一次）；代理选择规则在第 1、2 期的实现与 QA 里确立（`docs/team/20261207-1049-go-react-1-2/`） |
| `internal/agent/runtime/mcpconfig_test.go` | 起 Python 跑 `mcpconfig.write` 并比对 | **改写** | `TestMCPConfigMatchesFrozenPython`：与 `testdata/mcpconfig_python.json` 逐项比较（`agent mcp` 换下 `-m investment_assistant.toolsurface`，`cwd`、`exposure`、键集合相同） |
| `cmd/ia/shadow_daily_test.go` | `TestDailyShadowSeed`、`TestDailyShadowSelfCheck` 用 `IA_TEST_PYTHON` 起 Python 驱动脚本 | **改写 + 删两个端到端用例** | 保留 `TestScriptFromDump`；`TestDailyShadowSelfCheck` 的参数拒绝部分改名 `TestDailyShadowRefusals`（用 `--python /usr/bin/false`，到不了起进程）。**删除**两个端到端用例：它们要的是保留 Python 的检出里的驱动脚本，本期起这条路只经 `--legacy-root`（T9）；端到端由 T9 的演练（`shadow-legacy-root.md`，各加一次 `--self-check`）与 `TestShadowRunUsesLegacyScripts` 承担。第 5 期它们的结论在 `docs/team/20261209-0502-go-react-5/shadow-daily.md` |
| `cmd/ia/shadow_test.go` | 注释里提 Python；两侧都用 Go（`goShadow`） | **保留** | 不起 Python；还原、比对、清理、拒绝不安全输入仍是 Go 测试（T9 再补 `--legacy-root` 的用例） |
| `cmd/ia/collect_parity_test.go`、`cmd/ia/collect_parity.go`、`internal/marketdata/collectparity/` | `ia collect-parity` 起 Python 采集再逐表比对 | **随命令删除**（裁决 1） | 它是第 3 期的一次性闸门，已通过。证据：`docs/operations/go-yfinance-parity.md` 的「第 3 期采集对照」一节与第 3 期运行目录 `docs/team/20261207-1049-go-react-3/`（`04-qa-1.md`、`04-qa-2.md`）。此后采集的正确性靠 `internal/marketdata/collect` 的单元测试与冻结的 `testdata/yahoo`、`testdata/golden` |
| `cmd/ia/yahoo_compare_test.go`、`cmd/ia/yahoo_compare.go` | `ia yahoo-compare` 联网对照 `contracts/yahoo` | **随命令删除** | 第 0 期的一次性闸门，已通过，记录同上（`go-yfinance-parity.md`）。`yahooparity` 包与 `yahoo/parity_test.go` 读冻结夹具、不起 Python，**保留** |
| `internal/platform/db/migrate_test.go` | 只在注释与名字里提 Python：读第 5 期以前由 `export_schema.py` 导出的冻结结构快照 | **保留** | 不起 Python；`TestMigrateMatchesPythonSchema` 比对冻结快照，是标准答案 |
| `backend/cmd/agent/writes_test.go`、`internal/portfolio/writeparity_test.go`、`internal/research/facts/scenario_test.go`、`internal/marketdata/collect/adapters_yahoo_test.go`、`internal/marketdata/datasource/yahoo/chart_test.go`、`internal/agent/mcp/timeout_test.go` | 只在注释里提 `scripts/contracts/*.py` | **保留** | 读冻结夹具（`contracts/…`，T8 搬到 `backend/testdata/…`），不起任何进程 |
| `internal/platform/contracttest/{contracttest,equivalent}.go`、`internal/platform/golden/golden.go` | 只在注释里提 `scripts/contracts` | **保留，注释 T8 改** | 读冻结夹具 |
| `internal/gateway/{gateway_test,routes_test,routes}.go` | 字面量 `"python"` 是网关路由目标的名字（转发给 Python 页面服务的标签），不是解释器 | **保留** | 不起 Python；T11 之后网关的 `TargetPython` 的去留不在本期范围（见 AC 范围：不改网关行为） |
| `cmd/ia/shadow.go`、`cmd/ia/shadow_daily.go` | 非测试代码：起 `scripts/shadow/*.py` | **T9 处理** | 改为 `--legacy-root` |
| `backend/README.md` | 文字提到 `IA_TEST_PYTHON` | **改文字** | 改为 `locktest` 的说明 |

## 删除 `collect-parity`、`yahoo-compare` 的依据（AC-36）

- **为什么可删**：两个命令只能在保留 Python 的检出里运行（起 `scripts/shadow/py_collect.py`、读 `contracts/yahoo`），是第 0、3 期的一次性闸门。结论已经裁决：第 0 期 yfinance 对照「通过」（用户 2026-12-07 对复权收盘价的容差裁决写在 `go-yfinance-parity.md`），第 3 期采集对照通过。删 Python 后它们跑不起来，留着只会让 `ia --help` 列出一条无法运行的命令（AC-36 不允许）。
- **原记录位置**：第 0 期（结论在 `docs/operations/go-yfinance-parity.md` 的「闸门结论」「裁决」「比对项」「本次结果」各节与 `go-yfinance-parity-exact-diffs.csv`）；第 3 期运行目录 `docs/team/20261207-1049-go-react-3/` 与 `go-yfinance-parity.md` 的「第 3 期采集对照（`ia collect-parity`）」一节。
- **留下来的东西**：`yahooparity` 包与它的冻结夹具测试（升级 go-yfinance 时离线跑），联网小样本测试 `go test -tags live`；`backend/README.md` 已把两节命令说明改成「已随 Python 删除，结论见 go-yfinance-parity.md」。
- **核对**：`go run ./cmd/ia --help` 的子命令是 `daily`、`facts`、`help`、`migrate`、`shadow-run`；`git grep -n 'collect-parity\|yahoo-compare\|collectparity' -- backend` 只剩 `backend/README.md` 里那句「已随 Python 删除」的历史说明。`archtest` 里没有按 `collectparity` 包名写的规则，不需要删规则；`go test ./internal/archtest` 通过。

## 之后的状态（不设 `IA_TEST_PYTHON`、`PATH` 里没有 python）

`git grep -n IA_TEST_PYTHON -- backend` 无结果。用 `PATH=/usr/bin:/bin:<go 的目录>` 跑：

- `go test ./internal/platform/runlock/... ./internal/platform/httpx ./internal/agent/runtime ./cmd/ia -run 'Holder|Busy|Briefs|MCPConfig|Proxy|DailyRun|RuntimeBase|Migrate|Root' -v` 全部通过（`TestPythonStyleHolderBlocksGo`、`TestGoHolderBlocksPythonStyle`、`TestDailyRunBusyUnderLegacyHolder`、`TestMCPConfigMatchesFrozenPython`、`TestRuntimeBaseResolution` 等）。
- `go test -tags fakescript ./cmd/ia` 全部通过（含 `TestGoDailyBlocksEveryone`、`TestSchedulerRunBlocksChats`、`TestInitiatorKilled`）。
- `go test ./internal/agent/service ./internal/archtest ./internal/marketdata/...` 通过。

## AC-32：整套 Go 测试在没有 Python 的环境里（T15）

**环境**：`.local/nopy/bin` 里为 `PATH` 各目录下的每个可执行文件建了符号链接（共 2369 个），名字以 `python`、`pip` 开头的一律不链（跳过 12 个，如 `python3`、`python3.11`、`pip3`）。命令在 `env -u IA_TEST_PYTHON PATH=$PWD/.local/nopy/bin` 下执行：

```
command -v python3 python        # 无输出，退出码 1
go vet ./...                     # 通过
go test -count=1 -v ./...        # 退出 0，71 个包 ok（另有 12 个包没有测试文件）
go test -count=1 -tags fakescript ./...   # 退出 0，71 个包 ok
```

数据库测试用 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p6`，没有跳过。`-v` 日志里的跳过只有：`TestHelperHoldLease`、`TestHelperLease`（只作为子进程运行）、`TestScriptedFakeFromTheEnvironment` 与 `TestTaggedBuildTakesTheHooks`（只在另一种构建里跑，`fakescript` 那一轮跑到）、`TestBriefRenderEndpoint` 的一个场景（设计上跳过）——与有 Python 的那一轮完全相同，没有因缺 Python 而跳过的。

日志在 `.local/final/nopy-test.log`、`nopy-fakescript.log`（不入库）。
