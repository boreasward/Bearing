# 将投资助手从 GCP VM 迁回本机 macOS（PM2 + LaunchAgent）设计文档

> 日期：2026-12-13  
> 状态：已批准  
> 范围：生产运行架构回迁（部署模板、数据迁移、公网反代切换、本地发布流程、文档与 GCP VM 清理）；不改动业务逻辑与数据库 schema。

---

## 1. 意图与背景

2026-12-12 起，`investment-assistant`（Go + React v4）生产环境运行在 Google Cloud VM（`gcp-vm`，Tailscale `100.123.74.78`）上，通过 `personal-vps`（`100.87.237.118`）的 Nginx 对外提供 `https://investment.jianjustin.fun`。将核心服务与数据库托管在 GCP VM 会引入长期的云厂商绑定、跨机交叉编译运维负担以及云端凭证维护成本。

本次迁移将全部应用服务、数据库、运行时文件与每日定时任务迁回本机 macOS（`macbook-air`，Tailscale `100.93.79.113`），仅保留 `personal-vps` 作为无状态 HTTPS/SSE 反代入口，并在全链路验收通过后彻底停用并清空 `gcp-vm` 上本项目的服务、文件与数据库。

---

## 2. 目标、非目标与反目标

### 目标

1. **零数据丢失回迁**：将 `gcp-vm` PostgreSQL 16 的 `investment_assistant` 数据库全量回迁至本机 PostgreSQL 17（涵盖昨晚在 `gcp-vm` 上新增的对话记录、消息、工具审计与 `v3_settings` 的 `agy` 配置），并将 `/var/lib/investment-assistant/{briefs,chats,sec-monitor}` 增量同步回 `~/Library/Application Support/investment-assistant/`。
2. **本机 PM2 托管 6 个常驻 Go 服务**：以本地编译的 Darwin arm64 原生二进制（严禁带 `-tags fakescript`）运行 `ia-marketdata`、`ia-research`、`ia-portfolio`、`ia-agent`、`ia-scheduler`、`ia-gateway`，配置 `pm2-logrotate` 日志轮转及 `pm2 startup launchd` + `pm2 save` 登录自启。
3. **macOS LaunchAgent 定时每日任务**：渲染并加载 `local.investment-assistant.go.daily.plist` 至 `~/Library/LaunchAgents/`，在周二至周六 11:30 `Asia/Shanghai` 触发 `backend/bin/ia daily run`，与 PM2 服务共享同一 `INVESTMENT_ASSISTANT_RUNTIME_BASE`（`~/Library/Application Support/investment-assistant`）确保 `pi.lock` 互斥。
4. **公网 HTTPS/SSE 入口平滑切换**：`ia-gateway` 绑定本机 Tailscale IP（`100.93.79.113:8787`，`HERMES_DASHBOARD_ALLOW_PUBLIC=1`，不暴露 `0.0.0.0`），复用原 Basic Auth 账号密码，将 `personal-vps` Nginx `proxy_pass` 从 `100.123.74.78:8787` 切至 `100.93.79.113:8787`。
5. **双运行时与按服务代理**：`ia-agent` 同时支持本机 `agy`（默认沿用库中当前设置 `agy` / `antigravity` / `gemini-4-neon-high`，复用已登录的 macOS Keychain 凭证）与 `pi`（`~/.pi-ia`）；仅向 `ia-agent` 注入代理（`HTTP_PROXY` / `HTTPS_PROXY=http://127.0.0.1:1082`，`NO_PROXY=127.0.0.1,localhost,::1`），其余 5 个服务、每日任务与 `.env` 保持无代理变量（由 macOS `scutil --proxy` 按既定规则处理外网采集与 Discord 推送）。
6. **仓库资产同步更新**：更新 `deploy/pm2/`、`deploy/launchd/`、`deploy/README.md`、`.agents/skills/`（将生产发布 skill 更新为本机编译与 PM2 重载流程）及 `docs/operations/` 中的生产拓扑描述。
7. **彻底清理 `gcp-vm` 本项目痕迹**：仅在本机 + 公网全链路验收全部通过、且本机与云端数据库双备份已校验留存后，彻底停用并清空 `gcp-vm` 上本项目的 PM2 应用、systemd 定时任务、运行目录、部署目录、环境文件与 `investment_assistant` 数据库。

