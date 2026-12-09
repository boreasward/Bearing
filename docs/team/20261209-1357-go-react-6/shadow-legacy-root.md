# T9 `ia shadow-run --legacy-root` 演练（AC-33 – AC-38）

2026-12-09，运行 `20261209-1357-go-react-6`，T9。全部在共用一次性服务器 `127.0.0.1:55433`（用户 `test`）上做，不碰真实库、不发推送、不起 Pi。输入只用种子数据 `backend/testdata/mcp/seed.sql`，没有真实 dump。

## 做法

```
git worktree add --detach .local/legacy-68e8a440 68e8a440           # legacy 检出（临时）
go build -tags fakescript -o .local/shadow/ia ./cmd/ia                  # 在 backend/ 下
createdb p6_seed                                                        # 一次性库
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p6_seed .local/shadow/ia migrate   # {"applied": 41 个}
psql -d p6_seed -X -q -v ON_ERROR_STOP=1 -f backend/testdata/mcp/seed.sql
pg_dump -Fc -f .local/shadow/seed.dump p6_seed                          # 120,439 字节
dropdb p6_seed
```

种子里 `v3_runs` 最新成功的交易日是 2026-11-04（`run-1`、`fixture-market`，状态 `ok`）。Python 解释器用主检出 `.venv/bin/python`（只执行，未安装任何东西），服务器 `--server postgresql://test@127.0.0.1:55433/workbench_test_p6`，输出 `--out .local/shadow/out`。

## 结果

| 命令 | 退出码 | 差异 | 备注 |
| --- | --- | --- | --- |
| `ia shadow-run --legacy-root .local/legacy-68e8a440 --python <py> --dump .local/shadow/seed.dump --session 2026-11-04 --server …` | 0 | 0 处 | 七类：草稿简报 2/2、运行记录 1/1、体检 0/0、信号 1/1、计划 2/2、计划事件 0/0、复查结论 1/1（Python 条数/Go 条数）；两边共用时刻 2026-11-05T14:00:00Z；不采集 |
| 同上加 `--self-check` | 1 | 1 处 | 输出「自检通过：人为改动的信号的收盘价 +0.01（MSFT pullback_end 2026-11-04）被报出」 |
| `ia shadow-run --daily --seed --legacy-root … --python <py> --server …` | 0 | 0 处 | 交易日 2026-11-06；十四类：运行结果、运行记录、体检 2/2、简报行 1/1、草稿文件 1/1、终稿文件 1/1、推送消息 2/2、工具调用 7/7、计划 2/2、计划事件 1/1、信号 2/2、关注名单 1/1、持仓复查 1/1、信号复核 2/2 全部差异 0；脚本 7 条、Python 执行 7 条、Go 执行 7 条；会话尝试 Python 2、Go 2；回退「两库执行同一段 shadow_rollback.sql」 |
| 同上加 `--self-check` | 1 | 1 处 | 输出「自检通过：人为改动的简报行的终稿多一个字符被报出」 |
| 不给 `--legacy-root`：`ia shadow-run --dump x --session 2026-11-04` | 2 | — | 原文：`要用 --legacy-root 指向一个保留 Python 的检出：其中要有 investment_assistant/ 与 scripts/shadow/ 下的驱动脚本（例如 git worktree add --detach .local/legacy-68e8a440 68e8a440）` |

报告（`report.md`）与中间文件在 `.local/shadow/out/`（被忽略，不入库）。

## 清理

- `git worktree remove --force .local/legacy-68e8a440`；`git worktree list` 里已无 legacy。
- `psql -l`：服务器上只剩 `workbench_test_p6`；`p6_seed` 已 `dropdb`，`shadow-run` 自建的 `workbench_test_p6` 下的 `sd_*`、`shadow_*` 库在命令结束时自己删掉了（`TestShadowRunRestoresComparesAndCleansUp`、`noDailyLeftovers` 也守这一点）。

## 测试（不起 Python、不连真实库）

`go test -tags fakescript ./cmd/ia -run 'Shadow|Disposable|OnlyThrow|Rollback|Legacy' -v` 与 `go test ./scripts -run TestDevScriptGuards` 通过：

- `TestShadowRunNeedsLegacyRoot`：事实任务、`--daily --dump`、`--daily --seed` 三种都在没有 `--legacy-root` 时退出 2、错误含 `--legacy-root`、`investment_assistant/`、`68e8a440`、`git worktree add --detach`，**不含**服务器拒绝信息（`--server` 给了一个 5432 端口的地址），记录用的假解释器没被执行。
- `TestShadowRunLegacyRootMissingPieces`：目录不存在报目录本身；缺 `investment_assistant/`；事实任务缺 `py_facts.py`、`--daily` 缺 `py_daily.py`、`--daily --seed` 缺 `build_input.py`，且只对各自的模式要求各自的脚本；相对路径、带结尾斜杠、符号链接都在消息里解析成绝对路径。
- `TestShadowRunUsesLegacyScripts`：把 `/bin/sh` 当解释器、legacy 目录里放一个记录 `$0`、`pwd`、`PYTHONPATH` 的脚本，三者都落在 legacy 目录；`legacyCommand` 是 `py_facts.py`、`py_daily.py`、`build_input.py` 共用的入口。
- `TestShadowRollbackEmbedded`：内嵌的 `shadow_rollback.sql` 的 sha256 等于 `git show 68e8a440:scripts/shadow/rollback.sql` 的值 `c72e7c5bfe1e84e814033e463228552a3a0575a7562c185717f3caef3a2c4068`。
- `TestOnlyThrowawayDatabasesAreAccepted`：`workbench_test_p6`、`p6_shadow_x` 接受，`investment_assistant`、`investment_assistant_p6`、`workbench_test` 拒绝；`TestDevScriptGuards`：`p6_dev` 被接受。
- 原有的 `TestShadowRunRestoresComparesAndCleansUp`（两侧都跑 Go）、`TestShadowRunRefusesUnsafeInput`、`TestDailyShadowRefusals` 照旧通过；后两个现在给一个假的 legacy 目录，确保它们拒绝的是自己的原因（不是 `--legacy-root`）。

## 本期没有做的

- `ia shadow-run --daily` 的端到端用例（旧 `TestDailyShadowSeed`、`TestDailyShadowSelfCheck`）不再是 Go 测试：它们要真的 Python 与 legacy 检出，演练就是它们的替身，上面表里的四次运行即 AC-37。
