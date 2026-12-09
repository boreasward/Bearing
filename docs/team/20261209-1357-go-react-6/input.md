# 需求：迁移到 Go + React 第 6 期（修第 5 期审查遗留，下线 Python 与 Svelte）

把投资助手从 Python + Svelte 渐进迁移到 Go + React。第 0–5 期已完成并合并进 `go-react-migration`。本次运行做**第 6 期**，也是最后一期，全部只在分支里完成：

1. 先修第 5 期独立审查的遗留（文末；R5-D1、R5-D2、R5-S1 是高优先级）；
2. 在分支里删除 Python 与 Svelte，把迁移文件挪到 `backend/migrations/`，把契约产物挪成 Go 的测试夹具；
3. 文档全部改成 Go / React；
4. 保住切换手册与影子运行在删掉 Python 之后仍然可用。

**`main` 与线上 Python 系统不变。** 线上要等用户验收后，按 `docs/operations/go-cutover.md` 先切到 Go、观察 3 个交易日，再把分支合进 `main`（spec §14.3）。本期不做任何线上切换。

## 必读（都在本 worktree 里）

1. `docs/specs/2026-12-05-go-react-migration-design.md`：§7 第 6 期，§11，**§14（最新，优先）**，尤其 §14.2 最后一条与 §14.3。
2. `backend/README.md`、`backend/OWNERSHIP.md`、`contracts/README.md`、`frontend/README.md`、`deploy/README.md`、`docs/operations/{go-cutover,go-daily,go-agent,go-shadow-run}.md`。
3. 上一期运行文档 `docs/team/20261209-0502-go-react-5/`，尤其：
   - `final-verification.md`「切换前仍然存在的未知」；
   - `shadow-daily.md`；
   - `cutover-rehearsal.md`。
4. 项目约定 `CLAUDE.md`、`docs/README.md`（文档分类与归档规则）、`docs/design-system.md`。

## 本次交付

### 一、第 5 期审查遗留（最先做，各带测试）

见文末。删 Python 之前先修完：凡是涉及与 Python 行为对照的测试，趁 Python 还在时跑通。

### 二、删除与搬迁（spec §7 第 6 期，按 §14.3 只在分支里）

**删除：**
- `investment_assistant/`、`tests/`（Python）、`web/`、`requirements.txt`、`pyproject.toml`；
- `scripts/` 下全部 Python 脚本（`contracts/`、`shadow/` 的 Python 部分、`dev/`、`pi_precheck/`、`start_local.py`）；
- `start.command`；
- `deploy/legacy-python/` 与 Python 版的 Dockerfile / compose / systemd / launchd 模板。

**搬迁：**
- `contracts/` 的导出产物（金样、接口快照、MCP、场景、schema、写入、yahoo 等）挪进 `backend/testdata/`，Go 测试改读新路径。
- 导出脚本随 Python 删掉。`contracts/README.md` 的内容并进 `backend/testdata/README.md`，写清：这些夹具从此是冻结的标准答案，改业务时怎样有意识地更新它们（Go 一侧的更新办法，或「改夹具须在提交信息里说明原因」的规则）。
- `migrations/` 挪到 `backend/migrations/`，`ia migrate` 与所有测试改读新路径。文件名、内容、`schema_migrations` 的记法不变，保证对已执行过迁移的真实库是空操作：用一次性库验证「先用旧路径的 Python 迁移到最新，再用新路径的 `ia migrate`」不做任何事。

**保留：**
- 根目录 `agent/`（Pi 的提示词）与 `config/`：先查清 Go 代码如何引用它们，路径变了就一起改。
- 有用的非 Python 脚本。