### 非目标

- 不修改任何 Go 业务代码、前端 UI 行为或 PostgreSQL schema（仍为迁移 `001`–`041`）。
- 不调整 `personal-vps` 的域名、SSL 证书、`sse.conf` 或其他站点。
- 不触碰 `gcp-vm` 上与本项目无关的服务或数据库（如 `/opt/windrose`、`windrose` 库、`finance` 库、系统级 PostgreSQL 服务本身、以及可能被其他工具使用的 `/opt/pi-agent` 与 `/opt/pi-node`）。
- 不引入 Docker 或本机独立反向代理（Nginx/Caddy）。

### 反目标（绝对不可发生）

- **禁止双活定时任务**：切回本机前必须先冻结 `gcp-vm` 服务与定时器，避免两台机器同时跑 11:30 每日任务导致 Discord 重复推送和数据分叉。
- **禁止覆盖本机 `config/local.json`**：本机 `config/local.json` 指向 OneDrive 笔记库路径（`filings.output_dir`、`sec_monitor.watchlist_path` 等），不可用 `gcp-vm` 的 `/var/lib/investment-assistant/config/local.json` 覆盖。
- **禁止泄露密钥**：任何密码、API Key、Webhook URL、`SERVER_PWD` 均不得写入 Git、文档或打印至终端日志。
- **禁止未验收先删云端**：在公网 HTTPS 全只读接口 + `agy` 对话 SSE 实测通过、且本地 `.local/backups/` 留有 `gcp-vm` 与本机迁移前两份经 `pg_restore --list` 校验的 dump 之前，不得执行 `gcp-vm` 破坏性清理。
- **禁止向 `.env` 写入 `*_proxy`**：代理仅注入 `ia-agent` 的 PM2 进程环境，避免污染其余服务与每日任务。

---

## 3. 架构方案对比与选型

本次围绕本机 macOS 托管方式评估了三种方案（均使用本机 PostgreSQL 17、`~/Library/Application Support/investment-assistant` 运行目录以及 `personal-vps` Nginx → Tailscale `100.93.79.113:8787` 链路）：

| 方案 | 做法 | 优点 | 权衡 |
| --- | --- | --- | --- |
| **A. 全 LaunchAgent + 主仓库就地运行** | 7 个 LaunchAgent 托管 6 个常驻服务与 1 个每日任务 | 原生 macOS 机制、无 Node/PM2 守护进程开销、与本机其他 `local.*` 服务一致 | 查看日志/重启需用 `launchctl` + `tail`，与此前 PM2 操作手感不同 |
| **B. 全 LaunchAgent + 独立本地运行目录** | 7 个 LaunchAgent，将产物 rsync 到 `~/.local/opt/investment-assistant` | 主仓库临时切分支不影响线上进程 | 多一层本地同步和 `.env` 维护；已有 `.worktrees/` 隔离开发约定时收益有限 |
| **C. 本机 PM2 + LaunchAgent 每日定时（已选定）** | 6 个常驻 Go 服务由本机 PM2 托管（`pm2 startup launchd` + `pm2 save`），周二至周六 11:30 每日任务由 LaunchAgent 触发，二进制就地运行于主仓库 `main` | 保留与此前 GCP VM 完全一致的 `pm2 status` / `pm2 logs` / `pm2 restart` 运维体验；复用 `ecosystem.config.cjs` 模板与 `kill_timeout: 150000` / `treekill: false` 优雅退出机制；每日定时沿用 macOS 原生 `StartCalendarInterval` 兼容唤醒补跑 | 需同时维护 PM2（常驻）与 LaunchAgent（每日定时）两套配置，常驻一层轻量 PM2 Node 守护进程 |

