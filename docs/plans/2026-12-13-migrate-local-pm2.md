# 迁移投资助手至本机 macOS（PM2 + LaunchAgent）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 将 `investment-assistant`（Go + React v4）生产服务、PostgreSQL 数据库与每日定时任务从 `gcp-vm` 零丢失迁回本机 macOS（PM2 托管 6 常驻服务 + LaunchAgent 每日定时），经 `personal-vps` Nginx 维持 `https://investment.jianjustin.fun` 公网 HTTPS/SSE 入口，并在全链路验收后彻底清空 `gcp-vm` 上本项目的服务、文件与数据库。

**Architecture:** 先在隔离 worktree（`feature/2026-12-13-迁移本地PM2`）完成部署模板（`deploy/pm2/ecosystem.config.cjs`、`deploy/launchd/*.plist`）、测试（`backend/scripts/deploy_render_test.go`）、本地发布 skill（`.agents/skills/push-ia-prod/SKILL.md`）与运维文档更新并合并回 `main`；再按「本机备份 → 冻结 `gcp-vm` → 导出恢复库与增量同步运行目录 → 本机编译并拉起 PM2 + LaunchAgent → 切换 `personal-vps` Nginx 并全链路实测（含 `agy` SSE）→ 彻底清理 `gcp-vm`」六步单向安全切流。

**Tech Stack:** Go 1.24+（Darwin arm64 原生二进制）、React + Vite（`frontend/dist`）、PostgreSQL 17.10（Homebrew，从 PG 16.16 `pg_dump`/`pg_restore` 回迁）、PM2 7.1.4（+ `pm2-logrotate` + `pm2 startup launchd`）、macOS `launchd`、Tailscale（`100.93.79.113`）、`personal-vps` Nginx（`/www/server/nginx`）、`agy` 1.5.30（macOS Keychain OAuth）与 `pi`。

**Spec:** [docs/specs/2026-12-13-migrate-local-pm2-design.md](../specs/2026-12-13-migrate-local-pm2-design.md)

## Global Constraints

- **隔离开发**：所有仓库改动必须在 `.worktrees/2026-12-13-迁移本地PM2`（分支 `feature/2026-12-13-迁移本地PM2`）完成并验收后合并回 `main`，合并后删除 worktree 与特性分支。
- **生产构建红线**：生产 Go 二进制严禁带 `-tags fakescript`，固定使用 `go build -trimpath`；前端使用 `npm ci && npm run build`。
- **密钥与配置红线**：绝不向 Git、文档、模板或终端打印任何密码、API Key、Webhook URL、`SERVER_PWD`；绝不覆盖本机 `config/local.json`（保留 OneDrive 路径）；绝不向 `.env` 写入任何 `*_proxy` 变量。
- **按服务代理隔离**：仅向本机 PM2 的 `ia-agent` 注入 `HTTP_PROXY=http://127.0.0.1:1082`、`HTTPS_PROXY=http://127.0.0.1:1082`、`NO_PROXY=127.0.0.1,localhost,::1`；其余 5 个 PM2 服务与 LaunchAgent 每日任务均不注入任何代理变量。
- **网络监听红线**：5 个领域服务仅监听 `127.0.0.1:8791–8795`；`ia-gateway` 仅监听本机 Tailscale IP `100.93.79.113:8787`（`HERMES_DASHBOARD_ALLOW_PUBLIC=1`），`0.0.0.0` 无监听。
- **数据安全与防双活**：必须先确认 `gcp-vm` `pi.lock` 空闲、对本机旧库留备份、冻结 `gcp-vm` PM2 与 systemd 定时器，再执行 `pg_dump`；必须在本机与公网全链路（含 `agy` SSE）验收全部通过且 `.local/backups/` 两份 dump 均经 `pg_restore --list` 校验后，才允许执行 Task 5 清理 `gcp-vm`。
- **共存保护**：清理 `gcp-vm` 时严禁触碰 `windrose`、`finance`、系统级 PostgreSQL 服务本身及 `/opt/windrose`、`/opt/pi-agent`、`/opt/pi-node`。
- **测试分级**：Task 1 只跑相关测试 `cd backend && go test -count=1 -v ./scripts/...`；全套测试（`go vet ./...`、带本机 `55433` 一次性库的 `go test -count=1 ./...`、`go test -tags fakescript -count=1 ./...`、`cd frontend && npm test && npm run build`）只在 Task 3 收尾跑一次。

## 执行顺序与依赖

- **Task 1 与 Task 2 文件互不重叠，可并行执行**（Task 1 负责部署模板、测试与 skill；Task 2 负责所有 Markdown 运维与部署文档，共享契约由 `docs/specs/2026-12-13-migrate-local-pm2-design.md` 锁定）。
- **Task 3 依赖 Task 1 与 Task 2**：在 worktree 内跑全量测试与全量 code review，合并回 `main` 并清理 worktree。
- **Task 4 依赖 Task 3**：在干净的 `main` 上执行数据回迁、本机编译、PM2 + LaunchAgent 上线、`personal-vps` Nginx 切流与全链路验收。
- **Task 5 依赖 Task 4 全部绿灯**：彻底清理 `gcp-vm` 上本项目的遗留服务、文件与数据库。

