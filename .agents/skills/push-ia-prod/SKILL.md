---
name: push-ia-prod
description: >-
  Build Linux amd64 Go binaries and React frontend dist locally (no source code
  uploaded), rsync only runtime artifacts to gcp-vm:/opt/investment-assistant-go,
  restart the 6 PM2-managed Go services, and verify health, DB fingerprints, ports,
  and public HTTPS endpoints. Use when deploying investment-assistant changes to
  production on gcp-vm.
---

# 发布 investment-assistant 到生产环境（GCP VM + PM2）

将本仓库当前代码在**本机交叉编译**为 Linux amd64 静态二进制与 React `frontend/dist` 产物，仅同步运行必需文件（**不上传任何源码与本地密钥**）至 `gcp-vm`，随后滚动重启 PM2 托管的 6 个 Go 服务并完成全链路验收。

## 生产拓扑与约束

- **主机**：`chenjianrui@100.123.74.78`（Tailscale 内网直连，SSH 密钥 `~/.ssh/gcp_server`）
- **运行目录**：`/opt/investment-assistant-go`
  - `/.env`：软链指向 `/etc/investment-assistant.env`（仅在远端维护，同步时排除）
  - `/bin/pi`：宿主机 Pi 包装脚本，注入 `/opt/pi-node/current/bin` 后执行 `/opt/pi-agent/bin/pi`（同步时排除）
  - `/ecosystem.config.cjs`：PM2 编排配置（同步时排除；变更时需单独同步并 `pm2 startOrReload`）
- **运行时目录**：`/var/lib/investment-assistant`（共享 `pi.lock`、`briefs/`、`chats/`、`logs/`、`config/local.json`）
- **公网入口**：`https://investment.jianjustin.fun`（`personal-vps` `100.87.237.118` Nginx HTTPS/SSE 反代 → `http://100.123.74.78:8787`）
- **严禁事项**：
  - 不带 `-tags fakescript` 构建生产二进制；
  - 不上传源码、`config/local.json`、`.env` 或测试夹具；
  - 不向仓库或终端输出任何密码、API Key、Webhook URL；
  - `pi.lock` 被占用（对话或每日任务正在执行）时，**禁止强行重启 `ia-agent`**，须等待释放或先向用户确认。

## 执行步骤

### 1. 发布前检查

1. 在本地确认当前分支与工作区状态（默认应从干净的 `main` 发布；若在特性分支或有未提交改动，先向用户确认）：
   ```bash
   git status -sb
   git log -n 3 --oneline
   ```
2. 检查远端 `pi.lock` 是否空闲，并确认是否有未执行的 SQL 迁移：
   ```bash
   ssh -i ~/.ssh/gcp_server -o BatchMode=yes chenjianrui@100.123.74.78 '
   python3 -c "
   import fcntl, os
   p = \"/var/lib/investment-assistant/pi.lock\"
   if os.path.exists(p):
       fd = os.open(p, os.O_RDONLY)
       try:
           fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
           fcntl.flock(fd, fcntl.LOCK_UN)
           print(\"pi.lock: IDLE\")
       except BlockingIOError:
           print(\"pi.lock: BUSY\")
           raise SystemExit(1)
       finally:
           os.close(fd)
   else:
       print(\"pi.lock: NOT_EXISTS\")
   "
   sudo -u postgres psql -d investment_assistant -Atc "SELECT filename FROM schema_migrations ORDER BY filename DESC LIMIT 3;"
   '
   ```
   若本地 `backend/migrations/` 包含远端尚未执行的 `.sql` 文件，须先告知用户并在同步产物后、重启服务前执行迁移（必要时先做 `pg_dump`）。

### 2. 本地编译与打包运行产物

在仓库根目录执行，产物统一暂存于 `.local/prod-bundle/`（已加入 `.gitignore`）：

