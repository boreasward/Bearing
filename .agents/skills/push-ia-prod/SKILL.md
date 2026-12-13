---
name: push-ia-prod
description: >-
  Build native macOS Go binaries and React frontend dist locally on main,
  run pending PostgreSQL migrations if any, restart the 6 local PM2-managed
  Go services, and verify health, DB fingerprints, listening ports, LaunchAgent
  daily timer, and public HTTPS endpoints. Use when deploying
  investment-assistant changes to local macOS production.
---

# 发布 investment-assistant 到本机生产环境（macOS + PM2 + LaunchAgent）

在主仓库 `/Users/chenjianrui/workspaces/investment-assistant`（干净的 `main` 分支）编译 7 个原生 Go 二进制与 React `frontend/dist` 产物，按需执行 PostgreSQL 迁移，随后滚动重启本机 PM2 托管的 6 个 Go 常驻服务并完成本机与公网 HTTPS 全链路验收。

## 生产拓扑与约束

- **主机**：本机 macOS（`macbook-air`，Tailscale `100.93.79.113`）
- **主仓库运行目录**：`/Users/chenjianrui/workspaces/investment-assistant`（`main` 分支）
  - `/.env`：本地密钥与数据库配置（权限 `600`，不入库，**不得写入任何 `*_proxy` 变量**）
  - `/config/local.json`：本机助手配置（含 OneDrive 笔记库路径，不入库）
  - `/.local/pm2/ecosystem.config.cjs`：本机 PM2 包装配置（注入本机路径、`IA_BIND_HOST=100.93.79.113`、仅对 `ia-agent` 注入代理 `http://127.0.0.1:1082`，引用 `deploy/pm2/ecosystem.config.cjs`）
- **运行时目录**：`$HOME/Library/Application Support/investment-assistant`（共享 `pi.lock`、`briefs/`、`chats/`、`logs/`、`sec-monitor/`）
- **每日定时任务**：`~/Library/LaunchAgents/local.investment-assistant.go.daily.plist`（周二至周六 11:30 `Asia/Shanghai`）
- **数据库**：本机 Homebrew PostgreSQL 17（`127.0.0.1:5432/investment_assistant`）
- **公网入口**：`https://investment.jianjustin.fun`（`personal-vps` `100.87.237.118` Nginx HTTPS/SSE 反代 → `http://100.93.79.113:8787`）
- **严禁事项**：
  - 不带 `-tags fakescript` 构建生产二进制；
  - 不向仓库或终端输出任何密码、API Key、Webhook URL；
  - 不向 `.env` 写入任何 `*_proxy` 变量（代理仅通过 `.local/pm2/ecosystem.config.cjs` 注入 `ia-agent`）；
  - `pi.lock` 被占用（对话或每日任务正在执行）时，**禁止强行重启 `ia-agent`**，须等待释放或先向用户确认。

## 执行步骤

### 1. 发布前检查

1. 在主仓库确认当前分支与工作区状态（默认从干净的 `main` 发布；若在特性分支或有未提交改动，先向用户确认）：
   ```bash
   git status -sb
   git log -n 3 --oneline
   ```
2. 检查本机 `pi.lock` 是否空闲，并确认是否有未执行的 SQL 迁移：
   ```bash
   python3 -c '
   import fcntl, os
   p = os.path.expanduser("~/Library/Application Support/investment-assistant/pi.lock")
   if os.path.exists(p):
       fd = os.open(p, os.O_RDONLY)
       try:
           fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
           fcntl.flock(fd, fcntl.LOCK_UN)
           print("pi.lock: IDLE")
       except BlockingIOError:
           print("pi.lock: BUSY")
           raise SystemExit(1)
       finally:
           os.close(fd)
   else:
       print("pi.lock: NOT_EXISTS")
   '
   psql -d investment_assistant -Atc "SELECT filename FROM schema_migrations ORDER BY filename DESC LIMIT 3;"
   ```
   若 `backend/migrations/` 包含库中尚未执行的 `.sql` 文件，须先告知用户并执行 `mkdir -p .local/backups && pg_dump -Fc -d investment_assistant -f .local/backups/before-migrate-$(date +%Y%m%d-%H%M%S).dump` 留好备份，再在编译后执行 `./backend/bin/ia migrate`。

### 2. 本地编译运行产物

在主仓库根目录执行（**严禁带 `-tags fakescript`**）：

