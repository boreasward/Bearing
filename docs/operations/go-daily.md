# Go 版每日任务

每日任务的 Go 版：采集与事实、简报会话、终稿、Discord 推送、周报。步骤与取值与 Python 版（`investment_assistant/daily/job.py`）相同；Python 版仍是线上在跑的那个，见 [daily-run.md](daily-run.md)。切换步骤见 [go-cutover.md](go-cutover.md)。

## 谁来跑

同一个函数 `scheduler/service.RunDaily` 有两个入口：

| 入口 | 用途 |
| --- | --- |
| `ia daily run` | 定时器用它：退出码就是任务结果，定时器能记失败；不依赖 `scheduler` 服务活着 |
| `POST /internal/daily/run`（`scheduler`，`127.0.0.1:8795`，`IA_SCHEDULER_ADDR`） | 手工触发。只监听回环，非回环地址拒绝启动；健康检查 `GET /internal/healthz` |

触发接口的请求体可省；`{"collect": false}` 不采集，`{"spec": {"runtime", "provider", "model"}}` 临时指定模型。响应是 `{"exit_code", "result", "error"}`：

| HTTP | exit_code | 情形 |
| --- | --- | --- |
| 200 | 0 | 定稿（`final`）或无模型（`draft`） |
| 500 | 1 | 事实任务出错（`result.status = error`），或推送等某一步失败（看 `error`） |
| 503 | 2 | 库不可用，或某个服务连的是另一个库 |
| 400 | 2 | 请求体不对 |
| 409 | 3 | 已有会话在跑 |

调用方断开不会停掉正在跑的任务；停掉 `scheduler` 服务会。

## 一次运行

```mermaid
sequenceDiagram
  participant D as RunDaily（ia / scheduler）
  participant R as research
  participant A as agent
  participant P as portfolio
  participant N as Discord
  D->>D: 持 pi.lock（brief）+ lease；忙则退出 3
  D->>R: 开跑前检查（healthz、dbid；portfolio、agent、marketdata 同）
  D->>R: POST /internal/facts/run（采集 + 事实任务）
  alt 事实任务出错
    D->>D: 简报行 error
    D->>N: 错误通知（只推一次）
  else 无模型
    D->>D: 简报行 draft
    D->>R: signals/close-unprocessed、brief/render
  else 简报会话日
    D->>D: 简报行 draft（带 runtime / provider / model）
    D->>A: POST /internal/brief/run（带 lease）
    D->>R: signals/close-unprocessed（会话成败都做）
    D->>D: 简报行 final（用量、耗时、议程、原因）
    D->>R: brief/render → <交易日>.md
    D->>N: 简报（只推一次）
  end
  D->>P: 每周最后一个交易日：POST /internal/weekly
  D->>N: 周报（只推一次）
  D->>D: 释放锁
```

## 锁与 lease

整段运行持同一把 `<运行目录>/pi.lock`（持有者记为 `brief`），和 Python 版、Go 对话是同一把锁，互相排斥。简报会话在 `agent` 里跑：`RunDaily` 把一次性的 lease 交给它，`agent` 核对 lease 属于当前持锁者才在锁下运行；没有 lease 的请求照常撞锁。细节见 [go-agent.md](go-agent.md)。

`<运行目录>` 由配置的 `v3.briefs_dir` 决定，所以 `scheduler`（或 `ia`）与 `agent`、`research` 要读同一份配置、从同一个工作目录启动。

## 开跑前检查

持锁之后、写任何东西之前依次检查：

| 检查 | 不通过时 |
| --- | --- |
| 本进程的库连接 | `数据库不可用：数据库不可达`，退出 2 |
| `research`、`portfolio` 的健康检查与库指纹 | `数据库不可用：<服务> 服务不可达`，退出 2，不写、不推 |
| `agent` | 记一行日志，继续；会话按失败处理（无模型日不受影响） |
| `marketdata`（只在要采集时查） | 记一行日志，继续；事实任务记采集失败、用库里的数据 |
| 每个答得上来的服务的 `/internal/dbid` 与本进程相同 | `数据库不一致：<服务> 连的库与本进程不同`，退出 2，不写、不推 |