```bash
set -euo pipefail
BUNDLE="$PWD/.local/prod-bundle"
rm -rf "$BUNDLE"
mkdir -p "$BUNDLE/backend/bin" "$BUNDLE/frontend" "$BUNDLE/agent" "$BUNDLE/docs" "$BUNDLE/config"

# 1) 交叉编译 7 个 Linux amd64 静态二进制（严禁带 -tags fakescript）
(cd backend && GOTOOLCHAIN=local CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -o "$BUNDLE/backend/bin/" \
  ./cmd/gateway ./cmd/marketdata ./cmd/research ./cmd/portfolio ./cmd/agent ./cmd/scheduler ./cmd/ia)

# 2) 构建前端生产产物
(cd frontend && npm ci && npm run build)
cp -R frontend/dist "$BUNDLE/frontend/dist"

# 3) 复制 Go 服务运行必需的非源码文件（与 Dockerfile 运行层保持一致）
cp -R backend/migrations "$BUNDLE/backend/migrations"
cp agent/playbook.md agent/instructions.md "$BUNDLE/agent/"
cp -R docs/knowledge "$BUNDLE/docs/knowledge"
rsync -a --exclude='local.json' config/ "$BUNDLE/config/"

# 4) 本地核对产物类型与体积
file "$BUNDLE/backend/bin/gateway" "$BUNDLE/backend/bin/ia"
ls -lh "$BUNDLE/backend/bin/"
test -s "$BUNDLE/frontend/dist/index.html"
```

### 3. 同步产物到 `gcp-vm`

使用**根目录锚定**的 `--exclude` 规则，确保仅保留远端根目录的 `.env`、`bin/` 与 `ecosystem.config.cjs`，同时完整同步 `backend/bin/`：

```bash
rsync -az --delete \
  --exclude='/.env' \
  --exclude='/bin/' \
  --exclude='/ecosystem.config.cjs' \
  -e "ssh -i $HOME/.ssh/gcp_server -o BatchMode=yes" \
  "$PWD/.local/prod-bundle/" \
  chenjianrui@100.123.74.78:/opt/investment-assistant-go/
```

> 注意：不要写成 `--exclude='bin/'`（未锚定会误排除 `backend/bin/`）。

### 4. 执行迁移（如有）并重启 PM2 服务

```bash
ssh -i ~/.ssh/gcp_server -o BatchMode=yes chenjianrui@100.123.74.78 '
set -euo pipefail
cd /opt/investment-assistant-go

# 如有新迁移，先执行（无新迁移时幂等跳过，但仍建议仅在确认有新迁移时运行）：
# ./backend/bin/ia migrate

pm2 restart ia-marketdata ia-research ia-portfolio ia-agent ia-scheduler ia-gateway
sleep 2
pm2 status --nostream
'
```

如果本次同时调整了 `ecosystem.config.cjs`，则先同步配置再执行：

```bash
pm2 startOrReload /opt/investment-assistant-go/ecosystem.config.cjs --update-env && pm2 save
```

### 5. 上线验收

在 `gcp-vm` 执行只读核查，确认服务健康、库指纹一致、无公网暴露且公网 HTTPS 入口正常：

```bash
ssh -i ~/.ssh/gcp_server -o BatchMode=yes chenjianrui@100.123.74.78 '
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
ss -tlnp | grep -E "8787|879[1-5]"

echo "=== 4. Gateway & HTTPS smoke ==="
curl -fsS --noproxy "*" -o /dev/null -w "tailscale /healthz -> %{http_code}\n" http://100.123.74.78:8787/healthz
curl -sS -o /dev/null -w "https / (no auth, expect 401) -> %{http_code}\n" https://investment.jianjustin.fun/

AUTH_USER=$(grep -E "^HERMES_DASHBOARD_USER=" /etc/investment-assistant.env | cut -d= -f2- | tr -d "\r\n")
AUTH_PWD=$(grep -E "^SERVER_PWD=" /etc/investment-assistant.env | cut -d= -f2- | tr -d "\r\n")
for p in / /api/account /api/today /api/briefs/latest /api/plans /api/watchlist /api/runs /api/settings /api/chats; do
  code=$(printf "user = \"%s:%s\"\n" "$AUTH_USER" "$AUTH_PWD" | curl -sS -K - -o /dev/null -w "%{http_code}" "https://investment.jianjustin.fun${p}")
  printf "https %-20s -> %s\n" "$p" "$code"
done

echo "=== 5. CLI check ==="
cd /opt/investment-assistant-go && \
  INVESTMENT_ASSISTANT_RUNTIME_BASE=/var/lib/investment-assistant \
  INVESTMENT_ASSISTANT_PI_BIN=/opt/investment-assistant-go/bin/pi \
  INVESTMENT_ASSISTANT_PI_DIR=/opt/pi-agent \
  ./backend/bin/ia daily settings show
'
```

验收通过后，清理本地暂存产物：

```bash
rm -rf "$PWD/.local/prod-bundle"
```

## 回滚

若上线后发现回归，在本地切回上一稳定提交（或使用临时 worktree 检出目标 SHA），按上述第 2–5 步重新编译并 `rsync` 同步、重启 PM2 服务即可秒级回退。
