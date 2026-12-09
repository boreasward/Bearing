# T11 删除记录

T1–T10 都已提交（`git log` 里 `c705a802` … `814906fd`），删除前 `git status` 没有未提交的改动，删除用 `git rm -r`。主检出里的 Python 仍可从 `68e8a440`（删除前的最后版本）取回，`ia shadow-run --legacy-root` 与切换手册的「合并后的回滚」都靠这个提交。

## 删了什么（删除前的已跟踪文件数）

| 路径 | 文件数 | 说明 |
| --- | ---: | --- |
| `investment_assistant/` | 156 | Python 后端（全部 `.py`） |
| `tests/` | 170 | Python 测试；其中 167 个 `.py`，另有 `tests/fixtures/numbers_snapshot.json`、`tests/fixtures/us_research/` 各一（T8 说明过：没有任何 Go 测试读它们） |
| `web/` | 300 | Svelte 前端（`web/src` 291 个，另有 `package.json`、`package-lock.json`、`svelte.config.js`、`vite.config.ts`、`vitest.config.ts`、`vitest-setup.ts`、`tsconfig.json`、`components.json`、`index.html`） |
| `scripts/` | 68 | `contracts/`（54，含 `golden_cases/` 24）、`shadow/`（8，T9 之后只作为保留 Python 的检出里的驱动脚本）、`dev/`（1）、`pi_precheck/`（2）、`launchd/`（1，每日任务 plist 模板）、`start_local.py`、`README.md` |
| `deploy/legacy-python/` | 5 | Python 版 Dockerfile、compose、`.service`、`.timer`、README |
| `frontend/src/web-parity.test.ts`、`frontend/scripts/page-parity.mjs` | 2 | 新旧页面对照（旧页面没了）；`frontend/package.json` 没有引用 `page-parity.mjs` 的脚本项，不用改 |
| `requirements.txt`、`pyproject.toml`、`start.command` | 3 | |
| 根目录空的 `contracts/` | — | T8 搬走内容后留下的空目录（不入库），顺手 `rmdir` |

合计 704 个已跟踪文件。

## 改了什么

- `.gitignore`：去掉 `.venv/`、`venv/`、`env/`、Python 字节码、`web/node_modules/`、`web/dist/`（主检出的 `.venv` 在它自己的 `.git/info/exclude` 里，不受影响）。
- `.dockerignore`：去掉 `.venv`、`**/__pycache__`、`**/*.pyc`、`web/src`、`tests`。
- `Dockerfile`：头注释去掉「Python 版镜像见 deploy/legacy-python/」。
- `deploy/README.md`：删去 `legacy-python/` 一行与「两版镜像都用」；「定时：沿用 legacy-python/…」改为直接给出 `.timer` 写法（带 `Asia/Shanghai` 的 `OnCalendar`）。

## 核对

- `git ls-files '*.py' '*.svelte'` 为空；根目录没有 `investment_assistant`、`tests`、`web`、`migrations`、`contracts`、`requirements.txt`、`pyproject.toml`、`start.command`、`scripts`。
- `cd backend && go build ./... && go vet ./...` 通过；`go test ./internal/platform/config -run 'RepositoryLayout|RepoRoot'` 通过；另跑了 `./cmd/ia`、`./internal/platform/{contracttest,golden,runlock}` 通过（这些离删除的东西最近）；`cd frontend && npx tsc --noEmit -p tsconfig.app.json` 通过（全量在 T15）。
- Go 代码里还出现 `investment_assistant`、`scripts/shadow`、`scripts/contracts` 的地方都是**注释**（说明某段 Go 移植自哪个 Python 文件）或 T9 测试里造的假「legacy 检出」，不是运行时依赖。

## 保留的目录与引用它们的 Go 代码

| 保留 | 谁引用 | 证明存在 |
| --- | --- | --- |
| `agent/`（`playbook.md`、`instructions.md`） | `cmd/agent/main.go`、`cmd/agent/brief.go`、`cmd/agent/mcp.go` | `TestRepositoryLayout` |
| `docs/knowledge/concepts/` | `cmd/agent`（同上，作为 agent 的知识文件） | 同上 |
| `config/sic_groups.json`、`config/sector_overrides.json` | `internal/marketdata/collect/adapter_sector.go` | 同上 |
| `config/universes/nasdaq100.json` | `internal/platform/universe`（`DefaultPath`） | 同上 |
| `config/universes/backtest.json` | `internal/research/backtest`（`PoolFile`） | 同上 |
| `config/investment-assistant.example.json` | `internal/platform/config`（助手设置的默认路径与示例） | 同上 |

它们全部从 `config.RepoRoot()`（第一个含 `backend/migrations/` 的祖先目录）解析；`TestRepositoryLayout` 逐项检查存在（T6）。

## 留下的非 Python 脚本

`backend/scripts/dev.sh`（一次起全部服务）、`backend/scripts/pi-smoke.sh`（真实 Pi 冒烟，含 `--live`）、`deploy/render.sh`（渲染模板）、`deploy/cutover-lib.sh`（切换手册函数库）、`deploy/pi-wrapper.sh`（容器里调宿主 Pi）。

## 交给 T12 / T13 的残留引用

`git grep -n 'legacy-python\|start_local\|start.command'`（排除 `docs/archive`、`docs/specs`、`docs/plans`、`docs/team`、`CHANGELOG.md`）还有 13 处命中，没有一处在运行时代码里：

- 要在 T12/T13 改的文档：`README.md:13`（`./start.command`）、`docs/README.md`、`docs/getting-started.md`（3 处）、`docs/operations/local-service.md`（3 处，T12 归档）、`docs/operations/go-cutover.md`（1 处：附录 A 描述 Python 页面服务的启动方式 `./start.command`，是对已删除的 Python 版的事实陈述，保留）。
- 注释里把 `start.command` 当作被取代者提到：`deploy/README.md:44`、`deploy/launchd/local.investment-assistant.go.gateway.plist:34`、`backend/scripts/deploy_render_test.go:256`。这是事实性说明（gateway 模板为什么固定听 127.0.0.1），T13 看情况改成「Python 版的 `start.command`」即可。
- `backend/scripts/cutover_manual_test.go:52`：测试里的禁用串，有意保留。
