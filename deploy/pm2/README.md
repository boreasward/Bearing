# 生产部署：GCP VM 原生二进制 + PM2

当前线上生产架构（2026-12-12 上线）：**不使用 Docker**，在开发机交叉编译 7 个 Linux amd64 静态 Go 二进制与 React `frontend/dist`，仅同步运行产物至 Google Cloud VM（`gcp-vm`，不存放源码）；6 个 Go 常驻服务由 PM2 托管，前端由 PM2 下的 `ia-gateway` 直接托管，每日任务由宿主机系统级 `systemd` 定时器执行，对外经 Tailscale 内网由 `personal-vps` Nginx 提供 HTTPS 与无缓冲 SSE 反代。

```mermaid
flowchart LR
  B[浏览器] -->|HTTPS| N["personal-vps Nginx<br/>proxy_buffering off"]
  N -->|Tailscale :8787| G["ia-gateway（PM2）<br/>Basic Auth + frontend/dist"]
  G --> R["ia-research 127.0.0.1:8792"]
  G --> P["ia-portfolio 127.0.0.1:8793"]
  G --> A["ia-agent 127.0.0.1:8794"]
  R --> M["ia-marketdata 127.0.0.1:8791"]
  T["systemd timer<br/>Tue..Sat 11:30 CST"] --> D["ia daily run"]
  D --> R
  D --> P
  D --> A
  S["ia-scheduler 127.0.0.1:8795"] -.手动触发.-> D
  A --> AGY["agy（Antigravity CLI）或 bin/pi"]
  R & P & A & M & D --> DB[(PostgreSQL 16)]
```

## 目录与模板

| 文件 | 用途 |
| --- | --- |
| `ecosystem.config.cjs` | PM2 6 服务编排模板（脱敏，不含密钥；`interpreter: 'none'` 直接跑二进制） |
| `pi-wrapper.sh` | 宿主机 Pi 包装脚本（给 Pi 注入 `/opt/pi-node/current/bin` 到 `PATH`） |
| `investment-assistant-go-daily.service` | 系统级每日任务单元模板（`ExecStart=.../backend/bin/ia daily run`） |
| `investment-assistant-go-daily.timer` | 周二至周六 11:30 `Asia/Shanghai` 定时器模板 |

## 关键约定