## Review Focus

- **PG 16 → PG 17 角色差异导致恢复报错**：`gcp-vm` dump 带有 `ubuntu`/`postgres` 角色归属，恢复到本机 `chenjianrui` 角色时若不带 `--no-owner --no-privileges` 会报角色不存在——Task 4 Step 3 固定带 `--no-owner --no-privileges` 并比对 6 张核心表行数与 `schema_migrations`。
- **远端 `.agy/conversation_id` 导致本地续聊失败**：`gcp-vm` 昨晚创建的 `agy` 会话在 `chats/<id>/.agy/conversation_id` 中记录了远端 ID，同步回本机后若保留该文件会导致 `agy --conversation <id>` 找不到会话报错——Task 4 Step 4 `rsync` 显式 `--exclude='.agy/conversation_id' --exclude='.pi/ia.env'`。
- **PM2 代理误注入非 `agent` 服务或 `HOME` 阻断 Keychain**：若 `ecosystem.config.cjs` 把代理放到 `commonEnv` 会破坏每日任务直连/系统代理策略；若 macOS 下 `ia-agent` 强行改写隔离 `HOME` 可能影响 Keychain 访问——Task 1 的 `TestPM2EcosystemTemplate` 显式断言代理仅存在于 `ia-agent` 且 `IA_HOME`/`IA_AGY_HOME` 正确透传。
- **本机 `.env` 缺少 Basic Auth 密钥导致 `gateway` 拒启**：`ia-gateway` 绑定非回环地址 `100.93.79.113` 且 `HERMES_DASHBOARD_ALLOW_PUBLIC=1` 时，未设 `SERVER_PWD` 会直接拒绝启动——Task 4 Step 4 从 `gcp-vm:/etc/investment-assistant.env` 管道补齐 `HERMES_DASHBOARD_USER` 与 `SERVER_PWD` 且不打印明文。
- **macOS `pm2` 在重启或重登录后丢失进程或 PATH 找不到二进制**：未执行 `pm2 startup launchd` + `pm2 save` 或 `ia-agent` `PATH` 缺少 `~/.local/bin:/opt/homebrew/bin` 会导致重启后服务离线或找不到 `agy`/`pi`——Task 4 Step 5 固化 `.local/pm2/ecosystem.local.cjs`、配置 `pm2-logrotate`、`pm2 startup launchd` 与 `pm2 save`，并在 Task 4 Step 6/7 验证 `ia daily settings show` 与真实 `agy` 对话。

---

### Task 1: 部署模板、测试与本地发布 Skill 更新

**Files:**
- Modify: `backend/scripts/deploy_render_test.go`
- Modify: `deploy/pm2/ecosystem.config.cjs`
- Modify: `deploy/launchd/local.investment-assistant.go.daily.plist`
- Modify: `deploy/launchd/local.investment-assistant.go.agent.plist`
- Modify: `.agents/skills/push-ia-prod/SKILL.md`

**Interfaces:**
- Consumes: `docs/specs/2026-12-13-migrate-local-pm2-design.md` §4.2、§4.4。
- Produces:
  - `deploy/pm2/ecosystem.config.cjs` 支持环境变量：`IA_APP_DIR`、`IA_RUNTIME_BASE`、`IA_LOG_DIR`、`IA_CONFIG_PATH`、`IA_BIND_HOST`、`IA_SERVER_PORT`、`IA_HOME`、`IA_PI_BIN`、`IA_PI_DIR`、`IA_PI_NODE_BIN`、`IA_AGY_BIN`、`IA_AGY_HOME`、`IA_AGENT_HTTP_PROXY`、`IA_AGENT_HTTPS_PROXY`、`IA_AGENT_NO_PROXY`、`IA_PATH`。
  - `deploy/launchd/local.investment-assistant.go.{daily,agent}.plist` 包含 `INVESTMENT_ASSISTANT_AGY_BIN`（`__HOME__/.local/bin/agy`）与 `INVESTMENT_ASSISTANT_AGY_HOME`（`__HOME__`）。
  - `.agents/skills/push-ia-prod/SKILL.md` 定义本机编译 + PM2 重启 + 全链路验收流程。

- [ ] **Step 1: 在 `backend/scripts/deploy_render_test.go` 添加失败测试**

