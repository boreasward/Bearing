# 第 4 期收尾验证（T28，AC-2、AC-79–AC-81）

2026-12-09 在本机一次性库 `workbench_test_p4`（127.0.0.1:55433）上执行；`INVESTMENT_ASSISTANT_DATABASE_URL` 显式为空，Pi 可执行文件、Pi 目录、运行时目录都指到 `.local/final/` 下的临时位置。起点提交 `b8f9a84`。

## 测试结果

| 项 | 命令 | 结果 |
| --- | --- | --- |
| Go 静态检查 | `go vet ./...`、`go vet -tags fakescript ./...`、`gofmt -l .` | 全部干净 |
| Go 全量（默认构建） | `go test -count=1 -p 1 -v`（除 `internal/platform/config` 外的全部包） | 64 个包通过，897 项 PASS（含子测试），0 失败，1 项 SKIP |
| Go 配置包 | `go test -count=1 -v ./internal/platform/config/`（用系统临时目录） | 35 项 PASS，0 SKIP |
| Go fakescript 构建 | `go test -count=1 -tags fakescript -v ./internal/agent/... ./cmd/agent/...` | 151 项 PASS，0 失败，1 项 SKIP |
| 前端 | `cd frontend && npm test && npm run build` | 32 个文件 433 项通过，构建成功 |
| Python 离线全量 | `$PY -m pytest -q` | 1093 passed、596 skipped（与基线相同） |
| Python 一次性库全量 | 同上，带 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL` | 1652 passed、37 errors（与基线相同，分布：`test_data_adapter_repo.py` 21、`test_migration_031.py` 11、`test_repo_031.py` 3、`test_feature_flags.py` 2） |
| 导出与对照脚本 | `$PY -m pytest -q scripts/contracts` | 67 passed（基线 55，增加的是本期新测试） |
| 端到端对照 | `agent_parity chat`、`agent_parity brief` | 均 0 处差异 |
| 对话面板页面对照 | `agent_parity pages` | `chat-new` 一致；另两页的差异见 `chat-page-parity.md` |

关于 AC-79 的「0 SKIP」：每种构建各有 1 项 SKIP，是一对互补的测试——`TestScriptedFakeFromTheEnvironment` 只能在 `fakescript` 构建里跑，`TestFakeWithoutScriptOnlyStartAndDone` 只能在默认构建里跑。两项在各自的构建里都通过，没有任何测试因为缺数据库或缺依赖被跳过。

`go test` 用了 `-p 1`（逐包执行）。`internal/platform/config` 单独跑，因为它的测试要求临时目录在仓库之外。

## 核对

| 项 | 结果 |
| --- | --- |
| `git diff --stat b8f9a84 -- investment_assistant tests web migrations` | 空 |
| 运行目录 | 只有文档与小文件（约 90 KB） |
| `p4_%` 数据库、测试 schema、遗留进程、8790–8794 与 8798 端口 | 都没有残留 |
| 提交信息末尾的 `Co-Authored-By: Claude Opus 5.5` | 本任务之前的 28 个提交全部带有 |
| 去重检索（AC-2） | 见 `dedup-notes.md` 末节，没有新引入的重复业务函数 |
| Review Focus 五项 | 对应的 7 个测试在本次全量里通过 |

## 全量审查与修复

审查由实现者本人做（本阶段不允许派生子代理），没有独立视角；范围是 Review Focus 与本期新增的 agent、工具面、对话前端代码，大量的金样与快照文件只靠测试核对。

发现并修复：

| 问题 | 修复 |
| --- | --- |
| `GET /api/backtest/reference?plan_id=` 在 `signal_kinds` 含非字符串时返回 500（Python 过滤掉） | 只保留字符串元素，补 `TestPlanReferenceLeavesOutWhatIsNotAName` |
| 简报会话在两次尝试之间的等待里被取消后，仍会再起一次运行时进程 | 等待结束后先看是否已取消，补子测试 `cancelled between two attempts` |
| `pi-smoke.sh` 沿用使用者的助手配置，其中的 `v3.briefs_dir` 会把冒烟的工作目录与锁放进真实目录 | 默认用 `.local/pi-smoke/config.json` 空配置，补进 `TestPiSmokeGuards` |
| `export_http.py` 里为快照造状态的 `DELETE` / `UPDATE` 让 Python 的追加表守护测试失败（离线与一次性库各多 1 个失败） | 这两组语句移到 `contracts/agent/write_setups.json`；重新导出后快照逐字节不变 |
| `cmd/ia` 的一次性库检查只认第 3 期的库名，在本期的库上有 6 项测试被跳过 | 按服务器库名里的期号决定前缀，补 `TestOwnDatabasesFollowThePhaseOfTheServerDatabase` |
| `docs/operations/go-agent.md` 里助手配置的默认路径写错 | 改正 |
| `chat-page-parity.md` 写「顺序一致」，实际有一张卡的按钮与来源行先后相反 | 改正记录 |

看过、决定不改：

- 复盘生成里某个计划算不出时，Go 只丢这一计划的未检查项，Python 丢同一股票的全部；唯一索引保证每只股票只有一个有效计划，两者结果相同。
- 对话页只在收到 `tool_end` 后刷新数据，写工具执行到一半被取消时不刷新；`web/` 行为相同。

另外，第一次重跑 Python 套件时多出的另一个失败（`test_runtime_pi.py`）来自本次验证的环境设置：测试要求 Pi 可执行文件名为 `pi`，把假文件改名后通过，与代码无关。

## 仍然存在的差异

- `portfolio` 的计划卡在 `signal_kinds` 含非字符串时仍返回错误，Python 原样透传；这些数据由宿主写入，没有改。
- 页面本身（今日、账户、计划等）还没有 `web/` 上的「带进对话」「就这个继续问」；AC-71 只要求看板与行情两个侧栏。
- 真实 Pi 冒烟脚本按要求只交付、未执行。
