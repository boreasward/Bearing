# Go 版每日任务

每日任务的 Go 版：采集与事实、简报会话、终稿、Discord 推送、周报。步骤与取值与 Python 版相同；业务说明（五件事、体检、信号与计划、周报、简报文件在哪）见 [daily-run.md](daily-run.md)，Python 版的原文归档在 [archive/v3/operations/daily-run.md](../archive/v3/operations/daily-run.md)。切换步骤见 [go-cutover.md](go-cutover.md)。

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
    Note over D,A: agent 不可用（连不上、断开、非 200、200 + cancelled）：退出 1，到此为止，<br/>不关信号、不定稿、不推送；agent 恢复后重跑
    D->>R: signals/close-unprocessed（会话跑完或 Pi 起不来都做）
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
| `agent`（非必需） | 不在：记一行日志，继续（无模型日不受影响；要跑会话时按下面的「agent 不可用」退出 1） |
| `agent` 的 `/internal/healthz` 报的 `runtime_base` 与本进程解析出的运行时目录相同 | 不同（两边的 `pi.lock` 不是同一把）：`运行时目录不一致：本进程 <目录>，agent <目录>`，退出 1，不写、不推。写法不同、结尾斜杠、符号链接指向同一目录不算不同；`agent` 没报这个字段时记 `skipped`，继续 |
| `marketdata`（只在要采集时查） | 记一行日志，继续；事实任务记采集失败、用库里的数据 |
| 每个答得上来的服务的 `/internal/dbid` 与本进程相同 | `数据库不一致：<服务> 连的库与本进程不同`，退出 2，不写、不推 |

库指纹由库名、库 oid、服务器端口与启动时间算出，不含主机名与凭据。