在 `backend/scripts/deploy_render_test.go` 中：
1. 在 `TestTemplatesContent` 中补充断言：`daily` 与 `agent` 两个 plist 的 `EnvironmentVariables` 均包含 `INVESTMENT_ASSISTANT_AGY_BIN == "/home/u/.local/bin/agy"` 与 `INVESTMENT_ASSISTANT_AGY_HOME == "/home/u"`。
2. 在 `TestTemplatesCarryNoSecrets` 的 `paths` 切片中加入 `filepath.Join(root, "deploy", "pm2", "ecosystem.config.cjs")`。
3. 新增 `TestPM2EcosystemTemplate(t *testing.T)`（若无 `node` 则 `t.Skip`）：通过 `node -e "console.log(JSON.stringify(require(process.argv[1])))"` 以隔离环境加载 `deploy/pm2/ecosystem.config.cjs`，校验两种场景：
   - **默认脱敏场景**（未设任何 `IA_*`）：共 6 个 app（`ia-marketdata`、`ia-research`、`ia-portfolio`、`ia-agent`、`ia-scheduler`、`ia-gateway`）；`ia-gateway` 默认 `HERMES_DASHBOARD_HOST == "127.0.0.1"` 且 `HERMES_DASHBOARD_ALLOW_PUBLIC == "0"`；`ia-agent` 有 `kill_timeout == 150000`、`treekill == false` 且不含任何 `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY` 键。
   - **本机 macOS 覆盖场景**（注入 `IA_APP_DIR=/srv/ia`、`IA_RUNTIME_BASE=/Users/u/Library/Application Support/investment-assistant`、`IA_CONFIG_PATH=/srv/ia/config/local.json`、`IA_BIND_HOST=100.93.79.113`、`IA_SERVER_PORT=8787`、`IA_HOME=/Users/u`、`IA_PI_BIN=/Users/u/.local/bin/pi`、`IA_PI_DIR=/Users/u/.pi-ia`、`IA_AGY_BIN=/Users/u/.local/bin/agy`、`IA_AGY_HOME=/Users/u`、`IA_AGENT_HTTP_PROXY=http://127.0.0.1:1082`、`IA_AGENT_HTTPS_PROXY=http://127.0.0.1:1082`、`IA_AGENT_NO_PROXY=127.0.0.1,localhost,::1`、`IA_PATH=/Users/u/.local/bin:/opt/homebrew/bin:/usr/bin:/bin`）：
     - 全部 6 个 app 的 `INVESTMENT_ASSISTANT_CONFIG == "/srv/ia/config/local.json"` 且 `INVESTMENT_ASSISTANT_RUNTIME_BASE == "/Users/u/Library/Application Support/investment-assistant"`；
     - `ia-gateway` 的 `HERMES_DASHBOARD_HOST == "100.93.79.113"`、`HERMES_DASHBOARD_ALLOW_PUBLIC == "1"`、`IA_STATIC_DIR == "/srv/ia/frontend/dist"`；
     - `ia-agent` 的 `HOME == "/Users/u"`、`INVESTMENT_ASSISTANT_PI_BIN == "/Users/u/.local/bin/pi"`、`INVESTMENT_ASSISTANT_PI_DIR == "/Users/u/.pi-ia"`、`INVESTMENT_ASSISTANT_AGY_BIN == "/Users/u/.local/bin/agy"`、`INVESTMENT_ASSISTANT_AGY_HOME == "/Users/u"`、`HTTP_PROXY == "http://127.0.0.1:1082"`、`HTTPS_PROXY == "http://127.0.0.1:1082"`、`NO_PROXY == "127.0.0.1,localhost,::1"`、`PATH == "/Users/u/.local/bin:/opt/homebrew/bin:/usr/bin:/bin"`；
     - 其余 5 个 app 均不得包含 `HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY`。

- [ ] **Step 2: 运行测试确认失败**

Run: `(cd .worktrees/2026-12-13-迁移本地PM2/backend && go test -count=1 -v ./scripts/...)`
Expected: FAIL（`TestTemplatesContent` 缺少 `INVESTMENT_ASSISTANT_AGY_BIN` / `INVESTMENT_ASSISTANT_AGY_HOME`，`TestPM2EcosystemTemplate` 缺少新环境变量透传）。

- [ ] **Step 3: 更新 `deploy/pm2/ecosystem.config.cjs` 与 `deploy/launchd/*.plist`**

1. 在 `deploy/pm2/ecosystem.config.cjs` 中：
   - 更新顶部注释，说明该模板适用于本机 macOS 生产与通用 Linux 主机（不再限定 GCP VM），密钥仍只从 `APP_DIR/.env` 加载；
   - 新增可覆盖常量：`CONFIG_PATH`（默认 `${RUNTIME_BASE}/config/local.json`，由 `IA_CONFIG_PATH` 覆盖）、`AGENT_HOME`（默认 `${RUNTIME_BASE}/home`，由 `IA_HOME` 覆盖）、`PI_BIN`（默认 `${APP_DIR}/bin/pi`，由 `IA_PI_BIN` 覆盖）、`AGENT_PATH`（默认 `${PI_NODE_BIN}:/usr/local/bin:/usr/bin:/bin`，由 `IA_PATH` 覆盖）、`AGENT_HTTP_PROXY` / `AGENT_HTTPS_PROXY` / `AGENT_NO_PROXY`（均默认空串，由 `IA_AGENT_HTTP_PROXY` / `IA_AGENT_HTTPS_PROXY` / `IA_AGENT_NO_PROXY` 覆盖，仅在非空时注入 `ia-agent.env`）；
   - `commonEnv.INVESTMENT_ASSISTANT_CONFIG` 使用 `CONFIG_PATH`；
   - `ia-agent.env` 使用 `AGENT_HOME`、`PI_BIN`、`AGENT_PATH` 及条件注入的代理变量，保持 `kill_timeout: 150000`、`treekill: false` 不变。
