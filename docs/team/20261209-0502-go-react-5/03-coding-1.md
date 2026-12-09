# go-react-5 编码总结（第 1 轮）

日期：2026-12-09。分支 `team/20261209-0502-go-react-5`，开工提交 `b137432d`。15 个任务按 `tasks.json` 顺序完成，每个一个提交；没有合并、没有推送。

**结论**：全部任务完成，全量测试通过。AC-50（Docker 构建）没有验证，AC-49 缺 `systemd-analyze`；收尾的独立全量审查没有做（本任务禁止派生 agent）。线上没有任何改动。

## 完成项

| 任务 | 做了什么 | 提交 | 覆盖的验收条款 |
| --- | --- | --- | --- |
| T1 | 锁搬到 `platform/runlock`，路径规整与 Python 一致，新增持锁凭据 | `acf5a81c` | AC-2、AC-33 |
| T2 | 取消与超时只杀 Pi，`agent pi-guard` 防孤儿，工具进程做完在途调用 | `210b3b97` | AC-1、AC-3、AC-6 |
| T3 | 简报会话可在调用方持锁下运行，凭据校验防绕过 | `abd1a3f3` | AC-30（agent 侧）、AC-33 |
| T4 | 库地址编码后写临时 env 文件、结束删除；MCP 配置逐项对应 | `19567bfc` | AC-4、AC-45、AC-46 |
| T5 | 工具调用超时与文案、参数存储、备注去空白、`signal_kinds` 透传 | `986a922f` | AC-5、AC-7 – AC-10 |
| T6 | 前端对话面板订阅、焦点、流中止；各页补「带进对话」 | `063d6a6a` | AC-11 – AC-15 |
| T7 | Discord 分段、渲染、发送与改写到文件 | `bc66a1ff` | AC-40 – AC-43 |
| T8 | 事实任务、终稿、信号收尾、周报内部接口与库指纹 | `45a29b58` | AC-17、AC-22、AC-25、AC-27、AC-44 |
| T9 | `scheduler` 服务与每日流程 | `f4b22541` | AC-16 – AC-28、AC-31、AC-37 – AC-39、AC-44 |
| T10 | `ia daily run / settings`，与 Python 双向互斥 | `5a59a81a` | AC-29 – AC-32、AC-34 – AC-36 |
| T11 | LaunchAgent、systemd、Docker 模板与渲染脚本；网关空上游不转发 | `9bf14adc` | AC-47 – AC-53 |
| T12 | `ia shadow-run --daily`（含 `--seed`、`--self-check`） | `21c512ca` | AC-54 – AC-62、AC-71 |
| T13 | 真实 dump 对照与记录 | `a468fb43` | AC-63、AC-64 |
| T14 | 切换手册与演练、`dev.sh` 带 `scheduler`、文档 | `b5ec5848` | AC-65 – AC-70、AC-72 |
| T15 | 全量验证，补一个 AC-71 的测试 | `4c5e71df` | AC-71、AC-73 – AC-76 |

逐条验收结论与保留意见见 [final-verification.md](final-verification.md)。

## 测试

开发中每个任务只跑相关的包与测试文件；收尾跑全量：

| 命令 | 结果 |
| --- | --- |
| `cd backend && go vet ./... && go test -count=1 ./...`（带 `workbench_test_p5`、`IA_TEST_PYTHON`） | 通过，71 个包 |
| `go vet -tags fakescript ./... && go test -count=1 -tags fakescript ./...` | 通过，71 个包 |
| `cd frontend && npm test && npm run build` | 446 项通过，构建成功 |
| `pytest -q scripts` | 84 passed |
| `pytest -q`（离线） | 1093 passed、596 skipped（基线） |
| `pytest -q`（一次性库） | 1652 passed、37 errors（基线，同一批） |

Go 里跨语言的测试（锁互斥、影子对照、命令行对照）在没设 `IA_TEST_PYTHON` 时会跳过，验收时要带上。

## 验收时值得先看的几件事

