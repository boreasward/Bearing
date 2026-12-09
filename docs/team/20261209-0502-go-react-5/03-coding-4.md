# go-react-5 编码总结（第 4 轮）

日期：2026-12-09。分支 `team/20261209-0502-go-react-5`，本轮起点 `2278c1cd`。

**结论**：第 3 轮 QA 唯一的失败项 AC-73（`TestSchedulerRunBlocksChats`、`TestInitiatorKilled` 两个不稳定测试）已修复；另按 QA 观察 1 在 gateway 全双工处补了注释。第 1、2 轮的失败项已在后两轮 QA 中确认修好，本轮没有再改。没有合并、没有推送。

## 完成项

| QA 项 | 任务 | 提交 | AC | 做了什么 |
| --- | --- | --- | --- | --- |
| 第 3 轮 §3 两个 FIFO 竞态用例 | T10 | `041c267e` | AC-73 | `lockRig.drain()` 读到写端关闭才返回，并断言读到的是以换行结尾的完整消息 |
| 第 3 轮 §4 观察 1（不影响判定） | T11 | `bf795022` | AC-73 | `gateway.go` 在 `EnableFullDuplex()` 处注明已知代价，只加注释 |

### `TestSchedulerRunBlocksChats` 与 `TestInitiatorKilled`

- **根因**：`backend/cmd/ia/daily_lock_test.go` 的 `drain()` 每次重新打开同一个 FIFO、读到换行就关。连续两次调用时，第二次打开读端可能接到上一条推送还没 `Close` 的写端，只读到 `EOF`；随后周报的写端打开 FIFO 时已没有读者。`FileSink` 只在测试与对照里用，产品代码没有问题。
- **先写失败**：在 `FileSink.Send` 的 `Close` 前临时加 `time.Sleep(200ms)`（只在工作区，已撤掉，未提交），改 `drain()` 之前运行 `go test -run 'TestSchedulerRunBlocksChats|TestInitiatorKilled|TestGoDailyBlocksEveryone' ./cmd/ia/`：`TestInitiatorKilled` 失败于 `daily_lock_test.go:543: EOF`，与 QA 报告的同一类错误。
- **改法**：`drain()` 用 `io.ReadAll(pipe)` 读到写端关闭，再要求以换行结尾。同样的延迟下，三个用例 3 轮共 9 次全过。
- 只改测试，产品代码没动。

### gateway 注释

QA 观察 1：请求体 ≥ 256 KB 且上游不读就先回答时，连接在回答后被服务端关闭但没声明，复用该连接的客户端可能看到 `server closed idle connection`。经网关的请求都是小 JSON，所以按 QA 的建议只在代码注释里记一笔，不改行为。观察 2 到 8 是既有行为或只能在切换时核对的事项，本轮没有处理。

## 测试

库用 `127.0.0.1:55433/workbench_test_p5`，`IA_TEST_PYTHON` 指向主检出的 `.venv`（只执行）。注意：不设 `IA_TEST_PYTHON` 时这三个用例会被跳过，看起来是通过，要验证必须设它。

| 命令 | 结果 |
| --- | --- |
| 改前，临时延迟下 `go test -count=1 -run 'TestSchedulerRunBlocksChats\|TestInitiatorKilled\|TestGoDailyBlocksEveryone' ./cmd/ia/` | 失败（`daily_lock_test.go:543: EOF`） |
| 改后，同一延迟下 `-count=3` 同一组用例 | 通过 |
| 撤掉延迟，`-count=20` 同一组用例 | 通过（377 s） |
| `go vet ./...`、`go vet -tags fakescript ./...`、`gofmt -l .` | 通过，无输出 |
| `go test -count=1 ./...`（默认构建）连跑 4 次 | 4 次 71 个包全过 |
| `go test -count=1 -tags fakescript ./...` 连跑 2 次 | 2 次全过 |

收尾核对：`workbench_test_p5` 里没有 `ia_test_*` 模式残留；工作区里受版本控制的文件只有这两处改动，均已提交。

本轮没有重跑前端 `npm test && npm run build`、`pytest -q` 离线与一次性库两套：本轮只改了一个 Go 测试文件和一处 Go 注释，这几套在第 3 轮 QA 里已按基线通过（446 项、1093 / 596、1652 / 37 errors），没有受影响的代码。

## 未完成或偏离的地方

1. 提交尾行按 AC-76 写 `Co-Authored-By: Claude Opus 5.5`，与前 20 个提交一致；实际执行本轮编码的是 Claude Sonnet 5.5。
2. 独立的全量代码审查仍然没有做（本任务禁止派生 agent）。QA 连续三轮抓到的都是测试竞态与审查该看的一类问题，切换前建议补做。
3. 前几轮已提出、仍需人看的事不变：`.local/shadow-real/` 含真实数据（git 已忽略），不用了可删；`.local/qa3/` 下的副本与二进制（QA 报告第 5 节列了路径）可删；真实 Pi、真实 Discord 与代理链路、`launchctl`、带采集的完整每日任务、Docker 与 systemd 模板只能在切换时核对。
4. 前几轮在 worktree 外留下过临时文件（`/tmp/devscript_test.go`，以及第 2 轮编码会话的临时目录），按限制没有删。