2. 在 `deploy/launchd/local.investment-assistant.go.daily.plist` 与 `deploy/launchd/local.investment-assistant.go.agent.plist` 的 `EnvironmentVariables` 中各加入：
   - `INVESTMENT_ASSISTANT_AGY_BIN` = `__HOME__/.local/bin/agy`
   - `INVESTMENT_ASSISTANT_AGY_HOME` = `__HOME__`
   - 同时确认 `daily.plist` 不包含任何 `*_PROXY` 键或 `__PROXY_ENV__` 标记。

- [ ] **Step 4: 更新 `.agents/skills/push-ia-prod/SKILL.md`**

将 `.agents/skills/push-ia-prod/SKILL.md` 改写为**本机 macOS 生产发布流程**（保持 skill 名称 `push-ia-prod`，更新 `description` 去除 `gcp-vm` 与交叉编译描述）：
- 拓扑与约束：本机 `macbook-air`（Tailscale `100.93.79.113:8787`）、主仓库 `/Users/chenjianrui/workspaces/investment-assistant`（`main` 分支）、运行时目录 `~/Library/Application Support/investment-assistant`、本机 PM2 配置 `.local/pm2/ecosystem.local.cjs`、每日任务 LaunchAgent `local.investment-assistant.go.daily`、公网入口 `https://investment.jianjustin.fun`（`personal-vps` Nginx → `http://100.93.79.113:8787`）；保留 4 条严禁事项（不带 `-tags fakescript`、不泄露密钥、`pi.lock` 占用时不强重启 `ia-agent`、不在 `.env` 写代理）。
- 执行步骤：
  1. 发布前检查：`git status -sb`、确认在干净 `main`、检查本机 `pi.lock` 空闲、查本机 `psql -d investment_assistant` 未执行迁移；
  2. 本地原生编译：`cd backend && GOTOOLCHAIN=local go build -trimpath -o bin/ ./cmd/...`（严禁 `-tags fakescript`）与 `cd frontend && npm ci && npm run build`；
  3. 如有新迁移，先 `pg_dump -Fc` 到 `.local/backups/` 再跑 `./backend/bin/ia migrate`；
  4. 重启本机 PM2 6 服务（`pm2 restart ia-marketdata ia-research ia-portfolio ia-agent ia-scheduler ia-gateway`，若改了配置则 `pm2 startOrReload .local/pm2/ecosystem.local.cjs --update-env && pm2 save`）；
  5. 全链路验收：5 个 `127.0.0.1:8791–8795/internal/healthz`、4 个 `/internal/dbid`、`lsof` 无 `0.0.0.0`、Tailscale `http://100.93.79.113:8787/healthz`、公网 HTTPS 无鉴权 `401` + Basic Auth 9 路由 `200`（从本机 `.env` 安全读取凭证不打印）、`./backend/bin/ia daily settings show`、`launchctl print gui/$(id -u)/local.investment-assistant.go.daily`；
  6. 回滚说明：检出上一稳定提交重新本机构建并 `pm2 restart`。

- [ ] **Step 5: 运行部署相关测试并验证通过**

Run: `(cd .worktrees/2026-12-13-迁移本地PM2/backend && go test -count=1 -v ./scripts/...)`
Expected: PASS（`TestRenderTemplates`、`TestTemplatesContent`、`TestTemplatesCarryNoSecrets`、`TestSystemdUnits`、`TestComposeFile`、`TestRenderProxyPerService`、`TestPM2EcosystemTemplate` 全部通过）。

- [ ] **Step 6: 提交 Task 1**

```bash
cd .worktrees/2026-12-13-迁移本地PM2
git add docs/specs/2026-12-13-migrate-local-pm2-design.md docs/plans/2026-12-13-migrate-local-pm2.md \
  backend/scripts/deploy_render_test.go deploy/pm2/ecosystem.config.cjs \
  deploy/launchd/local.investment-assistant.go.daily.plist \
  deploy/launchd/local.investment-assistant.go.agent.plist \
  .agents/skills/push-ia-prod/SKILL.md
git commit -m "feat(deploy): adapt PM2 template, launchd agy env, and local prod skill for macOS"
```

---

### Task 2: 运维与部署文档同步更新

**Files:**
- Modify: `deploy/pm2/README.md`
- Modify: `deploy/README.md`
- Modify: `deploy/pm2/investment-assistant-go-daily.service`
- Modify: `deploy/pm2/pi-wrapper.sh`
- Modify: `README.md`
- Modify: `frontend/README.md`
- Modify: `docs/getting-started.md`
- Modify: `docs/roadmap.md`
- Modify: `docs/operations/go-agent.md`
- Modify: `docs/operations/go-daily.md`
- Modify: `docs/operations/migrations-and-backup.md`
- Modify: `docs/operations/v3-facts.md`
- Modify: `docs/operations/daily-run.md`
- Modify: `docs/operations/backtest.md`

**Interfaces:**
- Consumes: `docs/specs/2026-12-13-migrate-local-pm2-design.md` 与 Task 1 约定的环境变量及路径名。
- Produces: 仓库全部非归档文档对当前生产拓扑描述一致（本机 macOS 原生二进制 + PM2 + LaunchAgent 每日定时 + 本机 PostgreSQL 17 + `personal-vps` Nginx 反代）。

- [ ] **Step 1: 更新 `deploy/pm2/README.md`、`deploy/README.md` 与 Linux 备选脚本注释**