1. **指定的 2026-12-07 覆盖有限**：真实库里当天的会话没做成，没有工具调用可重放。零差异只覆盖事实任务、简报行、文件、推送和失败重试。同一 dump 补跑 12-04、12-02 也零差异，但真实数据上始终没有重放到 `save_verdict`、`save_plan`（只在离线种子上比过）。见 [shadow-daily.md](shadow-daily.md)。
2. **带采集的完整每日任务没跑过**：对照与演练一律 `--no-collect`。
3. **Go 不读 macOS 系统代理**：切换前要确认 `.env` 里有代理变量（手册第 1 步）。
4. **没验证的**：Docker 构建与 compose、`systemd-analyze`、任何 `launchctl` 行为、真实 Pi、真实 Discord。
5. **没有独立审查**：只做了实现者自审（范围见 final-verification.md），切换前建议补一次。

## 偏离设计的地方与原因

| 任务 | 偏离 | 原因 |
| --- | --- | --- |
| T1 | 路径规整用与 `pathlib` 等价的写法，不是 `filepath.Clean` | `Clean` 会折叠 `..`，和 Python 解析出的不是同一个目录 |
| T2 | `pi-guard` 在 `internal/agent/runtime/guard.go` 里用 `init()` 分派 | 任何起 Pi 的二进制（含测试二进制）都要能当 guard |
| T4 | 另加了 `db.Normalize`，连库时按 libpq 读法处理密码 | 否则含 `#`、`?` 的密码 Go 一侧连不上 |
| T5 | 工具调用不设固定超时；信封内层键序登记为偏差；新增 `timeout` 文案 | 设上限就会让已经写成功的调用报错 |
| T6 | 同一对话加载中保留聚焦请求；页面对照没有浏览器截图 | — |
| T7 | 代理取值用 `httpproxy.Config`；429 且 `Retry-After: 30` 时按 2 秒、8 秒等待 | 后者是 Python 的实际行为 |
| T8 | 客户端行为经接口测试覆盖；多了 `facts/setup.go`；金样集合加 `weekly`；一个视图场景跳过 | — |
| T9 | 没有单独的 `TestCatchUpReviewPassThrough`；HTTP 触发的运行不随调用方断开而取消；运行中被中断时收尾信号但不推送；`agent` 回 409 记 `lease_rejected` | 漏跑补查由事实任务场景与影子种子覆盖 |
| T10 | 锁测试里 `research`、`portfolio` 用替身；用法行写 `ia`；stderr 多步骤日志；加了 `Deps.DBMissing`、`config.LoadDotenv` | 替身才能把任务停在某一步 |
| T11 | `marketdata` 从 `.env` 取代理（不在计划文件清单里）；`agent` 用 `KillMode=process`（原文档写的 `mixed` 会杀掉在途工具进程）；时区写在 `OnCalendar` 里；镜像带 `docs/knowledge` | — |
| T11 | 旧 Python 版 compose 加了 `dockerfile:` 一行：服务器上要先换掉 compose 文件再更新源码；旧定时单元里 systemd 不认的 `Timezone=` 行原样保留 | 移目录的直接后果；旧单元本期不改行为 |
| T12 | `--seed` 的种子基于 `contracts/mcp/seed.sql`（`build_input.py --offline`）；回退对 agent 写的事件范围更窄，另删新建计划上的成交；`guard.py` 放开到 `p<期号>` 库名；两种影子对照都改用去掉 `notify`、输出目录改写后的配置副本 | 种子要能离线重跑 |
| T13 | 除指定交易日外多跑了两天；金额扫描只查有辨识度的数值 | 见上文第 1 条 |
| T14 | `gateway` 的 LaunchAgent 模板固定只听 `127.0.0.1`（改的是 T11 的文件） | 演练前核对时发现它跟着 `.env` 走，而被接替的 `start.command` 强制本机 |
| T15 | 审查子代理没有派 | 本任务禁止派生 agent |

## 过程说明

- 提交尾行按 AC-76 与需求写的是 `Co-Authored-By: Claude Opus 5.5`；实际执行本次编码的模型是 Claude Sonnet 5.5（至少收尾阶段如此），需要改署名请告知（本任务不允许改写已有提交）。
- T11 里为核对「拒绝写入」，对真实的 `~/Library/LaunchAgents` 执行过一次 `render.sh`，脚本按预期拒绝，没有写入任何文件。之后的检查都用临时目录。
- 脚本、日志、演练目录和影子报告都在 worktree 的 `.local/` 下（测试框架与编译缓存照常用系统目录）。真实 dump 只还原到过 55433 上的自建库，用完删除，没有复制进仓库。
- `.local/shadow-real/` 里有真实数据（报告、脚本、简报文件，已被 git 忽略），不需要时可以删。