**选定方案**：方案 C（**本机 PM2 + LaunchAgent 每日定时**），按用户决策实施。

---

## 4. 目标架构与关键设计决策

### 4.1 拓扑图

```mermaid
flowchart LR
  B[浏览器 / 手机] -->|HTTPS| N["personal-vps Nginx<br/>investment.jianjustin.fun<br/>proxy_buffering off"]
  N -->|Tailscale 100.93.79.113:8787| G["ia-gateway（本机 PM2）<br/>Basic Auth + frontend/dist"]
  G --> R["ia-research 127.0.0.1:8792"]
  G --> P["ia-portfolio 127.0.0.1:8793"]
  G --> A["ia-agent 127.0.0.1:8794<br/>HTTP/HTTPS_PROXY=127.0.0.1:1082"]
  R --> M["ia-marketdata 127.0.0.1:8791"]
  T["LaunchAgent<br/>local.investment-assistant.go.daily<br/>Tue..Sat 11:30 CST"] --> D["ia daily run"]
  D --> R
  D --> P
  D --> A
  S["ia-scheduler 127.0.0.1:8795"] -.手动触发.-> D
  A --> AGY["~/.local/bin/agy（Keychain OAuth）<br/>或 ~/.local/bin/pi（~/.pi-ia）"]
  R & P & A & M & D --> DB[(本机 PostgreSQL 17<br/>127.0.0.1:5432/investment_assistant)]
```

### 4.2 路径、环境变量与代理设计

- **主仓库运行目录（`APP_DIR`）**：`/Users/chenjianrui/workspaces/investment-assistant`（遵循 `AGENTS.md` `.worktrees/` 隔离开发规范，主仓库长期保持干净的 `main` 分支，编译产物在 `backend/bin/` 与 `frontend/dist/`）。
- **运行时目录（`RUNTIME_BASE`）**：`/Users/chenjianrui/Library/Application Support/investment-assistant`（包含 `pi.lock`、`briefs/`、`chats/`、`logs/`、`sec-monitor/`；PM2 6 服务与 LaunchAgent 每日任务必须完全一致）。
- **配置文件（`INVESTMENT_ASSISTANT_CONFIG`）**：`${APP_DIR}/config/local.json`（保留本机 OneDrive 笔记库路径，不被覆盖）。
- **本机 `.env` 补齐**：保留本机现有的 `INVESTMENT_ASSISTANT_DATABASE_URL`、`SEC_USER_AGENT`、`FILINGS_REPORT_DIR`、`INVESTMENT_ASSISTANT_CONFIG`、`SCHEDULER_ENABLED`、`INVESTMENT_ASSISTANT_RUNTIME_BASE`、Discord Webhook/Bot Token、`FRED_API_KEY`、`WORKBENCH_AGENT_PROVIDER`；从 `gcp-vm:/etc/investment-assistant.env` 通过管道安全补入缺失的 `HERMES_DASHBOARD_USER` 与 `SERVER_PWD`（不打印明文，文件权限维持 `600`），并确认 `.env` 中不含任何 `*_proxy` 变量。
- **PM2 编排模板（`deploy/pm2/ecosystem.config.cjs`）**：
  - 将模板升级为**默认面向本机 macOS 生产、同时保持全环境变量可覆盖**（`IA_APP_DIR`、`IA_RUNTIME_BASE`、`IA_CONFIG_PATH`、`IA_BIND_HOST`、`IA_SERVER_PORT`、`IA_PI_BIN`、`IA_PI_DIR`、`IA_AGY_BIN`、`IA_AGY_HOME`、`IA_AGENT_HTTP_PROXY`、`IA_AGENT_HTTPS_PROXY`、`IA_AGENT_NO_PROXY`、`IA_PATH`），并采用通用脱敏默认值（不含任何个人绝对路径硬编码或密钥）。
  - 本机加载一份位于 `.local/pm2/ecosystem.local.cjs`（已由 `.local/` 加入 `.gitignore`）或通过本机包装配置传入实际本机路径与参数：
    - `IA_APP_DIR=/Users/chenjianrui/workspaces/investment-assistant`
    - `IA_RUNTIME_BASE=/Users/chenjianrui/Library/Application Support/investment-assistant`
    - `IA_CONFIG_PATH=/Users/chenjianrui/workspaces/investment-assistant/config/local.json`
    - `IA_BIND_HOST=100.93.79.113`、`IA_SERVER_PORT=8787`（模板据此自动设 `HERMES_DASHBOARD_ALLOW_PUBLIC=1`）
    - `IA_PI_BIN=/Users/chenjianrui/.local/bin/pi`、`IA_PI_DIR=/Users/chenjianrui/.pi-ia`
    - `IA_AGY_BIN=/Users/chenjianrui/.local/bin/agy`、`IA_AGY_HOME=/Users/chenjianrui`
    - `IA_AGENT_HTTP_PROXY=http://127.0.0.1:1082`、`IA_AGENT_HTTPS_PROXY=http://127.0.0.1:1082`、`IA_AGENT_NO_PROXY=127.0.0.1,localhost,::1`
    - `ia-agent` 保留 `kill_timeout: 150000`、`treekill: false`，并将 `HOME` 保持为 `/Users/chenjianrui`（或设置 `INVESTMENT_ASSISTANT_AGY_HOME=/Users/chenjianrui` 同时确保 `HOME` 不阻断 macOS Keychain 读取——在 macOS 下 `HOME=/Users/chenjianrui` 且 `INVESTMENT_ASSISTANT_AGY_HOME=/Users/chenjianrui` 最稳妥，而 `PI_CODING_AGENT_DIR` 与 `INVESTMENT_ASSISTANT_PI_DIR` 仍隔离在 `/Users/chenjianrui/.pi-ia`）。
    - `PATH` 包含 `/Users/chenjianrui/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin`。
