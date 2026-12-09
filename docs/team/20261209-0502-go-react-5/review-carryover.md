# 第 4 期审查遗留处理记录

## R4-A7：提问以 `-` 开头

查证方式：只读本机已安装 Pi 的发行代码，没有运行 Pi。

- 位置：`~/.pi/agent/install/releases/1.8.0/node_modules/@earendil-works/pi-coding-agent/dist/cli/args.js`，`parseArgs` 循环开头（第 61–72 行）：遇到单独的 `--` 时，其后的参数全部作为位置参数——`@` 开头的进 `fileArgs`，其余进 `messages`——然后结束解析。1.5.2 版同样（第 24 行起）。
- 不加 `--` 时：以单个 `-` 开头的未知参数产生 `Unknown option` 错误并以 1 退出（同文件第 295–297 行）；`--help` 被当成帮助开关。
- 结论：支持。Go 版在提问前加 `--`。Python 版仍是原样（本期不改 `investment_assistant/`）。
- 残留：以 `@` 开头的提问仍会被 Pi 当作文件引用，加不加 `--` 都一样。

测试：`internal/agent/runtime` 的 `TestPiPromptStartingWithDash`、`TestPiArgvAndEnv`。

## 第 4 期 B2、M2、M5、M6（R4-T4，AC-9）

四条都在第 4 期已修，本期只做核对：对应测试在本期实跑通过，没有需要补的测试或修复。

| 条目 | 第 4 期要求 | 是否已修 | 提交 | 证明它的测试 |
| --- | --- | --- | --- | --- |
| B2（AC-8）配置文件损坏时的错误码 | JSON 语法错 400；读文件失败 500；顶层数组用默认值，`null` 500 | 是 | `8e3c8e56` | `platform/config` 的 `TestLoadAssistantErrors`；`portfolio/service` 与 `research/view` 的 `TestConfigurationErrorsKeepPythonsStatus` |
| M2（AC-17）财报结构异常时部分入库 | `form` 非字符串、`accn` 为 null、`units` 非列表时整只失败 | 是（按 Python 实际行为，金样覆盖各种写法） | `2de44684` | `marketdata/collect` 的 `TestFundamentalsMatchPython`（`contracts/golden/adapters/fundamentals/`） |
| M5（AC-20）非法 UTF-8 的替换字符个数 | 按 Python `errors="replace"`，每个非法序列一个 U+FFFD | 是 | `c32ee674` | `marketdata/filinganalysis` 的 `TestDecodeMatchesPython`（`contracts/golden/utf8_replace/`） |
| M6（AC-21）HTML 定位与 libxml2 不一致 | 内联标签遇 `<p>`、`<center>` 先关闭；`</body>` 之后的归属同 libxml2 | 是 | `c32ee674` | `platform/htmltree` 的 `TestParseMatchesLxml`、`TestStartTagsCloseAsInLxml`（`contracts/golden/htmltree/`） |

## R4-A6、T1–T3 与保留项

| 条目 | 处理 | 测试 |
| --- | --- | --- |
| R4-A6 / T2 写工具 30 秒超时 | 工具调用不设固定超时；超时报 `timeout`，与 `unavailable` 区分 | `clients/{portfolio,research}` 的 `TestSlowToolOutlastsTheReadTimeout`；`agent/mcp` 的 `TestTimeoutDistinctFromUnavailable` |
| R4-T1 参数存储 | 浮点按 Python `repr` 存 | `agent/mcp` 的 `TestRecordedArgsMatchPython`；`agent/handler` 的 `TestCallArgsKeepTheirNumbers` |
| R4-T3 备注去空白 | 改用 `identity.Strip` | 现有 `research/tools` 测试；`writes.go` 不再含 `TrimFunc` |
| 计划卡 `signal_kinds` 含非字符串 | 原样透传、200 | `portfolio/handler` 的 `TestPlanCardSignalKindsPassthrough` |
| 信封键序 | 未改，`docs/operations/go-agent.md` 登记为偏差 | — |