1. 改写 `deploy/pm2/README.md`：
   - 标题与架构图更新为「生产部署：本机 macOS 原生二进制 + PM2 + LaunchAgent 每日定时」，移除对 `gcp-vm` 现行生产的依赖描述；
   - 说明 `.local/pm2/ecosystem.local.cjs` 包装引用 `deploy/pm2/ecosystem.config.cjs` 的做法、`pm2-logrotate` 与 `pm2 startup launchd` + `pm2 save`、LaunchAgent `local.investment-assistant.go.daily.plist` 的渲染与加载命令、按服务代理注入（仅 `ia-agent`）与本机 macOS Keychain `agy` 说明；
   - 保留通用 Linux 宿主参考说明（`investment-assistant-go-daily.{service,timer}`、`pi-wrapper.sh` 作为 Linux 备选模板）。
2. 更新 `deploy/README.md`：更新当前生产方案（2026-12-13 迁回本机 macOS PM2 + LaunchAgent）与验证状态表。
3. 将 `deploy/pm2/investment-assistant-go-daily.service` 与 `deploy/pm2/pi-wrapper.sh` 顶部注释中的 `GCP VM` 改为通用 `Linux host`。

- [ ] **Step 2: 更新根目录与 `docs/` 运维文档**

逐一检查并更新以下文件中仍写“当前生产在 GCP VM / `100.123.74.78` / PostgreSQL 16”的段落，统一为本机 macOS + PM2 + LaunchAgent + PostgreSQL 17 + `personal-vps` Nginx（保留历史迁移事实记录如“2026-12-12 切至 Go 版”，不篡改 `docs/archive/`、`docs/specs/`、`docs/plans/`、`CHANGELOG.md`）：
- `README.md`
- `frontend/README.md`
- `docs/getting-started.md`
- `docs/roadmap.md`
- `docs/operations/go-agent.md`
- `docs/operations/go-daily.md`
- `docs/operations/migrations-and-backup.md`
- `docs/operations/v3-facts.md`
- `docs/operations/daily-run.md`
- `docs/operations/backtest.md`

- [ ] **Step 3: 校验非归档文件无残留 `gcp-vm` / `100.123.74.78` 现行生产引用**

Run:
```bash
cd .worktrees/2026-12-13-迁移本地PM2
grep -rn "gcp-vm\|GCP VM\|100\.123\.74\.78" \
  --exclude-dir=.git --exclude-dir=node_modules --exclude-dir=archive \
  --exclude-dir=specs --exclude-dir=plans --exclude=CHANGELOG.md . || true
```
Expected: 无输出（或仅剩明确标为历史迁移记录的单行注释，无任何现行生产指向 `gcp-vm`）。

- [ ] **Step 4: 提交 Task 2**

```bash
cd .worktrees/2026-12-13-迁移本地PM2
git add deploy/ README.md frontend/README.md docs/
git commit -m "docs(deploy): update production topology and runbooks for local macOS PM2"
```

---

### Task 3: 特性分支全量验证、审查与合并回 `main`

**Files:**
- Verify & merge branch `feature/2026-12-13-迁移本地PM2` into `main`
- Remove worktree `.worktrees/2026-12-13-迁移本地PM2` and merged branch

- [ ] **Step 1: 在 worktree 执行全套分级收尾验证**

先同步依赖（`bash backend/scripts/worktree-setup.sh` 仅如需前端 `node_modules`），再运行全套验证（使用本机 `55433` 一次性测试库，用完立即 `dropdb`）：

```bash
cd .worktrees/2026-12-13-迁移本地PM2
createdb -h 127.0.0.1 -p 55433 -U test migrate_local_pm2_check
(
  cd backend
  go vet ./...
  INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/migrate_local_pm2_check go test -count=1 ./...
  go test -tags fakescript -count=1 ./...
)
dropdb -h 127.0.0.1 -p 55433 -U test migrate_local_pm2_check
(cd frontend && npm test && npm run build)
```
Expected: 全部退出码 0，无任何 FAIL / warning 错误。

- [ ] **Step 2: 派一轮全量 code review 审查 `main..HEAD` diff**

对 `git diff main...HEAD` 做一轮独立审查（确认无密钥泄露、无遗漏的 `gcp-vm` 现行引用、`deploy/pm2/ecosystem.config.cjs` 与 `deploy/launchd/` 模板行为与 spec 完全一致）；若有问题在 worktree 修复并复测。

- [ ] **Step 3: 合并回 `main` 并清理 worktree 与特性分支**

```bash
cd /Users/chenjianrui/workspaces/investment-assistant
git merge --no-ff "feature/2026-12-13-迁移本地PM2" -m "Merge branch 'feature/2026-12-13-迁移本地PM2'"
git worktree remove ".worktrees/2026-12-13-迁移本地PM2"
git branch -d "feature/2026-12-13-迁移本地PM2"
git status -sb
```
Expected: 主仓库处于干净 `main` 分支，worktree 与特性分支已清理。

---

### Task 4: 数据回迁、本机 PM2 + LaunchAgent 上线与 Nginx 切流验收

