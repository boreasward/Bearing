# T15 收尾验证

日期：2026-12-09。开工提交 `b137432d`。库一律是本机 55433 的一次性库。

## 全量测试

| 套件 | 命令 | 结果 |
| --- | --- | --- |
| Go vet（两种构建） | `go vet ./...`、`go vet -tags fakescript ./...` | 通过；`gofmt -l .` 无输出 |
| Go 全量 | `go test -count=1 ./...`（设 `workbench_test_p5` 与 `IA_TEST_PYTHON`） | 71 个包全过 |
| Go 全量（`fakescript`） | `go test -count=1 -tags fakescript ./...` | 71 个包全过 |
| 前端 | `npm test`、`npm run build` | 33 个文件 446 项通过；构建成功 |
| 脚本测试 | `pytest -q scripts` | 84 passed |
| Python 离线全量 | `pytest -q`（去掉两个库变量） | 1093 passed、596 skipped（与基线相同） |
| Python 一次性库全量 | 同上，带 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL` | 1652 passed、37 errors；分布 `test_data_adapter_repo.py` 21、`test_migration_031.py` 11、`test_repo_031.py` 3、`test_feature_flags.py` 2，与第 4 期记录相同 |

Go 全量里跳过的项：`TestHelperHoldLease`、`TestHelperLease`（只作为子进程运行）、`TestScriptedFakeFromTheEnvironment` 与 `TestTaggedBuildTakesTheHooks`（另一种构建里跑到）、`TestBriefRenderEndpoint` 的一个场景（设计上跳过）。没有因缺库或缺 Python 解释器跳过的。

全量之后又加了一个测试（`TestSchedulerRunBlocksChats`，AC-71）和一段部署文档；之后重跑了 `cmd/ia`、`scripts`、`archtest`，通过。

## 范围与残留（AC-75、AC-76）

| 项 | 结果 |
| --- | --- |
| 相对开工提交，`investment_assistant/`、`tests/`、`web/`、`migrations/` 的改动 | 0 个文件 |
| 运行目录 | 只有文档与小的 JSON |
| `p5_*` 库 | 0 个残留；`workbench_test_p5`（本运行指定的库）保留，里面没有残留的测试 schema |
| 别的运行的库 | `workbench_test_p3`、`p4`、`p12` 还在，没有动过 |
| 进程与端口 | 没有残留；5173、8790–8795、8798、8799 无监听 |
| 提交尾行 | 全部以 `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>` 结尾 |
| `AutoMigrate` | `backend/` 里 0 处 |
| 金额与价格 | 新增代码里唯一的 `float64` 是时间间隔换算 |

## 验收条款

| 条款 | 结论 | 依据与保留意见 |
| --- | --- | --- |
| AC-1 – AC-10 | 通过 | T1–T5 的测试；`review-carryover.md` |
| AC-11 – AC-15 | 通过 | T6 的组件测试与设计守护；`page-parity.md`（读代码与组件测试对照，没有浏览器截图） |
| AC-16 – AC-22、AC-24 – AC-28 | 通过 | `internal/scheduler/service` 的测试、通知与周报金样、影子对照。AC-19 的两种出错原因在事实任务层与 Python 对照，错误日的落库与推送在每日流程层测，没有按两种原因各做一次端到端 |
| AC-23 | 通过 | 离线种子的持仓计划未复查过，影子对照里两版逐日补查 3 个交易日、零差异；复查场景另与 Python 对照（`contracts/scenarios/review.*`） |
| AC-29 – AC-33 | 通过 | `cmd/ia/daily_lock_test.go`。采集包含在事实任务这一步里一起测，没有单独在采集中途发对话 |
| AC-34 – AC-39 | 通过 | 命令行对照用例与触发接口测试；参数错误的用法行写 `ia`，只比 `error:` 之后 |
| AC-40 – AC-43 | 通过 | `notify` 的测试与金样 |
| AC-44 – AC-46 | 通过 | `OWNERSHIP.md`、`go-agent.md`、`TestMCPConfigMatchesPython` |
| AC-47、48、51 – 53 | 通过 | `backend/scripts/deploy_render_test.go`、`plutil -lint`、`deploy-verification.md` |
| AC-49 | 部分 | 单元文件有断言测试；`systemd-analyze` 没做，`deploy/README.md` 已写明 |
| AC-50 | **未验证** | `docker build` 与 `docker compose config` 做不了（没有运行中的守护进程与 compose 插件），原因写在 `deploy/README.md` 与 `deploy-verification.md`；镜像能否构建成功没有实测 |
| AC-54 – AC-62 | 通过 | `cmd/ia/shadow_daily*_test.go`、`internal/research/shadow`。「没有对外网络请求」靠不采集、推送写文件、代理指向无人监听的地址保证，没有抓包 |
| AC-63 | 通过，覆盖有限 | 2026-12-07 零差异，但当天真实会话没做成、没有工具调用可重放；补跑 12-04、12-02 零差异；真实数据上没有重放到 `save_verdict`、`save_plan`（`shadow-daily.md`） |
| AC-64 | 通过 | 用 dump 里的股票代码、金额价格、简报总结扫过记录与本运行新增行（代码只扫了 `shadow-daily.md`，仓库既有夹具里本来就有常见代码） |
| AC-65 – AC-68 | 通过 | `docs/operations/go-cutover.md` |
| AC-69 | 通过 | `cutover-rehearsal.md`；`launchctl`、真实库、真实 Pi、`git worktree add`、`npm ci`、合并、浏览器逐页查看没有执行 |
| AC-70 | 通过 | `TestDevScriptStartsEveryService`，另实际起过一次 |
| AC-71 | 通过 | `TestDailyShadowSeed`、`TestSchedulerRunBlocksChats` |
| AC-72 | 通过 | 列出的文档已更新 |
| AC-73 – AC-76 | 通过 | 见上两节 |

## 全量审查

plan 要求收尾时由审查子代理做一次全量审查；本次任务禁止派生 agent，**没有做独立审查**。代替做的是实现者自审：每日流程对照 `daily/job.py` 逐步读过，另读了命令行装配、锁与凭据、预检、推送、简报行读写、内部客户端与服务端的超时，没有发现需要改代码的缺陷。自审替代不了独立审查，切换前建议补做。

## 切换前仍然存在的未知

- 真实 Pi 从未经 Go 版跑过；
- `launchctl` 的行为（加载、保活、定时触发、`AbandonProcessGroup`）没有实测；
- 带采集的完整每日任务没有跑过（对照与演练一律 `--no-collect`），真实 Discord 与代理链路没有走过；
- 系统代理：第 1 轮 QA 指出 Go 不读 macOS 系统代理（AC-40），第 2 轮已修，规则见 `docs/operations/go-daily.md`「代理」；
- Docker 与 systemd 模板见上。