服务在生产 GCP VM 上由 **PM2** 保活（`autorestart: true` + `pm2 startup systemd`，详见 [deploy/pm2/README.md](../../deploy/pm2/README.md)），本机或自建 Linux 也可由 launchd / systemd 保活（`KeepAlive` / `Restart=always`）：开机或崩溃后几秒内会回来。定时任务撞上某个服务不在时按上表退出非零，处理办法是看该服务的日志、确认健康后手工再跑一次 `ia daily run`（带上与定时任务相同的 `INVESTMENT_ASSISTANT_RUNTIME_BASE`，生产为 `/var/lib/investment-assistant`；本机命令见 [go-cutover](go-cutover.md#整体回滚合并前)与它的「观察期」）。

手工检查：

```bash
for port in 8791 8792 8793 8794 8795; do curl -fsS "http://127.0.0.1:$port/internal/healthz"; echo " :$port"; done
```

## 运行中出错

| 情形 | 行为 |
| --- | --- |
| 事实任务说库不能用（缺迁移等） | `数据库不可用：…`，退出 2 |
| 事实任务其他失败、连接断 | 退出 1 |
| **agent 不可用**：简报会话请求连不上、连接被重置、任何非 200（5xx、409 含 `brief_running`、`lease_invalid`、503 `agent_shutting_down`）、或 200 加 `error: cancelled`（agent 关停时中途停了会话） | `agent 不可用：<原因>；当天没有定稿、没有推送，agent 恢复后重跑 ia daily run 即可`，**退出 1**。简报行仍是 `draft`，`pushed_final_at` 为空，不关买入信号、不渲染、不推送 |
| 会话在 agent 里跑完，但 Pi 起不来、预算耗尽、超时（200 加其他 `error`） | 当作会话失败：照常收尾、定稿、推送，原因记在简报行的 `error` 里 |
| 收尾、渲染、写文件、周报某步失败 | 退出 1，已存的保留；重跑能收敛 |
| agent 恢复后重跑 | 当天跑简报会话、定稿、**推送一次**（写 `pushed_final_at`）；已推送过的日子再跑不重复推送 |
| 运行中被 SIGTERM | 仍把当天没处理的买入信号记 `unprocessed`，不定稿、不推送 |

日志在 stderr，每步一行 `daily: step=<步骤> status=ok|failed|skipped|busy`，步骤为 `lock`、`preflight`、`facts`、`brief_row`、`session`、`close_unprocessed`、`render`、`push`、`weekly`。日志里没有 webhook 地址与库地址。

### 为什么 agent 不可用不再定稿

第 5 期曾把「agent 连不上」当成会话失败：议程问 `research`，照常定稿并推送一份没有模型内容的简报，而定稿的日子之后不会再补。Python 版没有独立的 agent 进程，那条约定照搬的是「运行时起不来」，不适用于「agent 进程暂时不在」。11:30 碰上 agent 重启、部署或崩溃时，现在退出 1 并保持草稿，重跑即可补出完整简报；定时任务退出 1 且日志是「agent 不可用」时，先等 agent 起来再手工重跑，而不是直接回滚（见 [go-cutover](go-cutover.md) 的「观察期」）。

## 总时限

整次运行（从拿到 `pi.lock` 起）有一个总时限，到点就停，不会永远占着 `pi.lock`。

- **默认值**：事实任务 45 分钟 + 简报预算（配置 `v3.brief_budget_minutes`，默认 20 分钟）+ 15 分钟余量。预算 20 分钟时是 80 分钟，预算 60 分钟时是 120 分钟。
- **改法**：`ia daily run --timeout 90m`，或环境变量 `IA_DAILY_TIMEOUT=90m`（Go 时长写法，必须大于 0）；命令行参数优先于环境变量。`scheduler` 服务的 `POST /internal/daily/run` 读环境变量。值写错时 `ia` 打印中文原因并退出 1，不拿锁、不开跑；`scheduler` 回 500，不开跑。
- **各调用另有超时**（都在总时限之内）：

| 调用 | 超时 |
| --- | --- |
| 开跑前检查 | 每次 5 秒 |
| `FactsRun`（事实任务，含采集） | 45 分钟 |
| `BriefRun`（简报会话） | 简报预算 + 5 分钟 |
| `CloseUnprocessed`（关未处理的买入信号） | 1 分钟，不随总时限取消 |
| `RenderBrief` | 2 分钟 |
| 推送（一条消息的全部分段） | 2 分钟，不随总时限取消 |
| `Weekly`（周报） | 2 分钟 |
| `agent` 读议程（`agendaOf`） | 10 秒，调用方取消后也最多再等 10 秒（`BriefDeps.AgendaTimeout`） |

**到点时哪些落库、哪些不推**（`backend/internal/scheduler/service/timeout_test.go` 里的测试证明前三行与推送一行，渲染与周报两行没有单独的测试，见表；任何情况下返回时 `pi.lock` 都已释放，重跑收敛）：

| 到点时在做 | 已落库 | 推送 | 退出码 | 测试 |
| --- | --- | --- | --- | --- |
| 事实任务（research 不回话、库锁等住） | 什么都没写，没有简报行 | 不推 | 1，`每日任务超过总时限 <时限>` | `TestRunDailyTimeout` |
| 简报会话 | 简报行保持 `draft`；agent 收到断开、取消会话；`scheduler` 照原逻辑把当天没处理的买入信号关成 `unprocessed`（与被 SIGTERM 中断相同） | 不推，不渲染 | 1 | `TestTimeoutDuringSession` |
| 渲染 | 已写的行保留（草稿行、定稿行已更新的部分） | 不推 | 1 | 没有单独的测试：渲染与事实任务共用同一条「调用带超时、到点返回错误」的路径，由 `TestRunDailyTimeout` 的机制证明 |
| 推送一条消息的中途 | 这条消息的全部分段**发完**并记 `pushed_final_at`（不会切成半截，重跑不重复推已记的那条） | 下一条（周报）不开始 | 1 | `TestTimeoutDuringPushFinishesMessage` |
| 周报 | 周报行按已写的保留 | 周报没发出的不推 | 1 | 没有单独的测试，同上；周报开始前的「到点就不开始」由 `TestTimeoutDuringPushFinishesMessage` 证明 |

## 已知残余风险

**`scheduler` 被 `SIGKILL` 时，`agent` 收尾期间对话能起一轮。**（R5-S5，选「记为已知残余风险」，不做收尾锁。）

- **窗口**：`SIGKILL` 让内核立刻释放 `pi.lock`；`agent` 随请求断开杀掉 Pi，最多等 5 秒（`reapWait`），`agent mcp` 做完在途的工具调用最多再等 2 分钟（`drainGrace`）。这段时间里对话拿得到锁、能起一轮，两个运行时可能同时写。
- **后果**：同一时段多一轮对话；两边写入的仍然各是事务内的完整写入，最坏是同一交易日的简报会话与一轮对话交错，没有写出半截的行。
- **不修的理由**：`SIGKILL` 只来自人工 `kill -9` 或系统强杀，launchd 对日历任务不发这个信号；有了总时限之后，正常的停止都走取消、等会话收尾；收尾锁要在 `agent` 里另持一把与 lease 并行的锁，改动跨 `runlock`、`agent` 与第 5 期的互斥证明，收益只覆盖这个窗口。

以下几条来自第 6 期合并后的终审，记为残余风险，不挡切换：

- **简报会话超时也有同样的窗口。** 会话超过「预算 + 5 分钟」后 `scheduler` 返回并放开 `pi.lock`，`agent` 在 lease 下运行、自己不持锁，在途的那次尝试最多再要 2 分钟（`drainGrace`）才停。窗口与后果同上一条；只在会话本身超时才出现。
- **agent 不可用时没有通知。** 每日任务退出 1、不定稿不推送（见上文），但不另推错误消息；靠观察期「13:00 还没收到简报」发现。重跑补推只对当天有效：隔天再跑，交易日已经变了，前一天的简报不会补。
- **systemd 的 `After=` 只等进程起来，不等就绪。** 开机后马上补跑时，服务还没就绪，每日任务可能退出 2；`Persistent=` 不会再补，需要手工再跑一次。只影响 Linux 部署。
- **总时限按「醒着的时间」算。** macOS 上 Go 的计时用 `mach_absolute_time`，睡眠期间不走。线上 Python 历史里有两次事实任务按墙钟跑了 150 分钟和 470 分钟，查 `pmset -g log` 是机器那段时间在睡眠、只有短暂的 DarkWake；醒着时事实任务一般 1.5–3 分钟，45 分钟上限不会误伤。反过来说，机器睡着时 Go 版同样不会因为墙钟超时而放弃，表现与 Python 版相同。

## 推送

- 地址：配置文件 `notify.webhooks` 优先，其次环境变量 `DISCORD_WEBHOOK_SIGNALS`、`DISCORD_WEBHOOK_EARNINGS`；代理取法见下。
- 超过 1900 字的消息按行分段。某段失败时已发出的段不撤回，本条不记为已推，下次运行从第一段重发。
- 只有发出去了才记 `pushed_error_at` / `pushed_final_at` / `pushed_weekly_at`；记过的不再推。
- 推送失败：stderr `推送失败：<种类>：<原因>`，退出 1，不打印结果。简报推送失败时本次不出周报。

### 代理

> 这一节讲 **读取** 规则。**美西 GCP VM 生产环境直连外网，不配置任何代理变量**（环境文件与 PM2 / systemd 单元中均不含 `*_proxy` 与 `NODE_USE_ENV_PROXY`）。若在需要代理的本机 macOS 环境运行，代理按服务注入，见 [deploy/README](../../deploy/README.md)：只有 `agent`（对话里的 Pi）带代理，每日任务（`ia daily run`）与其余服务不设，`.env` 里也不写。

推送与 Nasdaq、SEC、FRED 采集按 Python `requests` 的规则选代理（`backend/internal/platform/httpx/proxy.go`）：

```mermaid
flowchart TB
  V{"进程环境与 .env 里有非空的<br/>任何 *_proxy 变量？"}
  V -- 有 --> E["只用变量：小写名优先，all_proxy 兜底，no_proxy 例外<br/>（只设了 no_proxy 就是直连）"]
  V -- 没有 --> M{"macOS？"}
  M -- 是 --> S["scutil --proxy 的 HTTP / HTTPS 代理与例外列表<br/>每个请求读一次"]
  M -- 否 --> D["直连"]
```

- 回环地址一律直连（Python 只按例外列表判断；发往本机的只有测试）。
- Yahoo 与 Pi 不读系统代理，两版相同。Go 的 Yahoo 客户端只认 `HTTPS_PROXY` / `https_proxy`。

## 测试用开关

只有 `-tags fakescript` 构建的二进制认 `IA_DAILY_NOW`（运行时刻，RFC 3339）和 `IA_NOTIFY_SINK`（消息写进这个文件，不发出去）。默认构建忽略它们并在 stderr 说一句。

## 命令行

```bash
ia daily run [--no-collect] [--runtime pi|fake --provider … --model …] [--env-file 文件]
ia daily settings show | options | set --runtime … --provider … --model …
```

参数、stdout 与退出码与 Python 版的 `daily` 命令相同（对照用例冻结在 `backend/testdata/cli/daily/`，是当时从 Python 版导出的）。`run` 打印一行结果 JSON；退出码 0 有简报、1 事实任务出错或某步失败、2 参数或数据库、3 已有会话在跑。

和 Python 版不同的地方：

- stderr 另有 `daily: step=…` 步骤日志；
- 参数错误的用法行写的是 `ia …`，`error:` 后面的句子相同。

`ia daily run` 比 Python 命令多一个 `--timeout`（整次运行的总时限，见上文「总时限」）。`--env-file` 与仓库 `.env` 的用法同 `load_dotenv`：进程环境里已有的变量优先。`settings set` 只写三个键，不像设置页那样把别的运行时的对话改成只读（Python 命令行也不改）。

## 切换期间：与 Python 版互斥

切换期间（Python 版还没有停）两版用同一把锁。Go 每日任务持锁时：经 `gateway` 或 Python 页面服务发对话得到 409 `brief_running`，Python `daily run`、第二个 `ia daily run`、触发接口都是忙，没有 lease 的 `/internal/brief/run` 与 `agent brief run` 被拒。Python 持锁时 `ia daily run` 退出 3，什么都不写。发起进程被杀后锁由内核释放，`agent` 随请求断开结束会话与 Pi。两个方向的自动化测试在 `backend/cmd/ia/daily_lock_test.go` 与 `backend/internal/platform/runlock/runlock_test.go`：Python 一侧用 `backend/internal/platform/runlock/locktest` 的子进程，按 Python 版 `lock.py` 的语义持锁、也按那种方式抢锁，不需要 Python；当时用真实 Python 程序做的对照留在运行记录里（`docs/team/20261209-1357-go-react-6/python-tests.md`）。Python 版停掉之后这一节只剩历史意义。

## 影子运行

同一份 dump 上让 Python 与 Go 各跑一次**整个**每日任务并比对。切换前和观察期都用它。Python 一侧来自保留 Python 的检出（`--legacy-root`，建法见 [go-shadow-run.md](go-shadow-run.md#前提)），不给时命令最先退出 2。

```bash
cd backend
# 离线种子：一条命令可重跑，不需要任何外部数据
go run ./cmd/ia shadow-run --daily --seed --legacy-root ../.local/legacy-68e8a440 --python <装好依赖的 python> \
  --server postgresql://test@127.0.0.1:55433/workbench_test_p6

# 真实 dump（pg_dump -Fc）。--config 传线上配置的路径即可，工具只读它的副本
go run ./cmd/ia shadow-run --daily --dump <文件> --session <交易日> --config <线上 config> \
  --legacy-root ../.local/legacy-68e8a440 --python <python> \
  --server postgresql://test@127.0.0.1:55433/workbench_test_p6 --out ../.local/shadow
```

退出码：0 零差异，1 有差异，2 跑不起来。`--self-check` 比对前改 Go 一侧终稿的一个字符，应当报出并退出 1。`--keep` 保留两个库。

```mermaid
flowchart TB
  D[dump] --> R1[(p5_sd_py)]
  D --> R2[(p5_sd_go)]
  R1 --> S[脚本：当日简报模式工具调用 + 总结]
  R1 --> B[两库执行同一段 shadow_rollback.sql]
  R2 --> B
  B --> P[Python run_daily]
  B --> G[Go：research、portfolio、agent + ia daily run]
  S --> P
  S --> G
  P --> C[比对与报告]
  G --> C
```

**不会碰到外面**：数据库只认本机 55433 且自建自删；配置用副本（去掉 `notify`，输出目录改到本次运行目录下）；推送写进 `pushes.jsonl`；运行时是 `fake`，Pi 路径指向一个只留记号的脚本（出现记号即失败）；代理变量指向一个没人监听的地址；Go 服务在一个没有 `.env` 的目录里启动。

**回退**（`backend/cmd/ia/shadow_rollback.sql`，原是 `scripts/shadow/rollback.sql`）：真实 dump 取自当天任务跑完之后，所以两边都先抹掉当天会话与推送的结果——持仓复查、信号复核结论、买入信号的去向（`active_plan`、`earnings` 是事实任务自己的，保留）、被否决作废与因论点失效改过的计划、当天会话新建的计划（连同记在它上面的成交与事件）、简报行、简报模式的工具调用。宿主复查对计划的改动不回退。报告列出每一步改了几行。

**看报告**（`<out>/<交易日>-<随机>/report.md`）：开头是脚本条数与两边实际执行条数、会话尝试次数、回退行数、「本次没有新写入、只比到已有行的类别」；然后是每类两边条数与差异数，差异逐条列在后面。「空跑检查」出现说明这次比对没有意义（工具调用没按脚本执行，或没有任何推送）。脚本只放一遍：当天议程没做完时两边都在第 2 次尝试停下，次数不随时间变化。

抹平的只有：自增 id、本次运行写下的时刻（两边共用的固定时刻照比）、运行号、耗时、两边各自的目录前缀。报告里有数据原文，只留在 `.local/`，不要提交。
