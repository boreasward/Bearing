# 生产部署：本机 macOS 原生二进制 + PM2 + LaunchAgent

当前线上生产架构（2026-12-13 从云端迁回本机）：**不使用 Docker**，也不依赖任何云厂商 VM。在主仓库（`main` 分支）本地编译 7 个原生 macOS Go 二进制与 React `frontend/dist`；6 个 Go 常驻服务由本机 **PM2** 托管，前端由 PM2 下的 `ia-gateway` 直接托管，每日 11:30 任务由 macOS **LaunchAgent**（`local.investment-assistant.go.daily.plist`）触发，数据库运行于本机 Homebrew PostgreSQL 17，对外经 Tailscale 内网（`100.93.79.113:8787`）由 `personal-vps` Nginx 提供 HTTPS 与无缓冲 SSE 反代。

```mermaid
flowchart LR
  B[浏览器 / 手机] -->|HTTPS| N["personal-vps Nginx<br/>proxy_buffering off"]
  N -->|Tailscale 100.93.79.113:8787| G["ia-gateway（本机 PM2）<br/>Basic Auth + frontend/dist"]
  G --> R["ia-research 127.0.0.1:8792"]
  G --> P["ia-portfolio 127.0.0.1:8793"]
  G --> A["ia-agent 127.0.0.1:8794<br/>HTTP/HTTPS_PROXY=127.0.0.1:1082"]
  R --> M["ia-marketdata 127.0.0.1:8791"]
  T["LaunchAgent<br/>Tue..Sat 11:30 CST"] --> D["ia daily run"]
  D --> R
  D --> P
  D --> A
  S["ia-scheduler 127.0.0.1:8795"] -.手动触发.-> D
  A --> AGY["~/.local/bin/agy（Keychain OAuth）<br/>或 ~/.local/bin/pi（~/.pi-ia）"]
  R & P & A & M & D --> DB[(本机 PostgreSQL 17)]
```

## 目录与模板

| 文件 | 用途 |
| --- | --- |
| `ecosystem.config.cjs` | PM2 6 服务编排模板（脱敏，不含密钥；`interpreter: 'none'` 直接跑二进制；全部路径、监听地址与 `ia-agent` 代理均可通过 `IA_*` 环境变量覆盖） |
| `../launchd/local.investment-assistant.go.daily.plist` | **本机生产每日任务模板**：周二至周六 11:30 `Asia/Shanghai` 触发 `backend/bin/ia daily run` |
| `pi-wrapper.sh` | Linux 宿主机备选 Pi 包装脚本（给 Pi 注入 `/opt/pi-node/current/bin` 到 `PATH`） |
| `investment-assistant-go-daily.service` / `.timer` | Linux 宿主机备选系统级 systemd 每日任务模板 |

## 关键约定

- **前端托管方式**：前端使用 `HashRouter`，由 PM2 下的 `ia-gateway` 通过 `IA_STATIC_DIR=<APP_DIR>/frontend/dist` 直接托管 `/` 与 `/assets/*`，与 `/api/*` 共用同一层 HTTP Basic Auth（`HERMES_DASHBOARD_USER` / `SERVER_PWD`）与无缓冲全双工 SSE 转发，无需额外前端代理进程。
- **构建红线**：本地编译固定使用 `GOTOOLCHAIN=local go build -trimpath -o bin/ ./cmd/...`（**严禁带** `-tags fakescript`）。主仓库长期保持干净的 `main` 分支，日常新特性与改动统一在 `.worktrees/` 隔离开发。
- **密钥、配置与代理隔离**：
  - 密钥、数据库连接串、Webhook 与页面密码仅存于主仓库 `.env`（权限 `600`，不入库）；本机 `config/local.json` 指向 OneDrive 笔记库路径，不入库。
  - **`.env` 中不得写入任何 `*_proxy` 变量**：仅通过本机 PM2 包装配置（`.local/pm2/ecosystem.config.cjs`，已加入 `.gitignore`）向 `ia-agent` 注入 `IA_AGENT_HTTP_PROXY` / `IA_AGENT_HTTPS_PROXY`（如 `http://127.0.0.1:1082`）与 `IA_AGENT_NO_PROXY=127.0.0.1,localhost,::1`；其余 5 个服务与 LaunchAgent 每日任务均不设代理变量（macOS 下由 `scutil --proxy` 自动处理采集与 Discord 推送）。
