# go-react-5 编码总结（第 3 轮）

日期：2026-12-09。分支 `team/20261209-0502-go-react-5`，本轮起点 `0f8477dc`。

**结论**：第 2 轮 QA 唯一的失败项 AC-73（两个不稳定测试）已修复，全量测试与基线一致。第 1 轮的两条失败项（AC-40、AC-73 的 `TestServeGivesUpAfterTheGrace`）在第 2 轮已修好，第 2 轮 QA 确认过，本轮没有再改。没有合并、没有推送。

## 完成项

| QA 失败项 | 任务 | 提交 | AC | 做了什么 |
| --- | --- | --- | --- | --- |
| §3.2 `TestGatewayStreamsAgentSSE`（产品代码） | T11 | `37f479a5` | AC-73 | `gateway` 转发前打开全双工 |
| §3.1 `TestDevScriptStartsEveryService`（测试竞态） | T14 | `2278c1cd` | AC-73 | 测试等 6 个假服务都写完启动记录，再给 `dev.sh` 发 `SIGTERM` |

### `gateway` 流式回答截断

- **根因**：上游开始回答时，Go 的 HTTP/1 服务端会收走还没转发完的请求体，转给上游的连接随之出错，回答被截断。
- **先写失败测试**：`TestGatewayAnswersWhileTheRequestIsStillArriving` 先发一半请求体，等回答开始后再发另一半，稳定复现同一根因。改代码前它在 5 秒后失败（回答开始不了），改后通过。测试自带看门狗，回归时是失败而不是挂住。
- **改动**：`backend/internal/gateway/gateway.go` 在转发前调用 `EnableFullDuplex()`，只影响走代理的请求，静态文件与鉴权不变。
- **副作用检查**：临时压测（带 `-race`，跑完已删）覆盖上游正常流式、上游不读请求体就回 413、上游不可达三种情形，请求体 2 B / 64 KB / 2 MB，同一连接复用；没有失败、panic 或数据竞争。不加修复时这组压测同样没有失败，所以它只说明没引入新问题；修复是否有效以上一条测试为准。

### `dev.sh` 测试竞态

- **复现**：给假服务写记录前临时加 `sleep 0.5`，3 次全失败，6 个服务都报没启动。
- **验证**：带这个延迟连跑 40 次全过；撤掉延迟再连跑 60 次全过。
- 只改测试，`dev.sh` 没动。

## 测试

库用 `127.0.0.1:55433/workbench_test_p5`，Python 用主检出的 `.venv`（只执行）。代码为 `2278c1cd`。

| 命令 | 结果 |
| --- | --- |
| `go vet ./...`、`go vet -tags fakescript ./...`、`gofmt -l .` | 通过，无输出 |
| `go test -count=1 -v ./...` | 71 个包全过；跳过 5 处，与前两轮相同 |
| `go test -count=1 ./...` 连跑 12 次 | 12 次全过 |
| `go test -count=1 -tags fakescript ./...` 连跑 6 次 | 6 次全过 |
| `go test -count=10 ./...`（每个用例重复 10 次，查漏网的不稳定用例） | 71 个包全过 |
| `go test -count=200 -run TestGatewayStreamsAgentSSE ./internal/gateway/` | 通过 |
| `go test -count=100 -run TestGatewayAnswersWhileTheRequestIsStillArriving ./internal/gateway/` | 通过 |
| `go test -count=60 -run TestDevScriptStartsEveryService ./scripts/` | 通过 |
| `cd frontend && npm test && npm run build` | 33 个文件 446 项通过，构建成功 |
| `pytest -q scripts` | 84 passed |
| `pytest -q`（离线） | 1093 passed、596 skipped（基线） |
| `pytest -q`（一次性库） | 1652 passed、37 errors；分布 21 / 11 / 3 / 2，与基线同一批 |

收尾核对：测试库里没有 `ia_test_*` 模式残留，没有 `p5_*` 库、遗留进程或监听端口；相对开工提交，`investment_assistant/`、`tests/`、`web/`、`migrations/` 没有改动；20 个提交都带指定的尾行。

## 未完成或偏离的地方

1. 提交尾行按 AC-76 写 `Co-Authored-By: Claude Opus 5.5`；实际执行本轮编码的是 Claude Sonnet 5.5。
2. 测试日志在 `.local/coder3/`（git 忽略，约 1.1M，只有测试输出）。

## 仍需人看的事

以下是前两轮已提出、本轮没有处理的，都不影响验收判定：

- `.local/shadow-real/` 含真实数据（git 已忽略），不用了可以删。
- 独立的全量代码审查仍然没有做（本任务禁止派生 agent）。本轮修的截断问题正是审查该发现的一类，切换前建议补做。
- 真实 Pi、真实 Discord 与代理链路、`launchctl` 行为、带采集的完整每日任务、Docker 与 systemd 模板，只能在切换时核对。
- 前两轮各在 worktree 外留下过临时文件（`/tmp/devscript_test.go`，以及第 2 轮编码会话的临时目录），按限制没有删。
