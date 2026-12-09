# 文档检查记录（AC-43、AC-46、AC-52）

按任务追加：T12 写运维文档，T13 写其余活文档，T14 写链接检查与残留检索。

## T12：运维文档（`docs/operations/`、`docs/README.md`）

### 归档与改写

| 原文 | 处理 |
| --- | --- |
| `docs/operations/local-service.md`（Python 外壳服务） | 整个挪进 `docs/archive/v3/operations/`，文件头注明归档，指向 `backend/README.md`；`docs/operations/` 没有同名的 Go 版（Go 的服务、端口、接口见 `backend/README.md`，部署见 `deploy/README.md`，切换见 `go-cutover.md`） |
| `docs/operations/pi-unattended.md`（Pi 可行性，v3 第 0 步） | 整个挪进归档；Go 版 agent 的运行已在 `go-agent.md` |
| `daily-run.md`、`migrations-and-backup.md`、`v3-facts.md`、`backtest.md` | 原文挪进归档（文件头指向 Go 版），原位置写 Go 版：命令一律是 `ia …`；业务说明保留；各次真实库执行、试跑、冒烟、验收对照表、实测记录留在归档原文，Go 版里以链接指向 |
| `go-agent.md`、`go-daily.md`、`go-yfinance-parity.md` | 去掉 Python 命令：pi-unattended 链接改指归档；`mcpconfig.py` 对照节改为冻结夹具；`contracts/…` 改成 `backend/testdata/…`；「与 Python 版互斥」改成切换期间的口吻、测试说明不再要 `IA_TEST_PYTHON`；`go-yfinance-parity.md` 的「重跑」「采集对照」两节注明命令已随 Python 删除 |
| `go-shadow-run.md` | T9 已按 `--legacy-root` 改写，T12 没动 |

`docs/README.md`：「系统现在是什么样」改为第 0–6 期完成、待用户验收与切换；运维表更新到 Go 版，新增「v3 运维文档（已归档）」表；删去指向 `scripts/README.md` 的行；维护规则里的 `tests/test_docs_links.py` 改为 `backend/scripts/docslinks_test.go`（T14 建），并加了一句归档规则。

移动带来的链接：归档文件里的相对链接按新位置重算（归档目录内链接检查 0 处断）；`docs/roadmap.md`、`docs/getting-started.md`、`CHANGELOG.md` 里指向被移走文档的链接改到归档位置（只改路径、不改正文；CHANGELOG 的已有条目文字没动，历史条目保留，见 K12），指向仍在原位的文档且带锚点的执行记录链接也改到归档（锚点在归档原文里）。

### Step 5 核对：`git grep -n 'python -m\|\.venv\|pytest\|pip install\|start.command\|requirements.txt\|pyproject.toml' -- docs/operations docs/README.md`

命中全部是有意保留，逐条：

| 文件:内容 | 保留理由 |
| --- | --- |
| `docs/README.md`（归档表里 `local-service.md` 一行写到 `start.command`） | 描述被归档文档的内容 |
| `go-agent.md`「`.pi/mcp.json` 的内容」对照表里 Python 一列的 `.venv` | 对照表说明 Python 版是怎么写这份配置的；Go 一侧由冻结夹具 `mcpconfig_python.json` 守着 |
| `go-cutover.md`：`.venv/bin/python -c …`（第 1 步读库地址）、`.venv`（合并后回滚的符号链接）、`.venv/bin/python -m investment_assistant.daily run`（回滚后手工补跑）、附录 A 的 `./start.command` 与 `investment_assistant.api.server` | 切换手册的合并前步骤与回滚都在 Python 检出里执行，这些命令是执行时的事实；T10 的 `TestCutoverManual` 检查过手册的其余部分 |
| `go-shadow-run.md`：`.venv/bin/python`（`--python` 的例子）、第 175 行 `python -m investment_assistant.facts run` 的 `TypeError` 记录 | 影子运行的 Python 一侧靠保留 Python 的检出；第 175 行是一条已知现象的说明（Python 版自己的 bug，影子工具如何绕开） |
| `go-yfinance-parity.md`：`python -m scripts.contracts.export_yahoo`、`.venv/bin/python -m …`、「已尝试的修正」里的 Python 说明 | 第 0 期闸门的复现记录；这两节顶部已加第 6 期说明：命令已随 Python 删除，保留作记录 |

### 链接

`docs/` 活文档、`README.md`、`backend/`、`frontend/`、`deploy/` 的相对链接（跳过围栏代码块与行内代码，同 T14 的口径）用临时脚本查过：T12 之后只剩 `README.md → contracts/README.md`（`contracts/` 在 T8 搬走，根 `README.md` 属 T13）；T14 的正式检查接手。