**依赖 Python 的 Go 测试**（用 `IA_TEST_PYTHON` 或起 Python 解释器的，如 `cmd/ia/daily_lock_test.go`、`internal/platform/runlock/runlock_test.go`、`internal/platform/httpx/proxy_test.go`、`internal/agent/runtime/mcpconfig_test.go`，以及任何调 `scripts/` Python 的测试）：
- 改成不依赖 Python 的等价测试。例如跨语言锁的测试，改为用一个按 Python `runtime/lock.py` 语义持锁的 Go 子进程（同样的 `flock`、同样写持有者文字），并在测试注释里写明对应的 Python 行为；
- 或者删掉，在运行文档里说明它在第 5 期已经证明过什么、为什么现在可以删。

**验收要求**（spec §7 第 6 期）：
- 仓库里没有 `.py` 与 `.svelte`（`git ls-files '*.py' '*.svelte'` 为空）；
- `cd backend && go vet ./... && go test ./...` 全过（设了一次性库变量，数据库测试不跳过），`go test -tags fakescript ./...` 同样全过；
- `cd frontend && npm test && npm run build` 全过。

### 三、删掉 Python 之后，影子运行与切换手册仍然可用

- **影子运行**（spec §14.2 最后一条）：用户验收之前，编排者每个交易日都要跑事实任务与每日任务的影子对照，Python 一侧来自仍保留 Python 的检出。给 `ia shadow-run`（含 `--daily`）加一个参数，例如 `--legacy-root <dir>`，指向一个含 `investment_assistant/` 与第 5 期 `scripts/shadow/*.py` 的检出（例如在第 5 期合并点 `68e8a440` 上开的 worktree）；Python 一侧的驱动脚本从那里取，Go 一侧用当前代码。
  - 不给 `--legacy-root` 时给出清楚的报错。
  - 安全限制不变。
  - 用一个建在 `68e8a440` 上的临时 worktree（放 `.local/` 下，用完删掉）在种子数据上跑一次，证明可用。
  - `docs/operations/go-shadow-run.md` 写清用法。
- **切换手册**：
  - 按 R5-D1–D6 修改；
  - 补上：手册执行时 `main` 仍是 Python，Go 服务从钉住在 `ACCEPTED_SHA` 的 worktree 运行；
  - 观察期结束、合进 `main` 后，Python 代码就从 `main` 消失，此后回滚要用合并前的提交（写清怎么做）；
  - 整体回滚步骤在一次性环境里再演练一遍（不执行任何真实 `launchctl`），记录写进运行目录。

### 四、文档

- `README.md`、`docs/getting-started.md`、`docs/README.md`、`docs/operations/*`、`docs/design-system.md`（Svelte 组件改为 React 组件的实际路径）、`docs/roadmap.md`（第 12 步状态：第 0–6 期完成、待用户验收与切换）、`CHANGELOG.md`。全部改成 Go / React 的命令与路径。
- 只描述 Python 版的运维文档（如 `daily-run.md` 的 Python 部分、`local-service.md`、`pi-unattended.md` 里的 Python 命令）：
  - 按 `docs/README.md` 的归档规则挪进 `docs/archive/`，或改写成 Go 版；
  - 切换手册的回滚步骤仍要用到的 Python 运维知识（两个 LaunchAgent 的样子、怎么重新加载），保留在 `go-cutover.md` 的附录里。
- `CLAUDE.md` 的「测试分级」：去掉 pytest 两套，改为 `go vet` + `go test`（一次性库）+ `go test -tags fakescript` + `cd frontend && npm test && npm run build`。其余约定不改。
- `docs/specs/`、`docs/plans/`、`docs/team/` 是只增不改的历史记录，**不要改动**；里面指向已删除文件的链接，在 `tests/test_docs_links.py` 删掉之后不再检查。
- 用一个 Go 测试（或 `backend/scripts/` 下的检查）替代 `test_docs_links.py`：检查活文档的相对链接（`README.md`、`docs/` 下除 `specs/`、`plans/`、`team/`、`archive/` 之外的 `.md`、`backend/**/*.md`、`frontend/**/*.md`、`deploy/**/*.md`）。

### 五、收尾

- 跑全套测试，见验收口径。
- 去重与残留检索：
  - `git grep -n 'investment_assistant\|\.venv\|pytest\|python -m\|svelte\|web/'`。代码与活文档里不应再有；归档、spec、plan、team 记录除外；有意保留的逐条说明。
