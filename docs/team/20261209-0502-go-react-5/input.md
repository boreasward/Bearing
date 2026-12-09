# 需求：迁移到 Go + React 第 5 期（每日任务、部署模板、影子运行与切换手册）

把投资助手从 Python + Svelte 渐进迁移到 Go + React。第 0–4 期已完成并合并进 `go-react-migration`。本次运行做**第 5 期**，全部只在分支里完成：

1. 先修第 4 期全量审查的遗留（文末，三条高优先级的先做）；
2. 新建 `scheduler` 服务与 `ia daily`：移植每日任务、推送与通知；
3. 部署模板改为 Go 版（只写进仓库，不安装）；
4. 每日任务影子工具，并在一份真实库的只读 dump 上跑通；
5. 切换手册。

**线上 Python 系统不变，本期不改 `investment_assistant/`、`tests/`、`web/`；不做任何线上切换。**

## 必读（都在本 worktree 里）

1. `docs/specs/2026-12-05-go-react-migration-design.md`：§5、§6.4、§7 第 5 期、§11、§12.2 第 3 条、§13，**§14 第 5、6 期的调整（最新，优先）**。
2. 已有成果：`backend/README.md`、`backend/OWNERSHIP.md`、`contracts/README.md`、`frontend/README.md`、`docs/operations/{go-agent,go-shadow-run,daily-run,local-service,pi-unattended,migrations-and-backup}.md`。代码结构（`internal/platform/*`、`internal/clients/*`、`internal/gateway/*`、`internal/{portfolio,research,marketdata,agent}/*`、`internal/domain/*`、`archtest`、`cmd/ia`、`frontend/src/*`）照着用，不要另起一套。
3. 上一期运行文档 `docs/team/20261208-2258-go-react-4/`（尤其 `final-verification.md`「仍然存在的差异」与 `agent-parity.md`）。
4. 项目约定 `CLAUDE.md`、`docs/README.md`、`docs/design-system.md`。
5. Python 现状：
   - 每日任务 `investment_assistant/daily/`（`job.py`：错误日、无模型日、简报会话日、周报、终稿渲染、简报行；`push.py`；`__main__.py` 的 `run` 与 `settings` 子命令及参数）；
   - 通知 `investment_assistant/notify/`（`discord.py` 的频道、分段 `chunk`、`render_discord`；`message.py`）；
   - 现有部署：`deploy/`（Dockerfile 在仓库根、`docker-compose.yml`、`investment-daily.service/.timer`、`pi-wrapper.sh`）、`scripts/launchd/local.investment-assistant.daily.plist.example`、`start.command` 与 `scripts/start_local.py`（页面服务的启动链路，见 `docs/operations/local-service.md`「启动链路」）。

## 本次交付

### 一、审查遗留（最先做，各带测试）

见文末「第 4 期审查遗留」。R4-A1、R4-A2、R4-A3 是高优先级：A3 决定了 `scheduler` 怎么持锁，必须在写 `scheduler` 之前定下来。

### 二、`scheduler` 服务与 `ia daily`

- `cmd/scheduler`（`127.0.0.1:8795`，`IA_SCHEDULER_ADDR`）、`internal/scheduler/**`、`internal/clients/scheduler/**`。
- 移植 `daily/job.py`、`daily/push.py`、`notify/`。流程与 Python 一致：
  - 持锁；
  - 采集（可 `--no-collect`）→ 事实任务 → 简报行 → 简报会话 → 终稿渲染 → 推送；
  - 错误日、无模型日、周报（周界与 Python 相同）；
  - 推送失败不影响已存的简报；
  - 每一步落库的行、文件路径与内容、Discord 消息的分段与渲染逐字节相同。
- 采集、事实任务、简报会话都经 `internal/clients/{marketdata,research,agent}` 调各服务的内部接口；缺的接口在归属服务补。
- **锁**：整段每日任务持 `pi.lock`（同路径、同 `flock`，与 Python 每日任务、Python 与 Go 的对话都互斥）。期间对话得到 409 `brief_running`，与 Python 相同。按 R4-A3 定方案并写进 `02-architecture.md`。
- `ia daily run`：参数与 `python -m investment_assistant.daily run` 相同（`--no-collect`、`--runtime/--provider/--model`、`--env-file`）。`ia daily settings show/options/set` 与 Python 相同。scheduler 另有一个内部触发接口，供 LaunchAgent / systemd 模板用其一调起。
- **Discord**：生产代码按 Python 读 webhook 的配置。测试与对照**一律不发网络请求**：用可注入的发送端（写到文件或内存）；测试里的 webhook 地址指向本机假服务器或无效地址。**不要读取或打印任何真实 webhook。**
- §12.2 第 3 条：事实任务写计划与计划事件的临时例外，按 §14.1 第 2 条处理，结论写进 `OWNERSHIP.md`。