**Files (local runtime & remote ops, not committed):**
- Create: `.local/backups/local-before-migrate-<ts>.dump`
- Create: `.local/backups/gcp-final-<ts>.dump`
- Create: `.local/pm2/ecosystem.local.cjs`
- Modify: `.env`（仅安全补入 `HERMES_DASHBOARD_USER`、`SERVER_PWD`）
- Install: `~/Library/LaunchAgents/local.investment-assistant.go.daily.plist`
- Modify (remote `personal-vps`): `/www/server/panel/vhost/nginx/investment.jianjustin.fun.conf`（备份后仅改第 75 行 `proxy_pass`）

- [ ] **Step 1: 迁移前检查 `gcp-vm` `pi.lock` 并备份本机旧库**

1. 检查 `gcp-vm` 的 `/var/lib/investment-assistant/pi.lock` 必须返回 `IDLE`（若 `BUSY` 则停止等待或向用户报告，绝不强杀）；
2. 在本机执行：
```bash
mkdir -p .local/backups
TS="$(date +%Y%m%d-%H%M%S)"
pg_dump -Fc -d investment_assistant -f ".local/backups/local-before-migrate-${TS}.dump"
shasum -a 256 ".local/backups/local-before-migrate-${TS}.dump"
pg_restore --list ".local/backups/local-before-migrate-${TS}.dump" | head -n 5
```
Expected: `pi.lock: IDLE`；本机备份生成、sha256 记录、`pg_restore --list` 正常输出目录。

- [ ] **Step 2: 冻结 `gcp-vm` 写入（防双活分叉）**

```bash
ssh -i ~/.ssh/gcp_server -o BatchMode=yes chenjianrui@100.123.74.78 '
set -euo pipefail
sudo systemctl disable --now investment-assistant-go-daily.timer
pm2 stop ia-gateway ia-scheduler ia-agent ia-portfolio ia-research ia-marketdata
pm2 status
systemctl is-active investment-assistant-go-daily.timer || true
'
```
Expected: 6 个 PM2 进程状态全部为 `stopped`，`investment-assistant-go-daily.timer` 为 `inactive` / `disabled`。

- [ ] **Step 3: 导出 `gcp-vm` 数据库并恢复到本机 PostgreSQL 17**

1. 记录 `gcp-vm` 关键表基准行数（`v3_runs`、`v3_chats`、`v3_chat_messages`、`v3_briefs`、`v3_settings`、`schema_migrations`），通过 SSH 管道导出自定义格式 dump 至本机 `.local/backups/gcp-final-${TS}.dump` 并校验：
```bash
ssh -i ~/.ssh/gcp_server -o BatchMode=yes chenjianrui@100.123.74.78 \
  'sudo -u postgres pg_dump -Fc investment_assistant' \
  > ".local/backups/gcp-final-${TS}.dump"
shasum -a 256 ".local/backups/gcp-final-${TS}.dump"
pg_restore --list ".local/backups/gcp-final-${TS}.dump" | head -n 5
```
2. 恢复到本机 PostgreSQL 17（使用 `--clean --if-exists --no-owner --no-privileges` 处理 PG 16 → PG 17 角色差异）：
```bash
pg_restore --clean --if-exists --no-owner --no-privileges \
  -d investment_assistant ".local/backups/gcp-final-${TS}.dump"
```
3. 核对本机 `psql -d investment_assistant` 的 6 张表行数与 `v3_settings`、`schema_migrations` 最新条目与 `gcp-vm` 完全一致（含 `runtime=agy`、`provider=antigravity`、`model=gemini-4-neon-high`）。

- [ ] **Step 4: 增量同步运行时目录并安全补齐本机 `.env`**

1. 增量同步 `briefs/`、`chats/`、`sec-monitor/`（不加 `--delete`，排除 `.agy/conversation_id` 与 `.pi/ia.env`，绝不同步 `config/local.json`、`pi.lock`、`logs/`、`home/`）：
```bash
RUNTIME="$HOME/Library/Application Support/investment-assistant"
mkdir -p "$RUNTIME/briefs" "$RUNTIME/chats" "$RUNTIME/sec-monitor" "$RUNTIME/logs"
rsync -az -e "ssh -i $HOME/.ssh/gcp_server -o BatchMode=yes" \
  chenjianrui@100.123.74.78:/var/lib/investment-assistant/briefs/ "$RUNTIME/briefs/"
rsync -az --exclude='.agy/conversation_id' --exclude='.pi/ia.env' \
  -e "ssh -i $HOME/.ssh/gcp_server -o BatchMode=yes" \
  chenjianrui@100.123.74.78:/var/lib/investment-assistant/chats/ "$RUNTIME/chats/"
rsync -az -e "ssh -i $HOME/.ssh/gcp_server -o BatchMode=yes" \
  chenjianrui@100.123.74.78:/var/lib/investment-assistant/sec-monitor/ "$RUNTIME/sec-monitor/"
```
2. 通过 SSH 管道安全补入本机 `.env` 缺失的 `HERMES_DASHBOARD_USER` 与 `SERVER_PWD`（绝不向终端打印值，保持 `.env` 权限 `600`，且确认 `.env` 中无任何 `*_proxy` 键及 `config/local.json` 仍保留 OneDrive 路径）。

- [ ] **Step 5: 主仓库原生编译、启动本机 PM2 6 服务并安装 LaunchAgent 每日定时**

