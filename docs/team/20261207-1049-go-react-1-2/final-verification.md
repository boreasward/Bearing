# 收尾验证记录（T26）

2026-12-07，最终代码 `5afeee1`。结论：Go、前端、Python 与写对照全部通过。

## 结果

| 项 | 命令 | 结果 |
| --- | --- | --- |
| Go 静态检查 | `go vet ./...`、`gofmt -l .` | 干净 |
| Go 全量 | `go test -count=1 -v ./...`（`workbench_test_p12`） | 28 个包全过，269 通过、0 跳过、0 失败 |
| 分层守护 | `internal/archtest`（未修改） | 通过 |
| 前端 | `npm test && npm run build` | 28 个文件 255 个用例通过；构建无告警 |
| Python 离线全量 | `pytest -q`（不设库变量） | 1093 通过、596 跳过，与基线一致 |
| Python 一次性库全量 | `pytest -q`（临时库 `workbench_test`） | 1689 通过、0 跳过，与基线一致（有一次偶发 error，见下） |
| 契约脚本测试 | `pytest -q scripts/contracts`（`workbench_test_p12`） | 44 通过 |
| 写操作双跑对照 | `python -m scripts.contracts.write_parity compare` | `34 steps, 0 differences` |
| 页面对照 | 见 [page-parity.md](page-parity.md) | 16 项数字全部一致 |

## Python 基线

基线取自基准提交 `4658a65`（`git archive` 解到 `.local/` 下运行，不切分支），用借用的主仓库 `.venv`，只执行、不安装。

| | 离线 | 一次性库 |
| --- | --- | --- |
| 基线 `4658a65` | 1093 通过、596 跳过 | 1689 通过 |
| 当前 `5afeee1` | 1093 通过、596 跳过 | 1689 通过 |

当前代码第一次跑出过 2 个基线上没有的失败，已处理：

- `test_no_kept_code_references_a_dropped_table`：本次新增的导出脚本与对照测试里的 `trades`、`cash_flows`（函数参数名、接口路径片段）被当成 v2 表引用。改脚本写法（守护测试没改），金样重新导出逐字节不变（`5afeee1`）。
- `test_relative_links_resolve`：编码报告引用的本文件当时还没写。

### 固定库名的 37 个用例（已补跑）

使用 `tests/test_migration_031.py` 里 `migrated_db` 夹具的用例只接受 `workbench_test` 或 `workbench_v321_test` 两个库名。本运行约定额外的库叫 `p12_<名字>`，第一轮在 `p12_py` 上跑时它们全部被夹具拒绝（基线相同：1652 通过、37 error）。用户随后同意临时建 `workbench_test`（建之前确认实例上没有这个库），基线与当前代码各跑一遍全量，跑完删除。37 个用例全部通过。

### 一次偶发 error

补跑时当前代码的第一遍是 1688 通过、1 error：`test_api_chat.py::test_chat_running_is_409` 在夹具准备阶段报 `InFailedSqlTransaction`。随后 `test_api_chat.py` 连跑 5 遍各 18 通过，当前代码全量重跑 1689 通过。`investment_assistant/` 与 `tests/` 相对基准提交没有任何改动。推测是这个测试文件里后台对话线程与用例共用一条连接的时序问题，没有进一步定位。

## 边界核查

| AC | 核查 | 结果 |
| --- | --- | --- |
| 60 | `git diff --name-only 4658a65` 对第 3 期路径 | 没有命中；`go.mod` 无变化 |
| 61 | 同上对 `investment_assistant/`、`web/`、`migrations/` | 没有命中 |
| 62 | 只连过 `127.0.0.1:55433` 的一次性库；8787 与真实库没有碰；实例没有 initdb 或停止 | 自建的 `p12_*` 与临时的 `workbench_test` 已删除，`workbench_test_p12` 按默认保留；8790–8793、8798、5173 上没有残留进程 |
| 63 | 运行目录内容 | 只有文档与结果文件；临时脚本、日志、对照产物在 `.local/` |
| 70 | `4658a65..HEAD` 的提交署名 | 32 个提交全部带 `Co-Authored-By: Claude Opus 5.5` |

`web/node_modules`、`web/dist`、`frontend/dist` 是对照时构建的，都被 git 忽略，留在 worktree 里。

合并时待去重与待处理清单见 [03-coding-1.md](03-coding-1.md#合并时待去重)。