### 三、Pi 的 MCP 配置

按 §14.1 第 3 条：确认 Go 的简报会话与页面对话写的 `.pi/mcp.json` 指向 `agent mcp`，参数与 Python 的 `mcpconfig.py` 对应，结合 R4-A5 一起处理。`docs/operations/go-agent.md` 写清线上切换后 Pi 走的是哪条链路。

### 四、部署模板（只写进仓库，不安装、不加载）

- **LaunchAgent**：`deploy/launchd/` 或 `scripts/launchd/`，沿用现有占位符 `__REPO__`、`__HOME__`：
  - `gateway`（监听 8787，`IA_PYTHON_UPSTREAM` 置空或去掉，托管 `frontend/dist`）与 `marketdata`、`research`、`portfolio`、`agent`、`scheduler` 各一个常驻 plist（`RunAtLoad` + `KeepAlive`）；
  - 每日任务一个 plist：周二至周六 11:30，`INVESTMENT_ASSISTANT_RUNTIME_BASE` 与现在相同，共用 `pi.lock`；
  - 日志路径与现在的约定一致。
- **systemd**：`deploy/` 下对应的 `.service` / `.timer`。
- **Docker**：`Dockerfile` 与 `docker-compose.yml` 改为 Go 版：多阶段构建出各服务二进制与 `frontend/dist`，compose 起全部服务。现有的 Python 版文件挪到 `deploy/legacy-python/`，第 6 期删除。
- 验证：
  - `plutil -lint` 全部 plist；
  - 能用 `systemd-analyze verify` 就用，没有就说明；
  - `docker build` 能在本机跑就跑一次（不推镜像），不能就说明原因；
  - 再写一个渲染脚本，把占位符替换成 `.local/` 下的路径，生成的文件经 lint 通过。

### 五、每日任务影子工具

按 §14.1 第 5 条，扩展 `ia shadow-run`（或新子命令，例如 `ia shadow-run --daily`），沿用第 3 期的安全限制：只认 55433、自建自删库、只收 `-Fc`、不读 `INVESTMENT_ASSISTANT_DATABASE_URL` 与 `PG*`。

- 同一份 dump 还原到两个库：Python 跑 `daily run --no-collect`，Go 跑 `ia daily run --no-collect`。两边：
  - 运行时都用 `fake`；
  - 推送都写到文件，不发网络；
  - 运行时目录、Pi 目录、简报目录都在 `.local/` 下。
- `fake` 脚本从 dump 里该交易日真实的 `v3_tool_calls`（按 `agent_session` 与 `called_at` 排序）和 `v3_briefs` 的正文生成，两边执行同一串工具调用、给出同一段最终正文。Python 一侧需要的驱动脚本放 `scripts/shadow/`（可以加，不改 `investment_assistant/`）。
- 比对：
  - `v3_runs`、`v3_briefs`、终稿文件、推送内容（分段后的每条消息）、`v3_tool_calls`（排除自增 id 与时间戳）；
  - 计划、计划事件、信号、关注名单、复查结论；
  - 报告格式沿用第 3 期。
- `--self-check` 同样要有。
- 先在种子数据上跑通（`scripts/shadow/build_input.py` 的构造输入，补上工具调用与简报正文），再在下面这份真实 dump 上跑最近一个交易日：`/Users/chenjianrui/.herdr/shadow-dumps/real-20261209-0452.dump`（`pg_dump -Fc`，最近的交易日是 2026-12-07；线上配置是 `/Users/chenjianrui/workspaces/investment-assistant/config/local.json`，只读）。

### 六、切换手册

新增 `docs/operations/go-cutover.md`。

- 每一步写清：前置条件、命令、核对项、出问题时的回滚、需要用户授权的地方。
- 步骤：
  1. 备份真实库；
  2. 构建各服务与 `frontend/dist`，从模板渲染 plist；
  3. 装上领域服务的 LaunchAgent（先不碰 8787），经临时端口冒烟；
  4. 停 Python 每日任务的 LaunchAgent，装 Go 每日任务；
  5. 停 Python 页面服务（`local.investment-assistant`），`gateway` 接管 8787，页面冒烟；
  6. 真实 Pi 冒烟（第 4 期的脚本）；
  7. 观察 3 个定时交易日（每天核对哪些东西）；
  8. 把 `go-react-migration` 合进 `main`。