- **LaunchAgent 每日定时任务（`deploy/launchd/local.investment-assistant.go.daily.plist`）**：
  - 在现有模板基础上补充 `INVESTMENT_ASSISTANT_AGY_BIN`（`__HOME__/.local/bin/agy`）与 `INVESTMENT_ASSISTANT_AGY_HOME`（`__HOME__`），并由 `deploy/render.sh` 渲染至 `.local/deploy/launchd/local.investment-assistant.go.daily.plist`（过 `plutil -lint`），再复制到 `~/Library/LaunchAgents/` 并用 `launchctl bootstrap gui/$(id -u)` 加载。
  - 注意：`daily.plist` **不注入代理变量**（与 `deploy/README.md` 与 `docs/operations/go-daily.md` 规则一致；`ia daily run` 调 `ia-agent` 时由 `ia-agent` 自身带代理执行 `agy`/`pi`）。
- **PM2 自启与日志轮转**：
  - 安装并配置 `pm2-logrotate`（`max_size=20M`、`retain=14`、`compress=true`）；
  - 执行 `pm2 startup launchd` 注册登录自启 LaunchAgent，启动 6 服务后执行 `pm2 save`。
  - **已确认的本机约束**：`macbook-air` 为笔记本电脑，合盖休眠时公网访问与定时器会暂停；唤醒后 Tailscale 恢复联通，`launchd` 会按 macOS 机制补跑休眠期间错过的定时任务。

### 4.3 数据迁移与切流顺序（防分叉与可回滚）

严格按以下不可颠倒的顺序执行：

1. **阶段 1 — 准备与双备份**：
   - 确认 `gcp-vm` 上 `pi.lock` 处于 `IDLE`（若 `BUSY` 则等待或向用户确认，绝不强杀正在执行的对话/简报）。
   - 在本机对当前本机旧库 `investment_assistant` 做安全备份：`pg_dump -Fc` 至 `.local/backups/local-before-migrate-<ts>.dump`，记录 sha256 并 `pg_restore --list` 验可用。
