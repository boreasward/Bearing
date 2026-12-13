# Go `agent`：运行、锁与运行时（`agy` / `pi`）

`agent` 服务负责对话、简报与设置页接口，模型用的工具面（`agent mcp`），`agy` / `pi` / `fake` 运行时和简报会话。接口与内部结构见 [backend/README](../../backend/README.md#agent默认-1270018794)。**线上已迁回本机 macOS 生产（2026-12-13）**：生产运行于本机 macOS 原生二进制 + PM2（`ia-agent`，监听 `127.0.0.1:8794`），支持本机 `agy`（Antigravity CLI，`antigravity` 提供方，复用 macOS Keychain OAuth）与 `~/.local/bin/pi`，公网 SSE 链路与 `agent mcp` 32 个工具均已实机验收，详见 [deploy/pm2/README.md](../../deploy/pm2/README.md)。

```mermaid
flowchart LR
  B[浏览器] --> G[gateway :8790]
  G -->|简报 · 对话 · 设置| A[agent :8794]
  A -->|起子进程| PI[Pi]
  PI -->|stdio JSON-RPC| M[agent mcp]
  A & M -->|POST /internal/tools| PF[portfolio :8793]
  A & M -->|POST /internal/tools| R[research :8792]
  R -->|POST /internal/collect| MD[marketdata :8791]
  A & M --> DB[(PostgreSQL)]
```

## 运行

开发时一次起全部服务（只认一次性库，见 [backend/README](../../backend/README.md#一键启动开发用)）：

```bash
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/<一次性库> backend/scripts/dev.sh
```

单独起 `agent`：`cd backend && go run ./cmd/agent`。它要求数据库地址，只能绑回环地址（`IA_AGENT_ADDR`，默认 `127.0.0.1:8794`），启动时要能找到仓库里的 `agent/playbook.md` 与 `docs/knowledge/`。工具调用要求 `portfolio`、`research`（`ensure_data` 还要 `marketdata`）在运行。

收到 SIGINT / SIGTERM / SIGHUP 时，正在跑的对话与简报按取消处理（回答照样入库），Pi 被杀掉。

## 进程与生命周期

```mermaid
flowchart TB
  A["agent（或 agent brief run）"] -->|"fd 3 生命线（只有 agent 持写端）"| G[agent pi-guard]
  G -->|起子进程| PI[Pi]
  PI -->|"stdio（JSON-RPC）"| M[agent mcp]
  M --> DB[(PostgreSQL)]
```

- 取消、轮次超时：`agent` 关掉生命线，`pi-guard` 只杀 Pi（与 Python 的 `proc.kill()` 相同），不杀进程组。
- `agent` 以任何方式死掉（含 `SIGKILL`、崩溃）：内核关闭生命线写端，`pi-guard` 立即杀 Pi。
- `agent mcp` 发现 stdin 结束，或收到 SIGINT / SIGTERM / SIGHUP：不再接新请求，让在途的那次调用做完、写 `v3_tool_calls`（`call:N`）后退出，最长等 2 分钟。所以不会出现「业务写入了、审计行没有」。
- Pi 与 `agent` 同一进程组（同 Python）。
- macOS 与 Linux 用同一套做法：macOS 没有 `Pdeathsig`，管道写端随进程消失是两边都有的行为。
- 进程管理器按组清理时不能连工具进程一起杀（`agent` 停机只结束 Pi，不等工具进程）：生产 PM2 对 `ia-agent` 设 `kill_timeout: 150000` 与 `treekill: false`（见 [deploy/pm2/ecosystem.config.cjs](../../deploy/pm2/ecosystem.config.cjs)）；macOS LaunchAgent 设 `AbandonProcessGroup`，systemd 单元设 `KillMode=process`。`KillMode=mixed` 不行：主进程一退出就会 SIGKILL 组里剩下的进程。容器做不到这一点，见 [deploy/README](../../deploy/README.md)。
- 宿主机运行托管版 Pi 时：`agent` 启动 Pi 使用精简白名单 `PATH`（不含 `/opt/pi-node/current/bin`），因此生产环境通过包装脚本（[deploy/pm2/pi-wrapper.sh](../../deploy/pm2/pi-wrapper.sh)）先补齐 `PATH` 再 `exec /opt/pi-agent/bin/pi`。
- Pi 的提问以 `--` 之后的参数传入，`-3% …`、`--help` 这样的开头按正文处理（`@` 开头仍被 Pi 当作文件引用，Python 版同样）。

## 变量

进程环境优先于仓库根 `.env`。

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `INVESTMENT_ASSISTANT_DATABASE_URL` | 无 | `agent` 与它写给工具面的 env 文件都用这一个 |
| `INVESTMENT_ASSISTANT_CONFIG` | `/opt/hermes-investment-assistant/config/investment-assistant.json`（同 Python） | 助手配置（`v3.brief_budget_minutes`、`v3.tool_result_max_bytes`、`v3.briefs_dir` 等） |
| `INVESTMENT_ASSISTANT_RUNTIME_BASE` | `.local/v3` | 运行时目录，见下 |
| `INVESTMENT_ASSISTANT_PI_BIN` | `~/.local/bin/pi` | Pi 启动器 |
| `INVESTMENT_ASSISTANT_PI_DIR` | `~/.pi-ia` | Pi 专用配置目录（登录、`models.json`），见 [pi-unattended](../archive/v3/operations/pi-unattended.md) |
| `INVESTMENT_ASSISTANT_AGY_BIN` | `~/.local/bin/agy` | Antigravity CLI（`agy`）启动器 |
| `INVESTMENT_ASSISTANT_AGY_HOME` | 进程 `HOME` | `agy` 子进程使用的 `HOME`（含 `~/.gemini/antigravity-cli/` 登录凭证；生产可设为已 `agy login --no-browser` 授权的宿主机用户目录，不影响 `ia-agent` 自身 `HOME` 隔离） |
| `IA_AGENT_ADDR`、`IA_PORTFOLIO_ADDR`、`IA_RESEARCH_ADDR`、`IA_MARKETDATA_ADDR` | `127.0.0.1:8794 / 8793 / 8792 / 8791` | 监听与服务间地址 |

代理变量（名字含 `proxy`）写在仓库根 `.env` 里也会带给 Pi。

## `pi.lock` 与运行时目录

同一时刻只跑一个 Pi 会话（对话或简报）：`<运行时目录>/pi.lock` 上的非阻塞 `flock`，文件里记着持有者是 `chat` 还是 `brief`，供 `agent` 对话与每日任务互斥。

- 运行时目录是 `v3.briefs_dir` 的父目录；`v3.briefs_dir` 缺省为 `$INVESTMENT_ASSISTANT_RUNTIME_BASE/briefs`，再缺省 `.local/v3/briefs`（相对路径按仓库根算）。
- 实现在 `internal/platform/runlock`，`agent` 与 `scheduler` 共用。

### 调用方持锁（lease）

每日任务从事实任务之前到周报推送结束持同一把锁，而简报会话跑在 `agent` 里。持锁方因此取一份凭据：

1. 对 `pi.lock` 加锁并写 `brief`；
2. 对 `pi.lock.lease`（权限 0600）加锁，写入 32 字节随机数的十六进制。

`agent` 认一份凭据要同时满足：`pi.lock` 正被持有且内容是 `brief`；`pi.lock.lease` 的锁正被别人持有；文件内容与凭据相等。持有者一退出（含 `SIGKILL`）内核就放开这两把锁，残留的凭据文件随即失效。

不带凭据的调用（第三方直接打 `/internal/brief/run`、`agent brief run`、对话）只能自己对 `pi.lock` 加锁，每日任务运行时一律得到忙。要冒用凭据得读到本用户的 0600 文件并在持有者存活期间使用，超出单用户本机的威胁模型（防的是误并发，不是恶意代码）。
- **部署时 `INVESTMENT_ASSISTANT_RUNTIME_BASE` 必须设成绝对路径，且全部服务与定时任务使用同一个目录**（本机 macOS 生产为 `$HOME/Library/Application Support/investment-assistant`）。
- 对话工作目录 `<运行时目录>/chats/<chat_id>/`，简报 `<运行时目录>/briefs/<交易日>/attempt-<n>/`；每个工作目录下同时生成 `.pi/mcp.json`（供 Pi）与 `.agents/mcp_config.json`（供 `agy`），共用同一份 `.pi/ia.env`（权限 0600，含数据库地址，仅在轮次/尝试进行时存在）。`agy` 对话续接把 `conversation_id` 存于 `<workdir>/.agy/conversation_id`（0600），简报每次 attempt 无状态。

## `agent mcp`

工具面是 `agent` 同一个可执行文件的子命令，由 Pi 按 `.pi/mcp.json` 启动，一般不用手工运行：

```bash
agent mcp --session 2026-11-04 --mode chat --agent-session <编号> --env-file <workdir>/.pi/ia.env
```

- `--session`、`--mode`（`brief` 21 个工具 / `chat` 32 个工具）、`--agent-session` 必填；参数错退出码 2。
- 配置只来自进程环境与 `--env-file`，**不读仓库根 `.env`**（Pi 给子进程的环境是白名单，拿不到库地址，所以靠 env 文件）。
- env 文件由 `agent` 写：数据库地址、助手配置路径、三个服务地址。URL 形式的地址，用户名与密码按 libpq 的读法（Python 版就是这么连的）重新百分号编码，其余值里的单引号与反斜杠按 dotenv 转义；只有换行、以及密码之外出现的 `${`（dotenv 在单引号里也会展开）会拒绝启动会话（`env_file_unsafe: <变量名>`）。Go 各服务连库时用同一套读法，密码里写着裸 `#`、`?`、`$`、`'` 也能连。
- 该轮对话或该次简报尝试结束（成功、失败、取消）即删除 `ia.env`；进程被杀留下的，`agent` 下次启动时清掉（锁被占着时不清，那个会话可能还没读）。
- 连不上库时启动即退出。

手工查问题时可以直接喂 JSON-RPC：`printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' | agent mcp …`（用一次性库）。

### 工具调用的超时与记录

- 经 `portfolio` / `research` 的工具调用没有固定超时：处理超过 30 秒的写工具仍返回成功结果。上限是调用方的上下文（正常情况下即该轮对话的超时，之后至多再等在途调用 2 分钟）。页面与服务间的读仍是 30 秒。
- 请求发出后确实没等到回应时报 `timeout`（归属服务**可能已经做完**，写操作先查再决定是否重做）；连不上、非 200 报 `unavailable`。`timeout` 是 Go 版新增的文案。
- `v3_tool_calls.args` 与 `GET /api/chats/{id}/calls` 的 `args` 按 Python 的写法存：浮点写成 `repr(float)`（`31.20` → `31.2`，`1e2` → `100.0`），整数与字符串原样。

**与 Python 的偏差（信封键序）**：给模型的信封 `ref` 在前，与 Python 相同；`data` / `detail` 内部的键 Go 按字典序排列，Python 按构造顺序。值与 `result_sha256`（两边都对排序后的 JSON 求哈希）不受影响。

### `.pi/mcp.json` 的内容

| 项 | 取值 |
| --- | --- |
| 服务器名 | `ia` |
| `command` | 正在运行的 `agent` 可执行文件 |
| 前导参数 | `mcp` |
| `--session` `--mode` `--agent-session` | 交易日、`brief`/`chat`、会话编号 |
| `--env-file` | 本次运行写的 `.pi/ia.env` |
| `cwd` | 仓库根 |
| `exposure` | `direct` |

### `agy` 运行时权限边界与授权

- **宿主机授权**：在运行节点执行 `agy login --no-browser` 完成 Google OAuth 登录，可用 `agy login --status` 与 `agy models` 验证。无桌面 keyring 的 Linux 主机经 SSH 登录后会写入 `<AGY_HOME>/.gemini/antigravity-cli/antigravity-oauth-token-unified-session` 标记文件；`agent` 检测到该标记时自动向子进程注入 `SSH_CONNECTION=1`，使 PM2 / systemd 后台服务可直接读取文件凭证。设置三元组中 `runtime` 为 `agy`，`provider` 固定为 `antigravity`，`model` 为模型 slug（如 `gemini-4-neon-high`）。
- **权限边界**：每次调用通过临时 `--settings`（不落盘、不使用 `--dangerously-skip-permissions`）设置 `toolPermission: "request-review"`、`enableTerminalSandbox: false`，仅 `allow` 放行 `mcp(ia/*)`、`read_url(*)` 与 `ia` MCP schema 目录只读，显式 `deny` 封锁 `command(*)`、`write_file(*)`、`execute_url(*)`、`download_url(*)` 与 `<workdir>/.pi/ia.env` 读取。
- **进程守护**：与 Pi 共用 `pi-guard` 生命线守护与 `KillAll()`；取消/超时/退出只结束 `agy`，保留 `agent mcp` 完成在途审计写入。

### 线上调用链路

定时简报与页面对话均由 Go `agent` 发起，Pi 经 `.pi/mcp.json` 调用 `agent mcp`：

```mermaid
flowchart TB
  subgraph 定时简报
    T[LaunchAgent 定时] --> D[ia daily run<br/>持 pi.lock 与凭据]
    D -->|POST /internal/brief/run + lease| A1[agent :8794]
  end
  subgraph 页面对话
    B[浏览器] --> G[gateway :8787] -->|POST /api/chats/…/messages| A2[agent :8794<br/>自己拿 pi.lock]
  end
  A1 --> PG[agent pi-guard] --> PI[Pi]
  A2 --> PG
  PI -->|按 .pi/mcp.json 启动| M[agent mcp]
  M -->|POST /internal/tools| PF[portfolio :8793]
  M -->|POST /internal/tools| R[research :8792]
  R -->|POST /internal/collect| MD[marketdata :8791]
  M & PF & R --> DB[(PostgreSQL)]
```

## 简报会话

```bash
agent brief run --session 2026-11-04          # 在本进程里跑，要求 research、portfolio 在运行
curl -sS -X POST 127.0.0.1:8794/internal/brief/run -d '{"session":"2026-11-04"}'
```

两个入口同一套逻辑：运行时用设置页选的那一套；打印 / 返回 `{attempts, complete, usage, elapsed_seconds, error, agenda}`。命令行议程完成退出 0、未完成或被拒 1（`{"error":…}`）、参数错 2。接口只在回环上、不经 `gateway`，同步返回，调用方断开即取消。

接口还接受三个可选字段（每日任务用）：

| 字段 | 说明 |
| --- | --- |
| `lease` | 调用方持有的锁凭据（见上节）。验证通过时在调用方的锁下运行，每次尝试开始前再验一次，失效则停下、`error` 记 `lease_lost`；没给或验不过一律按自己拿锁处理 |
| `spec` | `{"runtime","provider","model"}`，三项都给；代替设置页的选择 |
| `budget_seconds` | 代替 `v3.brief_budget_minutes` |

草稿、定稿与推送由每日任务做（见 [go-daily](go-daily.md)）。

## 真实 Pi 冒烟：`backend/scripts/pi-smoke.sh`

**会启动真实 Pi、读写 `~/.pi-ia`、产生模型费用。先征得使用者同意再跑。** 本期只交付脚本，没有执行。

前提：

1. Pi 已按 [pi-unattended](../archive/v3/operations/pi-unattended.md) 装好并登录；
2. 本机 55433 上有一个新建的空库（脚本只接受本机 55433 的地址，其他一律拒绝）；
3. 装有 `psql`，8790、8792–8794 端口空闲；
4. 本机没有别的 Pi 任务在跑，或把 `INVESTMENT_ASSISTANT_RUNTIME_BASE` 设成它们用的目录（脚本默认用 `.local/pi-smoke/runtime`，与线上的锁互不可见）。
   脚本默认使用自己的空助手配置（`.local/pi-smoke/config.json`）；要用别的配置就显式给 `INVESTMENT_ASSISTANT_CONFIG`，其中的 `v3.briefs_dir` 会改变运行时目录。

```bash
createdb -h 127.0.0.1 -p 55433 -U test p4_smoke
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p4_smoke \
  backend/scripts/pi-smoke.sh --dry-run                      # 只检查并打印要做什么
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p4_smoke \
IA_SMOKE_PROVIDER=<提供方> IA_SMOKE_MODEL=<模型> backend/scripts/pi-smoke.sh   # 简报、对话各一轮；可只传 brief 或 chat
dropdb -h 127.0.0.1 -p 55433 -U test p4_smoke
```

### 线上模式 `--live`

需要与运行中的线上服务共用 `pi.lock` 做冒烟时使用：

```bash
INVESTMENT_ASSISTANT_RUNTIME_BASE="$RUNTIME" INVESTMENT_ASSISTANT_DATABASE_URL=… \
IA_SMOKE_PROVIDER=… IA_SMOKE_MODEL=… backend/scripts/pi-smoke.sh --live
```

- `INVESTMENT_ASSISTANT_RUNTIME_BASE` 必须在进程环境里**显式**给出线上服务用的那个已存在的目录，缺了或目录不存在就退出 1。冒烟起的 `agent` 因此和线上服务拿同一把 `<目录>/pi.lock`：冒烟期间线上对话得到 409，冒烟的简报遇到线上会话也会被拒，不会在 `~/.pi-ia` 上同时起两个 Pi。
- 编译、连库、启动任何东西**之前**，脚本以只读方式对 `pi.lock` 探一次互斥锁（立即放开，文件不存在即空闲，不创建、不截断）。锁被占用（线上有对话或每日任务在跑）时打印「线上有 Pi 任务在用 pi.lock（持有者：…），本次不启动 Pi」并退出 1。`--dry-run --live` 在锁空闲时多打印一行「pi.lock：空闲」。
- 线上模式下简报的工作目录写在线上的 `briefs/<种子交易日>/attempt-N`。
- 不带 `--live` 时行为不变：运行时目录默认在 `.local/pi-smoke/runtime`。

脚本迁移空库、灌 `backend/testdata/mcp/seed.sql`，起 `portfolio`、`research`、`agent`、`gateway`（与工具面连同一个库），保存运行时后跑简报和一轮带工具调用的追问。通过的标准：简报议程完成；对话有 `done`、没有 `error`、至少一次工具调用。最后列出本次的工具调用记录。

## 部署注意事项

生产 PM2 模板见 [deploy/pm2/README.md](../../deploy/pm2/README.md)，本机/备选模板与渲染脚本见 [deploy/README](../../deploy/README.md)。和 `agent` 有关的两点：

- 构建 `agent` 时**不要**带 `-tags fakescript`；
- `INVESTMENT_ASSISTANT_RUNTIME_BASE` 全部进程取同一个绝对路径。