- 另写：
  - **服务从哪个目录运行**（切换期间 `main` 检出仍是 Python 代码，Go 服务应当从固定的构建目录或分支 worktree 运行，切换后再合并）；
  - **整体回滚**：任何一步出问题，恢复 Python 的两个 LaunchAgent 与 8787。
- 手册里引用的命令要真能用：在一次性库与临时端口上演练一遍，演练记录写进运行目录。**不执行任何真实的 `launchctl`。**

### 七、收尾

- 文档：
  - `backend/scripts/dev.sh` 起全部服务（含 `scheduler`）；
  - 更新 `backend/README.md`、`backend/OWNERSHIP.md`、`contracts/README.md`、`docs/getting-started.md`、`docs/operations/daily-run.md`（加 Go 版一节，Python 版保留到第 6 期）、`docs/roadmap.md` 第 12 步状态；
  - 新增 `docs/operations/go-daily.md`（`scheduler` 与 `ia daily` 的运行、锁、推送、影子运行）。
- 端到端：一次性库 + 种子数据，Go 与 Python 各跑一次完整每日任务（`fake` 运行时、推送到文件），两边落库与推送内容相同。scheduler 持锁期间经 8790 发对话得到 409 `brief_running`。

## 文件归属

本期只有这一个运行。`backend/`、`frontend/`、`contracts/`、`scripts/contracts/`、`scripts/shadow/`、`deploy/`、`scripts/launchd/`、`Dockerfile`、`docs/` 都可以改。不改的有：`investment_assistant/`、`tests/`（Python）、`web/`、`migrations/`。

## 硬约束

- **不改 `investment_assistant/`、`tests/`、`web/`、`migrations/`。**
- **线上一律不碰**：线上服务（8787）、LaunchAgent（`local.investment-assistant`、`local.investment-assistant.daily`）、systemd 定时任务、真实数据库都不碰、不重启。不执行任何 `launchctl bootstrap/bootout/load/unload/kickstart`，不往 `~/Library/LaunchAgents/` 写文件。
- **真实库**：
  - 本运行**不连接真实库**，也不读主检出的 `.env`。
  - 唯一的真实数据来源是上面那份只读 dump，只能用 `pg_restore` 还原到 55433 上本运行自建的库，用完删库。
  - dump 文件不得复制进仓库或运行目录。
  - 影子报告只放 `.local/`。**提交进 git 的任何文件**（含运行目录）只能写类别、条数、差异数，不得出现真实数据里的股票代码、价格、金额、持仓或简报原文。
- **Discord**：不发任何真实推送，不读取、不打印、不提交任何 webhook 地址。
- **不启动真实 Pi，不读写 `~/.pi-ia`**。测试与对照只用 `fake` 运行时或回放 `tests/fixtures/pi_events/` 的假可执行文件（`INVESTMENT_ASSISTANT_PI_BIN`、`INVESTMENT_ASSISTANT_PI_DIR`、`INVESTMENT_ASSISTANT_RUNTIME_BASE` 都指到 `.local/` 下）。
- **一次性库**：
  - 已有一个共用的 PostgreSQL 17 在 `127.0.0.1:55433` 运行（用户 `test`，免密），**不要 initdb、不要停它**，也不要动不是本运行建的库（`workbench_test_p3`、`workbench_test_p4`、`workbench_test_p12` 等）。
  - 本运行专用库 `workbench_test_p5`：`INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p5`。需要更多库就建 `p5_<名字>`，用完删掉。
  - **永远不要把任何测试、脚本或服务指向真实库**（`INVESTMENT_ASSISTANT_DATABASE_URL` 只能显式赋成一次性库地址）。
- **端口**：
  - gateway 8790、marketdata 8791、research 8792、portfolio 8793、agent 8794、scheduler 8795、临时 Python 页面服务 8798、Vite 5173；
  - 本机假 Discord 服务器用 8799；
  - 演练 `gateway` 时**不要监听 8787**。