- `backend/OWNERSHIP.md`：
  - 去掉「Python 仍在写」一类的描述；
  - 临时例外中原因是「与 Python 单事务一致」的，改为现在的理由（仍保留单事务）。
- 本期最后用 Go 代码重新跑一遍第 5 期留下的端到端：种子数据上的完整每日任务（`fake` 运行时、推送写文件），以及 scheduler 持锁时对话得到 409。

## 文件归属

本期只有这一个运行，整个仓库都可以改。例外是 `docs/specs/`、`docs/plans/`、`docs/team/`（历史记录，只增不改），以及 `docs/archive/` 里已有的文件。

## 硬约束

- **只在分支里**：不合并、不推送，不改 `main`。
- **线上一律不碰**：线上服务（8787）、LaunchAgent（`local.investment-assistant`、`local.investment-assistant.daily`）、systemd 定时任务、真实数据库都不碰、不重启。不执行任何 `launchctl bootstrap/bootout/load/unload/kickstart`，不往 `~/Library/LaunchAgents/` 写文件。
- **主检出**（`/Users/chenjianrui/workspaces/investment-assistant`）是线上 Python 运行的目录：
  - **不在里面执行任何 git 写操作，不改它的文件**；
  - 它的 `.venv` 可以借用来执行（只执行、不安装）；
  - 它的 `.env` 不读、不复制。
- **不连接真实库。** 本期不需要真实 dump；如果要验证影子工具，用种子数据。
- **不发 Discord**，不读取、打印或提交任何 webhook。
- **不启动真实 Pi**，不读写 `~/.pi-ia`。测试只用 `fake` 运行时或假 Pi 可执行文件（`INVESTMENT_ASSISTANT_PI_BIN`、`INVESTMENT_ASSISTANT_PI_DIR`、`INVESTMENT_ASSISTANT_RUNTIME_BASE` 都指到 `.local/` 下）。
- **一次性库**：
  - 共用的 PostgreSQL 17 在 `127.0.0.1:55433`（用户 `test`，免密），**不要 initdb、不要停它**，不要动不是本运行建的库；
  - 本运行专用库 `workbench_test_p6`：`INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p6`；更多库建 `p6_<名字>`，用完删掉；
  - 凡是按期号识别一次性库的代码（`dev.sh`、`cmd/ia` 的检查、影子工具），在 `p6` 下都要能用；
  - 永远不要把任何测试、脚本或服务指向真实库。
- **端口**：
  - gateway 8790、marketdata 8791、research 8792、portfolio 8793、agent 8794、scheduler 8795、临时 Python 页面服务 8798（删 Python 之前如有需要）、假 Discord 8799、Vite 5173；
  - 不监听 8787。
- **运行目录（`docs/team/<id>/`）只放文档与小文件**：临时数据、编译产物、日志、截图、临时脚本与临时 worktree 一律放 `.local/`（已被 git 忽略），用完删掉临时 worktree（`git worktree remove`）。
- **代码规则**：不加 gorm AutoMigrate；金额与价格用 `shopspring/decimal`；`archtest` 规则必须一直通过。
- **文案与提交**：文案与文档用简体中文，图一律 mermaid。提交信息结尾带 `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`。

## 验收口径

- 第 5 期审查遗留：逐条修复并带测试，或写明不修的理由。
- `git ls-files '*.py' '*.svelte'` 为空；`migrations/`、`contracts/`、`web/`、`tests/`、`investment_assistant/` 不在根目录。
- 新路径的 `ia migrate` 对已用旧路径迁移到最新的库是空操作（有测试或演练记录）。
- 以下全部通过（数据库测试不跳过）：
  - `cd backend && go vet ./... && go test ./... && go test -tags fakescript ./...`；
  - `cd frontend && npm test && npm run build`。
- 影子工具带 `--legacy-root` 在种子数据上跑通；切换手册的修改与回滚演练有记录。
- 活文档里没有过时的 Python / Svelte 命令；文档链接检查通过。