2. **阶段 2 — 冻结 `gcp-vm` 写入**：
   - 在 `gcp-vm` 停止 6 个 PM2 服务（`pm2 stop ia-gateway ia-scheduler ia-agent ia-portfolio ia-research ia-marketdata`）并停止/禁用每日定时器（`sudo systemctl disable --now investment-assistant-go-daily.timer`）。此时 `gcp-vm` 数据完全静止，不会与本机发生双写分叉，但文件与库仍完整保留作为切流期间的安全回滚点。
3. **阶段 3 — 导出与回迁数据**：
   - 使用本机 `pg_dump`（17.10，兼容导出 PG 16）或经 SSH 在 `gcp-vm` 用 `sudo -u postgres pg_dump -Fc investment_assistant` 导出至本机 `.local/backups/gcp-final-<ts>.dump`，校验 sha256 与 `pg_restore --list`。
   - 对本机 PostgreSQL 17 `investment_assistant` 执行恢复：`pg_restore --clean --if-exists --no-owner --no-privileges -d investment_assistant .local/backups/gcp-final-<ts>.dump`（因 `gcp-vm` 角色与本机 `chenjianrui` 角色不同，加 `--no-owner --no-privileges` 避免权限报错），随后核对关键表行数（`v3_runs`、`v3_chats`、`v3_chat_messages`、`v3_briefs`、`v3_settings`、`schema_migrations`）与 `gcp-vm` 完全一致。
   - 同步运行时目录：用 `rsync` 将 `gcp-vm:/var/lib/investment-assistant/briefs/`、`chats/`、`sec-monitor/` 增量同步至本机 `~/Library/Application Support/investment-assistant/`：
     - **不加 `--delete`**，避免误删本机已有历史文件；
     - **排除** `.agy/conversation_id` 与 `.pi/ia.env`（`gcp-vm` 侧创建的 `agy` `conversation_id` 对应远端 `~/.gemini/antigravity-cli/`，本机不存在；排除后页面仍可通过 DB 完整查看全部历史消息，且续聊时会干净开启本地新会话而不会因找不到远端 ID 报错）；
     - **绝不**同步 `gcp-vm` 的 `config/local.json`、`pi.lock`、`logs/`、`home/`。
   - 补齐本机 `.env` 中的 `HERMES_DASHBOARD_USER` 与 `SERVER_PWD`（经 SSH 管道写入，不打印明文）。
4. **阶段 4 — 合并代码、本地编译并启动本机服务**：
   - 将本特性分支（模板、skill、文档更新）验收合并回 `main` 后，在主仓库 `/Users/chenjianrui/workspaces/investment-assistant` 编译 7 个原生 Darwin Go 二进制（`cd backend && go build -trimpath -o bin/ ./cmd/...`，严禁 `-tags fakescript`）与前端 `frontend/dist`。
   - 启动本机 PM2 6 服务（配置 `pm2-logrotate`、`pm2 startup launchd`、`pm2 save`），加载 `local.investment-assistant.go.daily.plist` 至 `~/Library/LaunchAgents/`。
   - 本机内网自检：5 个领域服务 `127.0.0.1:8791–8795/internal/healthz`、4 个 DB 服务 `/internal/dbid` 一致、端口监听无 `0.0.0.0`（`gateway` 仅监听 `100.93.79.113:8787`）、`ia daily settings show` 返回 `agy`/`antigravity`/`gemini-4-neon-high`。
5. **阶段 5 — 切换 `personal-vps` Nginx 与全链路验收**：
   - 备份 `/www/server/panel/vhost/nginx/investment.jianjustin.fun.conf` 后，将第 75 行 `proxy_pass http://100.123.74.78:8787;` 改为 `proxy_pass http://100.93.79.113:8787;`，执行 `/www/server/nginx/sbin/nginx -t` 并 reload。
   - 公网全链路验收：
     - 无鉴权访问 `https://investment.jianjustin.fun/` 返回 `401`；
     - 带 Basic Auth 访问 `/` 及全部只读 API（`/api/account`、`/api/today`、`/api/briefs/latest`、`/api/plans`、`/api/watchlist`、`/api/runs`、`/api/settings`、`/api/chats`）均返回 `200`；
     - 实测一次真实 `agy` 对话（或 `POST /api/chats` + SSE 问候测试后清理测试会话，或直接通过只读设置检查 + 实测端到端对话链路），确认本机 Keychain OAuth + `127.0.0.1:1082` 代理 + `agent mcp` 均畅通无误；
     - 验证 `launchctl print gui/$(id -u)/local.investment-assistant.go.daily` 正常装载。