- **共享运行时目录与 `pi.lock`**：全部 6 个 PM2 服务与每日任务 LaunchAgent 必须使用同一个 `INVESTMENT_ASSISTANT_RUNTIME_BASE`（本机为 `$HOME/Library/Application Support/investment-assistant`），保证 `pi.lock`、`briefs/`、`chats/` 与 `logs/` 统一落盘。
- **`ia-agent` 优雅退出与双运行时**：`ecosystem.config.cjs` 对 `ia-agent` 显式配置 `kill_timeout: 150000` 与 `treekill: false`，避免 PM2 重启时连带强杀正在写 `v3_tool_calls` 的 `agent mcp` 子进程（最长等待 2 分钟 `drainGrace`）。本机同时支持 `agy`（`IA_AGY_BIN=$HOME/.local/bin/agy`、`IA_AGY_HOME=$HOME`、`IA_HOME=$HOME`，直接复用 macOS Keychain OAuth）与 `pi`（`IA_PI_BIN=$HOME/.local/bin/pi`、`IA_PI_DIR=$HOME/.pi-ia`）。
- **端口与网络隔离**：5 个领域服务仅监听 `127.0.0.1:8791–8795`；`ia-gateway` 仅监听本机 Tailscale 内网地址（`IA_BIND_HOST=100.93.79.113`、`HERMES_DASHBOARD_ALLOW_PUBLIC=1`、`IA_SERVER_PORT=8787`），`0.0.0.0` 无暴露。
- **笔记本休眠边界**：本机合盖休眠期间公网反代与 11:30 定时器会暂停；唤醒后 Tailscale 自动恢复，`launchd` 会按 macOS 机制补跑休眠期间错过的定时任务。

## 首次部署与日常发布

- **日常发布**：使用项目内 skill `.agents/skills/push-ia-prod/SKILL.md`（检查 `pi.lock` → 本机编译 Go 与前端 → 按需迁移 → 重启本机 PM2 6 服务 → 本机与公网 HTTPS 全链路验收）。
- **本机 PM2 包装配置（`.local/pm2/ecosystem.config.cjs`，不入库）**：在其中设置本机路径与 `IA_*` 环境变量后 `module.exports = require("../../deploy/pm2/ecosystem.config.cjs");`。
- **登录自启与日志轮转**（在本机执行一次）：

  ```bash
  # 安装 pm2-logrotate（单文件 20M、保留 14 份并压缩）
  pm2 install pm2-logrotate
  pm2 set pm2-logrotate:max_size 20M
  pm2 set pm2-logrotate:retain 14
  pm2 set pm2-logrotate:compress true

  # 启动 6 个常驻服务并注册 macOS launchd 开机自启
  pm2 start .local/pm2/ecosystem.config.cjs
  pm2 save
  pm2 startup launchd -u <user> --hp "$HOME"
  # 若输出要求执行补全命令，执行后再 pm2 save
  ```

- **每日定时任务（macOS LaunchAgent）**：

  ```bash
  deploy/render.sh --repo "$PWD" --home "$HOME"
  cp .local/deploy/launchd/local.investment-assistant.go.daily.plist "$HOME/Library/LaunchAgents/"
  launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/local.investment-assistant.go.daily.plist"
  ```

## 运维与回滚

```bash
# 查看进程与日志
pm2 status
pm2 logs ia-agent --lines 100
tail -n 100 "$HOME/Library/Application Support/investment-assistant/logs/go-daily.stderr.log"

# 核对健康与库指纹
for p in 8791 8792 8793 8794 8795; do curl -fsS --noproxy "*" "http://127.0.0.1:$p/internal/healthz"; echo " :$p"; done
for p in 8791 8792 8793 8794; do curl -fsS --noproxy "*" "http://127.0.0.1:$p/internal/dbid"; echo " :$p"; done

# 只读检查 CLI 与每日定时器
INVESTMENT_ASSISTANT_RUNTIME_BASE="$HOME/Library/Application Support/investment-assistant" \
  INVESTMENT_ASSISTANT_AGY_BIN="$HOME/.local/bin/agy" \
  INVESTMENT_ASSISTANT_AGY_HOME="$HOME" \
  ./backend/bin/ia daily settings show
launchctl print "gui/$(id -u)/local.investment-assistant.go.daily" | head -n 20
```

**回滚**：在主仓库检出上一稳定提交（或 `git revert`），重新本地编译 `backend/bin/` 与 `frontend/dist`，执行 `pm2 restart ia-marketdata ia-research ia-portfolio ia-agent ia-scheduler ia-gateway`。