1. 编译生产产物（严禁 `-tags fakescript`）：
```bash
cd /Users/chenjianrui/workspaces/investment-assistant
(cd backend && GOTOOLCHAIN=local go build -trimpath -o bin/ ./cmd/gateway ./cmd/marketdata ./cmd/research ./cmd/portfolio ./cmd/agent ./cmd/scheduler ./cmd/ia)
(cd frontend && npm ci && npm run build)
```
2. 创建 `.local/pm2/ecosystem.local.cjs`（注入本机 macOS 路径、`IA_BIND_HOST=100.93.79.113`、`IA_CONFIG_PATH=/Users/chenjianrui/workspaces/investment-assistant/config/local.json`、`IA_HOME=/Users/chenjianrui`、`IA_PI_BIN=/Users/chenjianrui/.local/bin/pi`、`IA_PI_DIR=/Users/chenjianrui/.pi-ia`、`IA_AGY_BIN=/Users/chenjianrui/.local/bin/agy`、`IA_AGY_HOME=/Users/chenjianrui`、`IA_AGENT_HTTP_PROXY=http://127.0.0.1:1082`、`IA_AGENT_HTTPS_PROXY=http://127.0.0.1:1082`、`IA_AGENT_NO_PROXY=127.0.0.1,localhost,::1`、`IA_PATH=/Users/chenjianrui/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin` 后 `require('../../deploy/pm2/ecosystem.config.cjs')`）。
3. 配置 `pm2-logrotate`（`max_size=20M`、`retain=14`、`compress=true`），启动 6 个服务，配置 `pm2 startup launchd` 并 `pm2 save`：
```bash
pm2 install pm2-logrotate
pm2 set pm2-logrotate:max_size 20M
pm2 set pm2-logrotate:retain 14
pm2 set pm2-logrotate:compress true
pm2 start .local/pm2/ecosystem.local.cjs
pm2 save
pm2 startup launchd -u chenjianrui --hp /Users/chenjianrui
```
（若 `pm2 startup launchd` 需执行其输出的 `sudo env PATH=...` 或 `launchctl` 命令，按提示执行完成后再 `pm2 save`。）
4. 渲染并安装每日任务 LaunchAgent：
```bash
deploy/render.sh --repo "$PWD" --home "$HOME"
cp .local/deploy/launchd/local.investment-assistant.go.daily.plist "$HOME/Library/LaunchAgents/"
launchctl bootout "gui/$(id -u)/local.investment-assistant.go.daily" 2>/dev/null || true
launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/local.investment-assistant.go.daily.plist"
```

- [ ] **Step 6: 本机内网自检**

```bash
# 1) 5 个领域服务 healthz
for p in 8791 8792 8793 8794 8795; do
  printf ":%s -> " "$p"
  curl -fsS --noproxy "*" "http://127.0.0.1:${p}/internal/healthz"
  echo
done
# 2) 4 个 DB 服务 dbid 一致
for p in 8791 8792 8793 8794; do
  printf ":%s -> " "$p"
  curl -fsS --noproxy "*" "http://127.0.0.1:${p}/internal/dbid" | tr -d "\n "
  echo
done
# 3) 监听地址无 0.0.0.0（gateway 仅监听 100.93.79.113:8787）
lsof -nP -iTCP -sTCP:LISTEN | grep -E "8787|879[1-5]"
# 4) Tailscale 直连 gateway /healthz
curl -fsS --noproxy "*" -o /dev/null -w "tailscale /healthz -> %{http_code}\n" http://100.93.79.113:8787/healthz
# 5) CLI 设置与 LaunchAgent 状态
INVESTMENT_ASSISTANT_RUNTIME_BASE="$HOME/Library/Application Support/investment-assistant" \
  INVESTMENT_ASSISTANT_AGY_BIN="$HOME/.local/bin/agy" \
  INVESTMENT_ASSISTANT_AGY_HOME="$HOME" \
  ./backend/bin/ia daily settings show
launchctl print "gui/$(id -u)/local.investment-assistant.go.daily" | head -n 25
```
Expected: 全部返回 200 / 一致指纹 / 无 `0.0.0.0` / `runtime: agy` / LaunchAgent 已装载。

- [ ] **Step 7: 切换 `personal-vps` Nginx 并执行公网全链路 + `agy` SSE 验收**

