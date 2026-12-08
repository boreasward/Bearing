# 开发记录（第 3 轮）：Go+React 第 4 期 工具面与对话

分支 `team/20261208-2258-go-react-4`，本轮起点 `edb23fa3`，终点 `7eee0208`。QA 第 2 轮的两个失败项（AC-8、AC-60 的三类输入）已修，3.2 里的四项观察一并处理。

## 完成项

| 任务 | 内容 | 提交 | 覆盖 AC |
| --- | --- | --- | --- |
| R3-1 | 配置损坏时 `POST /api/chats/{id}/messages` 整句放 `error` | `52081f10` | 8 |
| R3-2 | 超出 Python 时间范围（UTC、纽约、会话时区）的时刻不记账，工具信封与网页状态码同 Python | `1cf228aa` | 60 |
| R3-3 | `void_record` 的 `request_id` 含 NUL 且目标不存在时回 `unknown_target` | `0b1a6f4a` | 60 |
| R3-4 | 孤立代理项不再写成 U+FFFD，在 Python 编码失败处拒绝（工具、网页写接口与预览、发消息、设置） | `5ddfb637`、`7eee0208` | 60、41、44 |
| R3-5 | 三个计划写接口收到非 UTF-8 请求体时回 `There was an error parsing the body`（第 2 轮引入的缺陷） | `13809858` | 39 |
| R3-6 | 发消息写库失败时 `error` 帧按 psycopg 的文字（`text` 含 NUL） | `c81ebdbd`、`2ff0dad5` | 44 |
| R3-7 | 修偶发测试 `TestWorkersBookInInputOrderAndStopAtTheWholeCallFailure`，被测代码未改 | `fd8e67b3` | 79 |

### R3-4 的做法

Python 的 `str` 能装半个代理对，到编码时才失败。Go 这边照同样的时机失败：

```mermaid
flowchart LR
  A[请求体 / 工具参数] -->|pyjson 保留代理项| B[业务校验]
  B -->|先于编码的拒绝照常返回| C{用到这个字符串吗}
  C -->|作为 SQL 参数| D[platform/db 发送前拒绝]
  C -->|出现在返回结果| E[序列化应答时拒绝]
  C -->|都没有| F[正常成功]
```

- 新文件 `domain/pyjson/surrogate.go`、`platform/db/guard.go`。
- **给后续开发的注意点**：gorm 的 `.Row()` 在语句被拦下时返回 nil，会让进程崩溃。带调用方字符串的语句要用 `.Rows()`（`SaveSummary` 已改）。拦截只挂在 raw / row / query 上，本仓库的写入都是手写 SQL；以后改用 gorm 的 `Create` / `Update` 需要补挂。

### 新增的对照材料

均由 Python 导出，已有文件零变化：

- `contracts/mcp/surrogates.json`（27 例）；`refusals.json` 增加 5 例超范围时刻。
- `contracts/http/`：`PUT_settings__lone_surrogate`、`messages__lone_surrogate`、`messages__nul`。

另用临时差分脚本对照过四组（超范围时刻 70 例 × 4 个会话时区、NUL 182 例、代理项深层路径 89 例、代理项全参数 182 例）。最后一组余 27 例差异，都是下文那条 Python 崩溃的情形；其余 0 差异。脚本没有入库。

## 测试

| 命令 | 结果 |
| --- | --- |
| `gofmt -l .`、`go vet ./...`（默认与 `-tags fakescript`） | 干净 |
| `go test -count=1 -v ./...`（一次性库、`IA_TEST_PYTHON`） | 65 个包通过，963 PASS，0 失败，1 SKIP（`TestScriptedFakeFromTheEnvironment`） |
| 同上 `-tags fakescript` | 65 个包通过，963 PASS，0 失败，1 SKIP（`TestFakeWithoutScriptOnlyStartAndDone`） |
| `cd frontend && npm test && npm run build` | 433 项通过，构建成功 |
| `pytest -q`（离线） | 1093 passed、596 skipped，与基线相同 |
| `pytest -q`（一次性库） | 1652 passed、37 errors；分布 21 / 11 / 3 / 2，与基线相同 |
| `pytest -q scripts/contracts` | 67 passed |
| `agent_parity chat` / `brief` | 均 0 处差异 |
| `agent_parity pages` | 退出 1；差异只有时刻和一张卡的按钮与来源行先后，同 `chat-page-parity.md` |
| 在副本里重跑四个导出脚本 | 与仓库里的 `contracts/` 零差异 |

- Go 两套是在终点 `7eee0208` 上跑的。其余各项在 `fd8e67b3` 上跑，之后的提交只改了 `portfolio` 网页预览的应答、它的测试和 README。
- 先看到失败再改：R3-1 到 R3-3、R3-5、R3-6、预览修复都是如此；R3-7 用临时延时稳定复现，修后连跑 3000 次通过，去掉停止标记仍会失败。
- R3-4 有两处顺序不合 TDD：`surrogate_test.go` 与实现同时写成；两个接口测试实现前的输出被截断没看到，事后在旧提交副本上补验，确认失败。

## 未完成或偏离设计的地方

- **新增一条已知差异**（`backend/README.md`）：拒绝信息本身要引用代理项时（未知参数名、`get_concept` 未知 id），Python 的 `agent mcp` 进程退出；Go 照常回拒绝，代理项写成 U+FFFD。没有照搬崩溃。
- **QA 3.2 未处理**，都不在 AC 点名范围内：
  - 请求体里超过 4300 位的整数，Python 回 400，Go 照常处理。
  - 配置文件的其他异常（非 UTF-8、`NaN`、5000 位整数、`v3.briefs_dir` 非字符串）。
  - 第 1 轮 3.2 的其余观察（见 `03-coding-2.md`）。
- **AC-17 的 PRD 文字**与实现（跟随 Python）仍有出入，开发阶段没有改 PRD。
- 提交信息结尾按 AC-81 写 `Claude Opus 5.5`，实际执行模型是 Claude Sonnet 5.5。
- 临时脚本与源码副本放在 `.local/round3/`，跑完已删，`.local/parity/` 的对照产物也一并删了。Go 构建缓存、`t.TempDir()`、无头 Chrome 等由工具链写到 worktree 之外。
- 本文件与结果文件没有提交。