## 第 5 期独立审查遗留（先修，各带测试）

### 部署模板与切换手册（第 5 期独立审查）

- R5-D1（高）：代理设置不能复现，手册给的修法会改动线上 Python。`docs/operations/go-cutover.md:99,102`、`deploy/launchd/local.investment-assistant.go.agent.plist:24-41`。线上页面服务的 plist 设了 `HTTP(S)_PROXY=http://127.0.0.1:1082` 与 `NO_PROXY`，Python 对话把它们传给 Pi；线上每日任务的 plist 与 `.env` 都不设代理（每日任务直连）。Go 的 agent 只从自身环境或 `.env`（`AdoptEnvFile`）取代理，而模板里没有代理项，切到 Go 后对话里的 Pi 失去代理，可能 `model_error`。照第 1 步把代理写进 `.env`，又会让线上 Python 每日任务、Go 采集、Discord、每日 Pi 同时改走那个会抖的代理，且整体回滚不撤销 `.env` 的改动。改为：按线上现状逐服务复现——agent（对话）plist 带与线上页面服务相同的代理变量，每日任务 / scheduler / marketdata 与线上每日任务一致（不设代理）；`.env` 不动；手册第 1 步改成「读取线上两个 plist 的代理变量并记录」，模板渲染脚本支持按服务注入代理；加测试。
- R5-D2（高）：手册没钉住提交。`go-cutover.md:112`（`worktree add --detach $GO go-react-migration`）与 `:264`（`merge --ff-only go-react-migration`）都取当时的分支末端；观察期内分支又进了提交（如第 6 期），第 8 步会合并、重建没被观察过的代码。改为：手册开头记下用户验收的 SHA（`ACCEPTED_SHA`），worktree 建在这个 SHA 上，第 8 步先核对 `git -C $GO rev-parse HEAD` 等于它，再合并这个 SHA（分支之后的提交另行处理）。
- R5-D3（中）：第 8 步先删后验。`go-cutover.md:269-277` 的 bootout/cp/bootstrap 循环出错不停（刚 bootout 立即 bootstrap 可能 `5: Input/output error`），且 `worktree remove --force $GO` 在 `grep -lF "$GO"` 核对之前执行，那个核对只读 plist、标签没加载也能过。改为：`set -e` 或逐条判返回码；bootout 后等标签消失再 bootstrap；每个标签 `launchctl print` 看状态为 running / 已加载；最后才删旧 worktree。
- R5-D4（中）：第 3 步的对照会误报一致。`go-cutover.md:148-152` 的 `curl -sS` 没有 `-f`、`json.tool` 失败只写 stderr，两边都失败（如密码错得到相同的 401）时输出「一致」。先比较两边 HTTP 状态码并要求 200，再 diff。
- R5-D5（中）：第 6 步真实 Pi 冒烟用的锁与线上服务不同。`go-cutover.md:233-236`、`backend/scripts/pi-smoke.sh:45` 没设 `INVESTMENT_ASSISTANT_RUNTIME_BASE`，用的是 `.local/pi-smoke/runtime/pi.lock`；冒烟期间若有线上对话，会在同一个 `~/.pi-ia` 上起第二个 Pi。冒烟脚本在线上模式下用线上的运行时目录拿同一把锁（或先拿线上 `pi.lock` 再跑），手册写明。
- R5-D6（低）：bootstrap 之后立即健康检查、没有等待与重试（`go-cutover.md:140-141, 207-211`），服务还在启动时的「连接被拒」会诱发不必要的回滚。加带超时的重试（如 30 秒内每秒一次）。
- R5-D7（低，Mac 切换不用）：compose 以 `user: "1000:1001"` 运行，镜像里没有对应用户，HOME 为 `/`，Go 的默认值成了 `/.local/bin/pi`、`/.pi-ia`，而 Pi 挂在 `/usr/local/bin/pi`——compose 里显式设 `INVESTMENT_ASSISTANT_PI_BIN`/`_PI_DIR`/`HOME`；`deploy/systemd/investment-assistant-go-daily.service` 缺对各服务单元的 `After=`/`Wants=`，`Persistent=true` 开机补跑可能在服务起来前退出 2。`docker build` 从未跑过——若本机能起 Docker（colima 等）就跑一次，不能就保持说明。