- **运行目录（`docs/team/<id>/`）只放文档与小文件**：临时库数据、编译产物、日志、截图、临时脚本、影子报告一律放 worktree 下的 `.local/`（已被 git 忽略）。运行结束时运行目录会被整体提交。
- **worktree 里没有 `.env` 与 `.venv`**：
  - 可借用主检出 `/Users/chenjianrui/workspaces/investment-assistant/.venv` 的解释器（只执行、不安装）；
  - 不要复制 `.env`；
  - 起 Python 进程时把变量显式写在命令行上。
- **代码规则**：不加 gorm AutoMigrate；金额与价格用 `shopspring/decimal`；`archtest` 规则必须一直通过。
- **文案与提交**：文案与文档用简体中文，图一律 mermaid。提交信息结尾带 `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`。

## 验收口径

- 第 4 期审查遗留：逐条修复并带测试，或在运行文档里写明不修的理由。
- `scheduler` 与 `ia daily`：错误日、无模型日、简报会话日、周报、推送失败几种情形都有测试，与 Python 的结果（落库、文件、推送内容）相同；持锁行为与 Python 相同，有测试证明 Python 每日任务持锁时 Go 的对话与每日任务被拒，反之亦然。
- 端到端：种子数据上 Go 与 Python 的完整每日任务对照零差异。
- 每日任务影子工具：
  - 种子数据零差异；
  - 真实 dump 的 2026-12-07 零差异，或差异逐条修掉、说明原因；
  - `--self-check` 报得出改动；
  - 运行目录里只记条数与差异数。
- 部署模板通过 lint，渲染脚本可用；切换手册在一次性环境里演练过。
- 以下全部通过，Python 通过数与开工时的基线一致：
  - `cd backend && go vet ./... && go test ./...`（设了一次性库变量，数据库测试不跳过）；
  - `cd frontend && npm test && npm run build`；
  - Python 离线全量 pytest 与一次性库全量 pytest（基线：离线 1093 passed、596 skipped；一次性库 1652 passed、37 errors，37 个 error 是开工前就有的，分布见第 4 期 `final-verification.md`）。

## 第 4 期审查遗留（先修，各带测试）

### 前端（第 4 期全量审查）

- R4-F1（中）：对话面板每次按键、每个流式字都整页重绘。`frontend/src/features/chat/ChatPanel.tsx:14,20,38` 订阅整个 store（含 `input`），`historyItems(stored)` 每次重建、没有 memo，长对话里 15–20 张表格 / 行情卡时输入与流式会卡。改为按切片订阅、`historyItems` 记忆化、`Answer` 用 `memo`；加一个测试证明输入时历史卡片不重绘（如计数 render）。
- R4-F2（低）：`ChatComposer.tsx:16-20` 的 `focusPending` 只在输入框可用时清除；在只读或加载中的对话按「带进对话」/ Cmd+K 后，之后打开可写对话会突然抢焦点。不可用时也要清掉。
- R4-F3（低）：`store.ts:192-216` 与 `api/sse.ts:62-64`：帧回调抛错（如代理回了 HTML 200，`JSON.parse` 失败）时流没关，服务端看不到客户端离开，轮次一直占着运行时锁，下一次发送 409。`ask()` 的 `finally` 里调 `controller.abort()`，补测试。
- R4-F4（已知遗留）：今日、账户、计划、复盘页与今日 / 行情页行情卡上 `web/` 的「带进对话」「就这个继续问」还没移植（`chat-page-parity.md`），本期补齐。

### 后端 agent（第 4 期全量审查）