库指纹由库名、库 oid、服务器端口与启动时间算出，不含主机名与凭据。

服务都由 launchd / systemd 保活（`KeepAlive` / `Restart=always`）：开机或崩溃后几秒内会回来。定时任务撞上某个服务不在时按上表退出非零，处理办法是看该服务的日志、确认健康后手工再跑一次 `ia daily run`。

手工检查：

```bash
for port in 8791 8792 8793 8794 8795; do curl -fsS "http://127.0.0.1:$port/internal/healthz"; echo " :$port"; done
```

## 运行中出错

| 情形 | 行为 |
| --- | --- |
| 事实任务说库不能用（缺迁移等） | `数据库不可用：…`，退出 2 |
| 事实任务其他失败、连接断 | 退出 1 |
| 简报会话请求连不上、断开、5xx | 当作会话失败：原因记 `agent 服务不可达：…`，议程问 `research`；照常收尾、定稿、推送 |
| `agent` 拒绝 lease | 同上，原因记 `lease_rejected` |
| 收尾、渲染、写文件、周报某步失败 | 退出 1，已存的保留；重跑能收敛 |
| 运行中被 SIGTERM | 仍把当天没处理的买入信号记 `unprocessed`，不定稿、不推送 |

日志在 stderr，每步一行 `daily: step=<步骤> status=ok|failed|skipped|busy`，步骤为 `lock`、`preflight`、`facts`、`brief_row`、`session`、`close_unprocessed`、`render`、`push`、`weekly`。日志里没有 webhook 地址与库地址。

## 推送

- 地址：配置文件 `notify.webhooks` 优先，其次环境变量 `DISCORD_WEBHOOK_SIGNALS`、`DISCORD_WEBHOOK_EARNINGS`；经 `HTTPS_PROXY` 等代理变量。
- 超过 1900 字的消息按行分段。某段失败时已发出的段不撤回，本条不记为已推，下次运行从第一段重发。
- 只有发出去了才记 `pushed_error_at` / `pushed_final_at` / `pushed_weekly_at`；记过的不再推。
- 推送失败：stderr `推送失败：<种类>：<原因>`，退出 1，不打印结果。简报推送失败时本次不出周报。

## 测试用开关

只有 `-tags fakescript` 构建的二进制认 `IA_DAILY_NOW`（运行时刻，RFC 3339）和 `IA_NOTIFY_SINK`（消息写进这个文件，不发出去）。默认构建忽略它们并在 stderr 说一句。

## 命令行

```bash
ia daily run [--no-collect] [--runtime pi|fake --provider … --model …] [--env-file 文件]
ia daily settings show | options | set --runtime … --provider … --model …
```

参数、stdout 与退出码同 `python -m investment_assistant.daily`（对照用例在 `contracts/cli/daily/`，由 `scripts/contracts/export_cli_daily.py` 从 Python 版生成）。`run` 打印一行结果 JSON；退出码 0 有简报、1 事实任务出错或某步失败、2 参数或数据库、3 已有会话在跑。

和 Python 版不同的地方：

- stderr 另有 `daily: step=…` 步骤日志；
- 参数错误的用法行写的是 `ia …`，`error:` 后面的句子相同。

`--env-file` 与仓库 `.env` 的用法同 `load_dotenv`：进程环境里已有的变量优先。`settings set` 只写三个键，不像设置页那样把别的运行时的对话改成只读（Python 命令行也不改）。

## 与 Python 版互斥

两版用同一把锁。Go 每日任务持锁时：经 `gateway` 或 Python 页面服务发对话得到 409 `brief_running`，Python `daily run`、第二个 `ia daily run`、触发接口都是忙，没有 lease 的 `/internal/brief/run` 与 `agent brief run` 被拒。Python 持锁时 `ia daily run` 退出 3，什么都不写。发起进程被杀后锁由内核释放，`agent` 随请求断开结束会话与 Pi。两个方向的自动化测试在 `backend/cmd/ia/daily_lock_test.go`（要一次性库与 `IA_TEST_PYTHON`）。