6. **阶段 6 — 彻底清理 `gcp-vm` 本项目资源（不可逆，仅在阶段 5 全部通过后执行）**：
   - 再次确认本机 `.local/backups/gcp-final-<ts>.dump` 存在且可用；
   - 删除 `gcp-vm` 上 6 个 PM2 应用（`pm2 delete ia-marketdata ia-research ia-portfolio ia-agent ia-scheduler ia-gateway && pm2 save`）；
   - 停用并删除 `/etc/systemd/system/investment-assistant-go-daily.{service,timer}` 与遗留的 `/etc/systemd/system/investment-daily.{service,timer}`，执行 `sudo systemctl daemon-reload`；
   - 删除 `/opt/investment-assistant-go`、旧版遗留 `/opt/investment-assistant`、`/var/lib/investment-assistant` 与 `/etc/investment-assistant.env`；
   - 在 PostgreSQL 中先断开对 `investment_assistant` 的残留连接，再 `DROP DATABASE investment_assistant;`；
   - 核查清理结果：`pm2 list` 中无 `ia-*`、`systemctl list-unit-files "*invest*"` 为空、`psql` 中无 `investment_assistant`，且 `windrose` 与 `finance` 数据库及 `/opt/windrose` 完好无损。

### 4.4 仓库文件与文档更新清单

- `deploy/pm2/ecosystem.config.cjs`：扩展环境变量可配置项（`IA_CONFIG_PATH`、`IA_PI_BIN`、`IA_AGENT_HTTP_PROXY`、`IA_AGENT_HTTPS_PROXY`、`IA_AGENT_NO_PROXY`、`IA_PATH`、`IA_HOME`），兼容本机 macOS 生产与通用 Linux 主机。
- `deploy/pm2/README.md`：更新为本机 macOS（PM2 + LaunchAgent 每日定时）为主生产方案，移除对 GCP VM 的现行生产绑定描述。
- `deploy/launchd/local.investment-assistant.go.daily.plist`：补齐 `INVESTMENT_ASSISTANT_AGY_BIN` 与 `INVESTMENT_ASSISTANT_AGY_HOME` 占位符。
- `deploy/README.md`：同步最新生产拓扑与验证状态（2026-12-13）。
- `.agents/skills/push-ia-prod/SKILL.md`：更新为本机发布 skill（检查本机 `pi.lock` → 本机编译 Go 二进制与 `frontend/dist` → 按需迁移 → `pm2 restart` 6 服务 → 全链路本机与公网 HTTPS 验收），不再交叉编译或 `rsync` 至 `gcp-vm`。
- `docs/operations/go-agent.md`、`docs/operations/go-daily.md`、`docs/operations/migrations-and-backup.md`、`docs/operations/v3-facts.md`、`docs/README.md`、`README.md`：更新文中仍写“当前生产运行在 GCP VM”的运维说明与命令。

---

## 5. 留给实施阶段决定的细节

以下细节可在实施计划与执行中按现场情况决定，不影响整体方案：

- `gcp-vm` 上的另一个旧库 `hermes_investment_assistant` 是否一并清理（实施前先只读查看其最后修改时间与表结构，若是旧版遗留且无其他服务引用则向用户确认后再决定，默认不动避免误删未知数据）。
- 本机 PM2 启动参数的固化方式（使用 `.local/pm2/ecosystem.local.cjs` 引用 `deploy/pm2/ecosystem.config.cjs`，避免每次手动传一长串环境变量）。
- 验证 `agy` 对话链路时的测试方式（新建临时会话跑一轮轻量工具调用后删除测试数据，或复用只读校验 + 单轮无写操作对话）。