### scheduler 与锁（第 5 期独立审查）

- R5-S1（中，已确认）：agent 短暂不可用时，当天会被定稿成一份没有模型内容的简报并推送，之后再也不会补推。`internal/scheduler/service/preflight.go:25` 把 agent 标为非必需；`daily.go:245-249` 对任何 `BriefRun` 失败（连接被拒、重置、5xx、任何 409）都走 `lostSession`，记成会话失败、状态 `final`；`daily.go:212` 随即推送并写 `pushed_final_at`，agent 恢复后重跑会重做会话，却因 `!pushed` 跳过推送。agent 关停时（`Turns.Shutdown`）回 200 + `cancelled`（`brief_session.go:181-189`）同样被定稿推送。场景：11:30 正好 KeepAlive 重启 agent、部署重启、会话中 agent 崩溃。Python 没有独立的 agent 进程，这是新的失败方式。改为：有运行时设置时，传输错误、409、关停类失败返回错误（退出 1）且不推送，重跑能完成并推送；或 preflight 在有设置时把 agent 设为必需。两种场景都要有测试。
- R5-S2（低-中）：每日任务没有总时限。`FactsRun`、`RenderBrief`、`CloseUnprocessed`（`clients/research/daily.go`）、`Weekly`（`clients/portfolio/weekly.go`）、`BriefRun`（`clients/agent/client.go:28`）都没有客户端超时；agent 一侧的 `agendaOf` 在 `context.WithoutCancel` 下、用无超时的客户端（`brief_session.go:132`、`handler/internal.go:32`），scheduler 取消也停不下它。research 或库锁挂住时，`ia daily run` 永远阻塞并持有 `pi.lock`，launchd 不会给日历任务发信号、也不会起第二天的运行，所有对话都 `brief_running`。给整次运行加时限（事实任务 + 会话预算 + 余量，可配置），`agendaOf` 加超时并随调用方取消；超时时的落库与推送行为写进 `go-daily.md` 并有测试。
- R5-S3（低，仅 systemd）：同 R5-D7 第二条，`investment-assistant-go-daily.service` 加对各服务单元的 `After=`/`Wants=`（或 `Requires=`）。
- R5-S4（低，已确认）：带了 lease 但校验失败时被悄悄当成没带。`brief_session.go:245-252`：agent 与 scheduler 解析出的运行时目录不同时，agent 所在目录的 `pi.lock` 是空的，于是自己拿锁照跑，与 Python 和对话的互斥在这次会话里失效（例如 dev.sh 或手动启动 agent 时没设 `INVESTMENT_ASSISTANT_RUNTIME_BASE`，而 `ia` 的 plist 设了）。改为：带了 lease 却校验失败时回 409（新错误码如 `lease_invalid`），scheduler 把它当作上面 S1 的传输类失败；另外 agent 与 scheduler 的 `/internal/healthz` 报出各自的运行时目录，preflight 比较两者不一致就拒绝开跑。
- R5-S5（低，比 Python 好）：scheduler 被 `SIGKILL` 时 `pi.lock` 立即释放，而 agent 杀 Pi 最多 5 秒（`reapWait`）、`agent mcp` 收尾最多 2 分钟（`drainGrace`），这段时间里对话可以起一轮，两个运行时同时写。可选改进：agent 在会话的 Pi 与工具进程全部退出前，自己对 `pi.lock` 持有一个「收尾」锁（如会话开始时 agent 另开 fd，以 lease 校验通过后对 `pi.lock.lease` 之外的第二把锁），或在 `go-daily.md` 记为已知残余风险。由 architect 判断，写明理由。
