# T15 收尾核对

日期：2026-12-09。运行 `20261209-1357-go-react-6`，分支 `team/20261209-1357-go-react-6`，T1–T14 已提交（`git log 68e8a440..HEAD` 共 14 个，T15 提交后 15 个）。库一律是本机 55433 的一次性库；日志在 `.local/final/`（不入库）。

## 1. 全量测试（AC-51）

数据库测试用 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p6`。

| 套件 | 命令 | 结果 |
| --- | --- | --- |
| vet | `cd backend && go vet ./...` | 通过；`gofmt -l .` 无输出 |
| Go 全量 | `go test -v ./...` | 退出 0；71 个包 ok，12 个包没有测试文件；1226 个 `=== RUN`，无 FAIL |
| Go 全量（`fakescript`） | `go test -tags fakescript ./...` | 退出 0；71 个包 ok |
| 前端 | `cd frontend && npm test && npm run build` | 32 个文件 444 项通过；构建成功 |
| 无 Python（AC-32） | 见 `python-tests.md` 末节 | 同样两条 Go 命令全过，`command -v python3 python` 无输出 |

`go test -v` 日志里的 `--- SKIP`（`grep -E '^\s*--- SKIP' .local/final/go-test.log`）只有五项：`TestHelperHoldLease`、`TestHelperLease`（只作为子进程运行）、`TestScriptedFakeFromTheEnvironment`、`TestTaggedBuildTakesTheHooks`（另一种构建里跑到）、`TestBriefRenderEndpoint` 的一个场景（设计上跳过）。**没有因缺数据库或缺 Python 跳过的。**

规则核对：

| 项 | 结果 |
| --- | --- |
| `archtest` | `ok github.com/boreasward/Bearing/backend/internal/archtest` |
| `git grep -n AutoMigrate -- backend` | 无命中 |
| 新增的 `float64` | `git diff 68e8a440 -- backend \| grep -E '^\+.*float64'` 只有一行：`cutover_lib_test.go` 里 `var bootout, bootstrap float64`（假 `launchctl` 调用的时间戳），不是金额或价格 |
| 金额与价格 | 仍用 `shopspring/decimal`，本期没有改动金额类型 |
| 文档链接检查 | `go test ./scripts -run DocLink` 通过（T14） |

## 2. 端到端（AC-54、AC-55）

脚本 `.local/final/e2e.py`（不入库）：`go build -tags fakescript` 编出七个可执行文件，库用 T9 的离线种子（`build_input.py --offline` 生成的转储，无真实数据）还原，再用 `backend/cmd/ia/shadow_rollback.sql`（`ia shadow-run --daily` 用的同一份）把当天的简报与计划「收回」，`ia daily settings set --runtime fake …`；服务按 8790–8795 起；运行时目录、Pi 目录、配置都在 `.local/final/e2e/` 下（Pi 目录不是 `~/.pi-ia`），固定时刻 `IA_DAILY_NOW=2026-11-09T14:00:00Z`（种子交易日 2026-11-06 的下一个交易日 9:00 纽约），消息写进 `IA_NOTIFY_SINK` 文件，没有 webhook，不联网。fake 运行时放的是 T9 为这份种子生成的脚本（`script.json`，`once: true`）。

### AC-54：完整每日任务

库 `p6_e2e`，`ia daily run --no-collect --runtime fake --provider example --model example-model`：

- 退出码 0；结果行 `{"session": "2026-11-06", "status": "final", "attempts": 2, "complete": false, "pushed": true, "weekly_pushed": true, …}`；
- 步骤日志：`lock → preflight → facts(ok) → brief_row → close_unprocessed(closed=1) → session(attempts=2) → render → push(简报) → weekly → push(周报)`；
- 推送文件两条：简报（含 `虚构：MSFT 出了计划。` 与「新信号 MSFT：回调结束 → 未处理」「简报文件：…/2026-11-06.md」）和周报（`# 周报 · 2026-11-02–2026-11-06`）；
- `v3_briefs`：`2026-11-06 | final`；
- 结束后对 `<运行时目录>/pi.lock` 做一次非阻塞 `flock`：拿得到，锁已释放（脚本里 `pi.lock held after the run: False`）。

说明：`complete: false`、`attempts: 2` 是影子运行脚本的 `once: true` 造成的——第一次会话放完脚本，议程里还有一项没处理，第二次会话时脚本已放完（报「影子脚本已放完」）；与 T9 的影子对照里两边相同。结果状态仍是 `final`。

这轮之前我先用 `backend/testdata/mcp/seed.sql` 试过：种子里最新的基准日线早于固定时刻之前能读到的修订，事实任务报「基准日线缺失：SPY: missing_signal_bar」，每日任务按设计退出 1 并只推一条错误通知，没有定稿——这是预期的错误日路径，不是缺陷，但它不是「完整每日任务」，所以换成了上面的离线每日种子。另一次试跑里固定时刻取得过早（种子日线的 `fetched_at` 晚于它），同样是错误日；最终取 T9 影子运行用的时刻。

### AC-55：每日任务持锁时发对话

库 `p6_e2e_409`；agent 的 fake 脚本把 `delay_seconds` 改成 3（让简报会话慢下来）。`POST :8795/internal/daily/run` 在后台跑：