1. 在 `personal-vps` 备份并切换 `/www/server/panel/vhost/nginx/investment.jianjustin.fun.conf` 的 `proxy_pass`：
```bash
ssh -o BatchMode=yes personal-vps '
set -euo pipefail
CONF="/www/server/panel/vhost/nginx/investment.jianjustin.fun.conf"
sudo cp "$CONF" "${CONF}.bak-before-local-migrate"
sudo sed -i "s|proxy_pass http://100\.123\.74\.78:8787;|proxy_pass http://100.93.79.113:8787;|" "$CONF"
sudo grep -n "proxy_pass" "$CONF"
sudo /www/server/nginx/sbin/nginx -t
sudo /www/server/nginx/sbin/nginx -s reload
'
```
2. 公网只读验收（从本机 `.env` 安全读凭证，不打印）：
```bash
curl -sS -o /dev/null -w "https / (no auth, expect 401) -> %{http_code}\n" https://investment.jianjustin.fun/
AUTH_USER=$(grep -E '^HERMES_DASHBOARD_USER=' .env | cut -d= -f2- | tr -d '\r\n')
AUTH_PWD=$(grep -E '^SERVER_PWD=' .env | cut -d= -f2- | tr -d '\r\n')
for p in / /api/account /api/today /api/briefs/latest /api/plans /api/watchlist /api/runs /api/settings /api/chats; do
  code=$(printf 'user = "%s:%s"\n' "$AUTH_USER" "$AUTH_PWD" | curl -sS -K - -o /dev/null -w "%{http_code}" "https://investment.jianjustin.fun${p}")
  printf "https %-20s -> %s\n" "$p" "$code"
done
```
3. 端到端 `agy` 对话 SSE 验收：通过公网 HTTPS 创建一条临时对话并发送轻量只读问候（验证 `personal-vps` SSE 反代 → 本机 `ia-gateway` → `ia-agent` → `127.0.0.1:1082` 代理 → 本机 `agy` Keychain OAuth → `agent mcp` 全链路返回 `done` 事件），验收通过后删除该临时测试会话（及对应 `chats/<id>` 目录）保持账本整洁。

---

### Task 5: 彻底清理 `gcp-vm` 上本项目的全部服务、文件与数据库

> **安全闸门**：仅在 Task 4 全部步骤绿灯且本机 `.local/backups/gcp-final-*.dump` 存在并可读后执行。

**Targets on `gcp-vm` (strictly scoped to `investment-assistant`):**
- PM2 apps: `ia-marketdata`, `ia-research`, `ia-portfolio`, `ia-agent`, `ia-scheduler`, `ia-gateway`
- systemd units: `/etc/systemd/system/investment-assistant-go-daily.{service,timer}`, `/etc/systemd/system/investment-daily.{service,timer}`
- Directories & files: `/opt/investment-assistant-go`, `/opt/investment-assistant`, `/var/lib/investment-assistant`, `/etc/investment-assistant.env`
- Database: `investment_assistant`（先只读检查 `hermes_investment_assistant` 归属；如不确定保留不动并向用户汇报）
- **绝不触碰**：`/opt/windrose`、`windrose` 库、`finance` 库、系统级 PostgreSQL 服务、`/opt/pi-agent`、`/opt/pi-node`

- [ ] **Step 1: 再次核验本机备份完整与服务健康**

确认 `.local/backups/gcp-final-*.dump` 可通过 `pg_restore --list`，且本机 `pm2 status` 6 服务均为 `online`、公网 `https://investment.jianjustin.fun/api/today` 返回 `200`。

- [ ] **Step 2: 清理 `gcp-vm` PM2、systemd、文件与数据库**

```bash
ssh -i ~/.ssh/gcp_server -o BatchMode=yes chenjianrui@100.123.74.78 '
set -euo pipefail

# 1) 删除 PM2 中本项目的 6 个应用并保存
pm2 delete ia-marketdata ia-research ia-portfolio ia-agent ia-scheduler ia-gateway || true
pm2 save

# 2) 停用并移除本项目 systemd 定时器与服务单元（含旧版 investment-daily）
sudo systemctl disable --now investment-assistant-go-daily.timer investment-daily.timer 2>/dev/null || true
sudo rm -f \
  /etc/systemd/system/investment-assistant-go-daily.service \
  /etc/systemd/system/investment-assistant-go-daily.timer \
  /etc/systemd/system/investment-daily.service \
  /etc/systemd/system/investment-daily.timer
sudo systemctl daemon-reload

# 3) 删除本项目部署目录、运行目录与环境文件
sudo rm -rf /opt/investment-assistant-go /opt/investment-assistant /var/lib/investment-assistant
sudo rm -f /etc/investment-assistant.env

# 4) 断开残留连接并删除 investment_assistant 数据库
sudo -u postgres psql -v ON_ERROR_STOP=1 -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '\''investment_assistant'\'' AND pid <> pg_backend_pid();"
sudo -u postgres psql -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS investment_assistant;"
'
```

- [ ] **Step 3: 核验清理彻底且共存服务完好**

```bash
ssh -i ~/.ssh/gcp_server -o BatchMode=yes chenjianrui@100.123.74.78 '
echo "=== pm2 ==="
pm2 jlist | python3 -c "import sys,json; print([p[\"name\"] for p in json.load(sys.stdin)])"
echo "=== systemd ==="
systemctl list-unit-files "*invest*" --no-pager || true
echo "=== /opt ==="
ls -la /opt
echo "=== /var/lib/investment-assistant & /etc/investment-assistant.env ==="
ls -ld /var/lib/investment-assistant /etc/investment-assistant.env 2>&1 || true
echo "=== postgres dbs ==="
sudo -u postgres psql -Atc "SELECT datname FROM pg_database WHERE datistemplate = false ORDER BY datname;"
'
```
Expected: PM2 无 `ia-*`；systemd 无 `invest*` 单元；`/opt/investment-assistant*`、`/var/lib/investment-assistant`、`/etc/investment-assistant.env` 均不存在；`investment_assistant` 库已删除；`windrose`、`finance` 库与 `/opt/windrose` 完好无损。
