# 部署模板（Go 版）

只是模板：本仓库里没有任何脚本会安装、加载或重启服务。切换步骤见 [docs/operations/go-cutover.md](../docs/operations/go-cutover.md)。

| 位置 | 内容 |
| --- | --- |
| `launchd/` | macOS：六个常驻服务与每日任务各一个 LaunchAgent |
| `systemd/` | Linux（不用容器）：六个常驻服务的用户单元，每日任务的 `.service` 与 `.timer` |
| `../Dockerfile`、`docker-compose.yml` | 容器：一个镜像，六个常驻服务与按需的 `daily` |
| `render.sh` | 把 `__REPO__`、`__HOME__` 换成实际路径 |
| `pi-wrapper.sh` | 容器里调用宿主 Pi 的包装脚本 |

```mermaid
flowchart LR
  B[浏览器] --> G[gateway :8787]
  G --> R[research :8792]
  G --> P[portfolio :8793]
  G --> A[agent :8794]
  R --> M[marketdata :8791]
  T[定时器] --> D[ia daily run]
  D --> R
  D --> P
  D --> A
  S[scheduler :8795] -.手动触发.-> D
```

**验证到哪一步**（2026-12-09）：LaunchAgent 模板与渲染结果过了 `plutil -lint`，进程按模板里的命令行与环境起过（没有用 `launchctl` 加载）。**systemd 单元没有用 `systemd-analyze` 校验**（开发机是 macOS）；**Docker 镜像没有构建过、`docker compose config` 没有执行**（开发机没有在运行的守护进程，也没有 compose 插件），只做了 YAML 解析断言与镜像里那条 Go 构建命令的本机交叉编译。第一次在 Linux 或容器里部署前先补做这两项。

## 渲染

```bash
(cd backend && go build -o bin/ ./cmd/...)
(cd frontend && npm ci && npm run build)
deploy/render.sh --repo "$PWD" --home "$HOME"        # 默认写到 .local/deploy/
```

`--out` 可改输出目录；任何 `Library/LaunchAgents` 都拒绝写入。

## 各进程从哪里读配置

- 模板里只有地址、端口、运行时目录和 `PATH`，没有任何密钥。数据库地址、账号、推送地址、SEC 标识等都在仓库根 `.env`（所以工作目录必须是仓库根）。
- **代理按服务注入，不写进 `.env`**：线上只有页面服务（对话，带给 Pi）走代理，每日任务与其余服务直连；把代理写进 `.env` 会让所有服务一起走那个会抖的代理。渲染时用 `render.sh --http-proxy <地址> --https-proxy <地址> --no-proxy <列表>`（都可选）只给 `agent` 的 plist 与 systemd 单元加 `HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY`；没给就一个都不加，其余模板永远不加。值里不能有引号、反斜杠或换行；systemd 单元里的 `%` 会写成 `%%`。没有任何代理变量时，macOS 上推送与 Nasdaq、SEC、FRED 采集走系统代理，Yahoo 与 Pi 直连；Linux 与容器里直连。规则见 [go-daily](../docs/operations/go-daily.md)「代理」。
- `INVESTMENT_ASSISTANT_RUNTIME_BASE` 由模板给出，全部进程相同：锁、简报文件都在它下面。
- macOS 的 `gateway` 模板固定只听 `127.0.0.1`（盖过 `.env` 的 `HERMES_DASHBOARD_HOST`；它接替的 Python 版 `start.command` 也是强制本机）；systemd 与容器按 `.env`。

## systemd（用户单元）

把渲染出的文件放进 `~/.config/systemd/user/`，`systemctl --user daemon-reload` 后启用六个 `.service` 与 `investment-assistant-go-daily.timer`；要在未登录时也运行，先 `loginctl enable-linger`。`agent` 用 `KillMode=process`，停下后 systemd 可能记一条「进程仍在运行」，那是在收尾的工具进程（最长 2 分钟）。

## 容器

```bash
docker compose -f deploy/docker-compose.yml build          # 需要代理时设 IA_BUILD_PROXY
docker compose -f deploy/docker-compose.yml up -d          # 六个常驻服务
docker compose -f deploy/docker-compose.yml run --rm daily # 跑一次每日任务
```

- 变量文件默认 `/root/investment-assistant.env`（`IA_ENV_FILE` 可改），卷沿用线上已有的目录。
- `agent` 服务显式设了 `INVESTMENT_ASSISTANT_PI_BIN=/usr/local/bin/pi`、`INVESTMENT_ASSISTANT_PI_DIR=/home/ubuntu/.pi/agent`、`HOME=/home/ubuntu`：以 `user: "1000:1001"` 运行时没有 HOME，不写这三项 Pi 会落到 `/.local/bin/pi` 与 `/.pi-ia`。
- systemd 的 `investment-assistant-go-daily.service` 用 `After=` 与 `Wants=` 依赖六个常驻服务单元，`Persistent=true` 的开机补跑不会赶在服务起来之前退出 2。
- `network_mode: host`：只有 `gateway` 按配置对外监听，领域服务仍只听 `127.0.0.1`。
- 定时：用一个 systemd 的 `.timer` 触发一个 `.service`，`.service` 里 `ExecStart=/usr/bin/docker compose -f <路径>/docker-compose.yml run --rm daily`（`Type=oneshot`）。周二至周六北京时间 11:30 的 `.timer` 这样写，时区要写在 `OnCalendar` 里（`[Timer]` 段没有时区键；写法同 `systemd/investment-assistant-go-daily.timer`）：

  ```ini
  [Unit]
  Description=Investment assistant daily run at 11:30 Asia/Shanghai

  [Timer]
  OnCalendar=Tue..Sat *-*-* 11:30:00 Asia/Shanghai
  Persistent=true

  [Install]
  WantedBy=timers.target
  ```
- **已知限制**：停或重启 `agent` 容器时，主进程一退出容器里的进程全部被结束。会话正在写数据时重启，可能留下「业务已写入、`v3_tool_calls` 没有对应记录」。重启前确认没有对话或每日任务在跑。