- 轮询到 `pi.lock` 被占（非阻塞 `flock` 失败）后，经 gateway `POST /api/chats` 建对话（200），再 `POST /api/chats/<id>/messages`：**409 `{"error":"brief_running"}`**；
- 每日任务的请求最后 200，`{"exit_code":0,"result":{"session":"2026-11-06","status":"final",…}}`；
- 之后 `pi.lock` 拿得到（锁已释放）；重启 agent 换成 `chat_tools.json`（简报脚本很慢、且会写计划，不适合对话），**同一个请求体**再发一次：200，SSE 事件 `start`、`text`、`tool_start`（`get_market`）…

两库在脚本结束时已 `dropdb`。

## 3. 核对（AC-48、AC-56、AC-57、AC-58）

### AC-48 历史记录不动

`git diff --name-status 68e8a440..HEAD -- docs/specs docs/plans docs/team docs/archive`：15 项，全部是 `A`；没有 `M`、`D`、`R`。

### AC-56 不碰线上

与 `.local/baseline/`（T1 前存的）比对：

| 项 | 基线 | 现在 |
| --- | --- | --- |
| 主检出 `git status --porcelain` | 0 行 | 0 行 |
| 主检出 `HEAD` | `1b666cb4f62055a3e756d93957697f5dda085b3d` | 相同 |
| `git rev-parse main` | 同上 | 同上 |
| `~/Library/LaunchAgents/` 的 `ls -lT`（名字、大小、时间） | `launchagents.txt` | 逐行相同 |
| 8787 的监听 | 无 | 无（`lsof -nP -iTCP:8787 -sTCP:LISTEN` 空） |
| 8790–8795、5173、8799 | — | 全部无监听（没有残留进程） |

命令历史：把本次会话记录里全部 755 条 Bash 命令过了一遍（`launchctl bootstrap|bootout|load|unload|kickstart|enable|disable|print`、`git push`、`git merge`、`git checkout|switch`、`git reset --hard|clean`、往 `~/Library/LaunchAgents/` 写）。命中的都不是真实执行：

- `launchctl` 的三处是写文档时的文本（`deploy/README.md` 与手册里的说明），不是执行；演练里用的是 `PATH` 里的假 `launchctl`（T10 演练记录里有调用序列），从未调用过真实的；
- `git merge --ff-only` 与 `git checkout -q -b go-branch` 出现在 T10 演练脚本里，对象是 `.local/rehearsal/` 下自建的临时 git 仓库（`$MAIN` 的替身），不是主检出；
- `git push`、`git reset --hard`、`git clean`：没有执行；本次核对命令自身含这些词，也被算作命中，已排除；
- `git checkout-index`（把树导出到 `.local/`）不是切换分支；
- 「往 LaunchAgents 写」的命中是 T1 存基线时对该目录的 `ls`，没有写。

没有连接真实库（所有库都是 55433 的 `p6_*` 或 `workbench_test_p6`）；没有读主检出的 `.env`；没有发 Discord（`IA_NOTIFY_SINK` 写文件，webhook 未设）；没有启动真实 Pi。

**一处需要说明的越界**：收尾核对时我执行过一次 `ls -la ~/.pi-ia`（只想确认目录是否存在），输出只看到了目录自身与总数两行，没有读任何文件内容，也没有写；按任务约束「不读写 `~/.pi-ia`」这仍然是一次不该做的访问，如实记在这里。

### AC-57 临时物清理

| 项 | 结果 |
| --- | --- |
| `git worktree list` | 没有本运行建的临时 worktree（`.local/gs-wt`、`.local/legacy-68e8a440` 等都已 `worktree remove`；列表里其余是别的运行的 worktree，没有动） |
| `psql -l` | `p6_*` 库 0 个；`workbench_test_p6` 保留（本运行指定的库） |
| 运行目录 | 只有 `.md` 与 `.json`（`find docs/team/20261209-1357-go-react-6 -type f ! -name '*.md' ! -name '*.json'` 无输出）；没有二进制、日志、截图、临时脚本 |
| `.local/` | 被 `.gitignore` 忽略，临时文件（基线、日志、脚本、符号链接目录、二进制）都在里面；仓库 `.local/` 之外没有遗留 |

### AC-58 提交

`git log 68e8a440..HEAD --format=%B | grep -c 'Co-Authored-By: Claude Opus 5.5'` 等于提交数（T15 提交前 14/14；T15 提交后 15/15，见下）。T1–T10 的提交时间都早于 T11（`fad41410`）；T11 之后依次是 T12、T13、T14、T15。每个提交同时带 `Co-Authored-By: Claude Sonnet 5.5`。没有合并、没有推送。

## 4. 没有做到或需要用户知道的事

- **没有做独立的全量 code review**：本次任务禁止派生 agent。`final-verification.md` 的 Step 7 要求请编排者做一次；我自己只做了自查：手册文本逐步演练（T10）、文档链接与路径核对（T12–T14）、全量测试。
- **没有真实环境的验证**：`launchctl` 真实行为、真实 Pi、`docker build`（见 `deploy-verification.md`）、带采集的完整每日任务（本次端到端用 `--no-collect`）都没有做。
- **`go-yfinance` 与 Python 的现场对照**只剩冻结夹具；验收前用 `--legacy-root` 跑影子对照可补上现场环节。
- 上面 §3 的 `~/.pi-ia` 一次 `ls`。
