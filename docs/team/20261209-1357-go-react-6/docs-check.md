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

## T13：其余活文档

### 改了什么

| 文件 | 处理 |
| --- | --- |
| `README.md` | 重写为 Go / React：现在能做什么（`ia daily run`、`agent mcp` 32 个工具、gateway 托管的页面、`ia facts`）、服务关系图（mermaid）、快速开始（`npm ci` / `go build -o bin/`）、四套测试命令；去掉 `./start.command`、`.venv`、`web/`、`contracts/` |
| `docs/getting-started.md` | 重写：前置（Go 1.23、Node 22、PostgreSQL 17）、`.env` 变量表（链到 backend/README 的完整表）、`ia migrate`、`backend/scripts/dev.sh`、`npm run dev`、四套测试；配置文件与关注名单两节原样保留（只改了 `nasdaq100.json` 的目录说法）；常见问题改成 Go 的说法 |
| `docs/design-system.md` | Svelte 5 / shadcn-svelte / Bits UI 改为 React 19 / shadcn/ui / Radix UI；§6 的路径换成 `frontend/src/components/{ui,domain}/`，props 里的 snippet、`bind:` 改成 `ReactNode`、受控的 `open` + `onOpenChange`；6.2.1–6.2.4 整段重写为 `features/`、`shell/`、`api/` 的对应；守护改指 `frontend/src/design-guards.test.ts`；维护表的路径换成 React 的文件 |
| `docs/roadmap.md` | 第 12 步状态加第 6 期并写「第 0 – 6 期完成，待用户验收与切换」 |
| `CHANGELOG.md` | 新增 `[4.0.0 第 6 期] - 未发布`：路径变化、`--legacy-root`、Go 测试不再要 Python、切换手册、第 5 期审查遗留；已有条目文字没动 |
| `CLAUDE.md` | 只改测试分级一条（`git diff CLAUDE.md` 一行删一行增） |
| `backend/OWNERSHIP.md` | 去掉「Python 仍在写」；临时例外的理由改成具体的单事务原因（事实任务里计划复查、体检、信号同事务；总结与工具调用记录同事务）；`grep -in python` 剩下的命中见下表 |
| `backend/README.md`、`frontend/README.md`、`deploy/README.md` | 标题去掉「迁移中」，现状改为第 0 – 6 期完成待切换；`frontend/README.md` 删除已不存在的 `web-parity.test.ts` 与「页面对照」一节（`scripts/page-parity.mjs` 已随 T11 删除），「从 `web/` 移植的部分」改为历史说明；`deploy/README.md`、gateway plist 注释与 `deploy_render_test.go` 注释里的 `start.command` 改成不依赖它的说法 |

### 组件清单对照（`design-system.md` §6.1、§6.2 与 `frontend/src/components/{ui,domain}/`）

`frontend/src/routes/UiGallery.test.tsx` 逐个比对文档两张表的第一列与画廊的 `data-component`：通过（T13 跑过这个测试文件，另有 `design-guards.test.ts` 与 `components/domain/`，共 40 个用例）。

| 差异 | 说明 |
| --- | --- |
| 目录里有、两张表里没有：`Markdown`、`PageCard`、`QueryBlock`、`TonePill` | 页面级组件，画廊不展示（画廊只对应两张表）；在 §6.2.1 的一张小表里登记，不进 §6.1、§6.2，免得画廊测试要求画廊也展示 |
| 目录里有、文档没有同名行：`sonner.tsx` | 文档以 `Toast`（`notify` 与 `Toaster`）登记，路径写 `ui/sonner.tsx` |
| 文档里的 `Table`、`Dialog` 括注 | 括注在 `DataTable`、`ConfirmDialog` 行里（底层 `ui/table.tsx`、`ui/dialog.tsx`） |
| §6.1 里 `DataTable`、`ConfirmDialog`、`TabNav`、`Field` 的路径 | 在 `components/domain/`（React 版放领域层），表第一列保持不变 |

### 文档里写到的路径

`design-system.md` 中反引号里的 `.ts/.tsx/.css/.json` 路径逐个核对（相对 `frontend/src` 及其 `components`、`features`、`shell`、`lib`、`api`、`styles` 子目录，`components.json` 在 `frontend/`）：全部存在。

### `grep -in python backend/OWNERSHIP.md` 的命中

- 第 10 行：说明切换前线上仍是 Python 在写、手册要求先停掉它的 LaunchAgent——这是切换时的事实，保留。
- 第 76–81 行（`price_bars` 等六行）：「这套读法在影子运行里与 Python 版逐项对过」——对照事实，保留。

### 仍有「Python」字样的活文档（有意保留）

- `backend/README.md`：「与 Python 的已知差异」「`.env` 的解析规则与 Python 的差异」等对照节，以及 gateway 的 `IA_PYTHON_UPSTREAM` 兜底（代码仍有这个设置，第 6 期不动）；这些是对照事实，不是「Python 仍在运行」的说法。
- `CHANGELOG.md`：历史条目。
- `docs/design-system.md` 第 3 行与状态词汇表两处：说明词汇的来历。

### getting-started 照做记录（`.local/` 下的干净检出，库 `p6_getting_started`，用完已删库与 worktree）

在 HEAD（T12 提交）的 detached worktree 里，按新 `docs/getting-started.md` 的顺序逐条执行：

| 步骤 | 命令 | 结果 |
| --- | --- | --- |
| 前端 | `cd frontend && npm ci && npm run build` | 通过，产出 `dist/`（`npm ci` 只有 fsevents 的 install-scripts 提示） |
| 后端 | `cd backend && GOTOOLCHAIN=local go build -o bin/ ./cmd/gateway … ./cmd/ia` | 通过，`bin/` 下七个可执行文件 |
| 建库 | `createdb -h 127.0.0.1 -p 55433 -U test p6_getting_started`；`backend/bin/ia migrate` | 一行 JSON，`applied` 为 001–041，再跑一次 `{"applied":[],"count":0}` |
| 示例数据 | `psql … -f backend/testdata/http/seed.sql` | 通过，`v3_plans` 3 行 |
| 起服务 | `backend/scripts/dev.sh`（`INVESTMENT_ASSISTANT_DATABASE_URL` 指向上面的库） | 六个服务就绪，`GET :8790/healthz` → `{"status":"ok"}`，`/` → 200，`/api/plans?group=holdings` 返回种子里的两份持仓计划 |
| 开发服务器 | `cd frontend && npm run dev` | `:5173` 返回 200，`/healthz` 经代理 200 |
| 命令行 | `ia daily settings show`、`ia facts show` | 前者输出 `{"runtime": "fake", …}`；后者在没有草稿的库上打印空草稿标题（没跑 `facts run`、`backtest-fetch`：它们联网，也不在文档的「照做」范围内） |
| 收尾 | 停服务（没有残留监听）、`dropdb`、`git worktree remove --force` | `p6_%` 库无残留，`git worktree list` 里没有 `.local/gs-wt` |

文档里的四套测试命令没有在这里跑（测试分级：留给 T15）。照做过程没有发现需要改文档的出入。