- R4-A1（高）：`backend/internal/agent/runtime/pi.go:167` 把 Pi 放进自己的进程组（`Setpgid`），`reap()`（`pi.go:209`）对整组 `SIGKILL`，连带杀掉 Pi 起的 `agent mcp` 子进程。Python 的 `proc.kill()` 只杀 Pi，工具进程会把正在做的调用做完并写审计行。取消或超时（长的 `ensure_data` 期间 Pi 无输出，最容易超时）发生在写工具执行中时，portfolio/research 已提交，`agent mcp` 却在 `mcp/record.go:76` 的 `record()` 之前被杀：成交在库里，却没有 `v3_tool_calls` 行、没有 `call:N`、没有工具卡。改成与 Python 等价（只杀 Pi，或先杀 Pi、给工具进程一个宽限期再收组），补测试。
- R4-A2（高，已确认）：`config.BriefsDir`（`platform/config/assistant.go:163-164`）不规整路径，`RuntimeBase`（`runtime/lock.go:29`）再取 `filepath.Dir`：`"/x/briefs/"` 在 Go 得 `/x/briefs`，Python 的 `Path(...).parent` 得 `/x`，于是两边锁的不是同一个 `pi.lock`，可以同时起 Pi（违反反目标 4）。`Dir` 前 `filepath.Clean`，测试覆盖结尾斜杠与 `/.`。
- R4-A3（高，第 5 期接线时必然碰到）：`RunBriefSession` 自己拿锁（`service/brief_session.go:102`），Python 的 `run_daily`（`daily/job.py:50`）从事实任务一直持 `"brief"` 锁到会话、渲染、推送结束。scheduler 先调事实任务再调 `/internal/brief/run` 的空档里对话能拿到锁，定时简报就 409。scheduler 持锁的设计必须与 Python 等价：整段每日任务一把锁，期间对话得到 409 `brief_running`，agent 的简报会话接口要支持「调用方已持锁」（如由 scheduler 进程持锁、agent 接口带持锁凭据，或简报会话在 scheduler 进程内调运行时）——由 architect 定，写清理由。
- R4-A4（中）：Pi 在独立进程组里，agent 崩溃、被 launchd `SIGKILL`、或 `agent brief run` 收到 `SIGHUP`（只处理了 SIGINT/SIGTERM）时 Pi 与工具进程成了孤儿，继续写库；而 flock 随 agent 消失，新的一轮能与孤儿并行。Python 的 Pi 与父进程同组。修法与 A1 一起定（如不单独成组，或 Linux 上 `Pdeathsig`、macOS 上监视父进程），处理 SIGHUP。
- R4-A5（中，已确认）：`runtime/mcpconfig.go:63-64` 对值里含 `'`、换行或 `${` 一律拒绝，密码含 `'` 时每次对话与简报都 `env_file_unsafe`；Python 直接传仓库 `.env` 路径。另外 `mcpconfig.go:81-82` 每次运行把完整数据库地址写进 `<runtime_base>/chats/<id>/.pi/ia.env` 与每个 `briefs/<session>/attempt-N/.pi/ia.env`，从不清理。改为与 Python 一样传原 `--env-file` 路径（或安全转义、运行结束删除），补测试。
- R4-A6（低）：工具调 portfolio/research 用 30 秒客户端超时（`clients/portfolio/client.go:39`、`clients/research/client.go:37`），`dispatch.go:204-206` 把任何客户端错误报成 `unavailable`：慢但成功的写会被模型当成失败、可能重试。写接口去掉或放宽超时（以运行时的轮次超时为准），超时报文与真正不可用区分。
- R4-A7（低，Python 同样有）：`pi.go:84` 把用户的提问作为最后一个参数传给 Pi，前面没有 `--`；`-3% 止损合理吗？`、`--help` 可能被 Pi 当成选项。先查 Pi 的参数解析（只读其源码或文档，不运行真实 Pi），能用 `--` 就加，否则记录。

### 后端工具面与去重（第 4 期全量审查）

- R4-T1（低，已确认）：`v3_tool_calls.args` 存的是原始 JSON（`agent/mcp/dispatch.go:79` 的 `stored := args` → `record.go:36` → `repository/toolcalls_write.go:36`），Python 存的是 `_plan_json(json.loads(line))`，浮点按 Python 的 repr 规整：模型发 `{"price": 31.20, "quantity": 1e2}`，Python 存 `{"price": 31.2, "quantity": 100.0}`，Go 存 `{"price": 31.20, "quantity": 100}`（jsonb 保留 `31.20`）。审计行与 `GET /api/chats/{id}/calls` 回的 `args` 都不同。按 Python 规整后再存，`record_test.go` 补对存储 args 的断言（含 `31.20`、`1e2`、整数、嵌套）。
- R4-T2（低）：同 R4-A6（30 秒客户端超时），一起修。
- R4-T3（低）：B4 没合干净：`backend/internal/research/tools/writes.go:217` 的 `noteArg` 自己写了一份 `strings.TrimFunc(unicode.IsSpace || 0x1c–0x1f)`，改调 `identity.Strip`。
- R4-T4：审查没核对 B2、M2（只看了一部分）、M5、M6，本期先逐条核对是否已修、补缺的测试，结果写进运行文档。
- 已知、保留：给模型的信封里 `data` / `detail` 的键排了序，Python 按构造顺序（值相同）——能低成本做成与 Python 同序就做，否则在 `docs/operations/go-agent.md` 记为偏差；计划卡 `signal_kinds` 含非字符串时报错（第 4 期 `final-verification.md` 的遗留），改成与 Python 一样透传。