```bash
set -euo pipefail

# 1) 编译 7 个原生 macOS Go 二进制
(cd backend && GOTOOLCHAIN=local go build -trimpath \
  -o bin/ \
  ./cmd/gateway ./cmd/marketdata ./cmd/research ./cmd/portfolio ./cmd/agent ./cmd/scheduler ./cmd/ia)

# 2) 构建前端生产产物
(cd frontend && npm ci && npm run build)

# 3) 核对产物
file backend/bin/gateway backend/bin/ia
ls -lh backend/bin/
test -s frontend/dist/index.html
```

### 3. 执行迁移（如有）并重启本机 PM2 服务

```bash
set -euo pipefail

# 如有新迁移，先确认已备份后再执行：
# ./backend/bin/ia migrate

pm2 restart ia-marketdata ia-research ia-portfolio ia-agent ia-scheduler ia-gateway
sleep 2
pm2 status
```

如果本次同时调整了 `deploy/pm2/ecosystem.config.cjs` 或 `.local/pm2/ecosystem.config.cjs`，改为重载并固化列表：

```bash
pm2 startOrReload .local/pm2/ecosystem.config.cjs --update-env && pm2 save
```

如果本次调整了 `deploy/launchd/local.investment-assistant.go.daily.plist`，重新渲染并重载每日任务 LaunchAgent：

```bash
deploy/render.sh --repo "$PWD" --home "$HOME"
cp .local/deploy/launchd/local.investment-assistant.go.daily.plist "$HOME/Library/LaunchAgents/"
launchctl bootout "gui/$(id -u)/local.investment-assistant.go.daily" 2>/dev/null || true
launchctl bootstrap "gui/$(id -u)" "$HOME/Library/LaunchAgents/local.investment-assistant.go.daily.plist"
```

### 4. 上线验收

执行只读核查，确认 5 个领域服务健康、4 个 DB 服务库指纹一致、无 `0.0.0.0` 暴露、每日定时器已加载且公网 HTTPS 入口正常：

```bash
set -euo pipefail

echo "=== 1. Healthz (5 domain services) ==="
for port in 8791 8792 8793 8794 8795; do
  printf ":%s -> " "$port"
  curl -fsS --noproxy "*" "http://127.0.0.1:${port}/internal/healthz"
  echo
done

echo "=== 2. DB fingerprint (4 DB services) ==="
for port in 8791 8792 8793 8794; do
  printf ":%s -> " "$port"
  curl -fsS --noproxy "*" "http://127.0.0.1:${port}/internal/dbid" | tr -d "\n "
  echo
done

echo "=== 3. Listening ports (no 0.0.0.0) ==="
lsof -nP -iTCP -sTCP:LISTEN | grep -E "8787|879[1-5]"

echo "=== 4. Gateway & HTTPS smoke ==="
curl -fsS --noproxy "*" -o /dev/null -w "tailscale /healthz -> %{http_code}\n" http://100.93.79.113:8787/healthz
curl -sS -o /dev/null -w "https / (no auth, expect 401) -> %{http_code}\n" https://investment.jianjustin.fun/

AUTH_USER=$(grep -E "^HERMES_DASHBOARD_USER=" .env | cut -d= -f2- | tr -d "\r\n" || true)
AUTH_USER="${AUTH_USER:-jianjustin}"
AUTH_PWD=$(grep -E "^SERVER_PWD=" .env | cut -d= -f2- | tr -d "\r\n")
for p in / /api/account /api/today /api/briefs/latest /api/plans /api/watchlist /api/runs /api/settings /api/chats; do
  code=$(printf "user = \"%s:%s\"\n" "$AUTH_USER" "$AUTH_PWD" | curl -sS -K - -o /dev/null -w "%{http_code}" "https://investment.jianjustin.fun${p}")
  printf "https %-20s -> %s\n" "$p" "$code"
done

echo "=== 5. CLI & LaunchAgent check ==="
INVESTMENT_ASSISTANT_RUNTIME_BASE="$HOME/Library/Application Support/investment-assistant" \
  INVESTMENT_ASSISTANT_AGY_BIN="$HOME/.local/bin/agy" \
  INVESTMENT_ASSISTANT_AGY_HOME="$HOME" \
  ./backend/bin/ia daily settings show
launchctl print "gui/$(id -u)/local.investment-assistant.go.daily" | head -n 15
```

## 回滚

若上线后发现回归，在主仓库回退到上一稳定提交（或 `git revert`），按上述第 2–4 步重新编译并 `pm2 restart` 即可秒级回退。