- **前端托管方式**：前端使用 `HashRouter`，由 PM2 下的 `ia-gateway` 通过 `IA_STATIC_DIR=<APP_DIR>/frontend/dist` 直接托管 `/` 与 `/assets/*`，与 `/api/*` 共用同一层 HTTP Basic Auth（`HERMES_DASHBOARD_USER` / `SERVER_PWD`）与无缓冲全双工 SSE 转发，无需额外前端代理进程。
- **不存源码、不带测试标记**：构建命令固定 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath`（**不带** `-tags fakescript`）。远端运行目录（`/opt/investment-assistant-go`）仅包含 `backend/bin/`、`backend/migrations/`、`frontend/dist/`、`agent/{playbook.md,instructions.md}`、`docs/knowledge/`、`config/`（不含 `local.json`），以及远端本地维护的 `.env` 软链、`bin/pi` 与 `ecosystem.config.cjs`。
- **密钥与环境**：所有密钥、数据库连接串、Webhook 与页面密码仅存于远端 `/etc/investment-assistant.env`（权限 `600`），通过 `APP_DIR/.env` 软链供各服务按 `cwd` 自动加载。美西 GCP VM 直连外网，环境文件中**不得残留**任何 `*_proxy` 或 `NODE_USE_ENV_PROXY` 变量。
- **共享运行时目录与 `pi.lock`**：全部 6 个 PM2 服务与 `investment-assistant-go-daily.service` 必须使用同一个 `INVESTMENT_ASSISTANT_RUNTIME_BASE`（线上为 `/var/lib/investment-assistant`），保证 `pi.lock`、`briefs/`、`chats/` 与 `logs/` 统一落盘。
- **`ia-agent` 优雅退出与运行时**：`ecosystem.config.cjs` 对 `ia-agent` 显式配置 `kill_timeout: 150000` 与 `treekill: false`，避免 PM2 重启时连带强杀正在写 `v3_tool_calls` 的 `agent mcp` 子进程（最长等待 2 分钟 `drainGrace`）。支持 `agy`（Antigravity CLI）与 `pi` 两种生产运行时：使用 `agy` 时在 `ia-agent` 环境变量中设置 `INVESTMENT_ASSISTANT_AGY_BIN`（如 `/home/<user>/.local/bin/agy`）与 `INVESTMENT_ASSISTANT_AGY_HOME`（如 `/home/<user>`，指向已通过 `agy login --no-browser` 授权的 Google OAuth 目录），保持 `ia-agent` 自身 `HOME=/var/lib/investment-assistant/home` 隔离不变。
- **端口与网络隔离**：5 个领域服务仅监听 `127.0.0.1:8791–8795`；`ia-gateway` 仅监听 Tailscale 内网地址（`HERMES_DASHBOARD_HOST=<Tailscale IP>`、`HERMES_DASHBOARD_ALLOW_PUBLIC=1`、`IA_SERVER_PORT=8787`），`0.0.0.0` 无暴露。

## 首次部署与日常发布

- **日常发布**：本仓库提供项目内 skill `.agents/skills/push-ia-prod/SKILL.md`，封装了 `pi.lock` 检查、本地交叉编译打包、`rsync` 根目录锚定同步、PM2 重启与全链路验收。
- **开机自启与日志轮转**（在 `gcp-vm` 上执行一次）：

  ```bash
  # 安装 pm2-logrotate（单文件 20M、保留 14 份并压缩）
  pm2 install pm2-logrotate
  pm2 set pm2-logrotate:max_size 20M
  pm2 set pm2-logrotate:retain 14
  pm2 set pm2-logrotate:compress true

  # 注册 systemd 开机自启并固化进程列表
  pm2 startup systemd -u <user> --hp /home/<user>
  # 按提示执行输出中的 sudo 命令后：
  pm2 start /opt/investment-assistant-go/ecosystem.config.cjs
  pm2 save
  ```

- **每日定时任务**：将 `investment-assistant-go-daily.{service,timer}` 复制至 `/etc/systemd/system/` 并替换 `<user>` 后执行：

  ```bash
  sudo systemctl daemon-reload
  systemd-analyze verify /etc/systemd/system/investment-assistant-go-daily.{service,timer}
  sudo systemctl enable --now investment-assistant-go-daily.timer
  ```

## 运维与回滚

```bash
# 查看进程与日志
pm2 status
pm2 logs ia-agent --lines 100
tail -n 100 /var/lib/investment-assistant/logs/go-daily.stderr.log

# 核对健康与库指纹
for p in 8791 8792 8793 8794 8795; do curl -fsS "http://127.0.0.1:$p/internal/healthz"; echo " :$p"; done
for p in 8791 8792 8793 8794; do curl -fsS "http://127.0.0.1:$p/internal/dbid"; echo " :$p"; done

# 只读检查 CLI 与定时器
cd /opt/investment-assistant-go && \
  INVESTMENT_ASSISTANT_RUNTIME_BASE=/var/lib/investment-assistant \
  INVESTMENT_ASSISTANT_PI_BIN=/opt/investment-assistant-go/bin/pi \
  INVESTMENT_ASSISTANT_PI_DIR=/opt/pi-agent \
  INVESTMENT_ASSISTANT_AGY_BIN=/home/<user>/.local/bin/agy \
  INVESTMENT_ASSISTANT_AGY_HOME=/home/<user> \
  ./backend/bin/ia daily settings show
systemctl list-timers investment-assistant-go-daily.timer
```

**回滚**：在本地检出上一个已验证的 Git 提交，重新交叉编译并 `rsync` 覆盖 `/opt/investment-assistant-go`（保留远端 `.env`、`bin/` 与 `ecosystem.config.cjs`），再执行 `pm2 restart ia-marketdata ia-research ia-portfolio ia-agent ia-scheduler ia-gateway`。
